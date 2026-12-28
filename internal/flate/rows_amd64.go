//go:build !purego

package flate

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

// scanWide does what scanMany does for the rows whose last vector lies within the slice.
func (r *rowScanner) scanWide(start, count, n, at int) (listed, done int) {
	step, all := r.step, len(r.rows)
	if r.words != nil {
		start, step, all = 8*start, 8*step, 8*len(r.words)
	}
	span := (step + 63) &^ 63
	if !cpu.AVX2 || all-start < span {
		return n, 0
	}
	count = min(count, (all-start-span)/step+1)
	pos, val := unsafe.SliceData(r.pos), unsafe.SliceData(r.val)
	if r.words != nil {
		return scanWordsAVX2(unsafe.Pointer(&r.words[start/8]), step, r.stride, count, pos, val, n, at)
	}
	return scanAVX2(unsafe.Pointer(&r.rows[start]), step, r.stride, count, pos, val, n, at)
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

// scanAVX2 lists the bytes that differ in count rows from cur on, step bytes apart. It stops
// early once there are more than partLimit.
//
//go:noescape
func scanAVX2(cur unsafe.Pointer, step, stride, count int, pos *uint32, val *uint8, n, at int) (listed, done int)

// scanWordsAVX2 does so for rows of words, which hold inverted bytes, the first on top.
//
//go:noescape
func scanWordsAVX2(cur unsafe.Pointer, step, stride, count int, pos *uint32, val *uint8, n, at int) (listed, done int)

// writeBMI2 writes codes for n bytes and returns how many bytes they fill.
//
//go:noescape
func writeBMI2(s *sparseEncoder, out unsafe.Pointer, pos *uint32, val *uint8, n int) int
