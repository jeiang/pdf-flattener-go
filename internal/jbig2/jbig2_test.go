package jbig2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// useLists has all bitmaps that can get a list do so until the end of the test, or none.
func useLists(t testing.TB, all bool) {
	before := leastList
	t.Cleanup(func() { leastList = before })
	if leastList.row, leastList.all = 2, 1; !all {
		leastList.all = 1 << 40
	}
}

// The files in testdata exercise every feature of the format, and all of them hold
// the same image. See testdata/README for where they come from.
func TestSuiteDecodesToOneImage(t *testing.T) {
	for _, lists := range []bool{false, true} {
		t.Run(fmt.Sprint("lists ", lists), func(t *testing.T) {
			useLists(t, lists)
			suite(t)
		})
	}
}

func suite(t *testing.T) {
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
	region := guard.New(1 << 20)
	for _, name := range files {
		data, _ := os.ReadFile(name)
		// A limit decides whether there is an image, but not what it shows.
		for limit := 1000; limit < 1<<20; limit += limit / 8 {
			b, err := d.Decode(data, nil, 399, 400, limit)
			if err != ErrTooLarge && (err != nil || !bytes.Equal(b.Append(nil, 399, 400), want)) {
				t.Errorf("%s: another image with a limit of %d: %v", name, limit, err)
				break
			}
		}
		// What is cut short must not lead beyond its end.
		for n := len(data); n > 0; n -= 1 + n/23 {
			d.Decode(region.Put(data[:n]), nil, 399, 400, 1<<24)
		}
		// Regions can be larger than the page. Only for those that refine it, a shorter one
		// changes what they show.
		if page := dataOf(data, 48); be32(page[4:]) == 400 && !strings.Contains(name, "refine-page") {
			binary.BigEndian.PutUint32(page[4:], 133)
			if b, err := d.Decode(data, nil, 399, 133, 1<<24); err != nil || !bytes.Equal(b.Append(nil, 399, 133), want[:133*50]) {
				t.Errorf("%s: another image on a shorter page: %v", name, err)
			}
		}
	}
	// What lies outside of the page takes no memory.
	data, _ := os.ReadFile("testdata/bitmap.jbig2")
	area := dataOf(data, 39)
	binary.BigEndian.PutUint32(area[4:], maxSide)
	if b, err := d.Decode(data, nil, 399, 400, 1<<20); err != nil || !bytes.Equal(b.Append(nil, 399, 400), want) {
		t.Errorf("a region that goes on below the page: %v", err)
	}
	binary.BigEndian.PutUint32(area, maxSide)
	binary.BigEndian.PutUint32(area[8:], 399)
	blank := &Bitmap{W: 399, H: 400, stride: 7, pix: make([]uint64, 400*7)}
	if b, err := d.Decode(data, nil, 399, 400, 1<<20); err != nil || !bytes.Equal(b.Append(nil, 399, 400), blank.Append(nil, 399, 400)) {
		t.Errorf("a region beside the page: %v", err)
	}
}

// dataOf returns that of the first segment of a kind.
func dataOf(b []byte, kind uint8) []byte {
	for rest := b[fileHeader(b):]; ; {
		s, more, ok := next(rest)
		if !ok {
			return nil
		}
		if s.kind == kind {
			return s.data
		}
		rest = more
	}
}

// Generic regions decode by runs and vector code. The result has to be what decoding
// pixel by pixel gives, down to the contexts and the position in the data.
func TestGenericMatchesPixelByPixel(t *testing.T) {
	useLists(t, true)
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
			g := &generic{template: int(seed & 3), typical: seed&16 != 0}
			g.at = g.places()
			data = region.Put(unstuffed(data[:r.Intn(len(data))]))
			if _, err := compareGeneric(d, w, h, data, g); err != nil {
				t.Fatalf("seed %d, vectors %v: %v", seed, wide, err)
			}
		}
	}
}

