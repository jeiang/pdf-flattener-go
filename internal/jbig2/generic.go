package jbig2

import (
	"math/bits"
	"slices"

	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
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

// plain reports whether the adaptive pixels are in their nominal places.
func (g *generic) plain() bool {
	home, n := g.places(), g.adaptives()
	return slices.Equal(g.at[:n], home[:n])
}

// generic decodes a generic region into b, whatever is in there before.
func (d *Decoder) generic(b *Bitmap, m *mq.Decoder, cx []uint8, g *generic) {
	if b.W == 0 || b.H == 0 {
		return
	}
	d.time += b.W * b.H / 16
	for y := d.genericRows(b, m, cx, g); y < b.H; y++ {
		clear(d.line(b, y))
	}
	listed := b.list != nil
	if listed {
		d.pass(b, b.H)
	}
	if d.err == ErrTooLarge {
		panic(d.err)
	}
	if b.stride == 1 {
		d.time += (perPixel*b.W + 10) * b.H
	} else if !listed {
		n := busy(b.pix, b.stride)
		for _, w := range b.row(0) {
			if w != 0 {
				n++
			}
		}
		d.time += 64 * perPixel * n
	}
}

const (
	bandRows = 32 // rows of a bitmap with a list that are in memory
	perPixel = 4  // nanoseconds that it takes to decode one, unless it is part of a blank area
)

// busy returns how many words of pix do not continue one color from the row above. It takes the
// first row only for what is above the second.
func busy(pix []uint64, stride int) int {
	uniform, words := uniformWide(pix, stride)
	n := words - uniform
	for i, w := range pix[stride+words:] {
		if w != pix[words+i] || w != 0 && w != ^uint64(0) {
			n++
		}
	}
	return n
}

// leastList is how many words a bitmap has at least, in a row and in all, to get a list instead.
var leastList = struct{ row, all int }{8, large}

// prepare gives a bitmap memory for generic, which decodes it from about size bytes. The first
// large one of an image gets a list.
func (d *Decoder) prepare(b *Bitmap, g *generic, size int) {
	if d.listed > 0 || !d.lists || b.stride < leastList.row || b.stride*b.H < leastList.all || (b.W+7)/8 > flate.WidestList || !g.plain() {
		d.alloc(b)
		return
	}
	n := (min(bandRows, b.H/8+1) + 2) * b.stride
	b.pix = d.memory(n + 8)[:n] // a vector may go on behind the rows
	clear(b.pix[:2*b.stride])
	d.list.Start((b.W + 7) / 8)
	d.listed = min(size, b.stride*b.H) + 1
	d.charge(d.listed)
	b.list, b.top = &d.list, -2
}

// line returns the memory for row y of b, once those before it are done.
func (d *Decoder) line(b *Bitmap, y int) []uint64 {
	if (y-b.top)*b.stride == len(b.pix) {
		d.pass(b, y)
	}
	return b.row(y)
}

// pass moves the rows of b before y to its list, except that the last two also stay, on which
// those that follow depend. It must not panic, since other images can depend on that. Without
// memory for the list, the rows are lost and generic does so in the end.
func (d *Decoder) pass(b *Bitmap, y int) {
	if b.list != nil {
		b.list.Add(b.pix[b.stride:cap(b.pix)], b.stride, y-b.top-2)
		d.time += 64 * perPixel * busy(b.pix[b.stride:(y-b.top)*b.stride], b.stride)
		pixels, size := b.stride*b.H, b.list.Memory()/8
		full := size > pixels
		more := max(size-d.listed, 0)
		if full {
			more = pixels
		}
		switch {
		case more > d.room:
			d.warn(ErrTooLarge)
			b.list = nil
			d.dropList()
		case full:
			d.unlist(b)
			d.dropList()
			return
		default:
			d.charge(more)
			d.listed += more
		}
	}
	copy(b.pix, b.pix[(y-2-b.top)*b.stride:])
	b.top = y - 2
}

// dropList takes back the memory of the list, for which another bitmap may have it.
func (d *Decoder) dropList() {
	d.list.Free()
	d.room += d.listed
	d.listed = 0
}

// unlist gives a bitmap all of its pixels if it has a list instead.
func (d *Decoder) unlist(b *Bitmap) {
	if b.list != nil {
		listed := *b
		b.list, b.top = nil, 0
		d.fill(b, 0)
		b.combine(&listed, 0, 0, opOr)
	}
}

// genericRows returns how many rows there are before the data is exhausted.
func (d *Decoder) genericRows(b *Bitmap, m *mq.Decoder, cx []uint8, g *generic) int {
	l := &layouts[g.template]
	var away []moved
	home := g.places()
	for i := range g.adaptives() {
		if g.at[i] != home[i] {
			away = append(away, moved{int(g.at[i].x), int(g.at[i].y), l.contextBit(int(home[i].x), int(home[i].y))})
		}
	}
	repeat := uint(0)
	if len(away) > 0 || g.skip != nil {
		if !d.slowly(b) {
			return 0
		}
		clear(b.pix)
		for y := range b.H {
			if g.typical {
				repeat ^= m.Bit(&cx[l.typical])
			}
			if repeat == 0 {
				b.slowRow(y, m, cx, l, away, g.skip)
			} else if y > 0 {
				copy(b.row(y), b.row(y-1))
			}
			if m.Exhausted() {
				break
			}
		}
		return b.H
	}
	states, p := (*[1 << 16]uint8)(cx[:1<<16]), l.placement()
	if b.W <= 64 {
		return narrow(b, m, states, g.typical, l, &p)
	}
	y := 0
	if g.template == 0 {
		if y, repeat = d.share(b, m, states, g.typical); y == b.H || y > 0 && m.Exhausted() {
			return y
		}
	}
	s := &d.lines
	s.begin(b.stride)
	if y > 0 {
		copy(s.up1[1:], b.row(y-1))
	}
	if y > 1 {
		copy(s.up2[1:], b.row(y-2))
	}
	for ; y < b.H; y++ {
		if g.typical {
			repeat ^= m.Bit(&cx[l.typical])
		}
		if repeat != 0 {
			copy(s.row, s.up1)
		} else {
			s.decode(b.W, m, states, l, &p)
		}
		copy(d.line(b, y), s.row[1:])
		s.row, s.up1, s.up2 = s.up2, s.row, s.up1
		if m.Exhausted() {
			return y + 1
		}
	}
	return b.H
}

// narrow decodes a region whose rows are single words.
func narrow(b *Bitmap, m *mq.Decoder, cx *[1 << 16]uint8, typical bool, l *layout, p *placement) int {
	var u [64 + 3]uint16
	var up1, up2 uint64
	mask := uint64(1)<<l.n0 - 1
	repeat := uint(0)
	for y := range b.pix {
		if typical {
			repeat ^= m.Bit(&cx[l.typical])
		}
		v := up1
		if repeat == 0 {
			windows((*[64]uint16)(u[:]), up1, up2, p)
			var row [2]uint64
			m.Pixels(cx, u[:b.W], mask, 0, row[:], 0)
			v = row[0]
		}
		b.pix[y] = v
		up2, up1 = up1, v
		if m.Exhausted() {
			return y + 1
		}
	}
	return b.H
}

// placement tells how the pixels from above get into a context: a window with pixel
// x-3 of the row above, or x-2 of the one before it, in the highest of 16 bits is
// shifted down and masked.
type placement struct {
	shift1, shift2 uint64
	mask1, mask2   uint16
	same           [2][8]uint16 // for surroundings of one color
}

func (l *layout) placement() placement {
	low1, low2 := l.n0, l.n0+l.n1
	p := placement{
		shift1: uint64(12 - l.ahead1 - low1), shift2: uint64(13 - l.ahead2 - low2),
		mask1: (1<<l.n1 - 1) << low1, mask2: (1<<l.n2 - 1) << low2,
	}
	for i := range p.same[1] {
		p.same[1][i] = p.mask1 | p.mask2
	}
	return p
}

// windows sets the parts of 64 contexts that come from above, given the words of the
// two rows above with nothing before and after them.
func windows(u *[64]uint16, up1, up2 uint64, p *placement) {
	if !windowsWide(u, up1, up2, p) {
		windowsBetween(u, &[3]uint64{1: up1}, &[3]uint64{1: up2}, p)
	}
}

// windowsBetween is like windows with the words before and after.
func windowsBetween(u *[64]uint16, up1, up2 *[3]uint64, p *placement) {
	in1, in2 := up1[0]<<61|up1[1]>>3, up2[0]<<62|up2[1]>>2
	next1, next2 := up1[1]<<61|up1[2]>>3, up2[1]<<62|up2[2]>>2
	for j := range u {
		u[j] = uint16(in1>>48>>p.shift1)&p.mask1 | uint16(in2>>48>>p.shift2)&p.mask2
		in1, in2 = in1<<1|next1>>63, in2<<1|next2>>63
		next1, next2 = next1<<1, next2<<1
	}
}

// lines holds the row being decoded and the two above it, and what those tell about
// the current row's contexts. Rows have a blank word before the first pixel and some
// after the last.
//
// The surroundings of a pixel are the pixels above it that its context may take in. A
// run is a stretch of longRun or more pixels with surroundings of one color; the
// decoder skips along runs and decodes one by one what lies between.
type lines struct {
	row, up1, up2 []uint64
	mixed         []uint64 // surroundings with both colors, by the pixel three to the left
	start         []uint64 // where longRun pixels without those follow, likewise
	windows       []uint16 // set for pixels close to mixed surroundings
	words         []uint64
}

const (
	longRun = 16
	lead    = 64 - 3 // from a pixel to its bit in mixed and start
)

func (s *lines) begin(stride int) {
	n := (stride+1+3)&^3 + 1
	s.words = grow(s.words, 5*n)
	clear(s.words)
	s.row, s.up1, s.up2 = s.words[:n], s.words[n:2*n], s.words[2*n:3*n]
	s.mixed, s.start = s.words[3*n:4*n], s.words[4*n:]
	s.windows = grow(s.windows, 64*n)
}

// survey finds the runs and prepares the contexts between them.
func (s *lines) survey(p *placement) {
	n := len(s.row) - 1
	up1, up2, mixed, start := s.up1[:n+1], s.up2[:n+1], s.mixed[:n+1], s.start[:n+1]
	if surveyWide(s, n, p) {
		return
	}
	// Each step looks twice as far to the right for a change of color or a
	// difference between the two rows.
	var z, z2, z4, z8 uint64 // of the word to the right
	for i := n - 1; i >= 0; i-- {
		a, b := up1[i], up2[i]
		v := (a ^ (a<<1 | up1[i+1]>>63)) | (b ^ (b<<1 | up2[i+1]>>63)) | (a ^ b)
		v2 := v | v<<1 | z>>63
		v4 := v2 | v2<<2 | z2>>62
		v8 := v4 | v4<<4 | z4>>60
		mixed[i] = v4 | v2<<4 | z2>>60
		start[i] = ^(v8 | v8<<8 | z8>>56 | v8<<(longRun-3) | z8>>(64-(longRun-3)))
		z, z2, z4, z8 = v, v2, v4, v8
	}
	for i := 1; i < n; i++ {
		if mixed[i-1]|mixed[i]|mixed[i+1] != 0 {
			windowsBetween((*[64]uint16)(s.windows[(i-1)*64:]), (*[3]uint64)(up1[i-1:]), (*[3]uint64)(up2[i-1:]), p)
		}
	}
}

// find returns the first pixel from x on whose bit in mixed or start is set, or w.
func find(set []uint64, x, w int) int {
	x += lead
	i := x >> 6
	v := set[i] << (x & 63)
	for v == 0 {
		i++
		x = i << 6
		if x >= w+lead {
			return w
		}
		v = set[i]
	}
	return min(x+bits.LeadingZeros64(v)-lead, w)
}

// blacken sets the pixels from x to end.
func blacken(row []uint64, x, end int) {
	i, last := x>>6+1, (end-1)>>6+1
	first, tail := ^uint64(0)>>(x&63), lastMask(end)
	if i == last {
		row[i] |= first & tail
		return
	}
	row[i] |= first
	for i++; i < last; i++ {
		row[i] = ^uint64(0)
	}
	row[last] |= tail
}

// decode decodes a row of w pixels.
func (s *lines) decode(w int, m *mq.Decoder, cx *[1 << 16]uint8, l *layout, p *placement) {
	s.survey(p)
	row := s.row
	clear(row)
	mask := uint64(1)<<l.n0 - 1
	h := uint64(0) // pixels decoded, the last in bit 0
	x := 0
	for x < w {
		// The first pixels of a run have others in their contexts to the left.
		end := find(s.start, x, w)
		if end > x {
			end = min(end+2, w)
		}
		if x < end {
			h = m.Pixels(cx, s.windows[x:end], mask, h, row[1:], x)
			x = end
		}
		if x == w {
			return
		}
		end = find(s.mixed, x, w)
		color := s.up1[x>>6+1] >> (63 - x&63) & 1
		all := -color
		same := &p.same[color]
		c := &cx[uint64(same[0])|all&mask]
		for x < end {
			n := end - x
			if off := (h ^ all) & mask; off != 0 {
				// Something else in the run, which has to leave the contexts.
				n = min(l.n0-bits.TrailingZeros64(off), n)
				h = m.Pixels(cx, same[:n], mask, h, row[1:], x)
				x += n
				continue
			}
			if uint64(mq.Likely(*c)) == color {
				var k int
				m.D, k = mq.Run(m.D, *c, n)
				if color != 0 && k > 0 {
					blacken(row, x, x+k)
				}
				if x += k; k == n {
					break
				}
			}
			h = h<<1 | uint64(m.Bit(c))
			mq.Put(row[1:], x, 1, h)
			x++
		}
	}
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
func (d *Decoder) mmr(b *Bitmap, src []byte) (int, error) {
	d.charge(len(b.pix))
	defer func() { d.room += len(b.pix) }()
	stride := (b.W + 7) / 8
	out, used, err := d.ccitt.Decode(nil, src, ccitt.Params{K: -1, Columns: b.W, Rows: b.H, BlackIs1: true}, len(b.pix)*8)
	defer pool.Put(out)
	if d.slow -= d.ccitt.Work / 8; d.slow < 0 {
		panic(ErrTooLarge)
	}
	if len(out) < stride*b.H {
		return used, errCorrupt
	}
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
