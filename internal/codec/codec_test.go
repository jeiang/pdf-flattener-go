package codec

import (
	"bytes"
	"compress/lzw"
	"encoding/ascii85"
	"encoding/hex"
	"math/rand/v2"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// text returns n bytes with repetitions of all kinds.
func text(r *rand.Rand, n int) (b []byte) {
	for len(b) < n {
		switch k := 1 + r.IntN(300); r.IntN(4) {
		case 0:
			b = append(b, bytes.Repeat([]byte{byte(r.Uint32())}, k)...)
		case 1:
			for range k {
				b = append(b, byte(r.Uint32()))
			}
		default:
			if len(b) > 0 {
				at := r.IntN(len(b))
				b = append(b, b[at:min(len(b), at+k)]...)
			}
		}
	}
	return b[:n]
}

// encodeLZW compresses b. Codes get longer one code early, which is what PDF wants by default,
// if late is 0, not if it is 1. When the table is full, it begins again or keeps it.
func encodeLZW(b []byte, late int, again bool) (out []byte) {
	var acc uint32
	var bits uint
	width := uint(9)
	put := func(code int) {
		acc = acc<<width | uint32(code)
		for bits += width; bits >= 8; bits -= 8 {
			out = append(out, byte(acc>>(bits-8)))
		}
	}
	table := map[string]int{}
	put(256)
	cur := []byte{}
	code := func(s []byte) int {
		if len(s) == 1 {
			return int(s[0])
		}
		return table[string(s)]
	}
	for _, c := range b {
		next := append(cur[:len(cur):len(cur)], c)
		if _, ok := table[string(next)]; ok || len(next) == 1 {
			cur = next
			continue
		}
		put(code(cur))
		cur = []byte{c}
		if len(table) == 4096-258 {
			continue
		}
		table[string(next)] = 258 + len(table)
		switch n := 258 + len(table) - late; {
		case n == 512 || n == 1024 || n == 2048:
			width++
		case n == 4095 && again:
			put(256)
			clear(table)
			width = 9
		}
	}
	if len(cur) > 0 {
		put(code(cur))
		if n := 259 + len(table) - late; n == 512 || n == 1024 || n == 2048 { // the decoder adds one more
			width++
		}
	}
	put(257)
	return append(out, byte(acc<<(8-bits)))
}

// TestDecoders compares the decoders with what encoders were given, also for input that
// is cut short, and with input and output that end where nothing may be touched.
func TestDecoders(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	in, out := guard.New(1<<18), guard.New(1<<17)
	type decode = func(dst, src []byte, limit int, drain Drain) ([]byte, error)
	early := func(dst, src []byte, limit int, drain Drain) ([]byte, error) {
		return LZW(dst, src, true, limit, drain)
	}
	late := func(dst, src []byte, limit int, drain Drain) ([]byte, error) {
		return LZW(dst, src, false, limit, drain)
	}
	whole := func(f decode) func(dst, src []byte, limit int) ([]byte, error) {
		return func(dst, src []byte, limit int) ([]byte, error) { return f(dst, src, limit, nil) }
	}
	pieces := func(f decode) func(dst, src []byte, limit int) ([]byte, error) {
		return func(dst, src []byte, limit int) ([]byte, error) {
			var all []byte
			rest, err := f(dst, src, limit, func(out []byte, free int) []byte {
				n := r.IntN(free + 1)
				all = append(all, out[:n]...)
				return out[:copy(out, out[n:])]
			})
			return append(all, rest...), err
		}
	}
	runs := func(b []byte) (out []byte) {
		for len(b) > 0 {
			n := 1
			for n < 128 && n < len(b) && b[n] == b[0] {
				n++
			}
			if n > 1 {
				out, b = append(out, byte(257-n), b[0]), b[n:]
				continue
			}
			n = min(len(b), 1+r.IntN(128))
			out, b = append(append(out, byte(n-1)), b[:n]...), b[n:]
		}
		return append(out, 128)
	}
	decoders := map[string]struct {
		encode func([]byte) []byte
		decode func(dst, src []byte, limit int) ([]byte, error)
	}{
		"LZW":               {func(b []byte) []byte { return encodeLZW(b, 0, true) }, whole(early)},
		"LZW, pieces":       {func(b []byte) []byte { return encodeLZW(b, 0, true) }, pieces(early)},
		"LZW, full":         {func(b []byte) []byte { return encodeLZW(b, 0, false) }, whole(early)},
		"LZW, full, pieces": {func(b []byte) []byte { return encodeLZW(b, 0, false) }, pieces(early)},
		"LZW, late, full":   {func(b []byte) []byte { return encodeLZW(b, 1, false) }, whole(late)},
		"LZW, late": {func(b []byte) []byte {
			var w bytes.Buffer
			e := lzw.NewWriter(&w, lzw.MSB, 8)
			e.Write(b)
			e.Close()
			return w.Bytes()
		}, whole(late)},
		"ASCII85": {func(b []byte) []byte {
			var w bytes.Buffer
			e := ascii85.NewEncoder(&w)
			e.Write(b)
			e.Close()
			return append(w.Bytes(), "~>"...)
		}, func(dst, src []byte, _ int) ([]byte, error) { return ASCII85(dst, src) }},
		"hexadecimal": {func(b []byte) []byte { return append(hex.AppendEncode(nil, b), '>') },
			func(dst, src []byte, _ int) ([]byte, error) { return Hex(dst, src) }},
		"run lengths":         {runs, whole(RunLength)},
		"run lengths, pieces": {runs, pieces(RunLength)},
	}
	for name, d := range decoders {
		for i := range 300 {
			want := text(r, r.IntN(1<<(1+i%16)))
			src := d.encode(want)
			// With an odd size, the pool does not take the memory for its own.
			got, err := d.decode(out.Put(make([]byte, len(want)|1))[:0], in.Put(src), 1<<20)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%s: %d bytes come back as %d: %v", name, len(want), len(got), err)
			}
			got, _ = d.decode(out.Put(make([]byte, r.IntN(len(want)+1)|1))[:0], in.Put(src[:r.IntN(len(src))]), 1<<20)
			if len(got) > len(want) && name != "ASCII85" && name != "hexadecimal" || !bytes.HasPrefix(want, got[:min(len(got), max(0, len(want)-4), max(0, len(got)-4))]) {
				t.Fatalf("%s: input cut short gives %d other bytes", name, len(got))
			}
		}
	}
}
