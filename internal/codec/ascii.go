package codec

import "encoding/binary"

func space(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

// ASCII85 appends the decoded form of src to dst.
func ASCII85(dst, src []byte) ([]byte, error) {
	i := 0
	for i < len(src) && space(src[i]) {
		i++
	}
	if len(src)-i >= 2 && src[i] == '<' && src[i+1] == '~' {
		i += 2
	}
	var group [5]byte
	n := 0
	for i < len(src) {
		if n == 0 {
			for len(src)-i >= 5 {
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
			return tail85(dst, group, n), nil
		default:
			return tail85(dst, group, n), ErrCorrupt
		}
	}
	return tail85(dst, group, n), nil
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

// RunLength appends the decoded form of src to dst, up to limit bytes of it.
func RunLength(dst, src []byte, limit int) ([]byte, error) {
	start := len(dst)
	for i := 0; i < len(src); {
		c := int(src[i])
		i++
		if c == 128 {
			return dst, nil
		}
		if len(dst)-start > limit {
			return dst[:start+limit], ErrTooLarge
		}
		if c < 128 {
			end := min(i+c+1, len(src))
			dst = append(dst, src[i:end]...)
			i = end
			continue
		}
		if i >= len(src) {
			return dst, ErrCorrupt
		}
		var run [128]byte
		for k := range run {
			run[k] = src[i]
		}
		dst = append(dst, run[:257-c]...)
		i++
	}
	return dst, nil
}
