// Command jpxcheck compares the JPEG 2000 decoder with OpenJPEG's on every image
// named on the command line, component by component.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeiang/pdf-flattener-go/internal/jpx"
)

func main() {
	opj := flag.String("opj", "opj", "path of the program built from bench/native/opj.c")
	refs := flag.String("refs", "", "directory of reference images to compare with instead")
	both := flag.Bool("theirs", false, "compare OpenJPEG with the reference images")
	verbose := flag.Bool("v", false, "also list images that agree")
	jobs := flag.Int("j", 1, "images to check at a time")
	runs := flag.Int("time", 0, "instead compare the best time of this many runs")
	flag.Parse()
	if *runs > 0 {
		race(flag.Args(), *opj, *runs)
		return
	}
	counts := map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	names := make(chan string)
	for range *jobs {
		wg.Go(func() {
			dir, err := os.MkdirTemp("/dev/shm", "jpxcheck")
			if err != nil {
				panic(err)
			}
			defer os.RemoveAll(dir)
			for name := range names {
				verdict, note := compare(name, *opj, *refs, dir, *both)
				mu.Lock()
				counts[verdict]++
				if *verbose || verdict != "same" && verdict != "close" {
					fmt.Printf("%-8s %s %s\n", verdict, filepath.Base(name), note)
				}
				mu.Unlock()
			}
		})
	}
	for _, name := range flag.Args() {
		names <- name
	}
	close(names)
	wg.Wait()
	fmt.Println(counts)
}

func compare(name, opj, refs, dir string, both bool) (verdict, note string) {
	defer func() {
		if r := recover(); r != nil {
			verdict, note = "PANIC", fmt.Sprint(r)
		}
	}()
	data, err := os.ReadFile(name)
	if err != nil {
		return "error", err.Error()
	}
	theirs, theirErr := []byte(nil), error(nil)
	if refs == "" {
		theirs, theirErr = openjpeg(data, opj, dir)
	}
	start := time.Now()
	im, err := jpx.Parse(data, 1<<30)
	if err != nil {
		if theirErr != nil {
			return "refused", err.Error()
		}
		return "FAILED", err.Error()
	}
	planes, geo, err := decode(im)
	took := time.Since(start)
	note = fmt.Sprintf("%dx%dx%d %v", im.Width, im.Height, len(im.Components), took.Round(time.Microsecond))
	if err != nil {
		note += " " + err.Error()
	}
	if refs != "" {
		var ok bool
		if theirs, ok = reference(im, refs, name); !ok {
			return "no-ref", note
		}
	}
	if theirErr != nil {
		return "only-us", note
	}
	if both {
		b, err := openjpeg(data, opj, dir)
		if err != nil {
			return "error", err.Error()
		}
		for i, p := range planes {
			for k := range p {
				v := int32(binary.LittleEndian.Uint32(b))
				if im.Components[i].Signed {
					v += 1 << (im.Components[i].Depth - 1)
				}
				p[k], b = v, b[4:]
			}
		}
	}
	worst, differ, total := 0, 0, 0
	at := 0
	var each []string
	for i, p := range planes {
		before := worst
		worst = 0
		if at+4*len(p) > len(theirs) {
			return "SIZE", fmt.Sprintf("%s: %d bytes, component %d needs %v", note, len(theirs), i, geo)
		}
		for _, v := range p {
			t := int(int32(binary.LittleEndian.Uint32(theirs[at:])))
			at += 4
			if im.Components[i].Signed {
				t += 1 << (im.Components[i].Depth - 1)
			}
			d := max(int(v)-t, t-int(v))
			if d != 0 {
				differ++
			}
			worst = max(worst, d)
			total++
		}
		each = append(each, strconv.Itoa(worst))
		worst = max(worst, before)
	}
	if at != len(theirs) {
		return "SIZE", fmt.Sprintf("%s: %d of %d bytes", note, at, len(theirs))
	}
	note += fmt.Sprintf(" worst %v, %.3f%% differ", each, 100*float64(differ)/float64(max(total, 1)))
	switch {
	case worst == 0:
		return "same", note
	case worst <= 1:
		return "close", note
	}
	return "DIFFER", note
}

