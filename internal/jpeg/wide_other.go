//go:build !amd64 || purego

package jpeg

func transformWide(dst *[64]int16, src []float32, stride int, scale *[64]float32) (uint64, bool) {
	return 0, false
}
