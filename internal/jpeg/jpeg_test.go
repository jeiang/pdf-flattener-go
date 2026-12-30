package jpeg

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"reflect"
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
	e.Start()
	r := NewRun()
	for y := 0; y < h; y += 8 {
		if y > 0 && y/8%strips == 0 {
			e.Write(r)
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
	e.Write(r)
	e.Add(r)
	return bytes.Join(e.Finish(all), nil)
}

func all(n int, do func(int)) {
	for i := range n {
		do(i)
	}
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

// TestLarge has the codes settled before the end of the image, in the middle of runs too.
func TestLarge(t *testing.T) {
	const w, h = 901, 500
	r := rand.New(rand.NewPCG(5, 6))
	noise := make([]float32, 3*w*h)
	for i := range noise {
		noise[i] = float32(r.IntN(256) - 128)
	}
	at := func(c, x, y int) float32 { return noise[(y*w+x)*3+c] }
	var want image.Image
	for _, strips := range []int{h, 1, 3, 16} {
		im, err := jpeg.Decode(bytes.NewReader(encode(w, h, 3, strips, at)))
		if err != nil {
			t.Fatalf("runs of %d strips: %v", strips, err)
		}
		if want == nil {
			want = im
		}
		if !reflect.DeepEqual(im, want) {
			t.Fatalf("runs of %d strips give another image", strips)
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

// TestStrips compares the vector code for whole strips with the rest, on blocks of a few
// frequencies, which leave long runs of zeros, and on noise.
func TestStrips(t *testing.T) {
	if !cpu.AVX2 {
		t.Skip("no vector code for this machine")
	}
	defer func(v bool) { cpu.AVX2, cpu.AVX512 = true, v }(cpu.AVX512)
	r := rand.New(rand.NewPCG(5, 6))
	region := guard.New(1 << 20)
	levels := []struct{ avx2, avx512 bool }{{false, false}, {true, false}, {true, cpu.AVX512}}
	for n := range 400 {
		e := Encoder{Width: 1 + r.IntN(700), Height: 16, Components: []int{1, 3, 4}[r.IntN(3)]}
		for i := range 64 {
			top := []int{1, 4, 255}[r.IntN(3)]
			e.Quant[0][i], e.Quant[1][i] = uint8(1+r.IntN(top)), uint8(1+r.IntN(top))
		}
		stride := (e.Width+7)&^7 + 8*r.IntN(3)
		strips := make([][][]float32, 2)
		for i := range strips {
			strips[i] = make([][]float32, e.Components)
			for c := range strips[i] {
				p := make([]float32, 7*stride+(e.Width+7)&^7)
				size := math.Exp2(r.Float64()*14 - 3)
				for x := 0; x < e.Width; x += 8 {
					for range r.IntN(6) {
						u, v, a := r.IntN(8), r.IntN(8), size*r.NormFloat64()
						for k := range 64 {
							p[k/8*stride+x+k%8] += float32(a * math.Cos(float64(2*(k%8)+1)*float64(u)*math.Pi/16) * math.Cos(float64(2*(k/8)+1)*float64(v)*math.Pi/16))
						}
					}
				}
				if n%4 == 0 {
					for i := range p {
						p[i] = float32(size * r.NormFloat64())
					}
				}
				strips[i][c] = p
			}
		}
		var want []byte
		for _, level := range levels {
			cpu.AVX2, cpu.AVX512 = level.avx2, level.avx512
			e.Start()
			for _, planes := range strips {
				run := NewRun()
				at := region
				in := make([][]float32, len(planes))
				for c, p := range planes {
					in[c] = guard.Put(at, p)
					at = at[:len(at)-4*len(p)]
				}
				e.Strip(run, in, stride)
				e.Write(run)
				e.Add(run)
			}
			got := bytes.Join(e.Finish(all), nil)
			if want == nil {
				want = got
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("image %d, %dx%d: %+v gives something else", n, e.Width, e.Components, level)
			}
		}
	}
}

// TestWrite compares the scan with one made bit by bit.
func TestWrite(t *testing.T) {
	defer func(v bool) { cpu.AVX512 = v }(cpu.AVX512)
	vectors := cpu.AVX512
	r := rand.New(rand.NewPCG(7, 8))
	for n := range 1000 {
		cpu.AVX512 = vectors && n%2 == 0
		tokens := make([]uint32, 1+r.IntN(3*writeSize/2))
		few := 1 + r.IntN(200)
		rare := 1 + r.IntN(300) // how seldom a coefficient has many bits
		empty := r.IntN(100)    // how many percent are nothing
		for i := range tokens {
			s, table := uint32(r.IntN(few)), uint32(r.IntN(4))<<symbolBits
			if r.IntN(100) < empty {
				s = 0
			}
			if table&acTable == 0 {
				s = s & 15 % 12
			} else if s&8 != 0 && r.IntN(rare) > 0 {
				s &^= 8
			}
			if s&15 == 0 && s != zeros16 {
				s = endOfBlock
			}
			tokens[i] = r.Uint32()&(1<<(s&15)-1)<<16 | table | s
		}
		e := Encoder{Width: 8, Height: 8, Components: 3}
		e.Start()
		for rest := tokens; len(rest) > 0; {
			run := NewRun()
			n := 1 + r.IntN(len(rest))
			run.tokens, rest = append(run.tokens, rest[:n]...), rest[n:]
			run.alone = r.IntN(n + 1)
			run.count()
			e.waiting = append(e.waiting, run)
		}
		e.begin(0)
		start := len(e.out)
		for _, run := range e.waiting {
			if r.IntN(4) > 0 {
				run.finish(&e)
			}
		}
		var want []byte
		b, n := byte(0), 0
		bit := func(v uint32) {
			if b, n = b<<1|byte(v&1), n+1; n == 8 {
				if want = append(want, b); b == 0xff {
					want = append(want, 0)
				}
				n = 0
			}
		}
		for _, t := range tokens {
			c, size := e.codes[t&(1<<tokenBits-1)], int(t&15)
			for i := int(c>>27) - size - 1; i >= 0; i-- {
				bit(c >> (size + i))
			}
			for i := size - 1; i >= 0; i-- {
				bit(t >> (16 + i))
			}
		}
		for n != 0 {
			bit(1)
		}
		if got := bytes.Join(e.Finish(all), nil)[start:]; !bytes.Equal(got, append(want, 0xff, 0xd9)) {
			t.Fatalf("image %d, vectors %v: %d tokens give something else", n, cpu.AVX512, len(tokens))
		}
	}
}