// Small symbols are refined some rows at a time, which must give what the general code does.
func TestRefineMatchesPixelByPixel(t *testing.T) {
	defer func(v bool) { cpu.AVX2 = v }(cpu.AVX2)
	region := guard.New(1 << 12)
	for _, wide := range []bool{false, cpu.AVX2} {
		cpu.AVX2 = wide
		d := &Decoder{}
		for seed := range int64(4000) {
			r := rand.New(rand.NewSource(seed))
			data := make([]byte, r.Intn(1500))
			few := 1 + r.Intn(20)
			for i := range data {
				if r.Intn(few) == 0 {
					data[i] = byte(r.Intn(256))
				} else if seed&4 != 0 {
					data[i] = 0xff >> (i & 1)
				}
			}
			ref := &Bitmap{W: r.Intn(100), H: r.Intn(90)}
			ref.stride = (ref.W + 63) / 64
			ref.pix = make([]uint64, ref.stride*ref.H)
			for i := range ref.pix {
				if ref.pix[i] = r.Uint64() >> r.Intn(64) << r.Intn(64); i%ref.stride == ref.stride-1 {
					ref.pix[i] &= lastMask(ref.W)
				}
			}
			w, h := 1+r.Intn(mq.MaxRefined), r.Intn(90)
			dx, dy := r.Intn(9)-4, r.Intn(9)-4
			if seed&8 != 0 {
				dx, dy = r.Intn(300)-150, r.Intn(300)-150
			}
			f := &refinement{template: int(seed & 1), at: nominalRefinement}
			data = region.Put(unstuffed(data))
			var pix [2][]uint64
			var decoders [2]mq.Decoder
			var states [2][]uint8
			for i := range pix {
				b := &Bitmap{W: w, H: h, stride: 1, pix: make([]uint64, h)}
				states[i] = d.refineStates(nil)
				decoders[i].Reset(data)
				if i == 0 {
					d.refineAny(b, ref, dx, dy, &decoders[i], states[i], f, false)
				} else {
					d.refine(b, ref, dx, dy, &decoders[i], states[i], f)
				}
				pix[i] = b.pix
			}
			if !slices.Equal(pix[0], pix[1]) {
				t.Fatalf("seed %d, vectors %v: %d by %d pixels are\n%016x\nwant\n%016x", seed, wide, w, h, pix[1], pix[0])
			}
			a1, c1, at1 := decoders[0].Save()
			a2, c2, at2 := decoders[1].Save()
			if a1 != a2 || c1 != c2 || at1 != at2 || !slices.Equal(states[0], states[1]) {
				t.Fatalf("seed %d, vectors %v: the decoder is in another state", seed, wide)
			}
		}
	}
}

// Regions that are decoded together must be what they are on their own.
func TestTogetherMatchesPixelByPixel(t *testing.T) {
	useLists(t, true)
	seed := int64(0)
	Together(1<<30, func() func(*Decoder) {
		if seed++; seed > 600 {
			return nil
		}
		seed := seed
		return func(d *Decoder) {
			r := rand.New(rand.NewSource(seed))
			w := 1 + r.Intn([]int{300, 3000, laneWidth}[r.Intn(3)])
			h := laneArea/w + 1 + r.Intn(50)
			data := make([]byte, r.Intn(6000))
			few := 1 + r.Intn(200)
			for i := range data {
				if r.Intn(few) == 0 {
					data[i] = byte(r.Intn(256))
				} else if seed&4 != 0 {
					data[i] = 0xff >> (i & 1)
				}
			}
			g := &generic{typical: seed&16 != 0}
			g.at = g.places()
			var picture *Bitmap
			switch {
			case seed%100 == 0:
				data, h = data[:len(data)/8], h*60 // for more rows than there is data
			case seed&3 == 0:
				g.typical = false
				picture = speckled(r, w, h)
				data = encodeGeneric(picture)
			}
			got, err := compareGeneric(d, w, h, unstuffed(data), g)
			if err != nil {
				t.Errorf("seed %d: %v", seed, err)
			} else if picture != nil && !slices.Equal(got.pix, picture.pix) {
				t.Errorf("seed %d: not the picture that was encoded", seed)
			}
		}
	})
}

// A panic in one of the functions, such as after a fault in the input, stops all of them.
// TestTogetherAtOnce is for the race detector: decoders go from one goroutine to the next.
func TestTogetherAtOnce(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				n := 0
				Together(1<<30, func() func(*Decoder) {
					if n++; n > 2 {
						return nil
					}
					return func(*Decoder) {}
				})
			}
		})
	}
	wg.Wait()
}

