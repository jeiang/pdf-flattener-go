package jpx

import "unsafe"

// Around the elements of a row there is memory for whole vectors.
const (
	lead = 8  // elements before a row, for what makes it
	tail = 32 // elements after it
)

// Rows of coefficients and samples are []int32. Components that use the irreversible
// transform keep float32 values in them.
func floats(b []int32) []float32 {
	return unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(b))), len(b))
}

// source yields rows from top to bottom. A row is good until the next call, and nobody
// changes it.
type source interface {
	next() []int32
}

// half is the part of a longer row that has every other sample of it. Mirrored at its
// last sample, the longer row goes on, and the half with it, for two elements.
type half struct {
	n    int    // elements
	from [2]int // where to find those two
}

// newHalf returns the half of columns x0 to x1 with those that are odd if high is 1,
// and with the even ones if it is 0.
func newHalf(x0, x1, high int) half {
	first := (x0 + 1 - high) >> 1
	h := half{n: (x1+1-high)>>1 - first}
	if x1-x0 < 2 {
		return h
	}
	for i := range h.from {
		x := 2*(first+h.n+i) + high
		for x < x0 || x >= x1 {
			if x < x0 {
				x = 2*x0 - x
			} else {
				x = 2*(x1-1) - x
			}
		}
		h.from[i] = x>>1 - first
	}
	return h
}

// extend writes the two elements behind the others.
func (h *half) extend(row []int32) {
	row[h.n], row[h.n+1] = row[h.from[0]], row[h.from[1]]
}

// bandRows yields the rows of one sub-band. It has them decoded a row of code-blocks at a time,
// or more if that is faster.
type bandRows struct {
	r           *Reader
	t           *tile
	comp, level int // numbers of the component and resolution
	res         *resolution
	band        *band
	blocks      int // in each row of code-blocks
	stride      int
	half        half
	line        []int32 // memory for a row, which other sub-bands use, too
	y           int     // next row
	cur         *blockRow
	top, end    int // the rows in cur
	after       int // first row that is for the next slab, too
}

func (b *bandRows) next() []int32 {
	if b.y >= b.end {
		b.load()
	}
	r, y := b.cur, b.y-b.top
	b.y++
	if r.cells == nil {
		return r.buf[y*r.stride:][:b.stride]
	}
	gather(b.line, r.words, r.cells, y, b.t.comps[b.comp].reversible)
	b.half.extend(b.line)
	return b.line
}

// gather puts row y of all cells next to one another in dst, which has room for a tail.
func gather(dst []int32, words []int16, cells []cell, y int, reversible bool) {
	if gatherWide(dst, words, cells, y, reversible) {
		return
	}
	for i := range cells {
		c := &cells[i]
		for k, v := range words[int(c.at)+y*int(c.pitch):][:c.width] {
			if reversible {
				dst[k] = int32(v)
			} else {
				floats(dst)[k] = float32(v) * c.step
			}
		}
		dst = dst[c.width:]
	}
}

func (b *bandRows) load() {
	if b.cur != nil && b.end <= b.after {
		b.r.dec.leave(b.r.slab, b.band, b.place(b.y))
	}
	b.open()
	for !b.cur.ready.Load() && b.r.work() {
	}
	await(&b.cur.ready)
}

// place returns the number of the row of code-blocks that has row y.
func (b *bandRows) place(y int) int { return y>>b.res.cbh - b.band.y0>>b.res.cbh }

// first returns the first row in row k of the code-blocks.
func (b *bandRows) first(k int) int {
	return max(b.band.y0, (b.band.y0>>b.res.cbh+k)<<b.res.cbh)
}

// open turns to the row of code-blocks that has row b.y.
func (b *bandRows) open() {
	cbh := b.res.cbh
	b.top, b.end = max(b.band.y0, b.y>>cbh<<cbh), min(b.band.y1, (b.y>>cbh+1)<<cbh)
	b.cur = b.band.blockRow(b.place(b.y), b)
}

