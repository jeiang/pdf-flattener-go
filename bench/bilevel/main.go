// Command bilevel times the decoders for CCITT Group 4 and for JBIG2 on the images of PDF
// files, against libtiff and jbig2dec if -native names the program built from
// bench/native/bilevel.c.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeiang/pdf-flattener-go/bench/internal/scan"
	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/jbig2"
)

type picture struct {
	w, h          int
	globals, data []byte
}

const limit = 1 << 30

func main() {
	jb2 := flag.Bool("jbig2", false, "JBIG2 instead of CCITT")
	native := flag.String("native", "", "program to compare with")
	runs := flag.Int("n", 5, "runs, of which the best counts")
	per := flag.Int("per", 1<<30, "how many images to take from one file at most")
	flag.Parse()

	var list []picture
	coded, raw := 0, 0
	for _, arg := range flag.Args() {
		filepath.WalkDir(arg, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || path != arg && !strings.EqualFold(filepath.Ext(path), ".pdf") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil || bytes.Contains(b, []byte("/Encrypt")) {
				return nil
			}
			n := 0
			for _, p := range pictures(b, *jb2) {
				if n++; n > *per {
					break
				}
				list = append(list, p)
				coded += len(p.data)
				raw += (p.w + 7) / 8 * p.h
			}
			return nil
		})
	}
	fmt.Printf("%d images, %.2f MB coded, %.1f MB of pixels\n", len(list), float64(coded)/1e6, float64(raw)/1e6)

	report := func(name string, best time.Duration, black int) {
		fmt.Printf("%-24s %9.1f ms %7.1f MB/s coded %6.2f GB/s of pixels", name, best.Seconds()*1e3, float64(coded)/1e6/best.Seconds(), float64(raw)/1e9/best.Seconds())
		if black > 0 {
			fmt.Printf(", %d pixels black", black)
		}
		fmt.Println()
	}
	measure := func(name string, f func(round int) (black int)) {
		best, black := time.Duration(1<<62), 0
		for round := range *runs {
			start := time.Now()
			n := f(round)
			took := time.Since(start)
			if round == 0 {
				black = n // which takes time to find out
			}
			if round > 0 || *runs == 1 {
				best = min(best, took)
			}
		}
		report(name, best, black)
	}
	if *jb2 {
		var d jbig2.Decoder
		one := func(d *jbig2.Decoder, p *picture, round int) (black int) {
			var g *jbig2.Globals
			if p.globals != nil {
				g = jbig2.ParseGlobals(p.globals, limit)
			}
			b, _ := d.Decode(p.data, g, p.w, p.h, limit)
			if b != nil && round == 0 {
				pix, stride := b.Words()
				for y := range min(b.H, p.h) {
					for _, w := range pix[y*stride:][:stride] {
						black += bits.OnesCount64(w)
					}
				}
			}
			return black
		}
		measure("one by one", func(round int) (black int) {
			for i := range list {
				black += one(&d, &list[i], round)
			}
			return black
		})
		if jbig2.Enough() > 0 {
			measure("16 at the same time", func(round int) (black int) {
				i := 0
				jbig2.Together(func() func(*jbig2.Decoder) {
					if i == len(list) {
						return nil
					}
					p := &list[i]
					i++
					return func(d *jbig2.Decoder) { black += one(d, p, round) }
				})
				return black
			})
		}
	} else {
		var d ccitt.Decoder
		var buf []byte
		measure("pixels", func(round int) (black int) {
			for i := range list {
				p := &list[i]
				buf, _, _ = d.Decode(buf[:0], p.data, ccitt.Params{K: -1, Columns: p.w, Rows: p.h, BlackIs1: true}, limit)
				if round == 0 {
					for _, b := range buf {
						black += bits.OnesCount8(b)
					}
				}
			}
			return black
		})
		measure("changes between rows", func(int) int {
			for i := range list {
				p := &list[i]
				if d.Start(p.data, ccitt.Params{K: -1, Columns: p.w, Rows: p.h, BlackIs1: true}, limit) {
					for !d.Next().Last {
					}
				}
			}
			return 0
		})
	}
	if *native == "" {
		return
	}
	f, err := os.CreateTemp("", "bilevel")
	if err != nil {
		panic(err)
	}
	defer os.Remove(f.Name())
	for _, p := range list {
		var head []byte
		for _, x := range []int{p.w, p.h, len(p.globals), len(p.data)} {
			head = binary.LittleEndian.AppendUint32(head, uint32(x))
		}
		f.Write(append(append(head, p.globals...), p.data...))
	}
	f.Close()
	kind := "ccitt"
	if *jb2 {
		kind = "jbig2"
	}
	out, err := exec.Command(*native, kind, f.Name(), strconv.Itoa(*runs)).Output()
	var ms float64
	var black int
	if _, e := fmt.Sscan(string(out), &ms, &black); err != nil || e != nil {
		fmt.Fprintln(os.Stderr, "bilevel:", err, e)
		os.Exit(1)
	}
	report(map[string]string{"ccitt": "libtiff", "jbig2": "jbig2dec"}[kind], time.Duration(ms*1e6), black)
}

var (
	number = map[string]*regexp.Regexp{}
	shared = regexp.MustCompile(`/JBIG2Globals\s+(\d+)\s+(\d+)\s+R`)
)

func init() {
	for _, key := range []string{"K", "Columns", "Width", "Height"} {
		number[key] = regexp.MustCompile("/" + key + `\s+(-?\d+)\b(?:\s+\d+\s+R)?`)
	}
}

// pictures returns the images whose dictionaries say all there is to know.
func pictures(b []byte, jb2 bool) (list []picture) {
	filter := "CCITTFaxDecode"
	if jb2 {
		filter = "JBIG2Decode"
	}
	scan.Streams(b, filter, func(dict, data []byte) bool {
		get := func(key string, missing int) int {
			m := number[key].FindSubmatch(dict)
			if m == nil {
				return missing
			}
			if bytes.HasSuffix(m[0], []byte("R")) {
				return 0
			}
			n, _ := strconv.Atoi(string(m[1]))
			return n
		}
		p := picture{w: get("Width", 0), h: get("Height", 0), data: data}
		if jb2 {
			if m := shared.FindSubmatch(dict); m != nil {
				p.globals = object(b, string(m[1])+" "+string(m[2])+" obj")
				if p.globals == nil {
					return true
				}
			}
		} else if get("K", 0) >= 0 || get("Columns", 1728) != p.w || bytes.Contains(dict, []byte("EncodedByteAlign")) {
			return true
		}
		if p.w > 0 && p.h > 0 && p.w*p.h < 1<<30 && len(data) > 0 {
			list = append(list, p)
		}
		return true
	})
	return list
}

// object returns the data of the stream with this head, which must not have a filter.
func object(b []byte, head string) []byte {
	i := bytes.Index(b, []byte("\n"+head))
	if i < 0 {
		return nil
	}
	b = b[i:]
	start, end := bytes.Index(b, []byte("stream")), bytes.Index(b, []byte("endstream"))
	if start < 0 || end < start || bytes.Contains(b[:start], []byte("/Filter")) {
		return nil
	}
	return bytes.TrimPrefix(bytes.TrimPrefix(b[start+6:end], []byte("\r")), []byte("\n"))
}
