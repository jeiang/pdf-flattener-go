package flate

import (
	"bytes"
	stdflate "compress/flate"
	"compress/zlib"
	"encoding/binary"
	"hash/adler32"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// samples covers the shapes that select different decoder paths: runs, short
// distances, literals only, long codewords, stored blocks, and block changes.
func samples() map[string][]byte {
	rng := rand.New(rand.NewPCG(1, 2))
	random := make([]byte, 200_000)
	for i := range random {
		random[i] = byte(rng.Uint32())
	}
	skewed := make([]byte, 300_000)
	for i := range skewed {
		v := rng.ExpFloat64() * 9
		skewed[i] = byte(min(v, 255))
	}
	text := bytes.Repeat([]byte("BT /F1 12 Tf 72 720 Td (Flattened page content) Tj ET\n0.5 0 0 rg 10 10 200 300 re f\n"), 2000)
	for i := 0; i < len(text); i += 1 + int(rng.Uint32N(97)) {
		text[i] = byte('0' + rng.Uint32N(10))
	}
	short := make([]byte, 0, 120_000)
	for len(short) < 120_000 {
		period := 1 + int(rng.Uint32N(20))
		pat := random[len(short)%1000 : len(short)%1000+period]
		for range 1 + rng.Uint32N(40) {
			short = append(short, pat...)
		}
	}
	mixed := append(append(append([]byte{}, random[:70_000]...), text...), skewed...)
	return map[string][]byte{
		"empty": {}, "one": {42}, "zeros": make([]byte, 500_000), "random": random,
		"skewed": skewed, "text": text, "periods": short, "mixed": mixed, "tiny": []byte("q 1 0 0 1 0 0 cm Q"),
	}
}

func TestInflateMatchesStandardLibrary(t *testing.T) {
	var d Decoder
	for name, want := range samples() {
		for _, level := range []int{stdflate.HuffmanOnly, 0, 1, 6, 9} {
			var buf bytes.Buffer
			w, _ := stdflate.NewWriter(&buf, level)
			w.Write(want)
			w.Close()
			tail := buf.Len()
			buf.WriteString("trailing bytes")
			got, n, err := d.Inflate([]byte("prefix"), buf.Bytes(), 0)
			if err != nil || !bytes.Equal(got[6:], want) || n != tail {
				t.Errorf("%s level %d: err %v, %d bytes want %d, consumed %d want %d", name, level, err, len(got)-6, len(want), n, tail)
			}
		}
	}
}

func TestInflateLimit(t *testing.T) {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(make([]byte, 1<<20))
	w.Close()
	var d Decoder
	for _, limit := range []int{1, 1000, 1<<20 - 1} {
		out, err := d.Zlib(nil, buf.Bytes(), limit)
		if err != ErrTooLarge || len(out) != limit {
			t.Errorf("limit %d: %d bytes, err %v", limit, len(out), err)
		}
	}
	if out, err := d.Zlib(nil, buf.Bytes(), 1<<20); err != nil || len(out) != 1<<20 {
		t.Errorf("exact limit: %d bytes, err %v", len(out), err)
	}
}

func FuzzInflate(f *testing.F) {
	for _, s := range samples() {
		var buf bytes.Buffer
		w, _ := stdflate.NewWriter(&buf, 6)
		w.Write(s[:min(len(s), 5000)])
		w.Close()
		f.Add(buf.Bytes())
	}
	var d Decoder
	f.Fuzz(func(t *testing.T, src []byte) {
		const limit = 1 << 20
		want, wantErr := io.ReadAll(io.LimitReader(stdflate.NewReader(bytes.NewReader(src)), limit+1))
		got, _, err := d.Inflate(nil, src, limit)
		if wantErr == nil && len(want) <= limit {
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("standard library decodes %d bytes; got %d, err %v", len(want), len(got), err)
			}
			return
		}
		if n := min(len(got), len(want)); !bytes.Equal(got[:n], want[:n]) {
			t.Fatal("prefix before the fault differs")
		}
	})
}

