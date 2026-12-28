//go:build !purego

package mq

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

// The kernels decode symbols whose contexts combine u[i] with the last 4, 3, or 2
// symbols. They return early, with left symbols to go and D without T taken off, when
// more bytes have to be read in a way they leave to fill. They read u up to three
// entries past the end.

//go:noescape
func pixels4AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)

//go:noescape
func pixels3AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)

//go:noescape
func pixels2AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64) (after uint64, left int)

// pixelsWide does what it can of Pixels and returns how many symbols are left.
func (m *Decoder) pixelsWide(cx *[1 << 16]uint8, u []uint16, mask, before uint64) (after uint64, left int) {
	left = len(u)
	if !cpu.AVX2 || cap(u) < left+3 {
		return before, left
	}
	all := u[:left+3]
	for left > 0 {
		p := &all[len(u)-left]
		switch mask {
		case 15:
			before, left = pixels4AVX2(m, cx, p, left, before)
		case 7:
			before, left = pixels3AVX2(m, cx, p, left, before)
		case 3:
			before, left = pixels2AVX2(m, cx, p, left, before)
		default:
			return before, left
		}
		if m.ct < 0 {
			m.fill()
			m.t = max(m.s, half)
			m.D -= m.t
		}
	}
	return before, 0
}
