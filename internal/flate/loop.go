package flate

import (
	"encoding/binary"
	"unsafe"
)

func load64(p unsafe.Pointer) uint64     { return binary.LittleEndian.Uint64((*[8]byte)(p)[:]) }
func store64(p unsafe.Pointer, v uint64) { binary.LittleEndian.PutUint64((*[8]byte)(p)[:], v) }
func store16(p unsafe.Pointer, v uint16) { binary.LittleEndian.PutUint16((*[2]byte)(p)[:], v) }

func loop(s *loopState) int { return loopGo(s) }

// loopGo decodes symbols while both margins hold. inSlack and outSlack bound what
// one round touches, so the body carries no bounds checks beyond the distance.
func loopGo(s *loopState) int {
	in, out := s.in, s.out
	ip, inEnd := s.inPos, s.inEnd
	op, outEnd := s.outPos, s.outEnd
	buf, n := s.buf, s.nbits
	lit, dist, mask := s.lit, s.dist, s.mask&(1<<litBits-1)
	res := loopMore

	buf |= load64(unsafe.Add(in, ip)) << (n & 63)
	ip += int((n&63 ^ 63) >> 3)
	n |= 56
	e := lit[buf&mask]
	for {
		saved := buf
		buf >>= e & 63
		n -= uint64(e)
		if e&eLiteral != 0 {
			store16(unsafe.Add(out, op), uint16(e>>lit1Shift))
			op += 1 + int(e>>12&1)
			e = lit[buf&mask]
			saved = buf
			buf >>= e & 63
			n -= uint64(e)
			if e&eLiteral != 0 {
				store16(unsafe.Add(out, op), uint16(e>>lit1Shift))
				op += 1 + int(e>>12&1)
				e = lit[buf&mask]
				saved = buf
				buf >>= e & 63
				n -= uint64(e)
				if e&eLiteral != 0 {
					store16(unsafe.Add(out, op), uint16(e>>lit1Shift))
					op += 1 + int(e>>12&1)
					e = lit[buf&mask]
					buf |= load64(unsafe.Add(in, ip)) << (n & 63)
					ip += int((n&63 ^ 63) >> 3)
					n |= 56
					if ip < inEnd && op < outEnd {
						continue
					}
					break
				}
			}
		}
		if e&eExcept != 0 {
			if e&eEnd != 0 {
				res = loopEnd
				break
			}
			e = lit[uint64(e>>16)+buf&(1<<(e>>8&15)-1)]
			saved = buf
			buf >>= e & 63
			n -= uint64(e)
			if e&eLiteral != 0 {
				*(*byte)(unsafe.Add(out, op)) = byte(e >> lit1Shift)
				op++
				e = lit[buf&mask]
				buf |= load64(unsafe.Add(in, ip)) << (n & 63)
				ip += int((n&63 ^ 63) >> 3)
				n |= 56
				if ip < inEnd && op < outEnd {
					continue
				}
				break
			}
			if e&eEnd != 0 {
				res = loopEnd
				break
			}
		}

		length := int(e >> 16)
		if e&eLitLen != 0 {
			*(*byte)(unsafe.Add(out, op)) = byte(e >> lit2Shift)
			op++
			length &= 0x7f
		}
		length += int(uint32(saved)&(1<<(e&31)-1)) >> (e >> 8 & 15)

		e = dist[buf&(1<<distBits-1)]
		if n&63 < 28+litBits {
			buf |= load64(unsafe.Add(in, ip)) << (n & 63)
			ip += int((n&63 ^ 63) >> 3)
			n |= 56
		}
		if e&eExcept != 0 {
			buf >>= distBits
			n -= distBits
			e = dist[uint64(e>>16)+buf&(1<<(e>>8&15)-1)]
		}
		d := int(e>>16) + int(uint32(buf)&(1<<(e&31)-1))>>(e>>8&15)
		buf >>= e & 63
		n -= uint64(e)
		if d > op {
			res = loopBad
			break
		}
		e = lit[buf&mask]
		buf |= load64(unsafe.Add(in, ip)) << (n & 63)
		ip += int((n&63 ^ 63) >> 3)
		n |= 56

		dst := unsafe.Add(out, op)
		src := unsafe.Add(dst, -d)
		op += length
		switch {
		case d >= 16:
			*(*[16]byte)(dst) = *(*[16]byte)(src)
			*(*[16]byte)(unsafe.Add(dst, 16)) = *(*[16]byte)(unsafe.Add(src, 16))
			for i := 32; i < length; i += 16 {
				*(*[16]byte)(unsafe.Add(dst, i)) = *(*[16]byte)(unsafe.Add(src, i))
			}
		case d >= 8:
			for i := 0; i < length; i += 8 {
				*(*uint64)(unsafe.Add(dst, i)) = *(*uint64)(unsafe.Add(src, i))
			}
		case d == 1:
			v := uint64(*(*byte)(src)) * 0x0101010101010101
			for i := 0; i < length; i += 8 {
				*(*uint64)(unsafe.Add(dst, i)) = v
			}
		default:
			v := *(*uint64)(src)
			for i := 0; i < length; i += d {
				*(*uint64)(unsafe.Add(dst, i)) = v
			}
		}
		if ip >= inEnd || op >= outEnd {
			break
		}
	}
	s.inPos, s.outPos, s.buf, s.nbits = ip, op, buf, n
	return res
}
