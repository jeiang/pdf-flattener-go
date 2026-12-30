package jpx

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// digest decodes b in strips of the given height and hashes all samples.
func digest(b []byte, form Form, height, limit int) (string, error) {
	im, err := Parse(b, limit)
	if err != nil {
		return "", err
	}
	sums := make([]hash.Hash, len(im.Components))
	for i := range sums {
		sums[i] = sha256.New()
	}
	row := make([]byte, 0, 4*im.Width)
	err = im.Decode(form, height, func(s *Strip) {
		for i, p := range s.Planes {
			for y := range s.Rows {
				row = row[:0]
				for _, v := range p[y*s.Stride:][:im.Width] {
					row = binary.LittleEndian.AppendUint32(row, uint32(v))
				}
				sums[i].Write(row)
			}
		}
	})
	all := sha256.New()
	for _, h := range sums {
		all.Write(h.Sum(nil))
	}
	return hex.EncodeToString(all.Sum(nil)[:8]), err
}

// decode has several readers decode the slabs of an image in random order.
func decode(b []byte, form Form, rows, readers, limit int, rnd *rand.Rand) ([]int32, error) {
	im, err := Parse(b, limit)
	if err != nil {
		return nil, err
	}
	n := len(im.Components)
	all := make([]int32, n*im.Width*im.Height)
	d := im.open(form, 8, rows)
	order := make(chan int, d.Slabs())
	for _, i := range rnd.Perm(d.Slabs()) {
		order <- i
	}
	close(order)
	var wg sync.WaitGroup
	for range readers {
		wg.Go(func() {
			r := d.Reader()
			defer r.Close()
			for i := range order {
				r.Slab(i, func(s *Strip) {
					for c, p := range s.Planes {
						for y := range s.Rows {
							copy(all[(c*im.Height+s.Y+y)*im.Width:], p[y*s.Stride:][:im.Width])
						}
					}
				})
			}
			r.Help()
		})
	}
	wg.Wait()
	return all, d.Err()
}

// TestReaders compares what readers of slabs make together with one that does it all.
func TestReaders(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.j*")
	if len(files) == 0 {
		t.Fatal("no files")
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range []Form{Samples, Luma} {
			want, wantErr := decode(b, form, 1<<20, 1, 1<<26, rnd)
			for _, rows := range []int{8, 24, 64} {
				for _, readers := range []int{1, 4} {
					if got, err := decode(b, form, rows, readers, 1<<26, rnd); !slices.Equal(got, want) || err != wantErr {
						t.Errorf("%s, form %d, slabs of %d rows, %d readers: different (%v, want %v)", name, form, rows, readers, err, wantErr)
					}
				}
			}
		}
	}
}

// TestConformance decodes files of ITU-T T.803. The expected results were compared
// with those of OpenJPEG: equal, or one off for the irreversible transform.
func TestConformance(t *testing.T) {
	want := map[string]string{
		"a1_mono.j2c": "e40da2a23af6ce4f",
		"b1_mono.j2c": "e40da2a23af6ce4f",
		"c1_mono.j2c": "e40da2a23af6ce4f",
		"d1_colr.j2c": "89a6c1c82ed91f18",
		"f1_mono.j2c": "e40da2a23af6ce4f",
		"g1_colr.j2c": "89a6c1c82ed91f18",
		"p0_01.j2k":   "0e26f61cee4ad135",
		"p0_02.j2k":   "22638b621ebdf764",
		"p0_03.j2k":   "3348b54452916fc8",
		"p0_06.j2k":   "2cdaa109c5cccd6e",
		"p0_09.j2k":   "9ba067ee796b8f30",
		"p0_10.j2k":   "5f2b516808bb101c",
		"p0_11.j2k":   "7259bd3321b2b356",
		"p0_12.j2k":   "58d1516951a1fbce",
		"p0_14.j2k":   "38afe3a20820c06d",
		"p0_15.j2k":   "3348b54452916fc8",
		"p0_16.j2k":   "0e26f61cee4ad135",
		"p1_01.j2k":   "19935ee03cd0bbac",
		"p1_06.j2k":   "d492c920971c734e",
		"p1_07.j2k":   "b7fcdc33e5c34d55",
	}
	for name, sum := range want {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, height := range []int{16, 7} {
			got, err := digest(b, Samples, height, 1<<28)
			if err != nil || got != sum {
				t.Errorf("%s in strips of %d: %s, %v, want %s", name, height, got, err, sum)
			}
		}
	}
}

