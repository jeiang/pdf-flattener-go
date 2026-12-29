package jpx

import (
	"math"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
)

// SlabRows is the least number of rows in a slab. Next to so many, those that slabs have
// to transform along with their neighbors do not count.
const SlabRows = 128

// Decoding is an image being decoded. It consists of slabs, runs of rows that several
// readers can work on at the same time. What more than one of them needs is decoded once.
type Decoding struct {
	im     *Image
	form   Form
	height int // of strips
	rows   int // of slabs

	reading sync.Mutex
	read    int // tiles before this one have been read

	mu       sync.Mutex
	tiles    []*tile // nil for those that are not needed any more, or cannot be read
	finished []bool  // by slab
	low      int     // the first slab that is not finished
	gone     int     // rows of tiles that no slab needs any more
	damaged  bool
}

// blockRow is a row of code-blocks of one sub-band.
type blockRow struct {
	buf  []int32
	next atomic.Int32   // the block to decode next
	left atomic.Int32   // blocks that are not decoded yet
	done sync.WaitGroup // until there are none and the rows are complete
}

// blockRows has those that are not in use, by the binary logarithm of len(buf).
var blockRows [32]sync.Pool

// Open prepares the image for readers. Strips will have height rows, and slabs at least
// the given number.
func (im *Image) Open(form Form, height, rows int) *Decoding {
	return im.open(form, height, (max(rows, SlabRows)+height-1)/height*height)
}

func (im *Image) open(form Form, height, rows int) *Decoding {
	return &Decoding{
		im: im, form: form, height: height, rows: rows, finished: make([]bool, (im.Height+rows-1)/rows),
		tiles: make([]*tile, len(im.cs.tiles)), damaged: !im.cs.complete,
	}
}

// Slabs returns the number of slabs.
func (d *Decoding) Slabs() int { return len(d.finished) }

// Rows returns the most rows a slab has.
func (d *Decoding) Rows() int { return min(d.rows, d.im.Height) }

// Err returns ErrTruncated if some of what was read so far is missing or damaged.
func (d *Decoding) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.damaged {
		return ErrTruncated
	}
	return nil
}

