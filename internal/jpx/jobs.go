package jpx

import "github.com/jeiang/pdf-flattener-go/internal/mq"

// job is a code-block to decode.
type job struct {
	t          *tile
	row        *blockRow // it is part of, or nil once it is decoded
	dst        []int32   // where it goes, with room for a multiple of four rows
	w, h       int
	wide       bool // there is room for a multiple of 16 columns
	reversible bool
	orient     uint8
	style      uint8
	roi        uint
	first      int32 // piece of its data
	planes     int   // from the first coded one on
	passes     int   // none if it is empty
	step       float32
}

// done tells the row that the code-block is decoded.
func (j *job) done() {
	if r := j.row; r != nil {
		j.row = nil
		r.decoded()
	}
}

// clear is for an empty code-block.
func (j *job) clear() {
	for y := range j.h {
		clear(j.dst[y*j.row.stride:][:j.w])
	}
}

// Limits of the samples that a reader takes code-blocks for at once
const (
	leastWork = 1 << 14
	mostWork  = 1 << 18
)

// enough returns how many samples the reader should take code-blocks for before it decodes
// them. Many at once are faster, but when several readers are about to be done with the
// image, those with none left have to wait for the others.
func (r *Reader) enough() int {
	if !useLanes() {
		return 1
	}
	left, n := r.dec.left.Load(), r.dec.readers.Load()
	switch {
	case n > 1:
		return int(max(leastWork, min(mostWork, left/(2*n))))
	case left < mostWork*3/2:
		return mostWork * 3 / 2 // what is left after a batch would be a small one
	}
	return mostWork
}

// work decodes code-blocks that are left: those of b.cur, then others that will be needed.
// It returns false if there are none.
func (r *Reader) work(b *bandRows) bool {
	defer r.settle()
	enough := r.enough()
	if r.take(b, enough) {
		r.look(enough)
	}
	r.d.decode(r.jobs)
	return len(r.jobs) > 0
}

// place is how far a reader has come with looking for code-blocks: all those are taken that
// slabs before this one need, and this one in the sub-bands before the given one, and in that
// one before row y.
type place struct{ slab, band, y int }

// look adds jobs until they are enough, first for the rest of the slab, then for those that
// no reader has begun with.
func (r *Reader) look(enough int) {
	im, d, at := r.dec.im, r.dec, &r.ahead
	for at.slab*d.rows < min(im.Height, im.tileTop(r.n+1)) {
		for ; at.band < len(r.bands); at.band, at.y = at.band+1, 0 {
			b := r.bands[at.band]
			until := b.until
			if at.slab != r.slab {
				until = b.needs((at.slab+1)*d.rows - 1)
			}
			for b.y = max(b.end, at.y); b.y < until; b.y = b.end {
				if b.open(); !r.take(&b, enough) {
					return
				}
				at.y = b.end
			}
		}
		*at = place{slab: max(at.slab, int(d.begun.Load())) + 1}
	}
}

// take adds code-blocks of b.cur to the jobs until they are enough. It returns true if none
// is left.
func (r *Reader) take(b *bandRows, enough int) bool {
	for r.size < enough {
		first, n := b.claim(enough - r.size)
		if n == 0 {
			return true
		}
		r.add(b, first, n)
	}
	return false
}

// add adds n code-blocks of b.cur to the jobs.
func (r *Reader) add(b *bandRows, first, n int) {
	at := len(r.jobs)
	for range n {
		r.jobs = append(r.jobs, job{row: b.cur}) // all of them, for settle to know
	}
	all := 0
	for i := range n {
		j := &r.jobs[at+i]
		b.describe(first+i, j)
		all += j.w * j.h
		if j.passes > 0 {
			r.size += j.w * j.h
		} else {
			r.size += 1 + j.w*j.h>>3
		}
	}
	r.dec.left.Add(-int64(all))
}

// settle ends a round of jobs. After a panic, it tells the rows of what was not done, for
// other readers not to wait for it.
func (r *Reader) settle() {
	for i := range r.jobs {
		r.jobs[i].done()
	}
	r.jobs, r.size = r.jobs[:0], 0
}

// maxSegment is more than the bytes a code-block can need: it has at most 4096 coefficients
// with 30 bit planes, and a coefficient takes no more than four symbols of 15 bits in each
// of these.
const maxSegment = 1 << 20

// segment appends the bits of a codeword segment to dst, as mq.Bits does. Its data is in the
// pieces from number at on, up to the one that makes its passes as many as limit. The next
// piece is returned, too, and the number of passes.
func (t *tile) segment(dst []byte, at int32, limit int) (data []byte, next int32, passes int) {
	var b mq.Bits
	b.Start(dst)
	size := 0
	for ; at >= 0 && passes < limit; at = t.pieces[at].next {
		p := &t.pieces[at]
		passes += int(p.passes)
		n := min(int(p.size), maxSegment-size)
		b.Add(t.data[p.pos:][:n])
		size += n
	}
	return b.End(), at, passes
}
