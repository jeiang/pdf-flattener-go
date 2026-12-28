//go:build !purego

package flate

import (
	"hash/adler32"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

//go:noescape
func adlerAVX2(p *byte, n int) (a, b uint32)

func checksum(p []byte) uint32 {
	n := len(p) &^ 31
	if !cpu.AVX2 || n == 0 {
		return adler32.Checksum(p)
	}
	a, b := adlerAVX2(&p[0], n)
	for _, v := range p[n:] {
		a += uint32(v)
		b += a
	}
	return b%65521<<16 | a%65521
}
