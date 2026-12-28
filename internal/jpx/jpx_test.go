package jpx

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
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

// TestWide compares vector code with what it stands for.
func TestWide(t *testing.T) {
	if !cpu.AVX2 {
		t.Skip("no vector code for this machine")
	}
	defer func() { cpu.AVX2 = true }()
	names, _ := filepath.Glob("testdata/*.j2*")
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range []Form{Samples, Centered, Luma} {
			cpu.AVX2 = false
			want, _ := digest(b, form, 8, 1<<28)
			cpu.AVX2 = true
			if got, _ := digest(b, form, 8, 1<<28); got != want {
				t.Errorf("%s in form %d differs", name, form)
			}
		}
	}
}

// TestBlocks compares the assembly code for code-blocks with the Go code, on data that
// makes both take every branch.
func TestBlocks(t *testing.T) {
	if !useWide() {
		t.Skip("no assembly code for this machine")
	}
	defer func() { cpu.AVX2 = true }()
	var two [2]coder
	for seed := range uint64(6000) {
		var orient, style uint8
		var w, h, planes int
		for i := range two {
			cpu.AVX2 = i == 0
			r := rand.New(rand.NewPCG(seed, 0))
			w, h = 1+r.IntN(64), 1+r.IntN(64)
			switch r.IntN(8) {
			case 0:
				w, h = 1+r.IntN(1024), 1+r.IntN(4)
			case 1:
				w, h = 1+r.IntN(4), 1+r.IntN(1024)
			}
			orient, style, planes = uint8(r.IntN(4)), uint8(r.IntN(64)), 1+r.IntN(maxPlanes)
			likely := []byte{0, 0xff, 0x7f, 0x80}[r.IntN(4)]
			odds := r.IntN(3)
			left := r.IntN(3 * planes)
			c := &two[i]
			c.begin(w, h, orient, style)
			c.decode(style, planes, func(limit int) ([]byte, int) {
				if left == 0 {
					return nil, 0
				}
				n := 1 + r.IntN(min(limit, left))
				left -= n
				b := make([]byte, r.IntN(1+r.IntN(400)))
				for i := range b {
					if b[i] = byte(r.Uint32()); odds > 0 && r.IntN(4) < odds {
						b[i] = likely
					}
				}
				return b, n
			})
		}
		for i, sig := range two[1].sig {
			if two[0].sig[i] != sig {
				t.Fatalf("seed %d, %d by %d, orientation %d, style %#x, %d planes: word %d is %#x, want %#x", seed, w, h, orient, style, planes, i, two[0].sig[i], sig)
			}
		}
		for s := range two[1].stripes {
			for j := range two[1].words {
				for m := two[1].sig[(s+1)*two[1].pitch+j+1]; m != 0; m &= m - 1 {
					i := (s*two[1].words+j)*64 + bits.TrailingZeros64(m)
					if two[0].coef[i] != two[1].coef[i] {
						t.Fatalf("seed %d, %d by %d, orientation %d, style %#x, %d planes: coefficient %d is %#x, want %#x", seed, w, h, orient, style, planes, i, two[0].coef[i], two[1].coef[i])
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
		defer time.AfterFunc(5*time.Second, func() { panic("too much work for the limit") }).Stop()
		if _, err := digest(b, Samples, 16, limit); err != nil && err != ErrTruncated {
			return
		}
		im, _ := Parse(b, limit)
		im.Steps(Luma)
		im.Decode(Luma, 8, func(*Strip) {})
	})
}
