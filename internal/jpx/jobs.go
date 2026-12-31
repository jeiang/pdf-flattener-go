package jpx

import "github.com/jeiang/pdf-flattener-go/internal/mq"

// job is a code-block to decode.
type job struct {
	t          *tile
	row        *blockRow // it is part of, or nil once it is decoded
	dst        []int32   // where it goes, with room for a multiple of four rows
	words      []int16   // or this
	stride     int       // of either
	w, h       int
	wide       bool // there is room for a multiple of 16 columns
	reversible bool
	orient     uint8
	style      uint8
	roi        uint
	first      int32 // piece of its data
	planes     int   // from the first coded one on
	below      int   // those that no pass is for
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
	if j.words != nil {
		return // it has a row of zeros
	}
	for y := range j.h {
		clear(j.dst[y*j.stride:][:j.w])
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

// work decodes code-blocks of the open tiles that are left, those first that the image needs
// first, for few rows to be in memory. It returns false if there are none.
func (r *Reader) work() bool {
	defer r.settle()
	enough, o := r.enough(), &r.dec.orders[r.n]
	for i := o.next.Load(); int(i) < len(o.rows) && r.size < enough; i++ {
		b := r.bands[o.rows[i].band]
		b.y = b.first(int(o.rows[i].row))
		if b.open(); r.take(&b, enough) {
			o.next.CompareAndSwap(i, i+1)
		}
	}
	r.d.decode(r.jobs)
	return len(r.jobs) > 0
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
	all, work := 0, 60*n // nanoseconds
	for i := range n {
		j := &r.jobs[at+i]
		b.describe(first+i, j)
		all += j.w * j.h
		work += j.w * j.h * j.passes
		switch {
		case j.passes > 0:
			r.size += j.w * j.h
		case j.words != nil:
			r.size += 1 + j.w*j.h>>4
		default:
			r.size += 1 + j.w*j.h>>1
		}
	}
	r.dec.left.Add(-int64(all))
	r.dec.im.cs.extra.Add(int64(work))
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
