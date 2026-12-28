package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/mq"

type refinement struct {
	template int
	typical  bool
	at       [2]offset // where the adaptive pixels are, template 0 only
}

var nominalRefinement = [2]offset{{-1, -1}, {-1, -1}}

// Contexts for refinement hold, from the highest bit down, pixels of the decoded
// row above, the decoded pixel to the left, and pixels of three reference rows.
const (
	refineTypical0 = 1 << 4 // context that codes whether a row repeats: only the center is set
	refineTypical1 = 1 << 3
)

// refine decodes a refinement region into b, which must be clear. The reference is
// ref with its upper left corner at dx, dy.
func (d *Decoder) refine(b, ref *Bitmap, dx, dy int, m *mq.Decoder, cx []uint8, r *refinement) {
	if b.W == 0 || b.H == 0 {
		return
	}
	cx = cx[:1<<13]
	typicalContext := refineTypical0
	if r.template != 0 {
		typicalContext = refineTypical1
	}
	moved := r.template == 0 && r.at != nominalRefinement
	d.blank = grow(d.blank, max(b.stride, ref.stride))
	clear(d.blank)
	above := d.blank
	reference := func(y int) []uint64 {
		if y < 0 || y >= ref.H {
			return d.blank[:ref.stride]
		}
		return ref.row(y)
	}
	implicit := uint(0)
	for y := range b.H {
		if r.typical {
			implicit ^= m.Bit(&cx[typicalContext])
		}
		row := b.row(y)
		r0, r1, r2 := reference(y-dy-1), reference(y-dy), reference(y-dy+1)
		// Windows of three pixels around the current column, the last of which enters
		// from the streams below.
		var c0, c1, c2, p, left uint
		c0 = uint(fetch(r0, -dx-1)>>62) & 3
		c1 = uint(fetch(r1, -dx-1)>>62) & 3
		c2 = uint(fetch(r2, -dx-1)>>62) & 3
		p = uint(above[0] >> 63)
		for i := range row {
			in0, in1, in2 := fetch(r0, i<<6-dx+1), fetch(r1, i<<6-dx+1), fetch(r2, i<<6-dx+1)
			inp := fetch(above[:len(row)], i<<6+1)
			n := min(b.W-i<<6, 64)
			out := uint64(0)
			for j := range n {
				c0 = c0<<1&7 | uint(in0>>63)
				c1 = c1<<1&7 | uint(in1>>63)
				c2 = c2<<1&7 | uint(in2>>63)
				p = p<<1&7 | uint(inp>>63)
				in0, in1, in2, inp = in0<<1, in1<<1, in2<<1, inp<<1
				var bit uint
				switch {
				case implicit != 0 && c0 == c1 && c1 == c2 && (c0 == 0 || c0 == 7):
					bit = c0 & 1
				case r.template != 0:
					bit = m.Bit(&cx[p<<7|left<<6|c0>>1&1<<5|c1<<2|c2&3])
				default:
					c := p<<10 | left<<9 | c0<<6 | c1<<3 | c2
					if moved {
						x := i<<6 + j
						row[i] = out << (63 - uint(j)) << 1
						c = c&^(1<<12|1<<8) | b.at(x+int(r.at[0].x), y+int(r.at[0].y))<<12 |
							ref.at(x-dx+int(r.at[1].x), y-dy+int(r.at[1].y))<<8
					}
					bit = m.Bit(&cx[c])
				}
				out = out<<1 | uint64(bit)
				left = bit
			}
			row[i] = out << (64 - uint(n))
		}
		above = row
		if m.Exhausted() {
			return
		}
	}
}