func TestDeflateDecodesWithStandardLibrary(t *testing.T) {
	var e Encoder
	var d Decoder
	for range 3 { // the hash table carries over between calls
		for name, want := range samples() {
			enc := e.Zlib([]byte("prefix"), want)[6:]
			r, err := zlib.NewReader(bytes.NewReader(enc))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s: err %v, %d bytes want %d", name, err, len(got), len(want))
			}
			if own, err := d.Zlib(nil, enc, 0); err != nil || !bytes.Equal(own, want) {
				t.Errorf("%s: own decoder err %v", name, err)
			}
			var j Joiner
			j.Start()
			for part := range slices.Chunk(want, 1+len(want)/3) {
				j.Add(e.Segment(nil, part))
			}
			if own, err := d.Zlib(nil, bytes.Join(j.Finish(), nil), 0); err != nil || !bytes.Equal(own, want) {
				t.Errorf("%s: in segments: err %v", name, err)
			}
		}
	}
}

// TestStaysInside has input and output end where nothing may be read or written.
func TestStaysInside(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	in, out := guard.New(1<<19), guard.New(1<<19)
	var e Encoder
	var d Decoder
	for name, want := range samples() {
		want = want[:min(len(want), 1<<19-rng.IntN(20))]
		enc := e.Zlib(nil, in.Put(want))
		for i := range 60 {
			src, size := enc, len(want)
			if i > 0 {
				src, size = enc[:rng.IntN(len(enc))], rng.IntN(len(want)+1)
			}
			got, err := d.Zlib(out.Put(make([]byte, size|1))[:0], in.Put(src), 0) // odd for the pool to leave it alone
			if n := min(len(got), len(want)); !bytes.Equal(got[:n], want[:n]) || i == 0 && (err != nil || n < len(want)) {
				t.Fatalf("%s: %d of %d bytes: %v", name, len(src), len(enc), err)
			}
		}
	}
}

// repeating returns bytes of which many repeat others, at all kinds of distances.
func repeating(r *rand.Rand) []byte {
	size, values := r.IntN(1<<r.IntN(18)), 1+r.IntN(1<<r.IntN(9))
	near, far, long := 1+r.IntN(17), 1+r.IntN(8), 1+r.IntN(300)
	var out []byte
	for len(out) < size {
		if len(out) == 0 || r.IntN(8) < far {
			for range 1 + r.IntN(40) {
				out = append(out, byte(r.IntN(values)))
			}
			continue
		}
		way, n := 1+r.IntN(min(len(out), 1<<near)), 1+r.IntN(40)
		if r.IntN(long) == 0 {
			n = r.IntN(1 << r.IntN(18))
		}
		for range n {
			out = append(out, out[len(out)-way])
		}
	}
	return out[:size]
}

// TestLengths makes codes for all kinds of frequencies.
func TestLengths(t *testing.T) {
	avx512 := cpu.AVX512
	defer func() { cpu.AVX512 = avx512 }()
	for seed := range uint64(20000) {
		r := rand.New(rand.NewPCG(seed, 3))
		from, to, limit := 0, distances, maxLitLen
		switch seed % 3 {
		case 1:
			from, to, limit = distances, distances+32, 15
		case 2:
			from, to, limit = repeats, repeats+32, 7
		}
		var freq [allNine]uint32
		most, used := 1+r.IntN(32), 1+r.IntN(100)
		for i := from; i < to; i++ {
			if r.IntN(100) < used {
				freq[i] = r.Uint32() >> (32 - 1 - r.IntN(most))
			}
		}
		var all [2]codebook
		for level := range all {
			cpu.AVX512 = avx512 && level > 0
			c := &all[level]
			lengths(freq[from:to], c.lens[from:to], limit)
			c.assignSome(from, to, &extraBits)
		}
		if all[0] != all[1] {
			t.Fatalf("seed %d: the levels differ", seed)
		}
		space, count := 0, 0
		for i, n := range all[0].lens {
			if n > 0 {
				space += 1 << (15 - n)
				count++
			}
			if int(n) > limit || n == 0 && freq[i] > 0 {
				t.Fatalf("seed %d: code of %d bits for frequency %d", seed, n, freq[i])
			}
		}
		if space != 1<<15 || count < 2 {
			t.Fatalf("seed %d: %d codes fill %d of 32768", seed, count, space)
		}
	}
}

