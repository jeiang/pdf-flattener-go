// Command extract writes the raw data of streams behind one filter, found in PDF
// files or directories of them, to a directory. Equal streams are written once.
package main

import (
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

func main() {
	filter := flag.String("filter", "JPXDecode", "filter to look for")
	out := flag.String("out", "", "output directory")
	ext := flag.String("ext", ".jpx", "extension of the files written")
	most := flag.Int64("max", 2000, "how many streams to write at most")
	per := flag.Int("per", 40, "how many streams to take from one file at most")
	flag.Parse()
	os.MkdirAll(*out, 0o755)
	names := make(chan string, 64)
	var count, bytes_ atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for name := range names {
				b, err := os.ReadFile(name)
				if err != nil || count.Load() >= *most {
					continue
				}
				taken := 0
				streams(b, []byte("/"+*filter), func(s []byte) bool {
					sum := sha256.Sum256(s)
					dst := filepath.Join(*out, fmt.Sprintf("%x%s", sum[:8], *ext))
					if _, err := os.Stat(dst); err != nil && os.WriteFile(dst, s, 0o644) == nil {
						count.Add(1)
						bytes_.Add(int64(len(s)))
						taken++
					}
					return taken < *per && count.Load() < *most
				})
			}
		})
	}
	for _, arg := range flag.Args() {
		filepath.WalkDir(arg, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && (path == arg || strings.EqualFold(filepath.Ext(path), ".pdf")) {
				names <- path
			}
			return nil
		})
	}
	close(names)
	wg.Wait()
	fmt.Printf("%d streams, %d bytes\n", count.Load(), bytes_.Load())
}

// streams calls f with the data of every stream whose dictionary names only filter.
func streams(b, filter []byte, f func([]byte) bool) {
	at := 0
	for {
		i := bytes.Index(b[at:], filter)
		if i < 0 {
			return
		}
		at += i + len(filter)
		start := bytes.Index(b[at:], []byte("stream"))
		if start < 0 {
			return
		}
		start += at
		open := bytes.LastIndex(b[:at], []byte("obj"))
		if open < 0 || start-open > 1<<14 || bytes.Contains(b[open:start], []byte("endobj")) {
			continue
		}
		dict := b[open:start]
		if bytes.Count(dict, []byte("Decode"))-bytes.Count(dict, []byte("/Decode "))-bytes.Count(dict, []byte("/Decode["))-bytes.Count(dict, []byte("DecodeParms")) != 1 {
			continue
		}
		body := bytes.TrimPrefix(bytes.TrimPrefix(b[start+6:], []byte("\r")), []byte("\n"))
		end := bytes.Index(body, []byte("endstream"))
		if end < 0 {
			return
		}
		at = start + 6 + end
		if !f(bytes.TrimSuffix(bytes.TrimSuffix(body[:end], []byte("\n")), []byte("\r"))) {
			return
		}
	}
}
