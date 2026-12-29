//go:build !purego

package mq

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

// The kernels decode symbols whose contexts combine u[i] with the last 4, 3, or 2
// symbols, and set them in row from bit x on. They read u up to three entries past the end.

//go:noescape
func pixels4AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)

//go:noescape
func pixels3AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)

//go:noescape
func pixels2AVX2(m *Decoder, cx *[1 << 16]uint8, u *uint16, n int, before uint64, row *uint64, x int) (after uint64)

// pixelsWide is Pixels for the masks that there is a kernel for. u has three entries more.
func (m *Decoder) pixelsWide(cx *[1 << 16]uint8, u []uint16, mask, before uint64, row []uint64, x int) (after uint64, ok bool) {
	n := len(u) - 3
	r := &row[:(x+n-1)>>6+2][0]
	switch mask {
	case 15:
		return pixels4AVX2(m, cx, &u[0], n, before, r, x), true
	case 7:
		return pixels3AVX2(m, cx, &u[0], n, before, r, x), true
	case 3:
		return pixels2AVX2(m, cx, &u[0], n, before, r, x), true
	}
	return 0, false
}

//go:noescape
func refinedBMI2(m *Decoder, cx *uint8, u *uint16, n, width int, history uint64, out *uint64)

func (m *Decoder) refinedWide(cx []uint8, u []uint16, width int, history uint64, out []uint64) bool {
	if !cpu.AVX2 || len(u) == 0 {
		return false
	}
	refinedBMI2(m, &cx[0], &u[0], len(u), width, history, &out[0])
	return true
}