// tile returns tile n, nil if it cannot be read. Tiles are read in order, so what limits
// their number does not depend on who comes first.
func (d *Decoding) tile(n int) *tile {
	d.reading.Lock()
	defer d.reading.Unlock()
	for ; d.read <= n; d.read++ {
		t, err := d.im.cs.read(d.read)
		d.mu.Lock()
		if err != nil {
			t = nil
		}
		d.tiles[d.read] = t
		d.damaged = d.damaged || t == nil || t.truncated
		d.mu.Unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tiles[n]
}

// blockRow returns row k of the code-blocks in b, which the caller has to help decode.
func (d *Decoding) blockRow(b *band, k, size, blocks int) *blockRow {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(b.rows) <= k {
		b.rows = append(b.rows, make([]*blockRow, k+1-len(b.rows))...)
	}
	if b.rows[k] != nil {
		return b.rows[k]
	}
	class := bits.Len(uint(size - 1))
	r, _ := blockRows[class].Get().(*blockRow)
	if r == nil {
		r = &blockRow{buf: make([]int32, 1<<class)}
	}
	r.next.Store(0)
	r.left.Store(int32(blocks))
	r.done.Add(1)
	b.rows[k] = r
	return r
}

// drop frees the rows of code-blocks in b before number k.
func (b *band) drop(k int) {
	for ; b.dropped < min(k, len(b.rows)); b.dropped++ {
		if r := b.rows[b.dropped]; r != nil {
			blockRows[bits.Len(uint(len(r.buf)-1))].Put(r)
			b.rows[b.dropped] = nil
		}
	}
}

// leave tells that slab i is through with the rows of code-blocks in b before number k,
// which no later slab needs.
func (d *Decoding) leave(i int, b *band, k int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.low == i {
		b.drop(k)
	}
}

// finish frees what only slab i and those before it needed.
func (d *Decoding) finish(i int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.finished[i] = true
	if i != d.low {
		return
	}
	for d.low < len(d.finished) && d.finished[d.low] {
		d.low++
	}
	im, cs := d.im, d.im.cs
	y, down := d.low*d.rows, cs.down
	if y < im.Height {
		down = im.tileRow(y)
	}
	for ; d.gone < down; d.gone++ {
		for n := d.gone * cs.across; n < (d.gone+1)*cs.across; n++ {
			if t := d.tiles[n]; t != nil {
				t.eachBand(func(_, _ int, b *band) { b.drop(len(b.rows)) })
				d.tiles[n] = nil
			}
		}
	}
	if down == cs.down || im.tileTop(down) == y {
		return
	}
	for _, t := range d.tiles[down*cs.across : (down+1)*cs.across] {
		if t == nil {
			continue
		}
		var list []reach
		t.eachBand(func(c, r int, b *band) {
			comp := &t.comps[c]
			if r == 0 {
				list = comp.reaches(list, im.compRow(c, comp, y))
			}
			b.drop(list[r].first(b)>>comp.res[r].cbh - b.y0>>comp.res[r].cbh)
		})
	}
}

// eachBand calls f with the number of the component and the resolution of every sub-band.
func (t *tile) eachBand(f func(c, r int, b *band)) {
	for c := range t.comps {
		comp := &t.comps[c]
		if comp.x0 >= comp.x1 || comp.y0 >= comp.y1 {
			continue
		}
		for r := range comp.res {
			for n := range comp.res[r].bands {
				f(c, r, &comp.res[r].bands[n])
			}
		}
	}
}

// reach says where a resolution begins to yield its rows from some row on: with row in,
// for which it takes the sub-bands that make it, those with low-pass and with high-pass
// rows, from the other two on.
type reach struct{ in, low, high int }

func (r *reach) first(b *band) int {
	if b.orient&2 != 0 {
		return r.high
	}
	return r.low
}

// reaches returns the reach of every resolution when the component is to yield the rows
// from the given one on.
func (c *tileComp) reaches(list []reach, from int) []reach {
	list = append(list[:0], make([]reach, len(c.res))...)
	margin := 4 // each lifting step looks at the next row
	if c.reversible {
		margin = 2
	}
	for r := c.levels; r > 0; r-- {
		in := max(c.res[r].y0, (from-margin)&^1)
		list[r] = reach{in, (in + 1) >> 1, in >> 1}
		from = list[r].low
	}
	list[0] = reach{from, from, 0}
	return list
}

// tileTop returns the first row of the image that is in row n of the tiles.
func (im *Image) tileTop(n int) int {
	cs := im.cs
	return ceilDiv(min(max(cs.ty0+n*cs.th, cs.y0), cs.y1), im.stepY) - ceilDiv(cs.y0, im.stepY)
}

// tileRow returns the row of tiles that row y of the image is in.
func (im *Image) tileRow(y int) int {
	return ((y+ceilDiv(im.cs.y0, im.stepY))*im.stepY - im.cs.ty0) / im.cs.th
}

// compRow returns the row of component i in a tile that is closest to row y of the image.
func (im *Image) compRow(i int, c *tileComp, y int) int {
	return min(max((y+ceilDiv(im.cs.y0, im.stepY))*im.stepY/im.Components[i].dy, c.y0), c.y1-1)
}

// Reader decodes slabs, one at a time.
type Reader struct {
	dec   *Decoding
	d     *decoder
	strip Strip
	lefts []int // first columns of the tiles, and of what would be right of them
	slab  int
	open  []*tile    // the open row of tiles, with nil for those that cannot be read
	comps [][]row    // their components
	rows  []row      // all of these
	bands []bandRows // and all their sub-bands
	synth []synth
	n     int // number of the open row, -1 for none
	y     int // row of the image the components have come to
	reach []reach
}

// Reader returns a new reader.
func (d *Decoding) Reader() *Reader {
	im, cs := d.im, d.im.cs
	r := &Reader{dec: d, d: decoders.Get().(*decoder), open: make([]*tile, cs.across), comps: make([][]row, cs.across), n: -1}
	r.strip.Stride = (im.Width + 7) &^ 7
	for range cs.comps {
		p := make([]int32, d.height*r.strip.Stride)
		r.strip.Planes, r.strip.Floats = append(r.strip.Planes, p), append(r.strip.Floats, floats(p))
	}
	for col := range cs.across + 1 {
		r.lefts = append(r.lefts, ceilDiv(min(max(cs.tx0+col*cs.tw, cs.x0), cs.x1), im.stepX)-ceilDiv(cs.x0, im.stepX))
	}
	return r
}

// Close ends the use of the reader.
func (r *Reader) Close() {
	decoders.Put(r.d)
	r.d = nil
}

// Slab calls emit with the strips of slab i. Going on with the next one is a bit faster
// than with another.
func (r *Reader) Slab(i int, emit func(*Strip)) {
	dec, im, s := r.dec, r.dec.im, &r.strip
	r.slab = i
	s.Y, s.Rows = i*dec.rows, 0
	bottom := min(s.Y+dec.rows, im.Height)
	for y := s.Y; y < bottom; {
		n := im.tileRow(y)
		end := min(bottom, im.tileTop(n+1))
		if n != r.n || y != r.y {
			r.begin(n, y)
		}
		r.share()
		for ; y < end; y++ {
			line := (y - s.Y) * s.Stride
			for col, rows := range r.comps {
				left, right := r.lefts[col], r.lefts[col+1]
				for c := range s.Planes {
					dst := s.Planes[c][line+left : line+right]
					if rows == nil || rows[c].src == nil {
						clear(dst)
						continue
					}
					im.stretch(dst, &rows[c], left, y, c)
				}
				if rows != nil {
					im.finish(dec.form, s, rows, line+left, right-left)
				}
			}
			if s.Rows++; s.Rows == dec.height {
				emit(s)
				s.Y += dec.height
				s.Rows = 0
			}
		}
		r.y = y
	}
	if s.Rows > 0 {
		emit(s)
	}
	dec.finish(i)
}

// begin prepares the tiles of row n to yield the rows of the image from y on.
func (r *Reader) begin(n, y int) {
	r.n, r.d.used = n, 0
	im := r.dec.im
	rows, bands, steps := 0, 0, 0
	for col := range r.open {
		t := r.dec.tile(n*len(r.open) + col)
		r.open[col] = t
		if t == nil {
			continue
		}
		rows += len(t.comps)
		for i := range t.comps {
			bands += 1 + 3*t.comps[i].levels
			steps += t.comps[i].levels
		}
	}
	// Sources point into these, which must not grow after that.
	r.rows, r.bands, r.synth = slices.Grow(r.rows[:0], rows), slices.Grow(r.bands[:0], bands), slices.Grow(r.synth[:0], steps)
	for col, t := range r.open {
		if t == nil {
			r.comps[col] = nil
			continue
		}
		at := len(r.rows)
		for i := range t.comps {
			c := &t.comps[i]
			if c.x0 >= c.x1 || c.y0 >= c.y1 {
				r.rows = append(r.rows, row{})
				continue
			}
			from := im.compRow(i, c, y)
			r.rows = append(r.rows, row{src: r.source(t, i, from), y: from - 1, c: c})
		}
		r.comps[col] = r.rows[at:]
	}
}

// source returns what yields the rows of component i from the given one on.
func (r *Reader) source(t *tile, i, from int) (src source) {
	c := &t.comps[i]
	r.reach = c.reaches(r.reach, from)
	for k := range c.res {
		res := &c.res[k]
		out, low := from, half{n: res.x1 - res.x0} // what the next resolution takes of this one
		if k < c.levels {
			next := &c.res[k+1]
			out, low = r.reach[k+1].low, newHalf(next.x0, next.x1, 0)
		}
		var bands [3]source
		for n := range res.bands {
			b := &res.bands[n]
			at, columns := r.reach[k].first(b), low
			if k > 0 {
				columns = newHalf(res.x0, res.x1, int(b.orient&1))
			}
			r.bands = append(r.bands, bandRows{
				r: r, t: t, comp: i, level: k, n: n, stride: (columns.n + tail + 15) &^ 15, half: columns, y: at, end: at,
			})
			bands[n] = &r.bands[len(r.bands)-1]
		}
		if k == 0 {
			src = bands[0]
			continue
		}
		r.synth = append(r.synth, synth{
			low: [2]source{src, bands[1]}, high: [2]source{bands[0], bands[2]}, half: low, reversible: c.reversible,
			x0: res.x0, x1: res.x1, y1: res.y1, out: out,
		})
		s := &r.synth[len(r.synth)-1]
		s.start(r.reach[k].in, r.d)
		src = s
	}
	return src
}

// share finds out which rows of the sub-bands the next slab needs, too.
func (r *Reader) share() {
	im := r.dec.im
	end := (r.slab + 1) * r.dec.rows
	last := im.tileTop(r.n+1) <= end
	for i := range r.bands {
		b := &r.bands[i]
		if last {
			b.after = math.MaxInt
			continue
		}
		c := &b.t.comps[b.comp]
		if b.level == 0 {
			r.reach = c.reaches(r.reach, im.compRow(b.comp, c, end))
		}
		b.after = r.reach[b.level].first(&c.res[b.level].bands[b.n])
	}
}
