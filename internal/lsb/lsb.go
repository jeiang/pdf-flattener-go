// Package lsb reads bits of a byte slice, the lowest of each byte first.
package lsb

import "encoding/binary"

// Reader supplies zeros past the end of Src.
type Reader struct {
	Src    []byte
	Pos    int
	Buf    uint64
	N      uint // valid bits in Buf, bits above them are zero
	Excess int  // zero bytes supplied past the end
}

// Refill leaves at least 56 bits in Buf.
func (r *Reader) Refill() {
	if len(r.Src)-r.Pos >= 8 {
		r.Buf |= binary.LittleEndian.Uint64(r.Src[r.Pos:]) << (r.N & 63)
		r.Pos += int((63 - r.N) >> 3)
		r.N |= 56
		r.Buf &= 1<<(r.N&63) - 1
		return
	}
	r.refillEnd()
}

func (r *Reader) refillEnd() {
	for r.N < 56 {
		if r.Pos < len(r.Src) {
			r.Buf |= uint64(r.Src[r.Pos]) << r.N
			r.Pos++
		} else {
			r.Excess++
		}
		r.N += 8
	}
}

// Take consumes n bits that Buf already holds.
func (r *Reader) Take(n uint) uint {
	v := uint(r.Buf & (1<<(n&63) - 1))
	r.Buf >>= n & 63
	r.N -= n
	return v
}

// Overrun reports whether bits past the end of Src have been consumed.
func (r *Reader) Overrun() bool { return r.Excess > int(r.N>>3) }

// Used returns how many bytes of Src the consumed bits touch.
func (r *Reader) Used() int { return r.Pos - (int(r.N>>3) - r.Excess) }

// Align moves on to the next byte boundary and empties Buf. It must not follow an overrun.
func (r *Reader) Align() {
	r.Pos = r.Used()
	r.Buf, r.N, r.Excess = 0, 0, 0
}
