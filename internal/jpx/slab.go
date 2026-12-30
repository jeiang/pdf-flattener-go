package jpx

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// Decoding is an image being decoded. It consists of slabs, runs of rows that several
// readers can work on at the same time. What more than one of them needs is decoded once.
type Decoding struct {
	im     *Image
	form   Form
	height int // of strips
	rows   int // of slabs
	skew   int // so many rows more in the first one

	tiles    []slot
	finished []atomic.Bool // by slab
	low      atomic.Int64  // the first slab that is not finished
	damaged  atomic.Bool
	orders   []order      // by row of tiles
	left     atomic.Int64 // samples whose code-blocks nobody has taken yet
	readers  atomic.Int64

	mu   sync.Mutex // held by who frees memory
	gone int        // rows of tiles that no slab needs any more
}

// slot is the place of a tile.
type slot struct {
	taken, ready atomic.Bool
	t            atomic.Pointer[tile] // nil if it cannot be read, or is not needed any more
}

// order has the rows of code-blocks in a row of tiles, those first that the image needs first.
type order struct {
	once sync.Once
	rows []place
	next atomic.Int64 // in those before it, no code-block is left to decode
}

// place is a row of code-blocks, by the number of its sub-band among those of a reader.
type place struct{ band, row int32 }

// blockRow is a row of code-blocks of one sub-band. If all their coefficients are small enough,
// each code-block has its own in 16 bits, which takes much less memory.
type blockRow struct {
	buf    []int32 // or nil
	stride int
	words  []int16 // what there is instead
	cells  []cell
	rows   int
	half   half
	next   atomic.Int32 // the block to decode next
	left   atomic.Int32 // blocks that are not decoded yet
	ready  atomic.Bool  // there are none and the rows are complete
}

// cell is a code-block among the words of a blockRow.
type cell struct {
	at    int32 // its first word; those without data share a row of zeros
	pitch int32 // from one row to the next
	width int32
	step  float32 // to multiply the words with, if the transform is not reversible
}

// Rows without a block to decode: gone takes the place of those that are not needed any
// more, and blank of those that have no data, unless they are longer than zeros.
var (
	gone  = new(blockRow)
	blank = &blockRow{buf: zeros[:]}
	zeros [1 << 14]int32
)

func init() {
	gone.next.Store(math.MaxInt32)
	blank.next.Store(math.MaxInt32)
	blank.ready.Store(true)
}

// await returns once another reader has set ready. That takes most of them less time than
// it takes to stop a goroutine and to start it again.
func await(ready *atomic.Bool) {
	for n := 0; !ready.Load(); n++ {
		if n < 1000 {
			runtime.Gosched()
		} else {
			time.Sleep(50 * time.Microsecond)
		}
	}
}

// Open prepares the image for readers. Strips will have height rows, and slabs about
// the given number.
func (im *Image) Open(form Form, height, rows int) *Decoding {
	return im.open(form, height, max(1, (rows+height-1)/height)*height)
}

func (im *Image) open(form Form, height, rows int) *Decoding {
	d := &Decoding{im: im, form: form, height: height, rows: rows, tiles: make([]slot, len(im.cs.tiles)), orders: make([]order, im.cs.down)}
	if im.cs.down == 1 && rows%codeRows == 0 {
		d.skew = (skewed + height - 1) / height * height
	}
	d.finished = make([]atomic.Bool, max(1, (im.Height-d.skew+rows-1)/rows))
	d.damaged.Store(!im.cs.complete)
	for _, c := range im.Components {
		d.left.Add(int64(ceilDiv(im.cs.x1, c.dx)-ceilDiv(im.cs.x0, c.dx)) * int64(ceilDiv(im.cs.y1, c.dy)-ceilDiv(im.cs.y0, c.dy)))
	}
	return d
}

// Slabs returns the number of slabs.
func (d *Decoding) Slabs() int { return len(d.finished) }

// Rows returns the most rows a slab has.
func (d *Decoding) Rows() int { return min(d.rows+d.skew, d.im.Height) }

// A slab that begins where a row of code-blocks does also needs the end of the row before,
// which has to stay in memory for it. With the borders so many rows further down, that is not
// so in the largest three resolutions.
const (
	codeRows = 64 // of the usual code-blocks
	skewed   = 32
)

// top returns the first row of slab i, or the end of the image.
func (d *Decoding) top(i int) int {
	if i == 0 {
		return 0
	}
	return min(i*d.rows+d.skew, d.im.Height)
}

