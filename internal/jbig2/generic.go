package jbig2

import (
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// Contexts gather the template's pixels in reading order: rows from top to bottom,
// the pixel before the current one in the lowest bit. An adaptive pixel keeps the bit
// of its nominal place wherever it points.

type offset struct{ x, y int16 }

type generic struct {
	template int
	typical  bool
	extended bool
	at       [12]offset
	skip     *Bitmap
}

// layout is the shape of a template with its adaptive pixels in their nominal places:
// pixels taken from two rows up, one row up, and the current row. The window of an
// upper row ends ahead pixels to the right of the current one.
type layout struct {
	n2, ahead2 int
	n1, ahead1 int
	n0         int
	typical    int // context that codes whether a row repeats
}

var layouts = [4]layout{
	{5, 2, 7, 3, 4, 0x9b25},
	{4, 2, 6, 3, 3, 0x0795},
	{3, 1, 5, 2, 2, 0x00e5},
	{0, 0, 6, 2, 4, 0x0195},
}

var (
	nominal = [4][4]offset{
		{{3, -1}, {-3, -1}, {2, -2}, {-2, -2}},
		{{3, -1}},
		{{2, -1}},
		{{2, -1}},
	}
	nominalExtended = [12]offset{{-2, 0}, {0, -2}, {-2, -1}, {-1, -2}, {1, -2}, {2, -1}, {-3, 0}, {-4, 0},
		{2, -2}, {3, -1}, {-2, -2}, {-3, -1}}
)

// adaptives returns how many adaptive pixels the template has.
func (g *generic) adaptives() int {
	switch {
	case g.template != 0:
		return 1
	case g.extended:
		return 12
	}
	return 4
}

// places returns where the adaptive pixels go by default.
func (g *generic) places() (at [12]offset) {
	if g.extended && g.template == 0 {
		return nominalExtended
	}
	copy(at[:], nominal[g.template][:])
	return at
}

// moved is an adaptive pixel away from its nominal place.
type moved struct {
	x, y int
	bit  uint // its place in the context
}

// contextBit returns the bit of a context that belongs to the pixel at x, y.
func (l *layout) contextBit(x, y int) uint {
	switch y {
	case 0:
		return uint(-1 - x)
	case -1:
		return uint(l.n0 + l.ahead1 - x)
	}
	return uint(l.n0 + l.n1 + l.ahead2 - x)
}

// generic decodes a generic region into b, which must be clear.
func (d *decoder) generic(b *Bitmap, m *mq.Decoder, cx []uint8, g *generic) {
	if b.W == 0 || b.H == 0 {
		return
	}
	l := &layouts[g.template]
	var away []moved
	home := g.places()
	for i := range g.adaptives() {
		if g.at[i] != home[i] {
			away = append(away, moved{int(g.at[i].x), int(g.at[i].y), l.contextBit(int(home[i].x), int(home[i].y))})
		}
	}
	d.blank = grow(d.blank, b.stride)
	clear(d.blank)
	above, above2 := d.blank, d.blank
	repeat := uint(0)
	for y := range b.H {
		row := b.row(y)
		if g.typical {
			repeat ^= m.Bit(&cx[l.typical])
		}
		switch {
		case repeat != 0:
			copy(row, above)
		case len(away) > 0 || g.skip != nil:
			b.slowRow(y, m, cx, l, away, g.skip)
		case g.template == 0:
			row0(row, above, above2, b.W, m, (*[1 << 16]uint8)(cx))
		default:
			rowN(row, above, above2, b.W, m, cx, l)
		}
		above, above2 = row, above
		if m.Exhausted() {
			return
		}
	}
}

// row0 decodes a row with template 0.
func row0(row, up1, up2 []uint64, w int, m *mq.Decoder, cx *[1 << 16]uint8) {
	d := m.D
	up1, up2 = up1[:len(row)], up2[:len(row)]
	ctx := up1[0]>>60<<4 | up2[0]>>61<<11
	for i := range row {
		// The pixels that enter the context's upper rows, in order.
		in1, in2 := up1[i]<<4, up2[i]<<3
		if i+1 < len(row) {
			in1 |= up1[i+1] >> 60
			in2 |= up2[i+1] >> 61
		}
		out := uint64(0)
		n := min(w-i<<6, 64)
		left := n
		for left > 0 {
			if ctx == 0 && cx[0]&1 == 0 {
				// All around is white and will be for some pixels.
				var k int
				if d, k = mq.Run(d, cx[0], min(bits.LeadingZeros64(in1|in2)+1, left)); k > 0 {
					out <<= k & 63
					left -= k
					in1 <<= (k - 1) & 63
					in2 <<= (k - 1) & 63
					ctx = in1>>63<<4 | in2>>63<<11
					in1 <<= 1
					in2 <<= 1
					continue
				}
			}
			st := cx[uint16(ctx)]
			bit := uint(st & 1)
			if d -= mq.Qe[st]; d < 0 {
				d, bit = m.Slow(d, &cx[uint16(ctx)])
			}
			out = out<<1 | uint64(bit)
			ctx = ctx<<1&0xf7ee | uint64(bit) | in1>>63<<4 | in2>>63<<11
			in1 <<= 1
			in2 <<= 1
			left--
		}
		row[i] = out << (64 - uint(n)) & lastWord(n)
	}
	m.D = d
}

func lastWord(n int) uint64 { return ^uint64(0) << (64 - uint(n)) }

// rowN decodes a row with any template whose adaptive pixels are in place.
func rowN(row, up1, up2 []uint64, w int, m *mq.Decoder, cx []uint8, l *layout) {
	d := m.D
	up1, up2 = up1[:len(row)], up2[:len(row)]
	low1, low2 := uint(l.n0), uint(l.n0+l.n1)
	keep := uint64(1)<<(l.n0+l.n1+l.n2) - 1
	keep &^= 1 | 1<<low1 | 1<<low2
	cx = cx[:1<<(l.n0+l.n1+l.n2)]
	if l.n2 == 0 {
		up2 = make([]uint64, len(row))
	}
	ctx := up1[0]>>(63-uint(l.ahead1))<<low1 | up2[0]>>(63-uint(l.ahead2))<<low2
	for i := range row {
		in1, in2 := up1[i]<<uint(l.ahead1+1), up2[i]<<uint(l.ahead2+1)
		if i+1 < len(row) {
			in1 |= up1[i+1] >> (63 - uint(l.ahead1))
			in2 |= up2[i+1] >> (63 - uint(l.ahead2))
		}
		out := uint64(0)
		n := min(w-i<<6, 64)
		left := n
		for left > 0 {
			if ctx == 0 && cx[0]&1 == 0 {
				var k int
				if d, k = mq.Run(d, cx[0], min(bits.LeadingZeros64(in1|in2)+1, left)); k > 0 {
					out <<= k & 63
					left -= k
					in1 <<= (k - 1) & 63
					in2 <<= (k - 1) & 63
					ctx = in1>>63<<low1 | in2>>63<<low2
					in1 <<= 1
					in2 <<= 1
					continue
				}
			}
			st := cx[ctx]
			bit := uint(st & 1)
			if d -= mq.Qe[st]; d < 0 {
				d, bit = m.Slow(d, &cx[ctx])
			}
			out = out<<1 | uint64(bit)
			ctx = ctx<<1&keep | uint64(bit) | in1>>63<<low1 | in2>>63<<low2
			in1 <<= 1
			in2 <<= 1
			left--
		}
		row[i] = out << (64 - uint(n)) & lastWord(n)
	}
	m.D = d
}

// slowRow decodes row y with adaptive pixels anywhere and an optional skip mask.
func (b *Bitmap) slowRow(y int, m *mq.Decoder, cx []uint8, l *layout, away []moved, skip *Bitmap) {
	row := b.row(y)
	low1, low2 := uint(l.n0), uint(l.n0+l.n1)
	replaced := uint(0)
	for _, a := range away {
		replaced |= 1 << a.bit
	}
	var c0, c1, c2 uint // the windows onto the current row and the two above
	for x := range l.ahead1 {
		c1 = c1<<1 | b.at(x, y-1)
	}
	for x := range l.ahead2 {
		c2 = c2<<1 | b.at(x, y-2)
	}
	for x := range b.W {
		c1 = (c1<<1 | b.at(x+l.ahead1, y-1)) & (1<<l.n1 - 1)
		c2 = (c2<<1 | b.at(x+l.ahead2, y-2)) & (1<<l.n2 - 1)
		bit := uint(0)
		if skip == nil || skip.at(x, y) == 0 {
			c := (c0 | c1<<low1 | c2<<low2) &^ replaced
			for _, a := range away {
				c |= b.at(x+a.x, y+a.y) << a.bit
			}
			bit = m.Bit(&cx[c])
			row[x>>6] |= uint64(bit) << (63 - x&63)
		}
		c0 = (c0<<1 | bit) & (1<<l.n0 - 1)
	}
}

// mmr decodes a region coded like Group 4 fax into b and returns the bytes used.
func (d *decoder) mmr(b *Bitmap, src []byte) (int, error) {
	stride := (b.W + 7) / 8
	d.fax = d.fax[:0]
	out, used, err := d.ccitt.Decode(d.fax, src, ccitt.Params{K: -1, Columns: b.W, Rows: b.H, BlackIs1: true}, len(b.pix)*8)
	if len(out) < stride*b.H {
		return used, errCorrupt
	}
	d.fax = out
	b.load(out, stride)
	return used, err
}

// load sets the pixels of b from rows of stride bytes.
func (b *Bitmap) load(src []byte, stride int) {
	for y := range b.H {
		r, s := b.row(y), src[y*stride:(y+1)*stride]
		clear(r)
		for i, c := range s {
			r[i>>3] |= uint64(c) << (56 - i&7*8)
		}
		if len(r) > 0 {
			r[len(r)-1] &= lastMask(b.W)
		}
	}
}