// vectorLevels returns functions that choose the code for no vectors, AVX2, and AVX-512,
// as far as this machine has them. The choice ends with the test.
func vectorLevels(t *testing.T) (levels []func()) {
	avx2, avx512 := cpu.AVX2, cpu.AVX512
	set := func(a, b bool) func() { return func() { cpu.AVX2, cpu.AVX512 = a, b } }
	t.Cleanup(set(avx2, avx512))
	levels = append(levels, set(false, false))
	if avx2 {
		levels = append(levels, set(true, false))
	}
	if avx512 {
		levels = append(levels, set(true, true))
	}
	return levels
}

// TestWide compares vector code with what it stands for.
func TestWide(t *testing.T) {
	levels := vectorLevels(t)
	names, _ := filepath.Glob("testdata/*.j2*")
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range []Form{Samples, Centered, Luma} {
			var want string
			for i, level := range levels {
				level()
				if got, _ := digest(b, form, 8, 1<<28); i == 0 {
					want = got
				} else if got != want {
					t.Errorf("%s in form %d differs with AVX2 %v, AVX-512 %v", name, form, cpu.AVX2, cpu.AVX512)
				}
			}
		}
	}
}

// TestRowKernels compares the vector code for rows with the Go code, next to memory that
// must not be touched.
func TestRowKernels(t *testing.T) {
	levels := vectorLevels(t)
	const rows = 8
	regions := make([][rows]guard.Region, len(levels))
	for i := range regions {
		for k := range regions[i] {
			regions[i][k] = guard.New(1 << 14)
		}
	}
	inRing := func(f func(ring *[8][]int32, n int)) func(n int, p [][]int32) {
		return func(n int, p [][]int32) {
			var ring [8][]int32
			for i := range ring {
				ring[i] = append(p[i][:n:n], make([]int32, tail)...)
			}
			f(&ring, n)
			for i := range ring {
				copy(p[i], ring[i])
			}
		}
	}
	kernels := map[string]func(n int, p [][]int32){
		"even 5-3":    func(n int, p [][]int32) { lift53Even(p[0][:n], p[1], p[2]) },
		"odd 5-3":     func(n int, p [][]int32) { lift53Odd(p[0][:n], p[1], p[2]) },
		"both 5-3":    func(n int, p [][]int32) { lift53(p[0], p[1], p[2], p[3]) },
		"step 9-7":    func(n int, p [][]int32) { lift97Step(floats(p[0]), floats(p[1]), floats(p[2]), lifting97[n&3]) },
		"all 9-7":     inRing(func(ring *[8][]int32, n int) { lift97(ring, 5, n) }),
		"twice 9-7":   inRing(func(ring *[8][]int32, n int) { lift97Twice(ring, 7, n) }),
		"to centered": func(n int, p [][]int32) { center(p[0], 1+n%16, n&16 != 0) },
		"to luma":     func(n int, p [][]int32) { mixFloats(floats(p[0]), floats(p[1]), floats(p[2])) },
		"to colors":   func(n int, p [][]int32) { unmixFloats(floats(p[0]), floats(p[1]), floats(p[2])) },
		"to integers": func(n int, p [][]int32) { unmixInts(p[0], p[1], p[2]) },
		"clip ints":   func(n int, p [][]int32) { clipInts(p[0], 1+n%16) },
		"clip floats": func(n int, p [][]int32) { clipFloats(p[0], 1+n%16) },
	}
	r := rand.New(rand.NewPCG(9, 9))
	for name, f := range kernels {
		for n := range 300 {
			got := make([][rows][]int32, len(levels))
			for k := range rows {
				v := make([]int32, n)
				for i := range v {
					if strings.Contains(name, "9-7") || strings.Contains(name, "to l") || strings.Contains(name, "to c") && name != "to centered" || name == "clip floats" || name == "to centered" && n&16 == 0 {
						floats(v)[i] = float32(r.NormFloat64() * 300)
					} else {
						v[i] = int32(r.Uint32()) >> r.IntN(32)
					}
				}
				for i := range got {
					got[i][k] = guard.Put(regions[i][k], v)
				}
			}
			for i, level := range levels {
				level()
				f(n, got[i][:])
				for k := range rows {
					if !slices.Equal(got[i][k], got[0][k]) {
						t.Fatalf("%s, %d values, AVX2 %v, AVX-512 %v: row %d is\n%v\nwant\n%v", name, n, cpu.AVX2, cpu.AVX512, k, got[i][k], got[0][k])
					}
				}
			}
		}
	}
}

