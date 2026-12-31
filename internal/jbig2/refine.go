package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/mq"

type refinement struct {
	template int
	typical  bool
	at       [2]offset // where the adaptive pixels are, template 0 only
}

var nominalRefinement = [2]offset{{-1, -1}, {-1, -1}}

// Contexts for refinement hold, from the lowest bit up, the decoded pixel to the left, three
// decoded ones above from right to left, and pixels of three rows of the reference. Behind
// them come 16 for a pixel that is always 0.
const (
	refineContexts = 1<<13 + 16
	refineNothing  = 1 << 13

	refineTypical0 = 1 << 8 // context that codes whether a row repeats: only the center is set
	refineTypical1 = 1 << 7
)

// refineStates returns states for these contexts, in place of those in b.
func (d *Decoder) refineStates(b []uint8) []uint8 {
	b = d.contexts(b, refineContexts)
	for i := range b[refineNothing:] {
		b[refineNothing+i] = mq.Fixed
	}
	return b
}

// refineRows is how many rows of a symbol are decoded at a time.
const refineRows = 32

// refining is memory for that.
type refining struct {
	lines [refineRows + 2]uint64                    // of the reference, from the pixel left of the first
	above [refineRows*(mq.MaxRefined+1) + 16]uint16 // contexts without the decoded pixels
	out   [refineRows * (mq.MaxRefined + 1)]uint64
}

// refine decodes a refinement region into b, which must be clear. The reference is
// ref with its upper left corner at dx, dy.
func (d *Decoder) refine(b, ref *Bitmap, dx, dy int, m *mq.Decoder, cx []uint8, r *refinement) {
	if b.W == 0 || b.H == 0 {
		return
	}
	d.time += perPixel * b.W * b.H
	d.unlist(ref)
	if moved := r.template == 0 && r.at != nominalRefinement; moved || r.typical || b.W > mq.MaxRefined {
		if d.slowly(b) {
			d.refineAny(b, ref, dx, dy, m, cx, r, moved)
		}
		return
	}
	if d.refining == nil {
		d.refining = new(refining)
	}
	s, w := d.refining, b.W
	history := uint64(0)
	for y := 0; y < b.H && !m.Exhausted(); y += refineRows {
		rows := min(b.H-y, refineRows)
		for i := range rows + 2 {
			s.lines[i] = 0
			if at := y - dy - 1 + i; uint(at) < uint(ref.H) {
				s.lines[i] = fetch(ref.row(at), -dx-1)
			}
		}
		s.surround(w, rows, r.template)
		n := rows * (w + 1)
		m.Refined(cx, s.above[:n], w, history, s.out[:])
		history = s.out[n-1]
		for i := range rows {
			b.pix[y+i] = s.out[(i+1)*(w+1)-2] << (61 - w)
		}
	}
}

// surround sets above for some rows of w pixels, each with one more at the end.
func (s *refining) surround(w, rows, template int) {
	if template == 0 && s.surroundWide(w, rows) {
		return
	}
	shift0, shift1, mask0, mask2 := 10, 7, uint64(7), uint64(7)
	if template != 0 {
		shift0, shift1, mask0, mask2 = 8, 6, 2, 3
	}
	for y := range rows {
		l0, l1, l2 := s.lines[y], s.lines[y+1], s.lines[y+2]
		row := s.above[y*(w+1):][:w+1]
		for x := range row {
			at := (61 - x) & 63
			row[x] = uint16(l0>>at&mask0<<shift0 | l1>>at&7<<shift1 | l2>>at&mask2<<4)
		}
		row[w] = refineNothing
	}
}

// refineAny does what refine does for images of any width and with any refinement.
func (d *Decoder) refineAny(b, ref *Bitmap, dx, dy int, m *mq.Decoder, cx []uint8, r *refinement, moved bool) {
	cx = cx[:refineContexts]
	typicalContext := refineTypical0
	if r.template != 0 {
		typicalContext = refineTypical1
	}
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
					bit = m.Bit(&cx[c0&2<<8|c1<<6|c2&3<<4|p<<1|left])
				default:
					c := c0<<10 | c1<<7 | c2<<4 | p<<1 | left
					if moved {
						x := i<<6 + j
						row[i] = out << (63 - uint(j)) << 1
						c = c&^(1<<12|1<<3) | b.at(x+int(r.at[0].x), y+int(r.at[0].y))<<3 |
							ref.at(x-dx+int(r.at[1].x), y-dy+int(r.at[1].y))<<12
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
