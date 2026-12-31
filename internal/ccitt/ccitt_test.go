package ccitt

import (
	"bytes"
	"flag"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

var tiffcp = flag.String("tiffcp", "", "tiffcp binary from libtiff, to write testdata again")

const (
	patternColumns = 2623
	patternRows    = 420
)

// pattern has runs of every length in both colors, and rows that follow the one
// above in every way the two-dimensional codes know. Black is 1.
func pattern() []byte {
	stride := (patternColumns + 7) / 8
	img := make([]byte, stride*patternRows)
	black := func(y, from, to int) {
		for x := max(from, 0); x < min(to, patternColumns); x++ {
			img[y*stride+x/8] |= 0x80 >> (x % 8)
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	size := 0
	for y := range 160 {
		for x := y % 3; x < patternColumns; {
			black(y, x+size, x+2*size)
			x += 2 * size
			if size++; size > 2600 {
				size = 0
			}
		}
	}
	edges := make([]int, 40)
	for i := range edges {
		edges[i] = i * patternColumns / 39
	}
	for y := 160; y < patternRows; y++ {
		if y%50 < 5 {
			continue // blank rows
		}
		for i := 0; i+1 < len(edges); i += 2 {
			black(y, edges[i], edges[i+1])
		}
		for i := range edges {
			edges[i] += rng.IntN(9) - 4
		}
		if y%20 == 0 {
			edges[rng.IntN(len(edges))] += 60
		}
	}
	return img
}

// tiff wraps an uncompressed bilevel image in a TIFF file.
func tiff(img []byte) []byte {
	le := func(n int, v uint32) (b []byte) {
		for range n {
			b = append(b, byte(v))
			v >>= 8
		}
		return b
	}
	tags := [][3]uint32{{256, 4, patternColumns}, {257, 4, patternRows}, {258, 3, 1}, {259, 3, 1}, {262, 3, 0},
		{273, 4, 8}, {277, 3, 1}, {278, 4, patternRows}, {279, 4, uint32(len(img))}}
	b := append([]byte("II*\x00"), le(4, uint32(8+len(img)))...)
	b = append(b, img...)
	b = append(b, le(2, uint32(len(tags)))...)
	for _, t := range tags {
		b = append(b, le(2, t[0])...)
		b = append(b, le(2, t[1])...)
		b = append(b, le(4, 1)...)
		b = append(b, le(4, t[2])...)
	}
	return append(b, 0, 0, 0, 0)
}

// strip returns the data of a TIFF file's only strip.
func strip(b []byte) []byte {
	u := func(i, n int) (v int) {
		for k := n - 1; k >= 0; k-- {
			v = v<<8 | int(b[i+k])
		}
		return v
	}
	dir := u(4, 4)
	var off, size int
	for i := range u(dir, 2) {
		e := dir + 2 + 12*i
		switch u(e, 2) {
		case 273:
			off = u(e+8, 4)
		case 279:
			size = u(e+8, 4)
		}
	}
	return b[off : off+size]
}

func TestDecodesLibtiffOutput(t *testing.T) {
	want := pattern()
	for _, c := range []struct {
		name, scheme string
		p            Params
	}{
		{"g4", "g4", Params{K: -1}},
		{"g3-1d", "g3:1d", Params{K: 0}},
		{"g3-2d", "g3:2d", Params{K: 4}},
		{"g3-fill", "g3:1d:fill", Params{K: 0}},
	} {
		file := filepath.Join("testdata", c.name)
		if *tiffcp != "" {
			in, out := filepath.Join(t.TempDir(), "in.tif"), filepath.Join(t.TempDir(), "out.tif")
			if err := os.WriteFile(in, tiff(want), 0o644); err != nil {
				t.Fatal(err)
			}
			if msg, err := exec.Command(*tiffcp, "-r", "100000", "-c", c.scheme, in, out).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, msg)
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, strip(b), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		c.p.Columns, c.p.BlackIs1 = patternColumns, true
		for _, rows := range []int{0, patternRows, patternRows + 3} {
			c.p.Rows = rows
			var d Decoder
			got, _, err := d.Decode(nil, src, c.p, 1<<30)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			want := append(want, make([]byte, max(rows-patternRows, 0)*((patternColumns+7)/8))...)
			if !bytes.Equal(got, want) {
				t.Errorf("%s with %d rows: %d bytes, want %d, first difference at %d", c.name, rows, len(got), len(want), firstDiff(got, want))
			}
		}
	}
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

var words = [2][]string{strings.Fields(whiteShort + " " + whiteMakeUp + " " + sharedMakeUp),
	strings.Fields(blackShort + " " + blackMakeUp + " " + sharedMakeUp)}

// writer collects codes.
type writer struct {
	out []byte
	n   int // bits
}

func (w *writer) put(code string) {
	for _, c := range code {
		if w.n&7 == 0 {
			w.out = append(w.out, 0)
		}
		w.out[w.n>>3] |= byte(c-'0') << (7 - w.n&7)
		w.n++
	}
}

func (w *writer) run(color, size int) {
	for size >= 64 {
		k := min(size/64, 40)
		w.put(words[color][63+k])
		size -= 64 * k
	}
	w.put(words[color][size])
}

// fill adds zeros so that a byte ends some bits later.
func (w *writer) fill(bits int) {
	for (w.n+bits)&7 != 0 {
		w.put("0")
	}
}

func at(row []byte, x int) int {
	if x < 0 {
		return 0
	}
	return int(row[x>>3] >> (7 - x&7) & 1)
}

// encode returns the Group 4 codes of rows whose black pixels are 1, which start at byte
// boundaries if align is set. It writes runs for some changes that have a shorter code.
func encode(rows []byte, columns int, align bool, rng *rand.Rand) []byte {
	var w writer
	stride := (columns + 7) / 8
	find := func(row []byte, x, color int) int { // the next pixel of that color
		for x < columns && at(row, x) != color {
			x++
		}
		return x
	}
	above := make([]byte, stride)
	for ; len(rows) > 0; rows = rows[stride:] {
		row := rows[:stride]
		if rng.IntN(20) == 0 {
			w.put("001" + words[0][0] + words[1][0]) // some encoders start rows with runs of no pixels
		}
		for a0, color := -1, 0; a0 < columns; {
			a1 := find(row, max(a0, 0), color^1)
			b1 := a0 + 1
			for b1 < columns && (at(above, b1) == color || at(above, b1-1) != color) {
				b1++
			}
			b2 := find(above, b1, color)
			switch d := a1 - b1; {
			case b2 < a1:
				w.put("0001")
				a0 = b2
			case d >= -3 && d <= 3 && (a1 == columns || rng.IntN(30) > 0):
				w.put([]string{"0000010", "000010", "010", "1", "011", "000011", "0000011"}[d+3])
				a0, color = a1, color^1
			default:
				w.put("001")
				w.run(color, a1-max(a0, 0))
				a0 = find(row, a1, color)
				w.run(color^1, a0-a1)
			}
		}
		above = row
		if align {
			w.fill(0)
		}
	}
	w.put("000000000001000000000001")
	return w.out
}

const eol = "000000000001"

// between are the ways in which encoders separate the rows of Group 3 data. Tag is empty
// or the bit that says that the next row is one-dimensional.
var between = []struct {
	name string
	put  func(w *writer, tag string)
}{
	{"nothing", func(w *writer, tag string) { w.put(tag) }},
	{"code", func(w *writer, tag string) { w.put(eol + tag) }},
	{"zeros, code up to the boundary", func(w *writer, tag string) { w.fill(len(eol + tag)); w.put(eol + tag) }},
	{"zeros up to the boundary, code", func(w *writer, tag string) { w.fill(0); w.put(eol + tag) }},
	{"code, zeros up to the boundary", func(w *writer, tag string) { w.put(eol + tag); w.fill(0) }},
	{"zeros up to the boundary", func(w *writer, tag string) { w.fill(0); w.put(tag) }},
}

// TestBetweenRows checks that Group 3 data is read however its rows are separated, and
// whatever ByteAlign says. Only mixed data without codes needs the right value, as almost
// all bits make sense as a two-dimensional row.
func TestBetweenRows(t *testing.T) {
	var d Decoder
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 8))
		columns, count := 200+rng.IntN(3000), 20+rng.IntN(40)
		want := picture(rng, columns, count)
		for _, tag := range []string{"", "1"} {
			for i, b := range between {
				var w writer
				w.put(eol + tag)
				for y := range count {
					if y > 0 {
						b.put(&w, tag)
					}
					row := want[y*((columns+7)/8):]
					for x, color := 0, 0; x < columns; color ^= 1 {
						from := x
						for x < columns && at(row, x) == color {
							x++
						}
						w.run(color, x-from)
					}
				}
				for range 6 {
					b.put(&w, tag)
				}
				for _, align := range []bool{false, true} {
					if tag != "" && (i == 0 && align || i == len(between)-1 && !align) {
						continue
					}
					p := Params{K: len(tag), Columns: columns, Rows: count, ByteAlign: align, BlackIs1: true}
					if got, _, err := d.Decode(nil, w.out, p, 1<<30); err != nil || !bytes.Equal(got, want) {
						t.Errorf("seed %d, %+v, between rows %s: %v, first difference at %d of %d", seed, p, b.name, err, firstDiff(got, want), len(want))
					}
					if !strings.Contains(b.name, "code") {
						continue // without which nothing marks the end
					}
					p.Rows = 0 // the output grows then, in each attempt anew
					got, _, err := d.Decode(pool.Get(0), w.out, p, 1<<30)
					if err != nil || !bytes.HasPrefix(want, got) {
						t.Errorf("seed %d, %+v, between rows %s: %v, first difference at %d", seed, p, b.name, err, firstDiff(got, want))
					}
					pool.Put(got)
				}
			}
		}
	}
}

// picture returns rows that follow the one above in many ways.
func picture(rng *rand.Rand, columns, count int) []byte {
	stride := (columns + 7) / 8
	rows := make([]byte, 0, stride*count)
	edges := make([]int, rng.IntN(columns/(1+rng.IntN(20))+2))
	for i := range edges {
		edges[i] = rng.IntN(columns + 1)
	}
	still, noise := rng.IntN(100), rng.IntN(4)
	for range count {
		row := make([]byte, stride)
		switch k := rng.IntN(100); {
		case k < 4: // blank
		case k < 4+noise:
			for x := range columns {
				row[x>>3] |= byte(rng.IntN(2)) << (7 - x&7)
			}
		default:
			if rng.IntN(100) >= still {
				for i := range edges {
					edges[i] = min(max(edges[i]+rng.IntN(9)-4, 0), columns)
				}
				if len(edges) > 0 {
					edges[rng.IntN(len(edges))] = rng.IntN(columns + 1)
				}
			}
			slices.Sort(edges)
			for i := 0; i+1 < len(edges); i += 2 {
				for x := edges[i]; x < edges[i+1]; x++ {
					row[x>>3] |= 0x80 >> (x & 7)
				}
			}
		}
		rows = append(rows, row...)
	}
	return rows
}

// all returns the parts that Next gives, or nil if there are too many or Start refuses the data.
func all(d *Decoder, src []byte, p Params, limit int) (parts []Part) {
	if !p.Fits(limit) || !d.Start(src, p) {
		return nil
	}
	for {
		part := d.Next()
		part.Pos, part.Val = slices.Clone(part.Pos), slices.Clone(part.Val)
		parts = append(parts, part)
		if part.Last {
			return parts
		}
	}
}

// raster returns the rows that parts stand for.
func raster(t *testing.T, parts []Part, stride int) (rows []byte) {
	prev := make([]byte, stride)
	for _, p := range parts {
		b := make([]byte, p.Size)
		last := -1
		for i, at := range p.Pos {
			if int(at) <= last || p.Val[i] == 0 {
				t.Fatalf("byte %d with value %d is listed behind byte %d", at, p.Val[i], last)
			}
			last = int(at)
			b[at] = p.Val[i]
		}
		for ; len(b) > 0; b = b[stride+1:] {
			row := b[1 : stride+1]
			for x := range row {
				switch {
				case b[0] == tagUp:
					row[x] += prev[x]
				case b[0] != tagSub:
					t.Fatalf("filter %d", b[0])
				case x > 0:
					row[x] += row[x-1]
				}
			}
			rows, prev = append(rows, row...), row
		}
	}
	return rows
}

// checkNext compares what Next gives with the rows from Decode, and the vector code with
// the rest.
func checkNext(t *testing.T, d *Decoder, src []byte, p Params, limit int) {
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	defer func() { cpu.AVX2, cpu.AVX512 = avx2, avx512 }()
	cpu.AVX2, cpu.AVX512 = false, false
	parts := all(d, src, p, limit)
	if parts == nil {
		return
	}
	for _, wide := range []bool{false, avx512} {
		cpu.AVX2, cpu.AVX512 = avx2, wide
		got := all(d, src, p, limit)
		if !slices.EqualFunc(got, parts, func(a, b Part) bool {
			return a.Size == b.Size && a.Last == b.Last && slices.Equal(a.Pos, b.Pos) && slices.Equal(a.Val, b.Val)
		}) {
			t.Fatalf("%+v: vector code, AVX-512 %v, gives %d parts, not the %d of the rest", p, wide, len(got), len(parts))
		}
	}
	want, _, _ := d.Decode(nil, src, p, limit)
	stride := (p.Columns + 7) / 8
	if got := raster(t, parts, stride); !bytes.Equal(got, want) {
		at := firstDiff(got, want)
		t.Fatalf("%+v: %d bytes, want %d, first difference in row %d at %d", p, len(got), len(want), at/stride, at%stride)
	}
	var pixels []byte
	for _, part := range parts {
		pixels = part.Append(pixels, stride)
	}
	if !bytes.Equal(pixels, want) {
		t.Fatalf("%+v: Append gives other pixels, the first at %d", p, firstDiff(pixels, want))
	}
}

func TestNext(t *testing.T) {
	var d Decoder
	src, err := os.ReadFile(filepath.Join("testdata", "g4"))
	if err != nil {
		t.Fatal(err)
	}
	region := guard.New(1 << 23)
	for _, black := range []bool{false, true} {
		for _, rows := range []int{1, 100, patternRows, patternRows + 3} {
			p := Params{K: -1, Columns: patternColumns, Rows: rows, BlackIs1: black}
			checkNext(t, &d, region.Put(src), p, 1<<30)
			checkNext(t, &d, region.Put(src[:len(src)/2]), p, 1<<30)
		}
	}
	// Blank rows take a bit each, so shortly before the end they can be all that the reader holds.
	for i := range 1000 {
		want := slices.Concat(bytes.Repeat([]byte{15}, i%10), make([]byte, i/10), []byte{15})
		p := Params{K: -1, Columns: 8, Rows: len(want), BlackIs1: true}
		src := encode(want, p.Columns, false, rand.New(rand.NewPCG(1, 2)))
		src = src[:len(src)-3] // not all data ends with a code that says so
		if got, _, err := d.Decode(nil, src, p, 1<<20); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%d blank rows below %d others: %x, %v", i/10, i%10, got, err)
		}
	}
	for seed := range uint64(3000) {
		rng := rand.New(rand.NewPCG(seed, 7))
		columns, count := 1+rng.IntN(1<<(1+rng.IntN(11))), 1+rng.IntN(60)
		switch seed % 300 {
		case 0:
			columns = widest - rng.IntN(20)
		case 1:
			columns, count = 2000+rng.IntN(2000), 1500 // several parts
		}
		want := picture(rng, columns, count)
		p := Params{K: -1, Columns: columns, Rows: count, BlackIs1: true, ByteAlign: seed%5 == 0}
		src := region.Put(encode(want, columns, p.ByteAlign, rng))
		if got := raster(t, all(&d, src, p, 1<<30), (columns+7)/8); !bytes.Equal(got, want) {
			t.Fatalf("seed %d: %d rows of %d pixels differ", seed, count, columns)
		}
		p.BlackIs1 = seed&1 != 0
		checkNext(t, &d, src, p, 1<<30)
		p.Rows = 1 + rng.IntN(count+3)
		for range 5 {
			// Damage must not lead the ways apart.
			src[rng.IntN(len(src))] ^= 1 << rng.IntN(8)
			checkNext(t, &d, src[rng.IntN(len(src)):], p, 1<<30)
			checkNext(t, &d, src, p, 1<<30)
		}
	}
}

