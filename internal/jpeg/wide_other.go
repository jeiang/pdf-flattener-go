//go:build !amd64 || purego

package jpeg

func transformWide(dst *[64]int16, src []float32, stride int, scale *[64]float32) (uint64, bool) {
	return 0, false
}

func (e *Encoder) widen() {}

func (e *Encoder) stripWide(r *Run, planes [][]float32, stride int) bool { return false }

type splitCodes struct{}

func (*splitCodes) set(*codebook) {}

func (*packer) wide([]uint32, *Encoder) (size, done int) { return 0, 0 }
