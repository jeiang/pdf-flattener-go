package jbig2

import (
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

type intContext [512]uint8

// intKinds has by the number of ones behind the sign how many bits follow them, and what
// to add to those.
var intKinds = [6]struct{ bits, base int }{{2, 0}, {4, 4}, {6, 20}, {8, 84}, {12, 340}, {32, 4436}}

// integer decodes a number as in Annex A.2. ok is false for the out-of-band value.
func integer(m *mq.Decoder, cx *intContext) (v int, ok bool) {
	// path has a one and then all decisions: the sign, up to five ones, the bits.
	d, path := m.D, uint(1)
	for path < 4 || path&1 != 0 && path < 64 {
		c := &cx[path]
		st := *c
		bit := mq.Likely(st)
		if d -= mq.Qe(st); d < 0 {
			d, bit = m.Slow(d, c)
		}
		path = path<<1 | bit
	}
	size := bits.Len(path)
	negative := path>>(uint(size-2)&63)&1 != 0
	k := intKinds[(size-3+int(path&1))%len(intKinds)]
	for range k.bits {
		at := path
		if at >= 256 {
			at = at&255 | 256
		}
		c := &cx[at]
		st := *c
		bit := mq.Likely(st)
		if d -= mq.Qe(st); d < 0 {
			d, bit = m.Slow(d, c)
		}
		path = path<<1 | bit
	}
	m.D = d
	v = int(path&(1<<(k.bits&63)-1)) + k.base
	if negative {
		return -v, v != 0
	}
	return v, true
}

// symbolID decodes a symbol number of size bits as in Annex A.3.
func symbolID(m *mq.Decoder, cx []uint8, size int) int {
	d, path := m.D, uint(1)
	for range size {
		c := &cx[path]
		st := *c
		bit := mq.Likely(st)
		if d -= mq.Qe(st); d < 0 {
			d, bit = m.Slow(d, c)
		}
		path = path<<1 | bit
	}
	m.D = d
	return int(path) - 1<<size
}
