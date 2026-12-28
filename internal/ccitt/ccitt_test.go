package ccitt

import (
	"bytes"
	"flag"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
	var d Decoder
	f.Fuzz(func(t *testing.T, src []byte, k int8, columns, rows uint16, black, align bool) {
		p := Params{K: int(k), Columns: int(columns), Rows: int(rows), BlackIs1: black, ByteAlign: align}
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