// decode returns the samples of each component at its own resolution.
func decode(im *jpx.Image) ([][]int32, []string, error) {
	full := make([][]int32, len(im.Components))
	for i := range full {
		full[i] = make([]int32, im.Width*im.Height)
	}
	err := im.Decode(jpx.Samples, 16, func(s *jpx.Strip) {
		for i, p := range s.Planes {
			for y := range s.Rows {
				copy(full[i][(s.Y+y)*im.Width:], p[y*s.Stride:][:im.Width])
			}
		}
	})
	planes := make([][]int32, len(full))
	var geo []string
	for i := range planes {
		w, h := im.Size(i)
		for y := range h {
			for x := range w {
				px, py := im.Pixel(i, x, y)
				v := int32(-1)
				if px < im.Width && py < im.Height {
					v = full[i][py*im.Width+px]
				}
				planes[i] = append(planes[i], v)
			}
		}
		geo = append(geo, fmt.Sprintf("%dx%d", w, h))
	}
	return planes, geo, err
}

// reference reads the PGX images that come with the conformance files.
func reference(im *jpx.Image, dir, name string) ([]byte, bool) {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	var out []byte
	for i := range im.Components {
		b, err := os.ReadFile(fmt.Sprintf("%s/c1%s_%d.pgx", dir, base, i))
		if err != nil {
			return nil, false
		}
		head, body, _ := bytes.Cut(b, []byte("\n"))
		f := strings.Fields(strings.NewReplacer("+", " ", "-", " ").Replace(string(head)))
		signed := bytes.Contains(head, []byte("-"))
		depth, _ := strconv.Atoi(f[2])
		for len(body) > 0 {
			var v int32
			switch {
			case depth > 8 && f[1] == "ML":
				v, body = int32(binary.BigEndian.Uint16(body)), body[2:]
			case depth > 8:
				v, body = int32(binary.LittleEndian.Uint16(body)), body[2:]
			default:
				v, body = int32(body[0]), body[1:]
			}
			if signed {
				v = v << (32 - depth) >> (32 - depth)
			}
			out = binary.LittleEndian.AppendUint32(out, uint32(v))
		}
	}
	return out, true
}

func openjpeg(data []byte, opj, dir string) ([]byte, error) {
	in, out := filepath.Join(dir, "in.j2k"), filepath.Join(dir, "out")
	os.Remove(out)
	if err := os.WriteFile(in, jpx.Codestream(data), 0o600); err != nil {
		return nil, err
	}
	if msg, err := exec.Command(opj, in, out).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%v: %s", err, msg)
	}
	return os.ReadFile(out)
}

// race measures both decoders on each image, one thread each.
func race(names []string, opj string, runs int) {
	var ours, theirs, samples, size float64
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		in := "/dev/shm/jpxrace.j2k"
		if os.WriteFile(in, jpx.Codestream(data), 0o600) != nil {
			continue
		}
		out, err := exec.Command(opj, in, "", strconv.Itoa(runs)).Output()
		if err != nil {
			continue
		}
		them, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		best := 1e18
		var n float64
		for range runs {
			start := time.Now()
			im, err := jpx.Parse(data, 1<<30)
			if err != nil {
				break
			}
			im.Decode(jpx.Samples, 16, func(*jpx.Strip) {})
			best = min(best, float64(time.Since(start)))
			n = float64(im.Width * im.Height * len(im.Components))
		}
		if best == 1e18 {
			continue
		}
		ours, theirs, samples, size = ours+best, theirs+them, samples+n, size+float64(len(data))
		if len(names) < 40 {
			fmt.Printf("%s %.2f Msamples %.2f bit/sample: %.2f ms, OpenJPEG %.2f ms, %.2fx, %.1f ns/sample\n",
				filepath.Base(name), n/1e6, 8*float64(len(data))/n, best/1e6, them/1e6, them/best, best/n)
		}
	}
	fmt.Printf("%d images, %.1f Msamples, %.2f bit/sample: %.0f ms, OpenJPEG %.0f ms, %.2fx, %.1f ns/sample\n",
		len(names), samples/1e6, 8*size/samples, ours/1e6, theirs/1e6, theirs/ours, ours/samples)
}
