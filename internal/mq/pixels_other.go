//go:build !amd64 || purego

package mq

func (m *Decoder) pixelsWide(*[1 << 16]uint8, []uint16, uint64, uint64, []uint64, int) (uint64, bool) {
	return 0, false
}

func (m *Decoder) refinedWide([]uint8, []uint16, int, uint64, []uint64) bool { return false }