// claim takes code-blocks of cur that are left to decode, about so many as have the given
// number of samples. The caller has to do that. It returns the first one and how many.
func (b *bandRows) claim(samples int) (first, n int) {
	if int(b.cur.next.Load()) >= b.blocks {
		return 0, 0
	}
	n = min(1+(samples-1)>>(b.res.cbw+b.res.cbh), b.blocks)
	first = int(b.cur.next.Add(int32(n))) - n
	return first, max(0, min(n, b.blocks-first))
}

// block returns code-block i in the rows from top to end and its columns. It is nil if there
// is no data for it.
func (b *bandRows) block(i int) (q *block, x0, x1 int) {
	res, bd := b.res, b.band
	row, col := b.top>>res.cbh, bd.x0>>res.cbw+i
	x0, x1 = max(bd.x0, col<<res.cbw), min(bd.x1, (col+1)<<res.cbw)
	if x0 >= x1 {
		return nil, x0, x0
	}
	shrink := uint(1)
	if len(res.bands) == 1 {
		shrink = 0
	}
	py := row<<res.cbh>>(res.ppy-shrink) - res.py
	px := col<<res.cbw>>(res.ppx-shrink) - res.px
	p := &res.precincts[py*res.nx+px]
	g := &p.grids[max(bd.orient, 1)-1]
	if !p.open || g.nx == 0 {
		return nil, x0, x1
	}
	q = &b.t.blocks[int(g.blocks)+(row-int(g.cy))*int(g.nx)+col-int(g.cx)]
	if q.first < 0 {
		return nil, x0, x1
	}
	return q, x0, x1
}

// empty reports whether there is no data for the rows from top to end.
func (b *bandRows) empty() bool {
	for i := range b.blocks {
		if q, _, _ := b.block(i); q != nil {
			return false
		}
	}
	return true
}

// coded returns the number of passes that there are for q, of bit planes from the first coded one
// on, and how many of these planes at the end are in none of the passes.
func (b *bandRows) coded(q *block) (passes, planes, below int) {
	if q == nil {
		return 0, 0, 0
	}
	planes = b.band.planes + b.t.comps[b.comp].roi - int(q.missing)
	if planes <= 0 || planes > maxPlanes {
		return 0, 0, 0
	}
	for at := q.first; at >= 0; at = b.t.pieces[at].next {
		passes += int(b.t.pieces[at].passes)
	}
	return passes, planes, uncoded(passes, planes)
}

func uncoded(passes, planes int) int { return planes - (min(passes, 3*planes-2)+4)/3 }

// describe sets what there is to know about code-block i of cur.
func (b *bandRows) describe(i int, j *job) {
	q, x0, x1 := b.block(i)
	if x0 == x1 {
		return
	}
	bd, c, r := b.band, &b.t.comps[b.comp], b.cur
	j.t, j.w, j.h = b.t, x1-x0, b.end-b.top
	if r.cells != nil {
		j.words, j.stride, j.wide = r.words[r.cells[i].at:], int(r.cells[i].pitch), true
	} else {
		j.dst, j.stride, j.wide = r.buf[x0-bd.x0:], r.stride, x1 == bd.x1
	}
	if j.passes, j.planes, j.below = b.coded(q); j.passes > 0 {
		j.first, j.reversible, j.orient, j.style, j.roi, j.step = q.first, c.reversible, bd.orient, c.style, uint(c.roi), bd.step
	}
}

// synth puts two neighboring resolution levels together (Annex F): it takes rows
// of the lower one and of three sub-bands and yields rows of the higher one.
//
// Lifting runs over a window of rows. Once an odd row v is in, each lifting step k
// can be done for row v-k, which has both neighbors ready for it.
type synth struct {
	low, high  [2]source // for even and odd rows: low-pass and high-pass columns
	half       half
	reversible bool
	x0, x1     int
	y0, y1     int
	in, out    int  // next row to bring in, next row to hand out
	last       int  // the last one to bring in for this slab
	ready      int  // rows before it are final and no longer needed here
	waits      bool // the lifting steps for the last odd row are to be done with those for the next
	ring       [8][]int32
}

