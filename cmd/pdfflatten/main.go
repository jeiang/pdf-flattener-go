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
	"sync"
	"sync/atomic"

	flatten "github.com/jeiang/pdf-flattener-go"
)

func main() {
	var o flatten.Options
	flag.StringVar(&o.Password, "password", "", "user or owner password of the input")
	flag.IntVar(&o.Workers, "workers", 0, "goroutines per document, 0 for automatic")
	flag.BoolVar(&o.Screen, "screen", false, "keep what shows on a screen instead of what prints")
	dir := flag.String("o", "", "directory for the results, which keep the names of the inputs")
	jobs := flag.Int("j", runtime.GOMAXPROCS(0), "documents at a time, with -o")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: pdfflatten [flags] input.pdf output.pdf\n       pdfflatten [flags] -o directory input.pdf...\n\nA - stands for the standard input or output.")
		flag.PrintDefaults()
	}
	flag.Parse()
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

	var next atomic.Int64
	var failed atomic.Bool
	var wg sync.WaitGroup
	for range max(1, min(*jobs, len(args))) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(args) {
					return
				}
				if err := convert(targets[i], args[i], o); err != nil {
					fmt.Fprintf(os.Stderr, "pdfflatten: %s: %v\n", args[i], err)
					failed.Store(true)
				}
			}
		})
	}
	wg.Wait()
	if failed.Load() {
		os.Exit(1)
	}
}

func convert(dst, src string, o flatten.Options) error {
	if dst != "-" && src != "-" {
		_, err := flatten.File(dst, src, o)
		var p *os.PathError
		if errors.As(err, &p) && p.Path == src {
			err = p.Err // the caller names it
		}
		return err
	}
	read := func() ([]byte, error) { return os.ReadFile(src) }
	if src == "-" {
		read = func() ([]byte, error) { return io.ReadAll(os.Stdin) }
	}
	in, err := read()
	if err != nil {
		return err
	}
	if dst == "-" {
		_, err = flatten.Write(os.Stdout, in, o)
		return err
	}
	out, err := flatten.Bytes(in, o)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, out, 0o666)
}