func TestDeflate(t *testing.T) {
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	defer func() { cpu.AVX2, cpu.AVX512 = avx2, avx512 }()
	in := guard.New(1 << 18)
	var e Encoder
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 2))
		data := repeating(r)
		if seed%100 == 0 {
			data = make([]byte, 1<<17)
			for i := range data {
				data[i] = byte(r.Uint32()) // nothing to repeat, which fills a block to the last token
			}
		}
		data = in.Put(data)
		cpu.AVX2, cpu.AVX512 = false, false
		out := e.Zlib(nil, data)
		for level := 1; level < 3; level++ {
			cpu.AVX2, cpu.AVX512 = avx2, avx512 && level > 1
			if !bytes.Equal(e.Zlib(nil, data), out) {
				t.Fatalf("seed %d, level %d: %d bytes become something else", seed, level, len(data))
			}
		}
		z, err := zlib.NewReader(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(z); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("seed %d: %d bytes come back as %d others: %v", seed, len(data), len(got), err)
		}
	}
}

func FuzzDeflate(f *testing.F) {
	for _, s := range samples() {
		f.Add(s[:min(len(s), 5000)])
	}
	var e Encoder
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	f.Fuzz(func(t *testing.T, src []byte) {
		cpu.AVX2, cpu.AVX512 = false, false
		out := e.Zlib(nil, src)
		for level := 1; level < 3; level++ {
			cpu.AVX2, cpu.AVX512 = avx2, avx512 && level > 1
			if !bytes.Equal(e.Zlib(nil, src), out) {
				t.Fatalf("level %d differs", level)
			}
		}
		r, err := zlib.NewReader(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, src) {
			t.Fatalf("round trip failed: %v", err)
		}
	})
}

// unfilter undoes the filters of PNG that Rows uses.
func unfilter(t *testing.T, b []byte, stride int) (rows []byte) {
	prev := make([]byte, stride)
	for ; len(b) > 0; b = b[stride+1:] {
		row := b[1 : stride+1]
		switch b[0] {
		case 1:
			for x := 1; x < stride; x++ {
				row[x] += row[x-1]
			}
		case 2:
			for x := range row {
				row[x] += prev[x]
			}
		default:
			t.Fatalf("filter %d", b[0])
		}
		rows, prev = append(rows, row...), row
	}
	return rows
}

func TestRows(t *testing.T) {
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	defer func() { cpu.AVX2, cpu.AVX512 = avx2, avx512 }()
	region, other := guard.New(1<<20), guard.New(1<<20)
	var e Encoder
	var list List
	for seed := range uint64(1500) {
		rng := rand.New(rand.NewPCG(seed, 0))
		stride := 1 + rng.IntN(1<<rng.IntN(9))
		if seed%50 == 0 {
			stride += 2000 // more than one code covers
		}
		rows := region.Put(make([]byte, stride*(1+rng.IntN(300))))
		same, busy := rng.IntN(100), 1+rng.IntN(stride+1)
		for y := 0; y < len(rows); y += stride {
			row := rows[y : y+stride]
			if y > 0 {
				copy(row, rows[y-stride:])
			} else if seed&1 != 0 {
				copy(row, bytes.Repeat([]byte{0xff}, stride))
			}
			if rng.IntN(100) >= same {
				for range rng.IntN(busy) {
					row[rng.IntN(stride)] ^= byte(rng.Uint32() >> rng.IntN(32))
				}
			}
			if rng.IntN(20) == 0 {
				for x := range row {
					row[x] = ^row[x]
				}
			}
		}
		cpu.AVX2, cpu.AVX512 = false, false
		out, filtered := e.Rows([]byte("prefix"), rows, stride)
		step := (stride + 7) / 8
		words := make([]uint64, 0, len(rows)/stride*step)
		for y := 0; y < len(rows); y += stride {
			row := make([]byte, 8*step)
			for x, v := range rows[y : y+stride] {
				row[x] = ^v
			}
			for ; len(row) > 0; row = row[8:] {
				words = append(words, binary.BigEndian.Uint64(row))
			}
		}
		words = guard.Put(other, words)
		for level := range 3 {
			cpu.AVX2, cpu.AVX512 = avx2 && level > 0, avx512 && level > 1
			if got, _ := e.Rows([]byte("prefix"), rows, stride); !bytes.Equal(got, out) {
				t.Fatalf("seed %d: level %d differs", seed, level)
			}
			if got, ok := e.Words([]byte("prefix"), words, step, stride); ok != filtered || ok && !bytes.Equal(got, out) {
				t.Fatalf("seed %d, level %d: rows of words give something else", seed, level)
			}
			list.Start(stride)
			above := make([]uint64, step)
			for left := words; len(left) > 0; {
				n := min(1+rng.IntN(20), len(left)/step)
				list.Add(append(append(above, left[:n*step]...), left[n*step:][:min(8, len(left)-n*step)]...), step, n)
				above, left = left[(n-1)*step:n*step:n*step], left[n*step:]
			}
			if got, ok := e.List([]byte("prefix"), &list); ok != filtered || ok && !bytes.Equal(got, out) {
				t.Fatalf("seed %d, level %d: a list gives something else", seed, level)
			}
			back := make([]uint64, 0, len(words))
			if list.Each(func(row []uint64) { back = append(back, row...) }); !slices.Equal(back, words) {
				t.Fatalf("seed %d, level %d: a list has other rows", seed, level)
			}
		}
		r, err := zlib.NewReader(bytes.NewReader(out[6:]))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if filtered {
			got = unfilter(t, got, stride)
		}
		if !bytes.Equal(got, rows) {
			t.Fatalf("seed %d: %d rows of %d bytes come back different", seed, len(rows)/stride, stride)
		}
	}
}

