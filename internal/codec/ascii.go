package codec

import (
	"encoding/binary"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

func space(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

// ASCII85 appends the decoded form of src to dst, up to limit bytes of it.
func ASCII85(dst, src []byte, limit int) ([]byte, error) {
	limit += len(dst)
	i := 0
	for i < len(src) && space(src[i]) {
		i++
	}
	if len(src)-i >= 2 && src[i] == '<' && src[i+1] == '~' {
		i += 2
	}
	var group [5]byte
	var err error
	n := 0
read:
	for i < len(src) && len(dst) <= limit {
		if n == 0 {
			dst = pool.MoreTo(dst, 8, limit+8)
			for range min(len(src)-i, cap(dst)-len(dst)-4) / 5 { // which leaves room for one more group
				a, b, c, d, e := src[i]-'!', src[i+1]-'!', src[i+2]-'!', src[i+3]-'!', src[i+4]-'!'
				if a > 84 || b > 84 || c > 84 || d > 84 || e > 84 {
					break
				}
				v := (((uint32(a)*85+uint32(b))*85+uint32(c))*85+uint32(d))*85 + uint32(e)
				dst = binary.BigEndian.AppendUint32(dst, v)
				i += 5
			}
			if i >= len(src) {
				break
			}
		}
		c := src[i]
		i++
		switch {
		case c-'!' <= 84:
			group[n] = c - '!'
			if n++; n == 5 {
				v := (((uint32(group[0])*85+uint32(group[1]))*85+uint32(group[2]))*85+uint32(group[3]))*85 + uint32(group[4])
				dst = binary.BigEndian.AppendUint32(dst, v)
				n = 0
			}
		case c == 'z' && n == 0:
			dst = append(dst, 0, 0, 0, 0)
		case space(c):
		case c == '~':
			break read
		default:
			err = ErrCorrupt
			break read
		}
	}
	if dst = tail85(dst, group, n); len(dst) > limit {
		return dst[:limit], ErrTooLarge
	}
	return dst, err
}

// tail85 decodes a final group of n characters into n-1 bytes.
func tail85(dst []byte, group [5]byte, n int) []byte {
	if n < 2 {
		return dst
	}
	for i := n; i < 5; i++ {
		group[i] = 84
	}
	v := (((uint32(group[0])*85+uint32(group[1]))*85+uint32(group[2]))*85+uint32(group[3]))*85 + uint32(group[4])
	b := binary.BigEndian.AppendUint32(nil, v)
	return append(dst, b[:n-1]...)
}

var hexDigits = func() (t [256]uint8) {
	for i := range t {
		t[i] = 0xff
	}
	for i := range 10 {
		t['0'+i] = uint8(i)
	}
	for i := range 6 {
		t['a'+i], t['A'+i] = uint8(10+i), uint8(10+i)
	}
	return
}()

// Hex appends the decoded form of the ASCIIHex data src to dst.
func Hex(dst, src []byte) ([]byte, error) {
	i := 0
	for {
		for len(src)-i >= 2 {
			hi, lo := hexDigits[src[i]], hexDigits[src[i+1]]
			if hi|lo > 15 {
				break
			}
			dst = append(dst, hi<<4|lo)
			i += 2
		}
		var digit [2]byte
		n := 0
		for n < 2 {
			if i >= len(src) || src[i] == '>' {
				if n == 1 {
					dst = append(dst, digit[0]<<4)
				}
				return dst, nil
			}
			h := hexDigits[src[i]]
			if h > 15 && !space(src[i]) {
				return dst, ErrCorrupt
			}
			i++
			if h <= 15 {
				digit[n] = h
				n++
			}
		}
		dst = append(dst, digit[0]<<4|digit[1])
	}
}

// RunLength appends the decoded form of src to dst, up to limit bytes of it, or what drain
// leaves of that.
func RunLength(dst, src []byte, limit int, drain Drain) ([]byte, error) {
	const longest, step = 128, 16
	start := len(dst) // where the output begins, or would without drain
	for i := 0; i < len(src); {
		c := int(src[i])
		i++
		if c == 128 {
			return dst, nil
		}
		n := len(dst)
		if n-start > limit {
			return dst[:max(start+limit, 0)], ErrTooLarge
		}
		if cap(dst)-n < longest {
			if drain != nil {
				dst = drain(dst, n)
				start -= n - len(dst)
				n = len(dst)
			}
			dst = pool.MoreTo(dst, longest, start+limit+longest)
		}
		out := dst[n : n+longest]
		if c < 128 {
			c++
			if len(src)-i < longest {
				c = copy(out[:c], src[i:])
			} else {
				for k := 0; k < c; k += step {
					*(*[step]byte)(out[k:]) = *(*[step]byte)(src[i+k:])
				}
			}
			dst = dst[:n+c]
			i += c
			continue
		}
		if i >= len(src) {
			return dst, ErrCorrupt
		}
		c = 257 - c
		v := uint64(src[i]) * 0x0101010101010101
		for k := 0; k < c; k += step {
			b := out[k : k+step]
			binary.LittleEndian.PutUint64(b, v)
			binary.LittleEndian.PutUint64(b[8:], v)
		}
		dst = dst[:n+c]
		i++
	}
	return dst, nil
}