// start prepares for rows from s.out on, for which the sources begin with those for row in.
// If that is not the first row, it is treated like an edge, which spoils the rows next to
// it but none from s.out on.
func (s *synth) start(in int, d *decoder) {
	s.y0, s.in, s.ready = in, in, in
	n := (lead + s.x1 - s.x0 + tail + 7) &^ 7
	for i := range s.ring {
		s.ring[i] = d.ints(n)[lead:]
	}
}

func (s *synth) next() []int32 {
	for s.ready <= s.out {
		s.advance()
	}
	r := s.ring[s.out&7]
	s.half.extend(r)
	s.out++
	return r
}

// row returns row y of the window, mirrored at the edges of the tile.
func (s *synth) row(y int) []int32 {
	if y < s.y0 {
		y = 2*s.y0 - y
	}
	if y >= s.y1 {
		y = 2*(s.y1-1) - y
	}
	return s.ring[y&7]
}

func (s *synth) advance() {
	v := s.in
	s.in++
	if v < s.y1 {
		n := v & 1
		s.across(s.ring[v&7], s.low[n], s.high[n])
	}
	if s.y1-s.y0 == 1 {
		s.single(s.ring[v&7], v&1)
		s.ready = v + 1
		return
	}
	if v&1 == 0 {
		return
	}
	inside := func(y int) bool { return y >= s.y0 && y < s.y1 }
	w := s.x1 - s.x0
	if s.reversible {
		if inside(v-3) && inside(v) {
			lift53(s.ring[(v-3)&7][:w], s.ring[(v-2)&7], s.ring[(v-1)&7], s.ring[v&7])
		} else {
			if inside(v - 1) {
				lift53Even(s.row(v - 1)[:w], s.row(v-2), s.row(v))
			}
			if inside(v - 2) {
				lift53Odd(s.row(v - 2)[:w], s.row(v-3), s.row(v-1))
			}
		}
		s.ready = v - 1
	} else {
		if s.waits {
			lift97Twice(&s.ring, v, w)
			s.waits = false
		} else if inside(v-5) && v+2 <= s.last {
			s.waits = true
			return
		} else if inside(v-5) && inside(v) {
			lift97(&s.ring, v, w)
		} else {
			for k, f := range lifting97 {
				if y := v - 1 - k; inside(y) {
					lift97Step(floats(s.row(y))[:w], floats(s.row(y-1)), floats(s.row(y+1)), f)
				}
			}
		}
		s.ready = v - 3
	}
	if v >= s.y1 && s.ready >= s.y1-1 {
		s.ready = s.y1
	}
}

// across fetches the halves of a row and makes dst from them.
func (s *synth) across(dst []int32, lows, highs source) {
	lo, hi := lows.next(), highs.next()
	odd, w := s.x0&1, s.x1-s.x0
	switch {
	case w == 0:
	case &lo[0] == &zeros[0] && &hi[0] == &zeros[0]:
		clear(dst[:w])
	case w == 1:
		if odd == 0 {
			dst[0] = lo[0]
		} else {
			dst[0] = hi[0]
		}
		s.single(dst[:1], odd)
	case s.reversible:
		across53(dst[:w], lo, hi, odd)
	default:
		across97(floats(dst)[:w], floats(lo), floats(hi), odd)
	}
}

// single finishes a row whose transform had only one sample in some direction.
func (s *synth) single(row []int32, odd int) {
	for i := range row {
		switch {
		case s.reversible && odd == 1:
			row[i] /= 2
		case !s.reversible && odd == 1:
			floats(row)[i] *= scale97 / 2
		case !s.reversible:
			floats(row)[i] /= scale97
		}
	}
}

// Factors of the four lifting steps of the inverse 9-7 transform, in order.
var lifting97 = [4]float32{-0.443506852043971, -0.882911075530934, 0.052980118572961, 1.586134342059924}

func lift53Even(dst, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := lift53EvenWide(dst, a, b); i < len(dst); i++ {
		dst[i] -= (a[i] + b[i] + 2) >> 2
	}
}

func lift53Odd(dst, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := lift53OddWide(dst, a, b); i < len(dst); i++ {
		dst[i] += (a[i] + b[i]) >> 1
	}
}

