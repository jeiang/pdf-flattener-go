// Package mq implements the adaptive binary arithmetic decoder that JBIG2 (ITU-T T.88,
// Annex E) and JPEG 2000 (ITU-T T.800, Annex C) share.
//
// The standards describe registers A and C, where decoding the more probable symbol
// subtracts its Qe from both and then compares each with a bound. Here the decoder
// tracks S = A - C, which that step leaves alone, so the two comparisons become one:
// the step is over as long as A stays at or above T = max(S, one half). Hot loops keep
// D = A - T in a register:
//
//	d -= mq.Qe[state]
//	bit := uint(state & 1)
//	if d < 0 {
//		d, bit = m.Slow(d, &contexts[cx])
//	}
package mq

import "math/bits"

const (
	scale = 47 // position of the lowest bit of A
	half  = int64(0x8000) << scale

	// Bytes made up past the end before the data counts as exhausted. Encoders may
	// drop trailing bytes that these stand for, so there can be many.
	maxOver = 1 << 16
)

// Decoder is the state between symbols. D belongs to the caller while it decodes.
type Decoder struct {
	D    int64
	t, s int64
	src  []byte
	pos  int
	ct   int // bits of C known below scale
	over int // bytes made up after the end of the data
}

// Reset starts decoding src.
func (m *Decoder) Reset(src []byte) {
	*m = Decoder{s: half, src: src, ct: -15}
	m.fill()
	m.t = max(m.s, half)
	m.D = half - m.t
}

// Exhausted reports whether decoding has gone well past the end of the data.
func (m *Decoder) Exhausted() bool { return m.over > maxOver }

// Pos returns how many bytes of the data have been read.
func (m *Decoder) Pos() int { return m.pos }

// fill moves bytes into C, whose bits count negatively in s.
func (m *Decoder) fill() {
	for m.ct <= scale-8 {
		b, width := int64(0xff), 8
		if m.pos < len(m.src) {
			b = int64(m.src[m.pos])
			if m.pos > 0 && m.src[m.pos-1] == 0xff {
				if b > 0x8f {
					b = 0xff // a marker, which ends the data without being part of it
					m.over++
				} else {
					width = 7
					m.pos++
				}
			} else {
				m.pos++
			}
		} else {
			m.over++
		}
		m.s -= b << (scale - width - m.ct)
		m.ct += width
	}
}

// Slow finishes a symbol for which D became negative.
func (m *Decoder) Slow(d int64, cx *uint8) (int64, uint) {
	st := *cx
	qe := Qe[st]
	a := d + m.t
	bit := uint(st & 1)
	if a >= m.s {
		if a < qe {
			bit ^= 1
			*cx = lps[st]
		} else {
			*cx = mps[st]
		}
	} else {
		m.s -= a
		if a < qe {
			*cx = mps[st]
		} else {
			bit ^= 1
			*cx = lps[st]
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
	d := m.D - Qe[st]
	if d >= 0 {
		m.D = d
		return uint(st & 1)
	}
	d, bit := m.Slow(d, cx)
	m.D = d
	return bit
}

// Run returns how many symbols in a row, up to n, are certain to be the more probable
// one in a context with the given state, and takes them off d.
func Run(d int64, state uint8, n int) (int64, int) {
	k := int(uint64(d>>scale) * uint64(reciprocal[state]) >> 32)
	if k > n {
		k = n
	}
	return d - int64(k)*Qe[state], k
}

// A context's state is its row in the table below times two, plus the more probable
// symbol. The arrays have 256 entries to be indexed without a check.
var (
	Qe         [256]int64
	mps, lps   [256]uint8
	reciprocal [256]uint32
)

func init() {
	for i, r := range rows {
		for sense := range 2 {
			st := 2*i + sense
			Qe[st] = int64(r.qe) << scale
			mps[st] = uint8(2*r.mps + sense)
			lps[st] = uint8(2*r.lps + sense ^ r.swap)
			reciprocal[st] = uint32(1<<32/int64(r.qe) + 1)
			if r.qe == 1 {
				reciprocal[st] = 1<<32 - 1
			}
		}
	}
}

// Table E.1 of T.88, which is also table C.2 of T.800.
var rows = [47]struct{ qe, mps, lps, swap int }{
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
