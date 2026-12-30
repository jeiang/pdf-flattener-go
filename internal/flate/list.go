package flate

import (
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

const (
	// WidestList is how many bytes a row of a List has at most.
	WidestList = 1<<16 - 2

	runSize = 1 << 12 // bytes listed in a listRun
)

// List is an image with two colors in the form that the encoder gives its rows: the bytes in
// which each one differs from the one above, or the first from itself a byte before. That is
// much less than the pixels of most scanned pages. The zero value has no rows.
type List struct {
	stride int
	rows   int
	last   uint32     // position of the last byte
	parts  []listPart // the last one grows
	runs   []listRun  // of all parts, full except for the last one
}

// listPart is what the encoder gets at a time: some of the listed bytes, and how many bytes of
// the image these stand for.
type listPart struct{ n, size int }

// listRun has the values of some bytes, and the way to each from the one before it, which
// may be the last one of the run before. In each part, positions start anew.
type listRun struct {
	ways []uint16
	vals []uint8
}

// scanners have the memory for a few rows.
var scanners = sync.Pool{New: func() any { return new(rowScanner) }}

// Start makes it an empty list for rows of stride bytes.
func (l *List) Start(stride int) {
	l.Free()
	l.stride = stride
}

// Free gives the memory back.
func (l *List) Free() {
	for _, r := range l.runs {
		pool.Put(r.ways)
		pool.Put(r.vals)
	}
	clear(l.runs)
	l.runs, l.parts, l.rows, l.last = l.runs[:0], l.parts[:0], 0, 0
}

// Memory returns how many bytes it takes.
func (l *List) Memory() int { return 3 * runSize * len(l.runs) }

// Add appends count rows, which words has like those for Words, behind the one above them.
func (l *List) Add(words []uint64, step, count int) {
	r, width, y := scanners.Get().(*rowScanner), l.stride+1, 1
	r.words, r.step, r.stride = words, step, l.stride
	if l.rows == 0 && count > 0 {
		l.parts = append(l.parts, listPart{})
		r.begin(words[step : 2*step])
		r.room(width)
		l.put(r.pos[:r.scan(r.first, r.stride, tagSub, 0, 0)], r.val, width)
		y = 2
	}
	l.rows += count
	for y <= count {
		p := &l.parts[len(l.parts)-1]
		if p.n > partLimit || p.size >= maxPart {
			l.parts, l.last = append(l.parts, listPart{}), 0
			continue
		}
		many := count + 1 - y
		if p.n+many*width > partLimit {
			many = 1 // the row that goes beyond the limit is the last one of its part
		}
		r.room(many * width)
		n, done := r.scanMany(y*step, many, 0, p.size)
		l.put(r.pos[:n], r.val, done*width)
		y += done
	}
	r.words = nil
	scanners.Put(r)
}

// room makes room for n bytes, but keeps none.
func (r *rowScanner) room(n int) {
	if n += slack; n > len(r.pos) {
		r.pos, r.val = make([]uint32, n), make([]uint8, n)
	}
}

// put appends bytes to the last part, which so many of the image become.
func (l *List) put(pos []uint32, val []uint8, size int) {
	p := &l.parts[len(l.parts)-1]
	p.n += len(pos)
	p.size += size
	for len(pos) > 0 {
		last := len(l.runs) - 1
		if last < 0 || len(l.runs[last].ways) == runSize {
			l.runs = append(l.runs, listRun{pool.Of[uint16](runSize), pool.Get(runSize)})
			last++
		}
		r := &l.runs[last]
		at := len(r.ways)
		n := min(len(pos), runSize-at)
		r.ways, r.vals = r.ways[:at+n], append(r.vals, val[:n]...)
		before := l.last
		for i, v := range pos[:n] {
			r.ways[at+i] = uint16(v - before)
			before = v
		}
		l.last = before
		pos, val = pos[n:], val[n:]
	}
}

// listReader returns the parts of a list one after another, each in the same memory.
type listReader struct {
	l     *List
	pos   []uint32
	val   []uint8
	i     int // the next part
	first int // number of its first byte
}

func (l *List) reader() listReader {
	most := 0
	for _, p := range l.parts {
		most = max(most, p.n)
	}
	return listReader{l: l, pos: pool.Of[uint32](most)[:most], val: pool.Get(most)[:most]}
}

func (r *listReader) free() {
	pool.Put(r.pos)
	pool.Put(r.val)
}

func (r *listReader) next() Sparse {
	l, p := r.l, r.l.parts[r.i]
	pos, val := r.pos[:p.n], r.val[:p.n]
	at := uint32(0)
	for n := 0; n < p.n; {
		run, from := &l.runs[(r.first+n)/runSize], (r.first+n)%runSize
		ways := run.ways[from:min(from+p.n-n, runSize)]
		copy(val[n:], run.vals[from:][:len(ways)])
		to := pos[n:][:len(ways)]
		for i, way := range ways {
			at += uint32(way)
			to[i] = at
		}
		n += len(ways)
	}
	r.i++
	r.first += p.n
	return Sparse{pos, val, p.size, r.i == len(l.parts)}
}

// Each calls f with the rows, as they were added.
func (l *List) Each(f func(row []uint64)) {
	stride := l.stride
	row := make([]uint64, (stride+7)/8)
	subtract := func(x int, v uint8) {
		shift := 56 - x&7*8
		w := row[x>>3]
		row[x>>3] = w&^(0xff<<shift) | uint64(uint8(w>>shift)-v)<<shift
	}
	r := l.reader()
	defer r.free()
	for range l.parts {
		p := r.next()
		k := 0
		for at := 0; at < p.Size; at += stride + 1 {
			tag := p.Val[k]
			for k++; k < len(p.Pos) && int(p.Pos[k]) <= at+stride; k++ {
				subtract(int(p.Pos[k])-at-1, p.Val[k])
			}
			if tag == tagSub {
				left := uint8(0xff)
				for x := range stride {
					subtract(x, -left)
					left = uint8(row[x>>3] >> (56 - x&7*8))
				}
			}
			f(row)
		}
	}
}

// List is like Words for the rows of a list, of which there has to be one.
func (e *Encoder) List(dst []byte, l *List) (out []byte, ok bool) {
	r := l.reader()
	defer r.free()
	return e.Sparse(dst, l.stride+1, r.next)
}