func TestTogetherStops(t *testing.T) {
	data := encodeGeneric(speckled(rand.New(rand.NewSource(1)), 1000, 1000))
	ended := 0
	run := func(bad int) {
		n := 0
		Together(1<<30, func() func(*Decoder) {
			if n++; n > 50 {
				return nil
			}
			n := n
			return func(d *Decoder) {
				defer func() { ended++ }()
				if n == bad {
					panic("stop")
				}
				g := &generic{}
				g.at = g.places()
				if _, err := compareGeneric(d, 1000, 1000, unstuffed(data), g); err != nil {
					t.Error(err)
				}
			}
		})
	}
	func() {
		defer func() {
			if r := recover(); r != "stop" || ended < 30 || ended > 45 {
				t.Errorf("got %v, after %d functions", r, ended)
			}
		}()
		run(30)
	}()
	if ended = 0; !t.Failed() {
		run(0)
	}
	if ended != 50 {
		t.Errorf("only %d functions afterwards", ended)
	}
}

// speckled returns a picture with what takes many bits: pixels that are far from others.
func speckled(r *rand.Rand, w, h int) *Bitmap {
	b := &Bitmap{W: w, H: h, stride: (w + 63) / 64}
	b.pix = make([]uint64, b.stride*h)
	for y := h / 2; y < h; y++ {
		if r.Intn(4) > 0 {
			continue
		}
		step := 5 + r.Intn(9)
		for x := r.Intn(w); x < w && r.Intn(40) > 0; x += step {
			b.pix[y*b.stride+x>>6] |= 1 << (63 - x&63)
		}
	}
	if r.Intn(2) == 0 {
		last := lastMask(w)
		for i := range b.pix {
			if b.pix[i] ^= ^uint64(0); i%b.stride == b.stride-1 {
				b.pix[i] &= last
			}
		}
	}
	return b
}

// encodeGeneric returns the data of a generic region with template 0, as T.88 describes the
// encoder in E.2.
func encodeGeneric(b *Bitmap) []byte {
	out := []byte{0}
	a, c, ct := uint32(0x8000), uint32(0), 12
	put := func() {
		last := &out[len(out)-1]
		if *last != 0xff && c>>27 != 0 {
			*last++
			c &= 1<<27 - 1
		}
		if ct = 8; *last == 0xff {
			ct = 7
		}
		out = append(out, byte(c>>(27-ct)))
		c &= 1<<(27-ct) - 1
	}
	contexts := make([]struct {
		row    int
		likely uint
	}, 1<<16)
	for y := range b.H {
		for x := range b.W {
			i := 0
			for _, p := range [16]offset{{-2, -2}, {-1, -2}, {0, -2}, {1, -2}, {2, -2}, {-3, -1}, {-2, -1}, {-1, -1},
				{0, -1}, {1, -1}, {2, -1}, {3, -1}, {-4, 0}, {-3, 0}, {-2, 0}, {-1, 0}} {
				i = i<<1 | int(b.at(x+int(p.x), y+int(p.y)))
			}
			s := &contexts[i]
			qe, mps, lps, swap := mq.Row(s.row)
			a -= uint32(qe)
			likely := b.at(x, y) == s.likely
			if likely && a >= 0x8000 {
				c += uint32(qe)
				continue
			}
			if likely == (a < uint32(qe)) {
				a = uint32(qe)
			} else {
				c += uint32(qe)
			}
			if s.row = mps; !likely {
				if s.row = lps; swap {
					s.likely ^= 1
				}
			}
			for ; a < 0x8000; a <<= 1 {
				if c <<= 1; ct == 1 {
					put()
				} else {
					ct--
				}
			}
		}
	}
	end := c + a
	if c |= 0xffff; c >= end {
		c -= 0x8000
	}
	c <<= ct
	put()
	c <<= ct
	put()
	return out[1:]
}

func unstuffed(data []byte) []byte {
	var b mq.Bits
	b.Start(nil)
	b.Add(data)
	return b.End()
}

