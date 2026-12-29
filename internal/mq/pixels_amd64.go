//go:build !purego

package mq

// The kernels decode symbols whose contexts combine u[i] with the last 4, 3, or 2
// symbols, and set them in row from bit x on. They return early, with left symbols to go
// and D without T taken off, when more bytes have to be read in a way they leave to fill.
// They read u up to three entries past the end.

//go:noescape
func pixels4AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64, left int)

//go:noescape
func pixels3AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64, left int)

//go:noescape
func pixels2AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64, left int)

// pixelsWide is Pixels for the masks that there is a kernel for. u has three entries more.
func (m *Decoder) pixelsWide(cx *[1 << 16]uint8, u []uint16, mask, before uint64, row []uint64, x int) (after uint64, ok bool) {
	end := x + len(u) - 3
	r := &row[:(end-1)>>6+2][0]
	for {
		at := &u[x+len(u)-3-end]
		var left int
		switch mask {
		case 15:
			before, left = pixels4AVX2(m, cx, at, end-x, before, r, x)
		case 7:
			before, left = pixels3AVX2(m, cx, at, end-x, before, r, x)
		case 3:
			before, left = pixels2AVX2(m, cx, at, end-x, before, r, x)
		default:
			return 0, false
		}
		if m.ct < 0 {
			m.fill()
			m.t = max(m.s, half)
			m.D -= m.t
		}
		if left == 0 {
			return before, true
		}
		x = end - left
	}
}
