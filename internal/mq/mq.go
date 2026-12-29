// Package mq implements the adaptive binary arithmetic decoder that JBIG2 (ITU-T T.88,
// Annex E) and JPEG 2000 (ITU-T T.800, Annex C) share.
//
// The standards describe registers A and C, where decoding the more probable symbol
// subtracts its Qe from both and then compares each with a bound. Here the decoder
// tracks S = A - C, which that step leaves alone, so the two comparisons become one:
// the step is over as long as A stays at or above T = max(S, one half). Hot loops keep
// D = A - T in a register:
//
//	d -= mq.Qe(state)
//	bit := mq.Likely(state)
//	if d < 0 {
//		d, bit = m.Slow(d, &contexts[cx])
//	}
package mq

import (
	"encoding/binary"
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

const (
	scale = 47 // position of the lowest bit of A
	half  = int64(0x8000) << scale

	// Bits past the end before the data counts as exhausted. Encoders may drop trailing
	// bytes that these stand for, so there can be many.
	maxOver = 1 << 19
)

// Decoder is the state between symbols. D belongs to the caller while it decodes.
type Decoder struct {
	D    int64
	t, s int64
	src  []byte
	pos  int // of the next byte to read, which may be past the end
	ct   int // bits of C known below scale
}

// Reset starts decoding src, which comes from a Bits.
func (m *Decoder) Reset(src []byte) {
	*m = Decoder{s: half, src: src, ct: -15}
	m.fill()
	m.t = max(m.s, half)
	m.D = half - m.t
}

// Save returns the registers as the standard has them, A and the 16 bits of C that are
// compared with it, and the position in the data of the bit after these.
func (m *Decoder) Save() (a, c uint16, at int) {
	x := m.D + m.t
	return uint16(x >> scale), uint16((x - m.s) >> scale), m.at()
}

// Load makes the decoder go on from there.
func (m *Decoder) Load(a, c uint16, at int) {
	r := uint(at & 7)
	last := m.src[min(at>>3, len(m.src)-1)] & (0xff >> r)
	m.s = (int64(a)-int64(c))<<scale - int64(last)<<(scale-8+r)
	m.pos, m.ct = at>>3+1, 8-int(r)
	m.fill()
	m.t = max(m.s, half)
	m.D = int64(a)<<scale - m.t
}

// Source returns the data, and the position in it after which it counts as exhausted.
func (m *Decoder) Source() (src []byte, limit int) { return m.src, 8*len(m.src) + maxOver }

// Exhausted reports whether decoding has gone well past the end of the data.
func (m *Decoder) Exhausted() bool { return m.at() > 8*len(m.src)+maxOver }

// at returns the position of the first bit that is not in the upper 16 bits of C.
func (m *Decoder) at() int { return 8*m.pos - m.ct }

// fill moves bytes into C, whose bits count negatively in s.
func (m *Decoder) fill() {
	v := binary.BigEndian.Uint64(m.src[min(m.pos, len(m.src)-8):])
	room := uint(scale - m.ct)
	n := room >> 3
	m.s -= int64(v >> (64 - 8*n) << (room & 7))
	m.pos += int(n)
	m.ct += int(8 * n)
}

// Slow finishes a symbol for which D became negative.
func (m *Decoder) Slow(d int64, cx *uint8) (int64, uint) {
	st := *cx
	qe := Qe(st)
	a := d + m.t
	bit := Likely(st)
	if a >= m.s {
		if a < qe {
			bit ^= 1
			*cx = table.next[2*st+1]
		} else {
			*cx = table.next[2*st]
		}
	} else {
		m.s -= a
		if a < qe {
			*cx = table.next[2*st]
		} else {
			bit ^= 1
			*cx = table.next[2*st+1]
		}
		a = qe
	}
	n := bits.LeadingZeros64(uint64(a)) - 1
	a <<= n & 63
	m.s <<= n & 63
	m.ct -= n
	if m.ct < 0 {
		m.fill()
	}
	m.t = max(m.s, half)
	return a - m.t, bit
}

// Bit decodes one symbol.
func (m *Decoder) Bit(cx *uint8) uint {
	st := *cx
	d := m.D - Qe(st)
	if d >= 0 {
		m.D = d
		return Likely(st)
	}
	d, bit := m.Slow(d, cx)
	m.D = d
	return bit
}

// Pixels decodes a symbol for each entry of u, whose context is the entry combined with
// the symbols before it that mask covers. before holds earlier symbols, the last one in
// bit 0; the result has the new ones appended. They are also put in row from x on.
func (m *Decoder) Pixels(cx *[1 << 16]uint8, u []uint16, mask, before uint64, row []uint64, x int) uint64 {
	if cpu.AVX2 && cap(u) >= len(u)+3 && len(u) > 0 {
		if after, ok := m.pixelsWide(cx, u[:len(u)+3], mask, before, row, x); ok {
			return after
		}
	}
	d := m.D
	for len(u) > 0 {
		n := min(len(u), 64)
		for _, v := range u[:n] {
			c := &cx[v|uint16(before&mask)]
			st := *c
			bit := Likely(st)
			if d -= Qe(st); d < 0 {
				d, bit = m.Slow(d, c)
			}
			before = before<<1 | uint64(bit)
		}
		Put(row, x, n, before)
		u, x = u[n:], x+n
	}
	m.D = d
	return before
}

// Fixed is a state whose symbol is 0 without any data.
const Fixed uint8 = 0x57

// MaxRefined is the width of the widest image that Refined decodes.
const MaxRefined = 59

// Refined decodes a symbol for each entry of u. The context is the entry, which has the
// lowest four bits clear, with the symbol before in bit 0 and above that those from width
// to width+2 before. So for an image with one more pixel at the end of each row, those are
// the pixel to the left and the three above. history has the earlier symbols, the last one in
// bit 3, and so has each entry of out up to its own symbol.
func (m *Decoder) Refined(cx []uint8, u []uint16, width int, history uint64, out []uint64) {
	out = out[:len(u)]
	if m.refinedWide(cx, u, width, history, out) {
		return
	}
	d := m.D
	for i, v := range u {
		c := &cx[uint(v)|uint(history>>((width+1)&63)&14|history>>3&1)]
		st := *c
		bit := Likely(st)
		if d -= Qe(st); d < 0 {
			d, bit = m.Slow(d, c)
		}
		history = history<<1 | uint64(bit)<<3
		out[i] = history
	}
	m.D = d
}

// Put sets n pixels from x on, which are the low bits of v, in a clear part of a row. The
// word behind them has to exist, too.
func Put(row []uint64, x, n int, v uint64) {
	v <<= 64 - uint(n)
	r := uint(x & 63)
	w := row[x>>6:][:2]
	w[0] |= v >> r
	w[1] |= v << 1 << (63 - r)
}

// Run returns how many symbols in a row, up to n, are certain to be the more probable
// one in a context with the given state, and takes them off d.
func Run(d int64, state uint8, n int) (int64, int) {
	k := int(uint64(d>>scale) * uint64(reciprocal[state]) >> 32)
	if k > n {
		k = n
	}
	return d - int64(k)*Qe(state), k
}

// State returns the state of a context at the given row of the table below, with 0
// as the more probable symbol. That symbol is in bit 3 of states, where the row's
// low bits end.
func State(row int) uint8 { return uint8(row&7 | row>>3<<4) }

// Likely returns the more probable symbol of a state.
func Likely(state uint8) uint { return uint(state>>3) & 1 }

// Qe returns the size of the less probable symbol's interval in a state.
func Qe(state uint8) int64 { return table.qe[state] }

// stateTable has 256 entries of each kind to be indexed without a check.
type stateTable struct {
	qe   [256]int64
	next [256]uint8 // by twice the state, plus one after the less probable symbol
}

var (
	table      stateTable
	reciprocal [256]uint32
)

func init() {
	for i, r := range rows {
		for sense := range uint8(2) {
			st := State(i) | sense<<3
			table.qe[st] = int64(r.qe) << scale
			table.next[2*st] = State(r.mps) | sense<<3
			table.next[2*st+1] = State(r.lps) | (sense^r.swap)<<3
			reciprocal[st] = uint32(1<<32/int64(r.qe) + 1)
			if r.qe == 1 {
				reciprocal[st] = 1<<32 - 1
			}
		}
	}
}

// Row returns the size of the less probable symbol's interval in a row of the table
// below, the rows that follow after either symbol, and whether the less probable one
// then trades places with the other.
func Row(i int) (qe, mps, lps int, swap bool) {
	r := rows[i]
	return r.qe, r.mps, r.lps, r.swap != 0
}

// Rows is how many there are.
const Rows = 47

// Table E.1 of T.88, which is also table C.2 of T.800.
var rows = [Rows]struct {
	qe, mps, lps int
	swap         uint8
}{
	{0x5601, 1, 1, 1}, {0x3401, 2, 6, 0}, {0x1801, 3, 9, 0}, {0x0AC1, 4, 12, 0},
	{0x0521, 5, 29, 0}, {0x0221, 38, 33, 0}, {0x5601, 7, 6, 1}, {0x5401, 8, 14, 0},
	{0x4801, 9, 14, 0}, {0x3801, 10, 14, 0}, {0x3001, 11, 17, 0}, {0x2401, 12, 18, 0},
	{0x1C01, 13, 20, 0}, {0x1601, 29, 21, 0}, {0x5601, 15, 14, 1}, {0x5401, 16, 14, 0},
	{0x5101, 17, 15, 0}, {0x4801, 18, 16, 0}, {0x3801, 19, 17, 0}, {0x3401, 20, 18, 0},
	{0x3001, 21, 19, 0}, {0x2801, 22, 19, 0}, {0x2401, 23, 20, 0}, {0x2201, 24, 21, 0},
	{0x1C01, 25, 22, 0}, {0x1801, 26, 23, 0}, {0x1601, 27, 24, 0}, {0x1401, 28, 25, 0},
	{0x1201, 29, 26, 0}, {0x1101, 30, 27, 0}, {0x0AC1, 31, 28, 0}, {0x09C1, 32, 29, 0},
	{0x08A1, 33, 30, 0}, {0x0521, 34, 31, 0}, {0x0441, 35, 32, 0}, {0x02A1, 36, 33, 0},
	{0x0221, 37, 34, 0}, {0x0141, 38, 35, 0}, {0x0111, 39, 36, 0}, {0x0085, 40, 37, 0},
	{0x0049, 41, 38, 0}, {0x0025, 42, 39, 0}, {0x0015, 43, 40, 0}, {0x0009, 44, 41, 0},
	{0x0005, 45, 42, 0}, {0x0001, 45, 43, 0}, {0x5601, 46, 46, 0},
}
