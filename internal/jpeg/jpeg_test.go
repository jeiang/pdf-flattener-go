package jpeg

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// encode writes an image whose samples come from at, already centered, with so many
// strips in a run.
func encode(w, h, comps, strips int, at func(c, x, y int) float32) []byte {
	e := Encoder{Width: w, Height: h, Components: comps}
	stride := (w + 7) &^ 7
	planes := make([][]float32, comps)
	e.Start(nil)
	r := NewRun()
	for y := 0; y < h; y += 8 {
		if y > 0 && y/8%strips == 0 {
			e.Add(r)
			r = NewRun()
		}
		for c := range planes {
			planes[c] = make([]float32, 8*stride)
			for i := range planes[c] {
				planes[c][i] = at(c, min(i%stride, w-1), min(y+i/stride, h-1))
			}
		}
		e.Strip(r, planes, stride)
	}
	e.Add(r)
	return e.Finish()
}

// TestDecodes compares what the standard library reads with what was written.
func TestDecodes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 60 {
		w, h := 1+r.IntN(70), 1+r.IntN(70)
		comps := []int{1, 3, 4}[r.IntN(3)]
		noise := []float64{0, 4, 90}[r.IntN(3)]
		phase := r.Float64() * 7
		samples := map[[3]int]float32{}
		at := func(c, x, y int) float32 {
			k := [3]int{c, x, y}
			if _, ok := samples[k]; !ok {
				v := 100*math.Sin(phase+float64(c)+float64(x)/9)*math.Cos(float64(y)/11) + noise*(r.Float64()-0.5)
				samples[k] = float32(math.Round(max(-128, min(127, v))))
			}
			return samples[k]
		}
		b := encode(w, h, comps, 100, at)
		if again := encode(w, h, comps, 1+r.IntN(4), at); !bytes.Equal(again, b) {
			t.Fatalf("%dx%dx%d: runs make a difference", w, h, comps)
		}
		im, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%dx%dx%d: %v", w, h, comps, err)
		}
		if im.Bounds() != image.Rect(0, 0, w, h) {
			t.Fatalf("bounds %v, want %dx%d", im.Bounds(), w, h)
		}
		for y := range h {
			for x := range w {
				var got [4]uint8
				switch p := im.At(x, y).(type) {
				case color.Gray:
					got[0] = p.Y
				case color.YCbCr:
					got = [4]uint8{p.Y, p.Cb, p.Cr}
				case color.CMYK:
					// The library inverts what carries Adobe's marker.
					got = [4]uint8{255 - p.C, 255 - p.M, 255 - p.Y, 255 - p.K}
				}
				for c := range comps {
					if want := float64(at(c, x, y)) + 128; math.Abs(want-float64(got[c])) > 3 {
						t.Fatalf("%dx%dx%d at %d,%d component %d: %d, want %v", w, h, comps, x, y, c, got[c], want)
					}
				}
			}
		}
	}
}

// TestWide compares vector code with what it stands for.
func TestWide(t *testing.T) {
	if !cpu.AVX2 {
		t.Skip("no vector code for this machine")
	}
	defer func() { cpu.AVX2 = true }()
	r := rand.New(rand.NewPCG(3, 4))
	region := guard.New(1 << 12)
	for range 5000 {
		stride := 8 + r.IntN(30)
		src := make([]float32, 7*stride+8)
		size := math.Exp2(r.Float64()*20 - 6)
		for i := range src {
			src[i] = float32(r.NormFloat64() * size)
		}
		src = guard.Put(region, src)
		var scale [64]float32
		for i := range scale {
			scale[i] = r.Float32()
		}
		var want, got [64]int16
		cpu.AVX2 = false
		mask := transform(&want, src, stride, &scale)
		cpu.AVX2 = true
		if m := transform(&got, src, stride, &scale); m != mask || got != want {
			t.Fatalf("size %v: mask %x, want %x\n%v\n%v", size, m, mask, got, want)
		}
	}
}
