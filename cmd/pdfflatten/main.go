// Command pdfflatten rewrites PDF files as static pages.
//
//	pdfflatten [flags] input.pdf output.pdf
//	pdfflatten [flags] -o directory input.pdf...
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"

	flatten "github.com/jeiang/pdf-flattener-go"
)

func main() {
	var o flatten.Options
	flag.StringVar(&o.Password, "password", "", "user or owner password of the input")
	flag.IntVar(&o.Workers, "workers", 0, "goroutines per document, 0 for automatic")
	flag.BoolVar(&o.Screen, "screen", false, "keep what shows on a screen instead of what prints")
	most := flag.Int("max-stream", 256, "most MiB that one stream or image may unpack to")
	dir := flag.String("o", "", "directory for the results, which keep the names of the inputs")
	jobs := flag.Int("j", runtime.GOMAXPROCS(0), "documents at a time, with -o")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: pdfflatten [flags] input.pdf output.pdf\n       pdfflatten [flags] -o directory input.pdf...\n\nA - stands for the standard input or output.")
		flag.PrintDefaults()
	}
	flag.Parse()
	o.MaxStream = *most << 20
	args := flag.Args()
	if len(args) == 0 || *dir == "" && len(args) != 2 {
		flag.Usage()
		os.Exit(2)
	}
	targets := make([]string, len(args))
	if *dir == "" {
		args, targets = args[:1], args[1:]
	} else {
		from := map[string]string{}
		for i, name := range args {
			base := filepath.Base(name)
			if other, ok := from[base]; ok {
				fmt.Fprintf(os.Stderr, "pdfflatten: %s and %s would have the same output\n", other, name)
				os.Exit(2)
			}
			from[base], targets[i] = name, filepath.Join(*dir, base)
		}
	}

	// Most documents are done before there is much garbage to collect. The limit is for the others,
	// and with less they take longer.
	atOnce := max(1, min(*jobs, len(args)))
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(400)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		each := runtime.GOMAXPROCS(0)
		if o.Workers > 0 {
			each = min(each, o.Workers)
		}
		keepBelow(uint64(atOnce*min(64+16*each, 256)) << 20)
	}

	var next atomic.Int64
	var failed atomic.Bool
	var wg sync.WaitGroup
	for range atOnce {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(args) {
					return
				}
				r, err := convert(targets[i], args[i], o)
				if err != nil {
					fmt.Fprintf(os.Stderr, "pdfflatten: %s: %v\n", args[i], err)
					failed.Store(true)
				}
				if r.Incomplete > 0 {
					fmt.Fprintf(os.Stderr, "pdfflatten: %s: %d fields or comments lack text that no font at hand can show\n", args[i], r.Incomplete)
				}
				if r.Unconverted > 0 {
					fmt.Fprintf(os.Stderr, "pdfflatten: %s: %d streams could not be converted and stay as they are\n", args[i], r.Unconverted)
				}
			}
		})
	}
	wg.Wait()
	if failed.Load() {
		os.Exit(1)
	}
}

func convert(dst, src string, o flatten.Options) (flatten.Report, error) {
	if dst != "-" && src != "-" {
		r, err := flatten.File(dst, src, o)
		var p *os.PathError
		if errors.As(err, &p) && p.Path == src {
			err = p.Err // the caller names it
		}
		return r, err
	}
	read := func() ([]byte, error) { return os.ReadFile(src) }
	if src == "-" {
		read = func() ([]byte, error) { return io.ReadAll(os.Stdin) }
	}
	in, err := read()
	if err != nil {
		return flatten.Report{}, err
	}
	if dst == "-" {
		return flatten.Write(os.Stdout, in, o)
	}
	out, r, err := flatten.Append(nil, in, o)
	if err != nil {
		return r, err
	}
	return r, os.WriteFile(dst, out, 0o666)
}

// keepBelow limits the memory to so many bytes, or to a sixteenth more than what was in use after
// the last collection. Below what a document needs, Go would collect garbage without a pause.
func keepBelow(limit uint64) {
	debug.SetMemoryLimit(int64(limit))
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	var watch func()
	watch = func() {
		runtime.AddCleanup(new(any), func(int) { // after the next collection
			metrics.Read(live)
			used := live[0].Value.Uint64()
			debug.SetMemoryLimit(int64(max(limit, used+used/16)))
			watch()
		}, 0)
	}
	watch()
}
