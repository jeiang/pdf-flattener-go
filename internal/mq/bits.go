package mq

import "encoding/binary"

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

func (b *Bits) Add(src []byte) {
	dst, acc, n, last := b.dst, b.acc, b.n, b.last
	for len(src) > 0 && !b.ended {
		for len(src) >= 8 && last != 0xff {
			v := binary.BigEndian.Uint64(src)
			if x := ^v; (x-0x0101010101010101)&v&0x8080808080808080 != 0 {
				break // one of the bytes may be 0xff
			}
			dst = binary.BigEndian.AppendUint64(dst, acc<<(64-n)|v>>n)
			acc, last, src = v&(1<<n-1), byte(v), src[8:]
		}
		if len(src) == 0 {
			break
		}
		width, c := uint(8), src[0]
		if last == 0xff {
			if width = 7; c > 0x8f {
				b.ended = true
				break
			}
		}
		src, last = src[1:], c
		acc = acc<<width + uint64(c)
		if n += width; acc>>n != 0 {
			acc &= 1<<n - 1
			for i := len(dst) - 1; i >= 0; i-- {
				if dst[i]++; dst[i] != 0 {
					break
				}
			}
		}
		if n >= 8 {
			n -= 8
			dst = append(dst, byte(acc>>n))
			acc &= 1<<n - 1
		}
	}
	b.dst, b.acc, b.n, b.last = dst, acc, n, last
}

// End returns all of the data.
func (b *Bits) End() []byte {
	return append(append(b.dst, byte(b.acc<<(8-b.n)|(1<<(8-b.n)-1))), ones[:]...)
}

var ones = [Ones]byte{
	0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
	0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
}