// TestGather does the same for a row of cells.
func TestGather(t *testing.T) {
	levels := vectorLevels(t)
	input, output := guard.New(1<<15), guard.New(1<<13)
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 2000 {
		cells, words, n := make([]cell, 1+r.IntN(8)), make([]int16, 64), 0
		for k := range cells {
			c := &cells[k]
			if c.width = int32(1 + r.IntN(64)); r.IntN(4) > 0 {
				c.at, c.pitch, c.step = int32(len(words)), (c.width+15)&^15, r.Float32()
				for range 4 * c.pitch {
					words = append(words, int16(r.Uint32()))
				}
			}
			n += int(c.width)
		}
		words = guard.Put(input, words)
		var want []int32
		for _, level := range levels {
			level()
			row := guard.Put(output, make([]int32, n+tail))
			gather(row, words, cells, i&3, i&4 == 0)
			if want == nil {
				want = slices.Clone(row[:n])
			} else if !slices.Equal(row[:n], want) {
				t.Fatalf("row %d of %v, AVX2 %v, AVX-512 %v:\n%v\nwant\n%v", i&3, cells, cpu.AVX2, cpu.AVX512, row[:n], want)
			}
		}
	}
}

// TestAcross compares both versions of the horizontal transforms with Annex F, where every
// step mirrors the row at its ends.
func TestAcross(t *testing.T) {
	levels := vectorLevels(t)
	var regions [3]guard.Region
	for i := range regions {
		regions[i] = guard.New(1 << 13)
	}
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 1200 {
		n, x0, irreversible := 2+i/4, r.IntN(100), i&1 != 0
		odd := x0 & 1
		row := make([]int32, n)
		for i := range row {
			if row[i] = int32(r.Uint32()) >> r.IntN(32); irreversible {
				floats(row)[i] = float32(r.NormFloat64() * 300)
			}
		}
		halves := [2][]int32{}
		for high := range halves {
			for x := range n {
				if (x0+x)&1 == high {
					halves[high] = append(halves[high], row[x])
				}
			}
			h := newHalf(x0, x0+n, high)
			if h.n != len(halves[high]) {
				t.Fatalf("columns %d to %d have %d of kind %d, not %d", x0, x0+n, len(halves[high]), high, h.n)
			}
			for range tail {
				halves[high] = append(halves[high], int32(r.Uint32()))
			}
			h.extend(halves[high])
			halves[high] = guard.Put(regions[high], halves[high])
		}
		at := func(x int) int {
			for x < 0 || x >= n {
				if x = -x; x < 0 {
					x += 2 * (n - 1)
				}
			}
			return x
		}
		step := func(high int, f func(x, a, b int)) {
			for x := (odd + high) & 1; x < n; x += 2 {
				f(x, at(x-1), at(x+1))
			}
		}
		if irreversible {
			v := floats(row)
			for i, k := range lifting97 {
				step(i&1, func(x, a, b int) { v[x] += float32(k * (v[a] + v[b])) })
			}
		} else {
			step(0, func(x, a, b int) { row[x] -= (row[a] + row[b] + 2) >> 2 })
			step(1, func(x, a, b int) { row[x] += (row[a] + row[b]) >> 1 })
		}
		for _, level := range levels {
			level()
			all := guard.Put(regions[2], make([]int32, lead+n+tail))
			dst := all[lead:][:n]
			if irreversible {
				across97(floats(all)[lead:][:n], floats(halves[0]), floats(halves[1]), odd)
			} else {
				across53(dst, halves[0], halves[1], odd)
			}
			if !slices.Equal(dst, row) {
				t.Fatalf("%d samples from %d on, irreversible %v, AVX2 %v, AVX-512 %v:\n%v\nwant\n%v", n, x0, irreversible, cpu.AVX2, cpu.AVX512, dst, row)
			}
		}
	}
}

