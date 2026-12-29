package jbig2

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// The files in testdata exercise every feature of the format, and all of them hold
// the same image. See testdata/README for where they come from.
func TestSuiteDecodesToOneImage(t *testing.T) {
	files, err := filepath.Glob("testdata/*.jbig2")
	if err != nil || len(files) == 0 {
		t.Fatal("no test files", err)
	}
	var d Decoder
	decode := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := d.Decode(data, nil, 399, 400, 1<<24)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if b == nil {
			return nil
		}
		if b.W != 399 || b.H != 400 {
			t.Errorf("%s: %d by %d", name, b.W, b.H)
		}
		return b.Append(nil, b.W, b.H)
	}
	want := decode("testdata/bitmap.jbig2")
	for _, name := range files {
		if got := decode(name); !bytes.Equal(got, want) {
			t.Errorf("%s: differs in %d of %d bytes", name, differences(got, want), len(want))
		}
	}
	// What is cut short must not lead beyond its end.
	region := guard.New(1 << 20)
	for _, name := range files {
		data, _ := os.ReadFile(name)
		for n := len(data); n > 0; n -= 1 + n/23 {
			d.Decode(region.Put(data[:n]), nil, 399, 400, 1<<24)
		}
	}
}

// Generic regions decode by runs and vector code. The result has to be what decoding
// pixel by pixel gives, down to the contexts and the position in the data.
func TestGenericMatchesPixelByPixel(t *testing.T) {
	defer func(v bool) { cpu.AVX2 = v }(cpu.AVX2)
	region := guard.New(1 << 12)
	for _, wide := range []bool{false, cpu.AVX2} {
		cpu.AVX2 = wide
		d := &Decoder{}
		for seed := range int64(1500) {
			r := rand.New(rand.NewSource(seed))
			data := make([]byte, 3000)
			few := 1 + r.Intn(60)
			for i := range data {
				if r.Intn(few) == 0 {
					data[i] = byte(r.Intn(256))
				} else if seed&4 != 0 {
					data[i] = 0xff >> (i & 1) // more of the less probable symbol
				}
			}
			w, h := 1+r.Intn(400), 40
			if seed&8 != 0 {
				w = 1 + r.Intn(70)
			}
			stride := (w + 63) / 64
			got := &Bitmap{W: w, H: h, stride: stride, pix: make([]uint64, stride*h)}
			want := &Bitmap{W: w, H: h, stride: stride, pix: make([]uint64, stride*h)}
			for i := range got.pix {
				got.pix[i] = 0x5555555555555555 // of an earlier use of the memory
			}
			g := &generic{template: int(seed & 3), typical: seed&16 != 0}
			g.at = g.places()
			var bits mq.Bits
			bits.Start(nil)
			bits.Add(data[:r.Intn(len(data))])
			data = region.Put(bits.End())
			var m1, m2 mq.Decoder
			m1.Reset(data)
			m2.Reset(data)
			cx1, cx2 := make([]uint8, 1<<16), make([]uint8, 1<<16)
			d.generic(got, &m1, cx1, g)
			l := &layouts[g.template]
			repeat := uint(0)
			for y := range h {
				if g.typical {
					repeat ^= m2.Bit(&cx2[l.typical])
				}
				if repeat == 0 {
					want.slowRow(y, &m2, cx2, l, nil, nil)
				} else if y > 0 {
					copy(want.row(y), want.row(y-1))
				}
				if !slices.Equal(got.row(y), want.row(y)) {
					t.Fatalf("seed %d, vectors %v: row %d of template %d, %d wide, is\n%064b\nwant\n%064b", seed, wide, y, g.template, w, got.row(y), want.row(y))
				}
			}
			a1, c1, at1 := m1.Save()
			a2, c2, at2 := m2.Save()
			if a1 != a2 || c1 != c2 || at1 != at2 || !slices.Equal(cx1, cx2) {
				t.Fatalf("seed %d, vectors %v: the decoder is in another state", seed, wide)
			}
		}
	}
}

func differences(a, b []byte) int {
	n := max(len(a), len(b)) - min(len(a), len(b))
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.jbig2")
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data, []byte(nil))
	}
	var d Decoder
	f.Fuzz(func(t *testing.T, data, globals []byte) {
		const limit = 1 << 20
		slow := time.AfterFunc(3*time.Second, func() { panic("takes too long") })
		defer slow.Stop()
		b, err := d.Decode(data, ParseGlobals(globals, limit), 64, 64, limit)
		if b == nil && err == nil {
			t.Fatal("neither image nor error")
		}
		if b != nil {
			if n := len(b.Append(nil, 100, 100)); n != 1300 {
				t.Fatalf("%d bytes", n)
			}
		}
	})
}
