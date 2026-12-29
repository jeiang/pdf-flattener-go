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

// tallyWide counts runs of sampleRun bytes, step apart, whose positions start behind the first
// one in pos, and returns how many runs it did. It leaves out ways of more than width.
func (s *sparseEncoder) tallyWide(freq *[allNine]uint32, pos []uint32, val []uint8, step, width int) int {
	if !cpu.AVX512 || len(val) < sampleRun {
		return 0
	}
	runs := (len(val)-sampleRun)/step + 1
	tallyAVX512(s, freq, &pos[0], &val[0], step, runs, width)
	return runs
}

func (s *sparseEncoder) writeWide(out []byte, pos []uint32, val []uint8) (int, bool) {
	if !cpu.AVX2 {
		return 0, false
	}
	start, size := unsafe.Pointer(unsafe.SliceData(out)), len(out)
	some := func(n int) {
		size += writeBMI2(s, unsafe.Add(start, size), &pos[0], &val[0], n)
		pos, val = pos[n:], val[n:]
	}
	if cpu.AVX512 && !s.single && len(pos) > writeBlock {
		some(1)
		for len(pos) >= writeBlock {
			n, done := writeAVX512(s, unsafe.Add(start, size), &pos[0], &val[0], len(pos)/writeBlock)
			size += n
			pos, val = pos[done*writeBlock:], val[done*writeBlock:]
			if len(pos) >= writeBlock {
				some(writeBlock)
			}
		}
	}
	if len(pos) > 0 {
		some(len(pos))
	}
	return size, true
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

// writeAVX512 does so for up to 64 blocks behind another byte in the list, if no code for a
// byte has a single bit. It stops early at a block whose bytes are too far apart.
//
//go:noescape
func writeAVX512(s *sparseEncoder, out unsafe.Pointer, pos *uint32, val *uint8, blocks int) (size, done int)

//go:noescape
func tallyAVX512(s *sparseEncoder, freq *[allNine]uint32, pos *uint32, val *uint8, step, runs, width int)