// TestBlocks compares the assembly code for code-blocks with the Go code, on data that
// makes both take every branch.
func TestBlocks(t *testing.T) {
	levels := vectorLevels(t)
	if len(levels) == 1 {
		t.Skip("no assembly code for this machine")
	}
	input, outputs := guard.New(1<<20), make([][2]guard.Region, len(levels))
	for i := range outputs {
		outputs[i] = [2]guard.Region{guard.New(1 << 22), guard.New(1 << 21)}
	}
	decoders := make([]decoder, len(levels))
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 0))
		tl, jobs := new(tile), make([]job, 1+r.IntN(90))
		places, size, small := make([]int, len(jobs)), 0, make([]bool, len(jobs))
		for i := range jobs {
			j := &jobs[i]
			j.t, j.w, j.h, j.wide, j.reversible = tl, 1+r.IntN(64), 1+r.IntN(64), r.IntN(2) == 0, r.IntN(2) == 0
			switch r.IntN(16) {
			case 0:
				j.w, j.h = 1+r.IntN(1024), 1+r.IntN(4)
			case 1:
				j.w, j.h = 1+r.IntN(4), 1+r.IntN(1024)
			}
			if r.IntN(4) == 0 {
				j.style = uint8(r.IntN(64))
			}
			j.orient, j.planes, j.step, j.first = uint8(r.IntN(4)), 1+r.IntN(maxPlanes), 0.7, int32(len(tl.pieces))
			likely := []byte{0, 0xff, 0x7f, 0x80}[r.IntN(4)]
			odds := r.IntN(3)
			for left := r.IntN(3 * j.planes); left > 0; {
				n := 1 + r.IntN(min(left, segmentPasses(j.style, j.passes)))
				left -= n
				b := make([]byte, r.IntN(1+r.IntN(400)))
				for i := range b {
					if b[i] = byte(r.Uint32()); odds > 0 && r.IntN(4) < odds {
						b[i] = likely
					}
				}
				if j.passes > 0 {
					tl.pieces[len(tl.pieces)-1].next = int32(len(tl.pieces))
				}
				tl.pieces = append(tl.pieces, piece{pos: uint32(len(tl.data)), size: uint32(len(b)), next: -1, passes: uint8(n)})
				tl.data = append(tl.data, b...)
				j.passes += n
			}
			j.below = uncoded(j.passes, j.planes)
			small[i] = r.IntN(2) == 0 && fits(j.reversible, j.planes, j.below)
			j.wide = j.wide || small[i]
			if j.stride = j.w + r.IntN(20); j.wide {
				j.stride = (j.w + 15) &^ 15
			}
			places[i], size = size, size+j.stride*((j.h+3)&^3)
		}
		tl.data = input.Put(tl.data)
		got, words := make([][]int32, len(levels)), make([][]int16, len(levels))
		for i, level := range levels {
			level()
			got[i] = guard.Put(outputs[i][0], slices.Repeat([]int32{-1}, size))
			words[i] = guard.Put(outputs[i][1], slices.Repeat([]int16{-1}, size))
			list := slices.Clone(jobs)
			for k := range list {
				j, row := &list[k], new(blockRow)
				row.left.Store(2)
				if j.row = row; small[k] {
					j.words = words[i][places[k]:][:j.stride*((j.h+3)&^3)]
				} else {
					j.dst = got[i][places[k]:][:j.stride*((j.h+3)&^3)]
				}
			}
			decoders[i].decode(list)
			for k, v := range words[i] {
				got[i][k] ^= ^int32(v)
			}
			for k, j := range list {
				n := j.stride
				if j.wide {
					n = j.w
				}
				if j.row != nil {
					t.Fatalf("seed %d, AVX2 %v, AVX-512 %v: code-block %d is not done", seed, cpu.AVX2, cpu.AVX512, k)
				}
				for y := range j.h {
					at := places[k] + y*j.stride
					if a, b := got[i][at:][:n], got[0][at:][:n]; !slices.Equal(a, b) {
						t.Fatalf("seed %d, AVX2 %v, AVX-512 %v, code-block %d of %d by %d, orientation %d, style %#x, %d planes, %d passes: row %d is\n%x\nwant\n%x",
							seed, cpu.AVX2, cpu.AVX512, k, j.w, j.h, j.orient, j.style, j.planes, j.passes, y, a, b)
					}
				}
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	names, _ := filepath.Glob("testdata/*.j2*")
	for _, name := range names {
		if b, err := os.ReadFile(name); err == nil && len(b) < 1<<14 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		const limit = 1 << 20
		defer time.AfterFunc(20*time.Second, func() { panic("too much work for the limit") }).Stop()
		if _, err := digest(b, Samples, 16, limit); err != nil && err != ErrTruncated {
			return
		}
		im, _ := Parse(b, limit)
		im.Steps(Luma)
		rnd := rand.New(rand.NewPCG(1, 2))
		var want []int32
		var wantErr error
		for i, level := range vectorLevels(t) {
			level()
			if i == 0 {
				want, wantErr = decode(b, Luma, 1<<20, 1, limit, rnd)
			}
			if got, err := decode(b, Luma, 16, 3, limit, rnd); !slices.Equal(got, want) || err != wantErr {
				t.Fatalf("readers of slabs differ, AVX2 %v, AVX-512 %v: %v, want %v", cpu.AVX2, cpu.AVX512, err, wantErr)
			}
		}
	})
}
