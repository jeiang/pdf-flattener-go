//go:build !purego

package flate

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

// scanWide does what scanMany does for the rows whose last vector lies within rows.
func (r *rowScanner) scanWide(start, count, n, at int) (listed, done int) {
	if !cpu.AVX2 {
		return n, 0
	}
	span := (r.stride + 63) &^ 63
	count = min(count, (len(r.rows)-start-span)/r.stride+1)
	if len(r.rows)-start < span || count <= 0 {
		return n, 0
	}
	return scanAVX2(&r.rows[start], r.stride, count, unsafe.SliceData(r.pos), unsafe.SliceData(r.val), n, at)
}

func (s *sparseEncoder) writeWide(out []byte, pos []uint32, val []uint8) (int, bool) {
	if !cpu.AVX2 {
		return 0, false
	}
	if len(pos) == 0 {
		return len(out), true
	}
	end := unsafe.Add(unsafe.Pointer(unsafe.SliceData(out)), len(out))
	return len(out) + writeBMI2(s, end, unsafe.SliceData(pos), unsafe.SliceData(val), len(pos)), true
}

// scanAVX2 lists the bytes that differ in count rows from cur on. It stops early once
// there are more than partLimit.
//
//go:noescape
func scanAVX2(cur *byte, stride, count int, pos *uint32, val *uint8, n, at int) (listed, done int)

// writeBMI2 writes codes for n bytes and returns how many bytes they fill.
//
//go:noescape
func writeBMI2(s *sparseEncoder, out unsafe.Pointer, pos *uint32, val *uint8, n int) int
