// Command jpegquality measures what recoding JPEG 2000 images as JPEG costs: the
// size and the distance from the decoded image at several qualities.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	enc "github.com/jeiang/pdf-flattener-go/internal/jpeg"
	"github.com/jeiang/pdf-flattener-go/internal/jpx"
)

type result struct {
	size int
	psnr float64
	took time.Duration
}

func main() {
	list := flag.String("q", "75,80,85,90,92,95", "qualities to try; those below 10 are factors of the source's own steps")
	low := flag.Float64("low", 75, "the coarsest quality for steps from the source")
	verbose := flag.Bool("v", false, "print every image")
	originals := flag.String("originals", "", "directory of lossless images; the inputs are their lossy versions, named <original>-<anything>, and distances are the ones added to those of the inputs")
	workers := flag.Int("j", 8, "images in parallel")
	flag.Parse()
	var qualities []float64
	for _, s := range strings.Split(*list, ",") {
		q, err := strconv.ParseFloat(s, 64)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		qualities = append(qualities, q)
	}
	var mu sync.Mutex
	var in, samples int
	sums := make([]int, len(qualities))
	times := make([]time.Duration, len(qualities))
	psnrs := make([][]float64, len(qualities))
	var files int
	names := make(chan string)
	var wg sync.WaitGroup
	for range *workers {
		wg.Go(func() {
			for name := range names {
				data, err := os.ReadFile(name)
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					continue
				}
				var original []byte
				if *originals != "" {
					base := name[strings.LastIndexByte(name, '/')+1:]
					if original, err = os.ReadFile(*originals + "/" + base[:strings.IndexByte(base, '-')] + ".jpx"); err != nil {
						fmt.Fprintln(os.Stderr, err)
						continue
					}
				}
				n, rs := measure(data, original, qualities, *low)
				if rs == nil {
					continue
				}
				mu.Lock()
				files++
				in += len(data)
				samples += n
				line := fmt.Sprintf("%s\t%d\t%d\t%.3f", name[strings.LastIndexByte(name, '/')+1:], n, len(data), 8*float64(len(data))/float64(n))
				for i, r := range rs {
					sums[i] += r.size
					times[i] += r.took
					psnrs[i] = append(psnrs[i], r.psnr)
					line += fmt.Sprintf("\t%d\t%.1f", r.size, r.psnr)
				}
				if *verbose {
					fmt.Println(line)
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
	fmt.Printf("%d images, %d samples, %d bytes, %.3f bits/sample\n", files, samples, in, 8*float64(in)/float64(samples))
	for i, q := range qualities {
		slices.Sort(psnrs[i])
		at := func(p float64) float64 { return psnrs[i][int(p*float64(len(psnrs[i])-1))] }
		fmt.Printf("q%v\t%d bytes\t%.2fx\t%.3f bits/sample\tdB min %.1f p5 %.1f median %.1f p95 %.1f max %.1f\t%.2f ns/sample\n", q, sums[i],
			float64(sums[i])/float64(in), 8*float64(sums[i])/float64(samples), at(0), at(0.05), at(0.5), at(0.95), at(1), float64(times[i].Nanoseconds())/float64(samples))
	}
}

// measure returns the number of samples and what each quality gives, nil for images
// that are not recoded.
func measure(data, original []byte, qualities []float64, low float64) (samples int, rs []result) {
	im, err := jpx.Parse(data, 1<<28)
	if err != nil || len(im.Components) != 1 && len(im.Components) != 3 && len(im.Components) != 4 || im.Components[0].Depth != 8 || im.Color.Palette != nil {
		return 0, nil
	}
	n := len(im.Components)
	w, h := im.Width, im.Height
	ref := samplesOf(im)
	base := 0.0
	if original != nil {
		o, err := jpx.Parse(original, 1<<28)
		if err != nil || o.Width != w || o.Height != h || len(o.Components) != n {
			return 0, nil
		}
		lossy := ref
		ref = samplesOf(o)
		sum := 0
		for i, v := range lossy {
			d := int(v) - int(ref[i])
			sum += d * d
		}
		base = 10 * math.Log10(255*255*float64(w*h*n)/float64(max(sum, 1)))
	}
	form := jpx.Centered
	if n == 3 {
		form = jpx.Luma
	}
	var strips [][][]float32
	stride := 0
	im.Decode(form, 8, func(s *jpx.Strip) {
		stride = s.Stride
		var planes [][]float32
		for _, p := range s.Floats {
			for y := range 8 {
				from := p[min(y, s.Rows-1)*stride:][:stride]
				for x := w; x < stride; x++ {
					from[x] = from[w-1]
				}
				copy(p[y*stride:][:stride], from)
			}
			planes = append(planes, slices.Clone(p))
		}
		strips = append(strips, planes)
	})
	for _, q := range qualities {
		e := enc.Encoder{Width: w, Height: h, Components: n, Quant: [2][64]uint8{table(0, q), table(1, q)}}
		if q < 10 {
			e.Quant = matched(im, form, q, low)
		}
		start := time.Now()
		e.Start()
		run := enc.NewRun()
		for _, s := range strips {
			e.Strip(run, s, stride)
		}
		e.Write(run)
		e.Add(run)
		out := e.Finish(func(n int, do func(int)) {
			for i := range n {
				do(i)
			}
		})
		took := time.Since(start)
		back, err := jpeg.Decode(bytes.NewReader(bytes.Join(out, nil)))
		if err != nil {
			panic(err)
		}
		distance := psnr(back, ref, w, h, n)
		if original != nil {
			distance = base - distance
		}
		rs = append(rs, result{out.Size(), distance, took})
	}
	return w * h * n, rs
}

func samplesOf(im *jpx.Image) []uint8 {
	w, n := im.Width, len(im.Components)
	out := make([]uint8, w*im.Height*n)
	im.Decode(jpx.Samples, 16, func(s *jpx.Strip) {
		for c, p := range s.Planes {
			for y := range s.Rows {
				for x, v := range p[y*s.Stride:][:w] {
					out[((s.Y+y)*w+x)*n+c] = uint8(v)
				}
			}
		}
	})
	return out
}

func psnr(im image.Image, ref []uint8, w, h, n int) float64 {
	sum := 0
	add := func(a, b uint8) { d := int(a) - int(b); sum += d * d }
	for y := range h {
		for x := range w {
			p := ref[(y*w+x)*n:]
			switch im := im.(type) {
			case *image.Gray:
				add(im.Pix[y*im.Stride+x], p[0])
			case *image.YCbCr:
				r, g, b := color.YCbCrToRGB(im.Y[im.YOffset(x, y)], im.Cb[im.COffset(x, y)], im.Cr[im.COffset(x, y)])
				add(r, p[0])
				add(g, p[1])
				add(b, p[2])
			case *image.CMYK:
				for c := range 4 {
					add(255-im.Pix[y*im.Stride+4*x+c], p[c])
				}
			}
		}
	}
	if sum == 0 {
		return 99
	}
	return 10 * math.Log10(255*255*float64(w*h*n)/float64(sum))
}

// table returns the standard's quantization table at a quality as libjpeg counts.
func table(kind int, quality float64) (t [64]uint8) {
	percent := 200 - 2*quality
	if quality < 50 {
		percent = 5000 / quality
	}
	for i, b := range enc.Standard[kind] {
		t[i] = uint8(max(1, min(255, (float64(b)*percent+50)/100)))
	}
	return t
}

// matched returns tables with the steps of the source times factor.
func matched(im *jpx.Image, form jpx.Form, factor, low float64) (t [2][64]uint8) {
	steps, exact := im.Steps(form)
	for k := range t {
		t[k] = table(k, low)
		for i := range t[k] {
			for c := range steps {
				if len(steps) != 3 || (c > 0) == (k > 0) {
					t[k][i] = uint8(max(1, min(float64(t[k][i]), steps[c][i]*factor+0.5)))
				}
			}
			if exact {
				t[k][i] = 1
			}
		}
	}
	return t
}
