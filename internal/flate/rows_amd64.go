//go:build !purego

package flate

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

// scanWide does what scanMany does for the rows whose last vector lies within rows.
func (r *rowEncoder) scanWide(rows []byte, start, stride, count, n, at int) (listed, done int) {
	if !cpu.AVX2 {
		return n, 0
	}
	count = min(count, (len(rows)-start-(stride+63)&^63)/stride+1)
	if len(rows)-start < (stride+63)&^63 || count <= 0 {
		return n, 0
	}
	return scanAVX2(&rows[start], stride, count, unsafe.SliceData(r.pos), unsafe.SliceData(r.val), n, at)
}

func (r *rowEncoder) writeWide(out []byte, n int) (int, bool) {
	if !cpu.AVX2 {
		return 0, false
	}
	if n == 0 {
		return len(out), true
	}
	return len(out) + writeBMI2(r, unsafe.Add(unsafe.Pointer(unsafe.SliceData(out)), len(out)), n), true
}

// scanAVX2 lists the bytes that differ in count rows from cur on. It stops early once
// there are more than batchLimit.
//
//go:noescape
func scanAVX2(cur *byte, stride, count int, pos *uint32, val *uint8, n, at int) (listed, done int)

// writeBMI2 writes codes for the first n bytes listed in r and returns how many bytes
// they fill.
//
//go:noescape
func writeBMI2(r *rowEncoder, out unsafe.Pointer, n int) int