// Err returns ErrTruncated if some of what was read so far is missing or damaged.
func (d *Decoding) Err() error {
	if d.damaged.Load() {
		return ErrTruncated
	}
	return nil
}

// read reads tile n unless another reader does.
func (d *Decoding) read(n int) {
	s := &d.tiles[n]
	if s.taken.Swap(true) {
		return
	}
	defer s.ready.Store(true)
	t, err := d.im.cs.read(n)
	if err != nil {
		t = nil
	}
	if t == nil || t.truncated {
		d.damaged.Store(true)
	}
	s.t.Store(t)
}

// blockRow returns row k of the code-blocks in b, which v is at. The caller has to help
// decode them.
func (b *band) blockRow(k int, v *bandRows) *blockRow {
	if r := b.rows[k].Load(); r != nil {
		return r
	}
	if v.stride <= len(zeros) && v.empty() {
		if b.rows[k].CompareAndSwap(nil, blank) {
			v.r.dec.left.Add(-int64(b.x1-b.x0) * int64(v.end-v.top))
		}
		return b.rows[k].Load()
	}
	r := &blockRow{rows: v.end - v.top, stride: v.stride, half: v.half}
	r.left.Store(int32(v.blocks))
	if !v.small(r) {
		r.buf = pool.Of[int32](v.stride * ((r.rows + 3) &^ 3))
		r.buf = r.buf[:cap(r.buf)]
	}
	if !b.rows[k].CompareAndSwap(nil, r) {
		r.free()
		return b.rows[k].Load()
	}
	return r
}

func (r *blockRow) free() {
	pool.Put(r.buf)
	pool.Put(r.words)
}

// fits tells whether coefficients fit in 16 bits, next to the sign and the bit that puts a value
// in the middle of its interval.
func fits(reversible bool, planes, below int) bool {
	if reversible {
		below = 0
	}
	return planes-below <= 14
}

// small makes room for the rows from top to end in 16 bits, if all their coefficients fit.
func (b *bandRows) small(r *blockRow) bool {
	c := &b.t.comps[b.comp]
	if c.roi != 0 || b.res.cbw < 4 {
		return false
	}
	cells, size := make([]cell, b.blocks), 1<<b.res.cbw
	for i := range cells {
		q, x0, x1 := b.block(i)
		passes, planes, below := b.coded(q)
		if !fits(c.reversible, planes, below) {
			return false
		}
		cells[i].width = int32(x1 - x0)
		if passes > 0 {
			cells[i].at, cells[i].pitch = int32(size), int32((x1-x0+15)&^15)
			cells[i].step = b.band.step * 0.5 * float32(uint64(1)<<below)
			size += int(cells[i].pitch) * ((r.rows + 3) &^ 3)
		}
	}
	if size > math.MaxInt32 {
		return false
	}
	r.words, r.cells = pool.Of[int16](size), cells
	r.words = r.words[:cap(r.words)]
	clear(r.words[:1<<b.res.cbw])
	return true
}

// decoded counts a code-block. After the last one, the rows are complete.
func (r *blockRow) decoded() {
	if r.left.Add(-1) > 0 {
		return
	}
	if r.buf != nil {
		for y := range r.rows {
			r.half.extend(r.buf[y*r.stride:])
		}
	}
	r.ready.Store(true)
}

// drop frees the rows of code-blocks in b before number k.
func (b *band) drop(k int) {
	for ; b.dropped < min(k, len(b.rows)); b.dropped++ {
		switch r := b.rows[b.dropped].Swap(gone); {
		case r == nil || r == blank:
		case r.ready.Load():
			r.free()
		default:
			b.busy = true
		}
	}
}

// leave tells that slab i is through with the rows of code-blocks in b before number k,
// which no later slab needs.
func (d *Decoding) leave(i int, b *band, k int) {
	if int(d.low.Load()) == i && d.mu.TryLock() {
		b.drop(k)
		d.mu.Unlock()
	}
}

