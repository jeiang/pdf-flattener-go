//go:build !amd64 || purego

package mq

func (m *Decoder) pixelsWide(_ *[1 << 16]uint8, u []uint16, _, before uint64) (after uint64, left int) {
	return before, len(u)
}
