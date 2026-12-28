// Package codec holds the small byte-oriented PDF filters: LZW, ASCII85, ASCIIHex,
// RunLength, and the PNG and TIFF predictors.
package codec

import (
	"encoding/binary"
	"errors"
	"unsafe"
)

var (
	ErrCorrupt  = errors.New("codec: corrupt data")
	ErrTooLarge = errors.New("codec: decoded data exceeds the limit")
)

const (
	lzwClear = 256
	lzwEnd   = 257
	copyPad  = 16 // slack that lets copies move whole words
)

// LZW appends the decoded form of src to dst, up to limit bytes of it. early is
// the filter's EarlyChange. On error it returns what was decoded before the fault.
func LZW(dst, src []byte, early bool, limit int) ([]byte, error) {
	// Every table string is a piece of the output: the previous code's string plus
	// the byte after it. A table entry is therefore a position and a length.
	var at, size [4096]int
	change := 0
	if early {
		change = 1
	}
	start := len(dst)
	out := dst[:cap(dst)]
	op := start
	var (
		buf   uint64 // unread bits, highest first
		n     uint
		pos   int
		width = uint(9)
		next  = lzwEnd + 1
		prev  = -1 // output position of the previous code's string
		plen  int
	)
	for {
		if n < width {
			if len(src)-pos >= 8 {
				buf |= binary.BigEndian.Uint64(src[pos:]) >> n
				pos += int((63 - n) >> 3)
				n |= 56
			} else {
				for n <= 56 && pos < len(src) {
					buf |= uint64(src[pos]) << (56 - n)
					pos++
					n += 8
				}
				if n < width {
					return out[:op], nil // the end marker is often missing
				}
			}
		}
		code := int(buf >> (64 - width))
		buf <<= width
		n -= width

		if code == lzwClear {
			width, next, prev = 9, lzwEnd+1, -1
			continue
		}
		if code == lzwEnd {
			return out[:op], nil
		}
		from, count := 0, 1
		if code > lzwEnd {
			if code >= next && (code > next || prev < 0) {
				return out[:op], ErrCorrupt
			}
			if code == next {
				from, count = prev, plen+1
			} else {
				from, count = at[code], size[code]
			}
		}
		if op-start+count > limit {
			return out[:op], ErrTooLarge
		}
		if len(out)-op < count+copyPad {
			bigger := make([]byte, max(2*len(out), op+count+copyPad, 4*len(src)))
			copy(bigger, out[:op])
			out = bigger
		}
		if code < lzwClear {
			out[op] = byte(code)
		} else if op-from >= 8 {
			d, s := unsafe.Pointer(&out[op]), unsafe.Pointer(&out[from])
			for i := 0; i < count; i += 8 {
				*(*uint64)(unsafe.Add(d, i)) = *(*uint64)(unsafe.Add(s, i))
			}
		} else {
			for i := range count {
				out[op+i] = out[from+i]
			}
		}
		if prev >= 0 && next < 4096 {
			at[next], size[next] = prev, plen+1
			next++
			if next+change >= 1<<width && width < 12 {
				width++
			}
		}
		prev, plen = op, count
		op += count
	}
}
