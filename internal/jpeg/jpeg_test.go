package jpeg

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"testing"
)

// encode writes an image whose samples come from at, already centered.
func encode(w, h, comps int, at func(c, x, y int) float32) []byte {
	e := Encoder{Width: w, Height: h, Components: comps}
	stride := (w + 7) &^ 7
	planes := make([][]float32, comps)
	e.Start(nil)
	for y := 0; y < h; y += 8 {
		for c := range planes {
			planes[c] = make([]float32, 8*stride)
			for i := range planes[c] {
				planes[c][i] = at(c, min(i%stride, w-1), min(y+i/stride, h-1))
			}
		}
		e.Strip(planes, stride)
	}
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
		b := encode(w, h, comps, at)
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
