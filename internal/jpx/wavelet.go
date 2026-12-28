package jpx

import "unsafe"

// Rows of coefficients and samples are []int32 with one more element at each end.
// Components that use the irreversible transform keep float32 values in them.
func floats(b []int32) []float32 {
	return unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(b))), len(b))
}

// source yields rows from top to bottom. A row belongs to the caller until the next call.
type source interface {
	next() []int32
}

// bandRows decodes one sub-band, a row of code-blocks at a time.
type bandRows struct {
	d      *decoder
	t      *tile
	c      *tileComp
	res    *resolution
	n      int // the band's index in res
	buf    []int32
	stride int
	y      int // next row
	end    int // first row that is not in buf
	top    int // row at the start of buf
}

func (b *bandRows) next() []int32 {
	if b.y >= b.end {
		b.load()
	}
	at := (b.y - b.top) * b.stride
	b.y++
	return b.buf[at : at+b.stride : at+b.stride]
}

func (b *bandRows) load() {
	bd := &b.res.bands[b.n]
	row := b.y >> b.res.cbh
	b.top, b.end = b.y, min(bd.y1, (row+1)<<b.res.cbh)
	clear(b.buf)
	if bd.x0 >= bd.x1 {
		return
	}
	shrink := uint(1)
	if len(b.res.bands) == 1 {
		shrink = 0
	}
	first := (b.y>>(b.res.ppy-shrink) - b.res.py) * b.res.nx
	for k := range b.res.precincts[first : first+b.res.nx] {
		p := &b.res.precincts[first+k]
		if !p.open {
			continue
		}
		g := &p.grids[b.n]
		if g.nx == 0 {
			continue
		}
		at := int(g.blocks) + (row-int(g.cy))*int(g.nx)
		for i := range int(g.nx) {
			q := &b.t.blocks[at+i]
			if q.first < 0 {
				continue
			}
			x0 := max(bd.x0, (int(g.cx)+i)<<b.res.cbw)
			x1 := min(bd.x1, (int(g.cx)+i+1)<<b.res.cbw)
			b.d.block(b.t, b.c, bd, q, b.buf[1+x0-bd.x0:], b.stride, x1-x0, b.end-b.top)
		}
	}
}

// synth puts two neighboring resolution levels together (Annex F): it takes rows
// of the lower one and of three sub-bands and yields rows of the higher one.
//
// Lifting runs over a window of rows. Once an odd row v is in, each lifting step k
// can be done for row v-k, which has both neighbors ready for it.
type synth struct {
	low, high  [2]source // for even and odd rows: low-pass and high-pass columns
	reversible bool
	x0, x1     int
	y0, y1     int
	in, out    int // next row to bring in, next row to hand out
	ready      int // rows before it are final and no longer needed here
	ring       [8][]int32
}

func newSynth(res *resolution, reversible bool, below, hl, lh, hh source, d *decoder) *synth {
	s := &synth{
		low: [2]source{below, lh}, high: [2]source{hl, hh}, reversible: reversible,
		x0: res.x0, x1: res.x1, y0: res.y0, y1: res.y1, in: res.y0, out: res.y0, ready: res.y0,
	}
	n := s.x1 - s.x0 + 2
	for i := range s.ring {
		s.ring[i] = d.ints(n)
	}
	return s
}

func (s *synth) next() []int32 {
	for s.ready <= s.out {
		s.advance()
	}
	r := s.ring[s.out&7]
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
			lift53(s.ring[(v-3)&7][1:w+1], s.ring[(v-2)&7][1:w+1], s.ring[(v-1)&7][1:w+1], s.ring[v&7][1:w+1])
		} else {
			if inside(v - 1) {
				lift53Even(s.row(v - 1)[1:w+1], s.row(v - 2)[1:], s.row(v)[1:])
			}
			if inside(v - 2) {
				lift53Odd(s.row(v - 2)[1:w+1], s.row(v - 3)[1:], s.row(v - 1)[1:])
			}
		}
		s.ready = v - 1
	} else {
		if inside(v-5) && inside(v) {
			lift97(&s.ring, v, w)
		} else {
			for k, f := range lifting97 {
				if y := v - 1 - k; inside(y) {
					lift97Step(floats(s.row(y))[1:w+1], floats(s.row(y - 1))[1:], floats(s.row(y + 1))[1:], f)
				}
			}
		}
		s.ready = v - 3
	}
	if v >= s.y1 && s.ready >= s.y1-1 {
		s.ready = s.y1
	}
}

// across fetches one row's halves and interleaves them into dst.
func (s *synth) across(dst []int32, lows, highs source) {
	odd := s.x0 & 1 // whether the first sample is a high-pass one
	w := s.x1 - s.x0
	nl, nh := (w+1-odd)/2, (w+odd)/2
	lo, hi := lows.next(), highs.next()
	if w == 1 {
		if odd == 0 {
			dst[1] = lo[1]
		} else {
			dst[1] = hi[1]
		}
		s.single(dst, odd)
		return
	}
	edges := func(b []int32, n int) { b[0], b[n+1] = b[1], b[n] }
	if s.reversible {
		edges(hi, nh)
		lift53Even(lo[1:nl+1], hi[odd:], hi[odd+1:])
		edges(lo, nl)
		lift53Odd(hi[1:nh+1], lo[1-odd:], lo[2-odd:])
	} else {
		l, h := floats(lo), floats(hi)
		edges(hi, nh)
		lift97Step(l[1:nl+1], h[odd:], h[odd+1:], lifting97[0])
		edges(lo, nl)
		lift97Step(h[1:nh+1], l[1-odd:], l[2-odd:], lifting97[1])
		edges(hi, nh)
		lift97Step(l[1:nl+1], h[odd:], h[odd+1:], lifting97[2])
		edges(lo, nl)
		lift97Step(h[1:nh+1], l[1-odd:], l[2-odd:], lifting97[3])
	}
	interleave(dst[1:w+1], lo[1:nl+1], hi[1:nh+1], odd)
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

// lift97 does all four steps for the six rows up to v.
func lift97(ring *[8][]int32, v, w int) {
	r0, r1 := floats(ring[(v-5)&7])[1:w+1], floats(ring[(v-4)&7])[1:w+1]
	r2, r3 := floats(ring[(v-3)&7])[1:w+1], floats(ring[(v-2)&7])[1:w+1]
	r4, r5 := floats(ring[(v-1)&7])[1:w+1], floats(ring[v&7])[1:w+1]
	for i := lift97Wide(r0, r1, r2, r3, r4, r5); i < w; i++ {
		e4 := r4[i] + float32(lifting97[0]*(r3[i]+r5[i]))
		e3 := r3[i] + float32(lifting97[1]*(r2[i]+e4))
		e2 := r2[i] + float32(lifting97[2]*(r1[i]+e3))
		r1[i] += float32(lifting97[3] * (r0[i] + e2))
		r2[i], r3[i], r4[i] = e2, e3, e4
	}
}

// interleave merges low-pass and high-pass samples. With odd, the first is a high one.
func interleave(dst, lo, hi []int32, odd int) {
	if odd == 1 {
		lo, hi = hi, lo
	}
	n := len(dst) / 2
	a, b := lo[:n], hi[:n]
	for i := interleaveWide(dst, a, b); i < n; i++ {
		d := dst[2*i:][:2]
		d[0], d[1] = a[i], b[i]
	}
	if len(dst)&1 != 0 {
		dst[len(dst)-1] = lo[n]
	}
}
