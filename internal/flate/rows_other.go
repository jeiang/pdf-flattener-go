//go:build !amd64 || purego

package flate

func (r *rowScanner) scanWide(start, count, n, at int) (listed, done int) { return n, 0 }

func (s *sparseEncoder) writeWide(out []byte, pos []uint32, val []uint8) (int, bool) { return 0, false }

func (s *sparseEncoder) tallyWide(freq *[allNine]uint32, pos []uint32, val []uint8, step, width int) int {
	return 0
}