// lift53 does both steps for the four rows up to an odd one: a and c are even, b
// and d odd. Rows b and c become final.
func lift53(a, b, c, d []int32) {
	b, c, d = b[:len(a)], c[:len(a)], d[:len(a)]
	for i := lift53Wide(a, b, c, d); i < len(a); i++ {
		e := c[i] - (b[i]+d[i]+2)>>2
		c[i] = e
		b[i] += (a[i] + e) >> 1
	}
}

func lift97Step(dst, a, b []float32, f float32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := lift97StepWide(dst, a, b, f); i < len(dst); i++ {
		dst[i] += float32(f * (a[i] + b[i])) // the conversion keeps the result the same on every CPU
	}
}

// lift97 does all four steps for the six rows up to v, which have w elements and a tail.
func lift97(ring *[8][]int32, v, w int) {
	r0, r1 := floats(ring[(v-5)&7])[:w], floats(ring[(v-4)&7])[:w]
	r2, r3 := floats(ring[(v-3)&7])[:w], floats(ring[(v-2)&7])[:w]
	r4, r5 := floats(ring[(v-1)&7])[:w], floats(ring[v&7])[:w]
	for i := lift97Wide(r0, r1, r2, r3, r4, r5); i < w; i++ {
		e4 := r4[i] + float32(lifting97[0]*(r3[i]+r5[i]))
		e3 := r3[i] + float32(lifting97[1]*(r2[i]+e4))
		e2 := r2[i] + float32(lifting97[2]*(r1[i]+e3))
		r1[i] += float32(lifting97[3] * (r0[i] + e2))
		r2[i], r3[i], r4[i] = e2, e3, e4
	}
}

// lift97Twice does what lift97 does for row v-2 and then for row v.
func lift97Twice(ring *[8][]int32, v, w int) {
	r := func(k int) []float32 { return floats(ring[(v-7+k)&7])[:w] }
	if !lift97TwiceWide(r(0), r(1), r(2), r(3), r(4), r(5), r(6), r(7)) {
		lift97(ring, v-2, w)
		lift97(ring, v, w)
	}
}

// across53 undoes the horizontal transform of a row of at least two samples and puts its
// halves together, both extended. With odd, the first sample is a high-pass one.
//
// It goes over the row once: when the samples of pair i come in, the first step is
// possible for pair i, and the second for the one before.
func across53(dst, lo, hi []int32, odd int) {
	if across53Wide(dst, lo, hi, odd) {
		return
	}
	h0, h1 := hi[odd], hi[0] // the pair in front of the first is mirrored, too
	l1 := lo[0] - (h0+h1+2)>>2
	for i := 1; 2*i-1-odd < len(dst); i++ {
		l0 := l1
		h0, h1 = h1, hi[i]
		l1 = lo[i-odd] - (h0+h1+2)>>2
		if i > 1 || odd == 0 {
			dst[2*i-2-odd] = l0
		}
		dst[2*i-1-odd] = h0 + (l0+l1)>>1
	}
	if (len(dst)+odd)&1 != 0 {
		dst[len(dst)-1] = l1
	}
}

// across97 is like across53 for the 9-7 transform. Each of its four steps can be done
// half a pair behind the one before it.
func across97(dst, lo, hi []float32, odd int) {
	if across97Wide(dst, lo, hi, odd) {
		return
	}
	h := hi[1+odd]
	var l1, h1, l2 float32
	step := func(l, next float32) (float32, float32) {
		a := l + float32(lifting97[0]*(h+next))
		b := h + float32(lifting97[1]*(l1+a))
		c := l1 + float32(lifting97[2]*(h1+b))
		x, y := l2, h1+float32(lifting97[3]*(l2+c))
		h, l1, h1, l2 = next, a, b, c
		return x, y
	}
	step(lo[1], hi[odd])
	step(lo[0], hi[0])
	for i := 1; 2*i-3-odd < len(dst); i++ {
		x, y := step(lo[i-odd], hi[i])
		if at := 2*i - 4 - odd; at >= 0 {
			dst[at], dst[at+1] = x, y
		} else if at == -1 {
			dst[0] = y
		}
	}
	if (len(dst)+odd)&1 != 0 {
		dst[len(dst)-1] = l2
	}
}
