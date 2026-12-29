// Package rc4 is the RC4 stream cipher.
//
// Each step swaps two places of the state, one of which depends on all steps before, and
// then uses the next place. A processor that waits for the swap before it loads the next
// place spends most of its time on that. So several places are loaded at once, and only
// if a swap changes one of them before its turn, they are loaded again.
package rc4

// XOR encrypts or decrypts src to dst, which has to be as long, and either the same memory
// or apart from it. The key has 1 to 256 bytes.
func XOR(dst, src, key []byte) {
	var s [256]uint8
	for i := range s {
		s[i] = uint8(i)
	}
	var k [256]uint8
	for n := max(1, copy(k[:], key)); n < len(k); n *= 2 {
		copy(k[n:], k[:n])
	}
	j := uint8(0)
	for n := 0; n < len(k); n += 4 {
		i := uint8(n)
		x0, x1, x2, x3 := s[i], s[i+1], s[i+2], s[i+3]
		j0 := j + x0 + k[i]
		j1 := j0 + x1 + k[i+1]
		j2 := j1 + x2 + k[i+2]
		if j0-i-1 < 3 || j1-i-2 < 2 || j2-i == 3 {
			for m := range uint8(4) {
				x := s[i+m]
				j += x + k[i+m]
				s[i+m], s[j] = s[j], x
			}
			continue
		}
		j = j2 + x3 + k[i+3]
		s[i], s[j0] = s[j0], x0
		s[i+1], s[j1] = s[j1], x1
		s[i+2], s[j2] = s[j2], x2
		s[i+3], s[j] = s[j], x3
	}
	dst = dst[:len(src)]
	i := uint8(1)
	j = 0
	for at := 0; at < len(src); at++ {
		if at == 7 {
			var n int
			n, j = groups(dst[at:], src[at:], &s, j)
			i += uint8(n)
			if at += n; at == len(src) {
				break
			}
		}
		x := s[i]
		j += x
		y := s[j]
		s[i], s[j] = y, x
		dst[at] = src[at] ^ s[x+y]
		i++
	}
}
