//go:build !purego

package jpeg

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

//go:noescape
func transformAVX2(dst *[64]int16, src *float32, stride int, scale *[64]float32) uint64

func transformWide(dst *[64]int16, src []float32, stride int, scale *[64]float32) (uint64, bool) {
	if !cpu.AVX2 {
		return 0, false
	}
	return transformAVX2(dst, &src[0], stride, scale), true
}
