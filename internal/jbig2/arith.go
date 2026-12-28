package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/mq"

type intContext [512]uint8

// integer decodes a number as in Annex A.2. ok is false for the out-of-band value.
func integer(m *mq.Decoder, cx *intContext) (v int, ok bool) {
	prev := uint(1)
	bit := func() uint {
		b := m.Bit(&cx[prev&511])
		if prev < 256 {
			prev = prev<<1 | b
		} else {
			prev = (prev<<1|b)&511 | 256
		}
		return b
	}
	negative := bit()
	n, base := 32, 4436
	for _, r := range [...]struct{ n, base int }{{2, 0}, {4, 4}, {6, 20}, {8, 84}, {12, 340}} {
		if bit() == 0 {
			n, base = r.n, r.base
			break
		}
	}
	for range n {
		v = v<<1 | int(bit())
	}
	v += base
	if negative != 0 {
		return -v, v != 0
	}
	return v, true
}

// symbolID decodes a symbol number of size bits as in Annex A.3.
func symbolID(m *mq.Decoder, cx []uint8, size int) int {
	prev := 1
	for range size {
		prev = prev<<1 | int(m.Bit(&cx[prev]))
	}
	return prev - 1<<size
}
