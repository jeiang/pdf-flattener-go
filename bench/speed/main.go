//go:build unix

// Command speed measures flattening of documents that are already in memory, or with -out
// from file to file.
//
//	speed [flags] file-or-directory...
//
// With -floor it only does what no program can avoid: it reads each document and writes a
// result that is already there.
//
// Every round flattens all documents once. It prints the best round and what the
// process spent in user code and in the kernel for all of them.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	flatten "github.com/jeiang/pdf-flattener-go"
)

type document struct {
	name string
	size int
	data []byte

	result []byte // for floor
	best   time.Duration
	out    int
}

func main() {
	rounds := flag.Int("n", 5, "rounds")
	jobs := flag.Int("j", 1, "documents at a time")
	workers := flag.Int("workers", 1, "goroutines per document")
	list := flag.String("list", "", "file with one path per line")
	limit := flag.Int64("max", 1<<62, "leave out larger files")
	top := flag.Int("top", 0, "print the slowest documents")
	profile := flag.String("cpuprofile", "", "write a CPU profile of the rounds")
	memory := flag.String("memprofile", "", "write a profile of all allocations")
	dir := flag.String("out", "", "write the results to files in this directory")
	floor := flag.Bool("floor", false, "with -out, only read the documents and write results made before")
	flag.Parse()
	if *memory != "" {
		runtime.MemProfileRate = 1 << 10
	}

	names := collect(flag.Args(), *list)
	docs := make([]*document, len(names))
	var next atomic.Int64
	spread(runtime.GOMAXPROCS(0), func() {
		for {
			i := int(next.Add(1)) - 1
			if i >= len(names) {
				return
			}
			if s, err := os.Stat(names[i]); err != nil || s.Size() > *limit {
				continue
			}
			b, err := os.ReadFile(names[i])
			if err != nil {
				continue
			}
			if out, _, err := flatten.Append(nil, b, flatten.Options{Workers: 1}); err == nil {
				docs[i] = &document{name: names[i], size: len(b), data: b, best: 1 << 62, out: len(out)}
				if *floor {
					docs[i].result = out
				}
			}
		}
	})
	docs = slices.DeleteFunc(docs, func(d *document) bool { return d == nil })
	in := 0
	for _, d := range docs {
		in += d.size
		if *dir != "" {
			d.data = nil
		}
	}
	debug.FreeOSMemory()

	if *profile != "" {
		f, err := os.Create(*profile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}
	var before, after syscall.Rusage
	var memBefore, memAfter runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	syscall.Getrusage(syscall.RUSAGE_SELF, &before)
	best := time.Duration(1 << 62)
	pages := atomic.Int64{}
	for range *rounds {
		next.Store(0)
		pages.Store(0)
		start := time.Now()
		spread(*jobs, func() {
			var buf []byte
			for {
				i := int(next.Add(1)) - 1
				if i >= len(docs) {
					return
				}
				d := docs[i]
				o := flatten.Options{Workers: *workers}
				var r flatten.Report
				var err error
				out := buf
				t := time.Now()
				switch target := filepath.Join(*dir, strconv.Itoa(i)+".pdf"); {
				case *dir == "":
					out, r, err = flatten.Append(buf[:0], d.data, o)
				case *floor:
					out, err = move(target, d, buf)
				default:
					r, err = flatten.File(target, d.name, o)
				}
				d.best = min(d.best, time.Since(t))
				if err != nil {
					fmt.Fprintln(os.Stderr, d.name, err)
					continue
				}
				if *dir == "" {
					d.out = len(out)
				}
				pages.Add(int64(r.Pages))
				buf = out
			}
		})
		best = min(best, time.Since(start))
	}
	syscall.Getrusage(syscall.RUSAGE_SELF, &after)
	runtime.ReadMemStats(&memAfter)
	if *memory != "" {
		runtime.GC() // the profile ends with the last one
		f, err := os.Create(*memory)
		if err == nil {
			err = pprof.Lookup("allocs").WriteTo(f, 0)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	out := 0
	for _, d := range docs {
		out += d.out
	}
	seconds := best.Seconds()
	n := float64(*rounds)
	user := time.Duration(after.Utime.Nano()-before.Utime.Nano()).Seconds() / n
	kernel := time.Duration(after.Stime.Nano()-before.Stime.Nano()).Seconds() / n
	fmt.Printf("%d documents, %d pages, %.1f MB in, %.1f MB out\n", len(docs), pages.Load(), float64(in)/1e6, float64(out)/1e6)
	fmt.Printf("%.4f s, %.0f MB/s in, %.0f documents/s, %.0f pages/s\n", seconds, float64(in)/1e6/seconds, float64(len(docs))/seconds, float64(pages.Load())/seconds)
	fmt.Printf("per round: user %.4f s, kernel %.4f s, %.0f allocations, %.1f MB allocated, %d collections in all\n", user, kernel,
		float64(memAfter.Mallocs-memBefore.Mallocs)/n, float64(memAfter.TotalAlloc-memBefore.TotalAlloc)/n/1e6, memAfter.NumGC-memBefore.NumGC)
	if *jobs == 1 {
		sum := time.Duration(0)
		for _, d := range docs {
			sum += d.best
		}
		fmt.Printf("best times of the documents: %.4f s in all\n", sum.Seconds())
	}
	if *top > 0 {
		slices.SortFunc(docs, func(a, b *document) int { return int(b.best - a.best) })
		for _, d := range docs[:min(*top, len(docs))] {
			fmt.Printf("%10.3f ms %9d bytes in %9d out  %s\n", d.best.Seconds()*1e3, d.size, d.out, d.name)
		}
	}
}

// move reads a document into buf and writes its result to the file named target, by way of
// another name.
func move(target string, d *document, buf []byte) ([]byte, error) {
	in, err := syscall.Open(d.name, syscall.O_RDONLY, 0)
	if err != nil {
		return buf, err
	}
	if cap(buf) < d.size+1 {
		buf = make([]byte, d.size+1)
	}
	for n, k := 0, 1; k > 0; n += k {
		if k, err = syscall.Read(in, buf[n:d.size+1]); err != nil {
			return buf, err
		}
	}
	syscall.Close(in)
	out, err := syscall.Open(target+".new", syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0o644)
	if err != nil {
		return buf, err
	}
	for b := d.result; len(b) > 0; {
		n, err := syscall.Write(out, b)
		if err != nil {
			return buf, err
		}
		b = b[n:]
	}
	syscall.Close(out)
	return buf, syscall.Rename(target+".new", target)
}

func spread(n int, f func()) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(f)
	}
	wg.Wait()
}

func collect(args []string, list string) (names []string) {
	if list != "" {
		f, err := os.Open(list)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer f.Close()
		for s := bufio.NewScanner(f); s.Scan(); {
			names = append(names, s.Text())
		}
	}
	for _, a := range args {
		filepath.WalkDir(a, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".pdf") {
				names = append(names, p)
			}
			return nil
		})
	}
	return names
}
