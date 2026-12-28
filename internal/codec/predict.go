package codec

import "encoding/binary"

// Predictor describes how rows were transformed before compression.
type Predictor struct {
	Kind    int // 1 none, 2 TIFF, 10 and up PNG
	Colors  int
	Bits    int
	Columns int
}

// Valid reports whether the parameters describe a usable row.
func (p Predictor) Valid() bool {
	return p.Colors > 0 && p.Colors <= 256 && p.Columns > 0 && p.Columns <= 1<<28 &&
		(p.Bits == 1 || p.Bits == 2 || p.Bits == 4 || p.Bits == 8 || p.Bits == 16)
}

func (p Predictor) rowBytes() int { return (p.Colors*p.Bits*p.Columns + 7) / 8 }

// Undo reverses the prediction in place and returns the shortened slice.
func (p Predictor) Undo(b []byte) []byte {
	if p.Kind < 2 || !p.Valid() {
		return b
	}
	if p.Kind == 2 {
		p.undoTIFF(b)
		return b
	}
	return p.undoPNG(b)
}

func (p Predictor) undoPNG(b []byte) []byte {
	row := p.rowBytes()
	bpp := max((p.Colors*p.Bits+7)/8, 1)
	var above []byte
	out := 0
	for in := 0; in < len(b); in += row + 1 {
		tag := b[in]
		src := b[in+1 : min(in+1+row, len(b))]
		cur := b[out : out+len(src)]
		copy(cur, src)
		out += len(src)
		if above == nil && (tag == 2 || tag == 4) {
			// Nothing is above the first row: Up is a copy and Paeth becomes Sub.
			tag = tag / 4
		}
		switch tag {
		case 1:
			for i := bpp; i < len(cur); i++ {
				cur[i] += cur[i-bpp]
			}
		case 2:
			up := above[:len(cur)]
			for i := range cur {
				cur[i] += up[i]
			}
		case 3:
			for i := range cur {
				left, up := 0, 0
				if i >= bpp {
					left = int(cur[i-bpp])
				}
				if above != nil {
					up = int(above[i])
				}
				cur[i] += byte((left + up) / 2)
			}
		case 4:
			for i := range cur {
				left, corner := 0, 0
				if i >= bpp {
					left, corner = int(cur[i-bpp]), int(above[i-bpp])
				}
				cur[i] += paeth(left, int(above[i]), corner)
			}
		}
		above = cur
	}
	return b[:out]
}

// Up appends cur to dst as a PNG row that holds the differences from prev, the row
// above it, which is all zeros for the first.
func Up(dst, cur, prev []byte) []byte {
	const high = 0x8080808080808080
	at := len(dst)
	dst = append(append(dst, 2), cur...)
	out, prev := dst[at+1:], prev[:len(cur)]
	for ; len(prev) >= 8; out, prev = out[8:], prev[8:] {
		x, y := binary.LittleEndian.Uint64(out), binary.LittleEndian.Uint64(prev)
		binary.LittleEndian.PutUint64(out, ((x|high)-(y&^high))^((x^^y)&high))
	}
	for i, v := range prev {
		out[i] -= v
	}
	return dst
}

func paeth(a, b, c int) byte {
	pa, pb := b-c, a-c
	pc := pa + pb
	if pa < 0 {
		pa = -pa
	}
	if pb < 0 {
		pb = -pb
	}
	if pc < 0 {
		pc = -pc
	}
	if pa <= pb && pa <= pc {
		return byte(a)
	}
	if pb <= pc {
		return byte(b)
	}
	return byte(c)
}

func (p Predictor) undoTIFF(b []byte) {
	row := p.rowBytes()
	for ; len(b) > 0; b = b[min(row, len(b)):] {
		r := b[:min(row, len(b))]
		switch p.Bits {
		case 8:
			for i := p.Colors; i < len(r); i++ {
				r[i] += r[i-p.Colors]
			}
		case 16:
			for i := 2 * p.Colors; i+1 < len(r); i += 2 {
				v := uint16(r[i])<<8 | uint16(r[i+1])
				v += uint16(r[i-2*p.Colors])<<8 | uint16(r[i-2*p.Colors+1])
				r[i], r[i+1] = byte(v>>8), byte(v)
			}
		default:
			mask := byte(1<<p.Bits - 1)
			var left [256]byte
			for i, n := 0, len(r)*8/p.Bits; i < n; i++ {
				at, shift := i*p.Bits/8, 8-p.Bits-i*p.Bits%8
				c := i % p.Colors
				left[c] = (left[c] + r[at]>>shift) & mask
				r[at] = r[at]&^(mask<<shift) | left[c]<<shift
			}
		}
	}
}
