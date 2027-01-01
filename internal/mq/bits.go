package mq

import (
	"encoding/binary"
	"math/bits"
	"slices"
)

// Bits puts together the data of a codeword segment, which may come in pieces.
//
// After a byte of ones, the highest bit of the next one is not data but adds to the bit
// before it. All of that is done here. After the end of the data the bits are ones, and the
// result has many of these.
type Bits struct {
	dst   []byte
	acc   uint64 // its last n bits are not in dst yet
	n     uint
	last  byte
	ended bool // by a marker
}

// Ones is how many bytes of ones there are at least at the end.
const Ones = 24

// Start begins with nothing, to be appended to dst.
func (b *Bits) Start(dst []byte) { *b = Bits{dst: dst} }

// Add appends the bits of src without those that are stuffed.
func (b *Bits) Add(src []byte) {
	const low, high = 0x7f7f7f7f7f7f7f7f, 0x8080808080808080
	at := len(b.dst)
	dst := slices.Grow(b.dst, len(src)+8)
	dst = dst[:cap(dst)]
	acc, n, last := b.acc, b.n, b.last
	for i := 0; i < len(src) && !b.ended; {
		// Eight bytes at a time up to the next byte of ones
		for last != 0xff && len(src)-i >= 8 {
			v := binary.BigEndian.Uint64(src[i:])
			binary.BigEndian.PutUint64(dst[at:], acc<<(-n&63)|v>>(n&63))
			if x := ^v; (x-0x0101010101010101)&v&high != 0 { // there may be one
				if k := bits.LeadingZeros64(^(x&low + low | x | low)) >> 3; k < 8 {
					if k > 0 {
						i, at = i+k, at+k
						acc = uint64(src[i-1]) & (1<<n - 1)
					}
					last = 0
					break
				}
			}
			i, at = i+8, at+8
			acc, last = v&(1<<n-1), byte(v)
		}
		if i == len(src) {
			break
		}
		width, c := uint(8), src[i]
		if last == 0xff {
			if width = 7; c > 0x8f {
				b.ended = true
				break
			}
		}
		i, last = i+1, c
		acc = acc<<width + uint64(c)
		if n += width; acc>>n != 0 {
			acc &= 1<<n - 1
			for k := at - 1; k >= 0; k-- {
				if dst[k]++; dst[k] != 0 {
					break
				}
			}
		}
		if n >= 8 {
			n -= 8
			dst[at] = byte(acc >> n)
			at++
			acc &= 1<<n - 1
		}
	}
	b.dst, b.acc, b.n, b.last = dst[:at], acc, n, last
}

// End returns all of the data.
func (b *Bits) End() []byte {
	return append(append(b.dst, byte(b.acc<<(8-b.n)|(1<<(8-b.n)-1))), ones[:]...)
}

var ones = [Ones]byte{
	0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
}