// compareGeneric decodes a region in every way that there is.
func compareGeneric(d *Decoder, w, h int, data []byte, g *generic) (got *Bitmap, err error) {
	stride := (w + 63) / 64
	want := &Bitmap{W: w, H: h, stride: stride, pix: make([]uint64, stride*h)}
	var m2 mq.Decoder
	m2.Reset(data)
	cx2 := make([]uint8, 1<<16)
	l := &layouts[g.template]
	repeat := uint(0)
	for y := range h {
		if m2.Exhausted() {
			break
		}
		if g.typical {
			repeat ^= m2.Bit(&cx2[l.typical])
		}
		if repeat == 0 {
			want.slowRow(y, &m2, cx2, l, nil, nil)
		} else if y > 0 {
			copy(want.row(y), want.row(y-1))
		}
	}
	a2, c2, at2 := m2.Save()
	for _, lists := range []bool{false, true} {
		d.release()
		d.image = limited(1 << 30)
		d.lists = lists
		got = &Bitmap{W: w, H: h, stride: stride}
		d.prepare(got, g, len(data))
		first := 0
		if got.list != nil {
			first = 2 * stride
		}
		for i := range got.pix[first:] {
			got.pix[first+i] = 0x5555555555555555 // of an earlier use of the memory
		}
		var m1 mq.Decoder
		m1.Reset(data)
		cx1 := make([]uint8, 1<<16)
		d.generic(got, &m1, cx1, g)
		d.unlist(got)
		for y := range h {
			if !slices.Equal(got.row(y), want.row(y)) {
				return nil, fmt.Errorf("row %d of template %d, %d wide, with a list: %v, is\n%064b\nwant\n%064b", y, g.template, w, lists, got.row(y), want.row(y))
			}
		}
		a1, c1, at1 := m1.Save()
		if a1 != a2 || c1 != c2 || at1 != at2 || !slices.Equal(cx1, cx2) {
			return nil, errors.New("the decoder is in another state")
		}
	}
	return got, nil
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

// segmentOf returns a segment that refers to others with numbers below 256.
func segmentOf(num uint8, kind uint8, refs, data []byte) []byte {
	b := []byte{0, 0, 0, num, kind}
	b = binary.BigEndian.AppendUint32(b, 7<<29|uint32(len(refs)))
	b = append(b, make([]byte, (len(refs)+8)/8)...)
	b = append(append(b, refs...), 1)
	return append(binary.BigEndian.AppendUint32(b, uint32(len(data))), data...)
}

func words(v ...uint32) (b []byte) {
	for _, w := range v {
		b = binary.BigEndian.AppendUint32(b, w)
	}
	return b
}

// sized returns the first fields of a region.
func sized(w, h uint32) []byte { return append(words(w, h, 0, 0), 0) }

// whole returns a page with one region, which can become a list.
func whole(w, h uint32, data []byte) []byte {
	return append(segmentOf(0, 48, nil, append(words(w, h, 0, 0), 0, 0, 0)), segmentOf(1, 38, nil, append(sized(w, h), data...))...)
}

// zeros is arithmetic code for as many of them as anybody asks for.
var zeros = append([]byte{0xff, 0xac}, make([]byte, 100<<10)...)

// TestMemory checks that the limit holds for everything that a few bytes can ask for.
func TestMemory(t *testing.T) {
	file, err := os.ReadFile("testdata/bitmap-symbol.jbig2")
	if err != nil {
		t.Fatal(err)
	}
	page := segmentOf(0, 48, nil, []byte{0, 0, 0, 64, 0, 0, 0, 64, 18: 0})
	table := slices.Concat([]byte{0}, words(1<<31, 1<<31-1), make([]byte, 1<<20))
	// 32 symbols of 1024 x 1024 pixels: their size in the codes of standard tables, then a bit for each white row
	symbols := slices.Concat([]byte{0, 1}, words(32, 32, 0xf800001d, 0xa7c00000, 0x76a00000, 0x3f9c00), bytes.Repeat([]byte{0xff}, 128))
	noise := append([]byte{0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}, make([]byte, 1<<20)...)
	rand.New(rand.NewSource(1)).Read(noise[9:])
	dots := &Bitmap{W: 2048, H: 6000, stride: 32, pix: make([]uint64, 32*6000)} // in the first quarter
	for i := range 32 * 1500 {
		dots.pix[i] = 0x5555555555555555 << (i / 32 % 2)
	}
	for name, data := range map[string][]byte{
		"contexts for later":     bytes.Repeat(segmentOf(1, 0, nil, slices.Concat([]byte{0x0e, 0, 0, 0}, words(0, 0))), 30000),
		"symbols without pixels": segmentOf(1, 0, nil, slices.Concat([]byte{0x0c, 0, 0, 0}, words(0, 512*100<<10), zeros)),
		"the same symbols again": slices.Concat(segmentOf(1, 0, nil, dataOf(file, 0)), page, segmentOf(2, 6, bytes.Repeat([]byte{1}, 1<<20), append(sized(64, 64), 0, 0, 0, 0, 0, 0))),
		"lines of a code table":  segmentOf(1, 53, nil, table),
		"a wide row":             append(page, segmentOf(1, 38, nil, slices.Concat(sized(maxSide/4, 1), []byte{6, 2, 0xff}, zeros))...),
		"patterns":               segmentOf(1, 16, nil, slices.Concat([]byte{0, 1, 1}, words(maxSide/4-1), zeros)),
		"results":                bytes.Repeat(segmentOf(1, 53, nil, make([]byte, 10)), 100000),
		"what a wide row needs":  append(page, segmentOf(1, 38, nil, slices.Concat(sized(maxSide/16, 1), []byte{6, 2, 0xff}, zeros))...),
		"symbols of 4 MB":        segmentOf(1, 0, nil, symbols),
		"a dictionary of others": slices.Concat(segmentOf(1, 0, nil, dataOf(file, 0)), segmentOf(2, 0, bytes.Repeat([]byte{1}, 1<<20), slices.Concat([]byte{0, 1}, words(0, 0)))),
		"rows from fax codes":    segmentOf(1, 36, nil, slices.Concat(sized(2048, 2400), []byte{1}, bytes.Repeat([]byte{0xff}, 300))),
		"a long list":            whole(2048, 1<<14, noise),
		"a list of tiny data":    whole(2048, 6000, append(noise[:9:9], encodeGeneric(dots)...)),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := new(Decoder).Decode(data, nil, 64, 64, 1<<20)
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 32<<20 || err != ErrTooLarge {
			t.Errorf("%s: %d MB for %d KB of data, %v", name, n>>20, len(data)>>10, err)
		}
	}
}

// TestWork checks that images end that take long, although they hardly take memory.
func TestWork(t *testing.T) {
	page := segmentOf(0, 48, nil, []byte{0, 0, 0, 64, 0, 0, 0, 64, 18: 0})
	white := func(rows int) []byte { return bytes.Repeat([]byte{0xff}, rows/8) } // in fax codes
	// a letter of 1024 x 1024 pixels, and text in which each four zeros are another one
	letter := segmentOf(1, 0, nil, slices.Concat([]byte{0, 1}, words(1, 1, 0xf800001d, 0xa7c00000, 0x76bfce00), white(1024), words(0x00400000)))
	text := segmentOf(2, 6, []byte{1}, slices.Concat(sized(64, 64), []byte{0, 1, 0, 0}, words(1<<31), []byte{1}, make([]byte, 1<<14)))
	// no letter, and arithmetic code that never gets to the end of the text
	none := segmentOf(1, 0, nil, append([]byte{0, 1}, words(0, 0)...))
	endless := segmentOf(2, 6, []byte{1}, slices.Concat(sized(64, 64), []byte{0, 0}, words(1<<31), []byte{0x0a, 0xff, 0xac}))
	for name, c := range map[string]struct {
		limit int
		data  []byte
	}{
		"rows of the page over and over": {1 << 20, append(page, bytes.Repeat(segmentOf(1, 38, nil, slices.Concat(sized(1<<15, 64), []byte{1}, white(64))), 100)...)},
		"a halftone with many dots": {1 << 20, slices.Concat(segmentOf(1, 16, nil, append([]byte{1, 1, 1}, append(words(0), white(8)...)...)), page,
			segmentOf(2, 22, []byte{1}, slices.Concat(sized(64, 64), []byte{1}, words(1<<13, 1<<13, 0, 0, 0))))},
		"a large letter over and over": {1 << 20, slices.Concat(letter, page, text)},
		"letters that do not exist":    {1 << 20, slices.Concat(none, page, endless)},
		"rows without a width":         {1 << 20, segmentOf(1, 36, nil, slices.Concat(sized(0, 1<<26), []byte{6, 2, 0xff}, zeros))},
		"pixels one at a time":         {64 << 20, segmentOf(1, 36, nil, slices.Concat(sized(1<<14, 1<<14+1), []byte{4, 5, 0xff}, zeros))},
	} {
		start := time.Now()
		if _, err := new(Decoder).Decode(c.data, nil, 64, 64, c.limit); err != ErrTooLarge {
			t.Errorf("%s: %v after %v", name, err, time.Since(start))
		}
	}
	// These are damaged, which must not take long to find out.
	fields := slices.Concat([]byte{0, 0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}, words(1))
	for name, data := range map[string][]byte{
		"rows without letters": segmentOf(1, 0, nil, slices.Concat(fields, words(1), []byte{0xa1, 0x41, 0xdf}, zeros)),
		"no letters to export": slices.Concat(letter, segmentOf(2, 0, []byte{1}, slices.Concat(fields, words(0), []byte{0xac, 1}, zeros))),
	} {
		start := time.Now()
		if _, err := new(Decoder).Decode(data, nil, 64, 64, 1<<20); err != errCorrupt || time.Since(start) > 5*time.Second {
			t.Errorf("%s: %v after %v", name, err, time.Since(start))
		}
	}
}

// TestWorkCounts checks that Work tells of what takes long, however little data it comes from,
// but not of blank areas.
func TestWorkCounts(t *testing.T) {
	usual := []byte{0, 3, 0xff, 0xfd, 0xff, 2, 0xfe, 0xfe, 0xfe}
	blank := append(usual, encodeGeneric(&Bitmap{W: 1024, H: 1024, stride: 16, pix: make([]uint64, 1<<14)})...)
	noise := append(usual, make([]byte, 1<<18)...)
	rand.New(rand.NewSource(1)).Read(noise[len(usual):])
	quarter := &Bitmap{W: 1024, H: 1024, stride: 16, pix: make([]uint64, 1<<14)}
	for i := range 1 << 12 {
		quarter.pix[i] = binary.BigEndian.Uint64(noise[8*i:])
	}
	region := func(w, h uint32, data []byte) []byte { return segmentOf(1, 36, nil, append(sized(w, h), data...)) }
	for _, lists := range []bool{false, true} {
		useLists(t, lists)
		for name, c := range map[string]struct {
			data        []byte
			least, most int
		}{
			"blank":           {whole(1024, 1024, blank), 0, 200000},
			"noise":           {whole(1024, 1024, noise), 3e6, 1e7},
			"a quarter noise": {whole(1024, 1024, append(usual, encodeGeneric(quarter)...)), 1e6, 2e6},
			"narrow":          {region(64, 1<<14, blank), 4e6, 1e7},
			"without a width": {bytes.Repeat(region(0, 1<<16, blank), 30), 1.9e6, 1e7},
			"in fax codes":    {region(8, 1<<19, []byte{1, 0xff}), 2e6, 1e7},
			"refined":         {append(region(32, 1<<14, blank), segmentOf(2, 40, []byte{1}, slices.Concat(sized(32, 1<<14), []byte{1}, zeros))...), 4e6, 1e7},
		} {
			d := new(Decoder)
			if _, err := d.Decode(c.data, nil, 64, 64, 16<<20); d.Work < c.least || d.Work > c.most {
				t.Errorf("%s: %d, %v", name, d.Work, err)
			}
		}
	}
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
		const limit = 1 << 18
		slow := time.AfterFunc(time.Minute, func() { panic("takes too long") })
		defer slow.Stop()
		g := ParseGlobals(globals, limit)
		defer g.Close()
		// Cut in different places, the image is several ones to decode together.
		type result struct {
			image []byte
			known bool // it has nothing to do with the memory for lists or pixels
		}
		var want [fewLanes + 2]result
		decode := func(d *Decoder, i int) result {
			b, err := d.Decode(data[:len(data)-i*i*len(data)/100], g, 64, 64, limit)
			if b == nil {
				if err == nil {
					t.Error("neither image nor error")
				}
				return result{nil, err != ErrTooLarge}
			}
			return result{b.Append(b.Append(nil, 100, 100), b.W, min(b.H, 4000)), true}
		}
		useLists(t, false)
		for i := range want {
			slow.Reset(20 * time.Second) // on a busy machine; alone, the fuzzer needs less than one
			want[i] = decode(&d, i)
		}
		useLists(t, true)
		slow.Reset(2 * time.Minute)
		n := -1
		Together(1<<30, func() func(*Decoder) {
			if n++; n >= len(want) {
				return nil
			}
			i := n
			return func(d *Decoder) {
				if got := decode(d, i); got.known && want[i].known && !bytes.Equal(got.image, want[i].image) {
					t.Errorf("image %d differs when it has a list and is decoded with others", i)
				}
			}
		})
	})
}
