// Package codec holds the small byte-oriented PDF filters: LZW, ASCII85, ASCIIHex,
// RunLength, and the PNG and TIFF predictors.
package codec

import (
	"encoding/binary"
	"errors"
	"math/bits"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

var (
	// ErrCorrupt reports data that stops making sense before its end.
	ErrCorrupt = errors.New("codec: corrupt data")
	// ErrTooLarge reports data that unpacks to more than the limit allows.
	ErrTooLarge = errors.New("codec: decoded data exceeds the limit")
)

// Drain takes output away from a decoder that has no room for more, so that it does not have
// to keep all of it. It returns out without some of the first free bytes, those that the
// decoder does not need any more. A decoder without one gets a larger buffer.
type Drain func(out []byte, free int) []byte

const (
	lzwClear = 256
	lzwEnd   = 257
	lzwFirst = 258
	lzwFull  = 4097 - lzwFirst // codes behind a clear code after which no string is added

	word  = 8                  // bytes copied at a time
	slack = 64/9*word + 2*word // bytes behind the output that run may touch
)

// lzwDecoder decodes codes. Each code but the first behind a clear code adds a string to the
// table: that of the code before it plus the byte behind that in the output. So string c
// begins at starts[c], where the output of a code does, and ends with the byte at
// starts[c+1], where that of the next one does. The entries of literals are 0, which makes
// their strings one byte long, and those of the other two codes give more than a word.
type lzwDecoder struct {
	buf    uint64 // unread bits, highest first
	n      int    // how many
	pos    int    // of the next byte
	op     int    // bytes put out since the last clear code
	k      int    // number of the next code since then
	add    int    // 1 until the table is full, then 0
	width  int    // of the codes
	last   int    // number of the last code of this width
	starts [4096 + 2]uint32
}

// clear forgets the strings. change is 1 if codes get longer one code early.
func (z *lzwDecoder) clear(change int) {
	z.op, z.k, z.add, z.width, z.last = 0, 0, 1, 9, 1<<9-lzwFirst-change
}

// run decodes codes as long as they need no care: up to the last one of this width, a clear
// code, the end, a fault, a string that is just being added, or room bytes behind p.
func (z *lzwDecoder) run(src []byte, p unsafe.Pointer, room int) {
	buf, n, op, next, width := z.buf, z.n, z.op, lzwEnd+z.k, z.width
	in, table := unsafe.Pointer(unsafe.SliceData(src)), unsafe.Pointer(&z.starts)
	mask := uint64(1)<<width - 1
	last := lzwEnd + z.last
	if z.add == 0 {
		last = next
	}
	for next <= last {
		if n < width {
			if len(src)-z.pos < 8 || op > room {
				break
			}
			buf |= binary.BigEndian.Uint64((*[word]byte)(unsafe.Add(in, z.pos))[:]) >> (uint(n) & 63)
			z.pos += (63 - n) >> 3
			n |= 56
		}
		code := bits.RotateLeft64(buf, width) & mask
		*(*uint32)(unsafe.Add(table, 4*next+4)) = uint32(op)
		if int(code) >= next {
			break
		}
		first := *(*uint32)(unsafe.Add(table, 4*code))
		more := int(*(*uint32)(unsafe.Add(table, 4*code+4)) - first) // bytes behind that one
		from, to := unsafe.Add(p, first), unsafe.Add(p, op)
		v := binary.LittleEndian.Uint64((*[word]byte)(from)[:])
		if code < lzwClear {
			v = code
		}
		binary.LittleEndian.PutUint64((*[word]byte)(to)[:], v)
		if more >= word {
			if code < lzwFirst || more > room-op {
				break
			}
			for i := word; i <= more; i += word {
				*(*uint64)(unsafe.Add(to, i)) = *(*uint64)(unsafe.Add(from, i))
			}
		}
		op += more + 1
		next += z.add
		buf <<= uint(width) & 63
		n -= width
	}
	z.buf, z.n, z.op, z.k = buf, n, op, next-lzwEnd
}

// LZW appends the decoded form of src to dst, up to limit bytes of it. early is
// the filter's EarlyChange. On error it returns what was decoded before the fault, or what
// drain left of that.
func LZW(dst, src []byte, early bool, limit int, drain Drain) ([]byte, error) {
	change := 0
	if early {
		change = 1
	}
	var z lzwDecoder
	z.starts[lzwEnd] = word
	z.clear(change)
	start := len(dst)                  // where the output begins, or would without drain
	out, base := dst[:cap(dst)], start // where that of the last clear code does
	for {
		if room := min(len(out)-slack, start+limit-slack) - base; room >= z.op {
			z.run(src, unsafe.Pointer(&out[base]), room)
		}
		if z.k > z.last && z.width < 12 {
			z.width++
			z.last = 1<<z.width - lzwFirst - change
		}
		if z.k == lzwFull {
			z.add = 0
		}
		for z.n < z.width {
			if z.pos >= len(src) {
				return out[:base+z.op], nil // the end marker is often missing
			}
			z.buf |= uint64(src[z.pos]) << (56 - z.n)
			z.pos++
			z.n += 8
		}
		code := int(z.buf >> (64 - z.width))
		z.buf <<= z.width
		z.n -= z.width
		switch {
		case code == lzwClear:
			base += z.op
			z.clear(change)
			continue
		case code == lzwEnd:
			return out[:base+z.op], nil
		case code > lzwEnd+z.k:
			return out[:base+z.op], ErrCorrupt
		}
		op := base + z.op
		z.starts[lzwFirst+z.k] = uint32(z.op)
		count := int(z.starts[code+1]-z.starts[code]) + 1
		if op-start+count > limit {
			return out[:op], ErrTooLarge
		}
		if len(out)-op < count {
			if out = out[:op]; drain != nil {
				out = drain(out, base)
				gone := op - len(out)
				start, base, op = start-gone, base-gone, op-gone
			}
			out = pool.MoreTo(out, count+slack, start+limit+slack)
			out = out[:cap(out)]
		}
		if code < lzwClear {
			out[op] = byte(code)
		} else {
			from := base + int(z.starts[code])
			for i := range count {
				out[op+i] = out[from+i]
			}
		}
		z.op += count
		z.k += z.add
	}
}