// TestDamage checks that a fault costs only the rows up to the next blank ones.
func TestDamage(t *testing.T) {
	const columns, lines = 2000, 20
	const stride, line = columns / 8, (40 + 12) * columns / 8
	rng := rand.New(rand.NewPCG(3, 4))
	want := make([]byte, 0, lines*line)
	for range lines {
		edges := make([]int, 40)
		for i := range edges {
			edges[i] = 25 + 50*i
		}
		for range 40 {
			row := make([]byte, stride)
			for i := range edges {
				edges[i] += rng.IntN(5) - 2
				for x := edges[i]; i&1 != 0 && x > edges[i-1]; x-- {
					row[x>>3] |= 0x80 >> (x & 7)
				}
			}
			want = append(want, row...)
		}
		want = append(want, make([]byte, 12*stride)...)
	}
	src := encode(want, columns, false, rng)
	p := Params{K: -1, Columns: columns, Rows: len(want) / stride, BlackIs1: true}
	var d Decoder
	faults := 0
	for at := len(src) * 5 / lines; at < len(src)*6/lines; at += 7 {
		bad := slices.Clone(src)
		bad[at] ^= 1 << rng.IntN(8)
		got, _, err := d.Decode(nil, bad, p, 1<<30)
		if err == nil {
			continue
		}
		faults++
		if !bytes.Equal(got[:4*line], want[:4*line]) || !bytes.Equal(got[8*line:], want[8*line:]) {
			t.Errorf("damage at %d of %d reaches rows that are far away", at, len(src))
		}
		checkNext(t, &d, bad, p, 1<<30)
	}
	if faults < 20 {
		t.Errorf("only %d faults", faults)
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"g4", "g3-1d", "g3-2d"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:600], int8(-1), uint16(patternColumns), uint16(30), true, false)
		f.Add(b[:600], int8(0), uint16(64), uint16(0), true, false)
		f.Add(b[:600], int8(4), uint16(9), uint16(0), false, true)
	}
	f.Add(bytes.Repeat([]byte{0xff}, 600), int8(-1), uint16(2710), uint16(0), true, false) // more rows than the limit allows
	var d Decoder
	region := guard.New(1 << 24)
	f.Fuzz(func(t *testing.T, src []byte, k int8, columns, rows uint16, black, align bool) {
		p := Params{K: int(k), Columns: int(columns), Rows: int(rows), BlackIs1: black, ByteAlign: align}
		src = region.Put(src)
		checkNext(t, &d, src, p, 1<<20)
		out, used, err := d.Decode(nil, src, p, 1<<20)
		if used < 0 || used > len(src) {
			t.Fatalf("used %d of %d", used, len(src))
		}
		if len(out) > 1<<20 {
			t.Fatalf("%d bytes are over the limit", len(out))
		}
		if err == nil && rows > 0 && len(out) != int(rows)*((int(columns)+7)/8) {
			t.Fatalf("%d bytes for %d rows of %d", len(out), rows, columns)
		}
	})
}
