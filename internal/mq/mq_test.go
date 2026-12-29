package mq

import (
	"bytes"
	"encoding/hex"
	"math/rand"
	"slices"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

func unstuffed(src []byte) []byte {
	var b Bits
	b.Start(nil)
	b.Add(src)
	return b.End()
}

// The test sequence of T.88, H.2.
func TestStandardSequence(t *testing.T) {
	want, _ := hex.DecodeString("00020051000000C00352872AAAAAAAAA82C02000FCD79EF6BF7FED904F46A3BF")
	data, _ := hex.DecodeString("84C73BFCE1A1430402200000410DBB86F4317FFF88FF37471ADB6ADFFFAC")
	var m Decoder
	m.Reset(unstuffed(data))
	var cx uint8
	got := make([]byte, 32)
	for i := range 256 {
		got[i/8] = got[i/8]<<1 | byte(m.Bit(&cx))
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got %x\nwant %x", got, want)
	}
}

// reference follows the flowcharts of T.88 Annex E literally.
type reference struct {
	src    []byte
	bp, ct int
	c, a   uint32
}

// referenceState is a row of the table times two, plus the more probable symbol.
type referenceState uint8

func (r *reference) at(i int) uint32 {
	if i < len(r.src) {
		return uint32(r.src[i])
	}
	return 0xff
}

func (r *reference) byteIn() {
	if r.at(r.bp) == 0xff {
		if b1 := r.at(r.bp + 1); b1 > 0x8f {
			r.c += 0xff00
			r.ct = 8
		} else {
			r.bp++
			r.c += b1 << 9
			r.ct = 7
		}
		return
	}
	r.bp++
	r.c += r.at(r.bp) << 8
	r.ct = 8
}

func (r *reference) reset(src []byte) {
	*r = reference{src: src}
	r.c = r.at(0) << 16
	r.byteIn()
	r.c <<= 7
	r.ct -= 7
	r.a = 0x8000
}

func (r *reference) bit(cx *referenceState) uint {
	row, mps := rows[*cx>>1], *cx&1
	qe := uint32(row.qe)
	r.a -= qe
	lpsExchange, d := false, mps
	if r.c>>16 < qe {
		lpsExchange = r.a >= qe
		r.a = qe
	} else {
		r.c -= qe << 16
		if r.a&0x8000 != 0 {
			return uint(d)
		}
		lpsExchange = r.a < qe
	}
	if lpsExchange {
		d = 1 - mps
		if row.swap == 1 {
			mps = 1 - mps
		}
		*cx = referenceState(row.lps)<<1 | mps
	} else {
		*cx = referenceState(row.mps)<<1 | mps
	}
	for {
		if r.ct == 0 {
			r.byteIn()
		}
		r.a <<= 1
		r.c <<= 1
		r.ct--
		if r.a&0x8000 != 0 {
			return uint(d)
		}
	}
}

func FuzzAgainstReference(f *testing.F) {
	f.Add([]byte("\x84\xC7\x3B\xFC\xE1\xA1\x43\x04\x02\x20\x00\x00\x41\x0D\xBB\x86\xF4\x31\x7F\xFF\x88\xFF\x37\x47\x1A\xDB\x6A\xDF\xFF\xAC"), uint8(3))
	f.Add([]byte{0xff, 0x7f, 0xff, 0x7f, 0, 0, 0, 1}, uint8(0))
	f.Add(bytes.Repeat([]byte{0x55, 0xff, 0x12}, 40), uint8(7))
	f.Fuzz(func(t *testing.T, src []byte, mask uint8) {
		for i, b := range src {
			if i > 0 && src[i-1] == 0xff && b&0xf0 == 0x80 {
				return // no encoder writes this, and the registers of the reference overflow
			}
		}
		var m Decoder
		var r reference
		m.Reset(unstuffed(src))
		r.reset(src)
		var c1 [256]uint8
		var c2 [256]referenceState
		history := uint8(0)
		for i := range 8*len(src) + 200 {
			x, y := m.Bit(&c1[history&mask]), r.bit(&c2[history&mask])
			if x != y {
				t.Fatalf("symbol %d is %d, want %d", i, x, y)
			}
			history = history<<1 | uint8(x)
			if i%16 == 0 {
				// A run must be symbols that single steps would decode the same way.
				st := c1[history&mask]
				d, k := Run(m.D, st, 40)
				m.D = d
				for range k {
					if r.bit(&c2[history&mask]) != Likely(st) {
						t.Fatalf("run of %d after symbol %d is wrong", k, i)
					}
				}
				m.Load(m.Save())
			}
		}
	})
}

// The vector code must leave the decoder, the states, and the symbols as Go code does.
func TestWide(t *testing.T) {
	if !cpu.AVX2 {
		t.Skip("no vector code here")
	}
	defer func() { cpu.AVX2 = true }()
	region, contexts, output := guard.New(500), guard.New(2*300), guard.New(8*8)
	for seed := range int64(3000) {
		r := rand.New(rand.NewSource(seed))
		src := make([]byte, r.Intn(400))
		few := 1 + r.Intn(20)
		for i := range src {
			if r.Intn(few) == 0 {
				src[i] = byte(r.Intn(256))
			} else if seed&1 != 0 {
				src[i] = 0xff >> (i & 1)
			}
		}
		src = region.Put(unstuffed(src))
		bits := 2 + seed%3
		mask := uint64(1)<<bits - 1
		spread := 1 + r.Intn(1<<(16-bits))
		var states [2][1 << 16]uint8
		var decoders [2]Decoder
		decoders[0].Reset(src)
		decoders[1].Reset(src)
		last := [2]uint64{}
		for round := range 40 {
			n, x := r.Intn(1<<r.Intn(9)), r.Intn(70)
			u := make([]uint16, n+3)
			for i := range u {
				u[i] = uint16(r.Intn(spread) << bits)
			}
			u = guard.Put(contexts, u)[:n]
			var rows [2][]uint64
			for i, wide := range []bool{false, true} {
				cpu.AVX2 = wide
				row := guard.Put(output, make([]uint64, max(0, x+n-1)>>6+2))
				last[i] = decoders[i].Pixels(&states[i], u, mask, last[i], row, x) & mask
				rows[i] = slices.Clone(row)
			}
			if last[0] != last[1] || !slices.Equal(rows[0], rows[1]) {
				t.Fatalf("seed %d, round %d: %d symbols from %d on are %x, want %x", seed, round, n, x, rows[1], rows[0])
			}
			if a, b := &decoders[0], &decoders[1]; a.D != b.D || a.s != b.s || a.t != b.t || a.ct != b.ct || a.pos != b.pos {
				t.Fatalf("seed %d, round %d: decoder is %+v, want %+v", seed, round, *b, *a)
			}
			if states[0] != states[1] {
				t.Fatalf("seed %d, round %d: states differ", seed, round)
			}
		}
	}
}