// TestSparse writes bytes at all kinds of distances, and with codes of all sizes.
func TestSparse(t *testing.T) {
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	defer func() { cpu.AVX2, cpu.AVX512 = avx2, avx512 }()
	var e Encoder
	for seed := range uint64(1000) {
		rng := rand.New(rand.NewPCG(seed, 1))
		width, near := 2+rng.IntN(3000), 1<<rng.IntN(12)
		often, values := rng.IntN(100), 1+rng.IntN(1<<rng.IntN(9))
		var parts []Sparse
		var want []byte
		way := 1
		for more := rng.IntN(3); len(parts) <= more; {
			p := Sparse{Size: way - 1}
			for range rng.IntN(1 << rng.IntN(16)) {
				v := uint8(1)
				if rng.IntN(100) >= often {
					v += uint8(min(rng.IntN(values), rng.IntN(values), 254))
				}
				p.Pos, p.Val = append(p.Pos, uint32(p.Size)), append(p.Val, v)
				if way = 1 + rng.IntN(near); rng.IntN(50) == 0 {
					way = 1 + rng.IntN(width)
				}
				way = min(way, width-1)
				p.Size += way
			}
			p.Size -= way - 1
			if p.Last = len(parts) == more; p.Last {
				p.Size += rng.IntN(width)
			}
			data := make([]byte, p.Size)
			for i, at := range p.Pos {
				data[at] = p.Val[i]
			}
			parts, want = append(parts, p), append(want, data...)
		}
		var first []byte
		for level := range 3 {
			cpu.AVX2, cpu.AVX512 = avx2 && level > 0, avx512 && level > 1
			n := 0
			out, ok := e.Sparse(nil, width, func() Sparse { n++; return parts[n-1] })
			if level > 0 {
				if !bytes.Equal(out, first) {
					t.Fatalf("seed %d: level %d differs", seed, level)
				}
				continue
			}
			first = out
			if !ok {
				continue
			}
			r, err := zlib.NewReader(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("seed %d: %d bytes come back as %d others: %v", seed, len(want), len(got), err)
			}
		}
	}
}

func TestChecksum(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	region := guard.New(1 << 17)
	b := bytes.Repeat([]byte{255}, 100_000)
	for i := range 2000 {
		p := region.Put(b[rng.IntN(100):][:rng.IntN(1<<rng.IntN(17))])
		if i == 1000 {
			for k := range b {
				b[k] = byte(rng.Uint32())
			}
		}
		if got, want := checksum(p), adler32.Checksum(p); got != want {
			t.Fatalf("%d bytes: %#x, want %#x", len(p), got, want)
		}
	}
}