// finish ends slab i.
func (d *Decoding) finish(i int) {
	d.finished[i].Store(true)
	done := func() bool {
		low := int(d.low.Load())
		return low < len(d.finished) && d.finished[low].Load()
	}
	if !done() {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if done() {
		for done() {
			d.low.Add(1)
		}
		d.free()
	}
}

// free frees what only finished slabs needed.
func (d *Decoding) free() {
	im, cs := d.im, d.im.cs
	low := int(d.low.Load())
	y, down := d.top(low), cs.down
	if y < im.Height {
		down = im.tileRow(y)
	}
	for ; d.gone < down; d.gone++ {
		for n := d.gone * cs.across; n < (d.gone+1)*cs.across; n++ {
			if t := d.tiles[n].t.Swap(nil); t != nil {
				busy := false
				t.eachBand(func(_, _ int, b *band) {
					b.drop(len(b.rows))
					busy = busy || b.busy
				})
				if t.over = !busy; t.over && t.helpers == 0 {
					t.recycle()
				}
			}
		}
	}
	if down == cs.down || im.tileTop(down) == y {
		return
	}
	for n := down * cs.across; n < (down+1)*cs.across; n++ {
		t := d.tiles[n].t.Load()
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
	for r := c.levels; r > 0; r-- {
		in := max(c.res[r].y0, (from-c.margin())&^1)
		list[r] = reach{in, (in + 1) >> 1, in >> 1}
		from = list[r].low
	}
	list[0] = reach{from, from, 0}
	return list
}

// margin returns the number of lifting steps, of which each looks at the next row.
func (c *tileComp) margin() int {
	if c.reversible {
		return 2
	}
	return 4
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
	d     decoder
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
	jobs  []job
	size  int // samples in the jobs, of which empty ones count less
}

var readers = sync.Pool{New: func() any { return new(Reader) }}

// Reader returns a new reader.
func (d *Decoding) Reader() *Reader {
	im, cs := d.im, d.im.cs
	r := readers.Get().(*Reader)
	r.dec, r.n = d, -1
	d.readers.Add(1)
	r.open, r.comps, r.lefts = grow(r.open, cs.across), grow(r.comps, cs.across), r.lefts[:0]
	r.strip = Strip{Stride: (im.Width + 7) &^ 7, Planes: r.strip.Planes[:0], Floats: r.strip.Floats[:0]}
	for range cs.comps {
		p := pool.Of[int32](d.height * r.strip.Stride)[:d.height*r.strip.Stride]
		r.strip.Planes, r.strip.Floats = append(r.strip.Planes, p), append(r.strip.Floats, floats(p))
	}
	for col := range cs.across + 1 {
		r.lefts = append(r.lefts, ceilDiv(min(max(cs.tx0+col*cs.tw, cs.x0), cs.x1), im.stepX)-ceilDiv(cs.x0, im.stepX))
	}
	return r
}

// Close ends the use of the reader and of its strips.
func (r *Reader) Close() {
	r.dec.readers.Add(-1)
	r.d.slab.Free()
	for _, p := range r.strip.Planes {
		pool.Put(p)
	}
	// What is kept must not hold on to tiles.
	clear(r.open)
	clear(r.comps)
	clear(r.rows[:cap(r.rows)])
	clear(r.bands[:cap(r.bands)])
	clear(r.synth[:cap(r.synth)])
	clear(r.jobs[:cap(r.jobs)])
	clear(r.strip.Planes)
	clear(r.strip.Floats)
	r.dec = nil
	if cap(r.bands)*int(unsafe.Sizeof(bandRows{})) <= keptBytes {
		readers.Put(r)
	}
}

// Slab calls emit with the strips of slab i. Going on with the next one is a bit faster
// than with another.
func (r *Reader) Slab(i int, emit func(*Strip)) {
	dec, im, s := r.dec, r.dec.im, &r.strip
	r.slab = i
	s.Y, s.Rows = dec.top(i), 0
	bottom := dec.top(i + 1)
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

// Help decodes code-blocks for the slabs that other readers are at, once there is none
// left to begin with. It returns when each code-block has been taken.
func (r *Reader) Help() {
	d := r.dec
	defer r.settle()
	enough := r.enough()
	for n := range d.tiles {
		d.read(n)
		await(&d.tiles[n].ready)
		d.mu.Lock()
		t := d.tiles[n].t.Load()
		if t != nil {
			t.helpers++
		}
		d.mu.Unlock()
		if t == nil {
			continue
		}
		t.eachBand(func(c, level int, bd *band) {
			b := r.band(t, c, level, bd, bd.y0)
			for k := range bd.rows {
				b.y = b.first(k)
				for {
					if row := bd.rows[k].Load(); row != nil && int(row.next.Load()) >= b.blocks {
						break
					}
					d.mu.Lock() // for nobody to free the row before one of its code-blocks is taken
					b.open()
					first, count := b.claim(enough - r.size)
					d.mu.Unlock()
					if count == 0 {
						break
					}
					if r.add(&b, first, count); r.size >= enough {
						r.d.decode(r.jobs)
						r.settle()
						enough = r.enough()
					}
				}
			}
		})
		d.mu.Lock()
		if t.helpers--; t.over && t.helpers == 0 {
			t.recycle()
		}
		d.mu.Unlock()
	}
	r.d.decode(r.jobs)
}

// begin prepares the tiles of row n to yield the rows of the image from y on.
func (r *Reader) begin(n, y int) {
	r.d.slab.Free()
	r.n = n
	im := r.dec.im
	tiles := r.dec.tiles[n*len(r.open):]
	for col := range r.open {
		r.dec.read(n*len(r.open) + col)
	}
	rows, bands, steps := 0, 0, 0
	for col := range r.open {
		await(&tiles[col].ready)
		t := tiles[col].t.Load()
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
	o := &r.dec.orders[n]
	o.once.Do(func() { o.rows = r.order() })
}

// order returns the rows of code-blocks in the open tiles, those first that the image needs
// first.
func (r *Reader) order() []place {
	var places []place
	var keys []uint64 // the row of the reference grid that needs each of them, and its number
	for i := range r.bands {
		b := &r.bands[i]
		c := &b.t.comps[b.comp]
		half := c.levels + 1 - max(b.level, 1) // so many times
		for k := range b.band.rows {
			y := b.first(k)<<half - c.margin()*(1<<half-1)
			keys = append(keys, uint64(max(y, c.y0)*r.dec.im.Components[b.comp].dy)<<32|uint64(len(places)))
			places = append(places, place{int32(i), int32(k)})
		}
	}
	slices.Sort(keys)
	sorted := make([]place, len(places))
	for i, k := range keys {
		sorted[i] = places[uint32(k)]
	}
	return sorted
}

// band returns what yields the rows of a sub-band from the given one on.
func (r *Reader) band(t *tile, comp, level int, bd *band, from int) bandRows {
	c := &t.comps[comp]
	res := &c.res[level]
	columns := half{n: bd.x1 - bd.x0}
	if c.levels > 0 {
		out := &c.res[max(level, 1)]
		columns = newHalf(out.x0, out.x1, int(bd.orient&1))
	}
	return bandRows{
		r: r, t: t, comp: comp, level: level, res: res, band: bd, blocks: bd.x1>>res.cbw - bd.x0>>res.cbw + 1,
		stride: (columns.n + tail + 15) &^ 15, half: columns, y: from, end: from,
	}
}

// source returns what yields the rows of component i from the given one on.
func (r *Reader) source(t *tile, i, from int) (src source) {
	c := &t.comps[i]
	r.reach = c.reaches(r.reach, from)
	var lines [2][]int32 // for rows of low-pass columns, and of high-pass ones
	if n := (c.x1 - c.x0 + tail + 15) &^ 15; c.levels == 0 {
		lines[0] = r.d.ints(n)
	} else {
		n = ((c.x1-c.x0+1)/2 + tail + 15) &^ 15
		lines = [2][]int32{r.d.ints(n), r.d.ints(n)}
	}
	for k := range c.res {
		res := &c.res[k]
		out, low := from, half{n: res.x1 - res.x0} // what the next resolution takes of this one
		if k < c.levels {
			next := &c.res[k+1]
			out, low = r.reach[k+1].low, newHalf(next.x0, next.x1, 0)
		}
		var bands [3]source
		for n := range res.bands {
			b := r.band(t, i, k, &res.bands[n], r.reach[k].first(&res.bands[n]))
			b.line = lines[b.band.orient&1][:b.stride]
			r.bands = append(r.bands, b)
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
		s.start(r.reach[k].in, &r.d)
		src = s
	}
	return src
}

// share finds out which rows of the sub-bands the next slab needs, too, and which is the last
// one that this slab does.
func (r *Reader) share() {
	im := r.dec.im
	end := r.dec.top(r.slab + 1)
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
		b.after = r.reach[b.level].first(b.band)
	}
	steps := r.synth
	for _, t := range r.open {
		if t == nil {
			continue
		}
		for i := range t.comps {
			c := &t.comps[i]
			if c.x0 >= c.x1 || c.y0 >= c.y1 {
				continue
			}
			row := im.compRow(i, c, end-1)
			for k := c.levels; k > 0; k-- {
				row = min((row+c.margin())|1, c.res[k].y1-1)
				steps[k-1].last = row
				row >>= 1
			}
			steps = steps[c.levels:]
		}
	}
}
