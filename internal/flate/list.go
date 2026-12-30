package flate

import "github.com/jeiang/pdf-flattener-go/internal/pool"

// List is an image with two colors in the form that the encoder gives its rows: the bytes in
// which each one differs from the one above, or the first from itself a byte before. That is
// much less than the pixels of most scanned pages. The zero value has no rows.
type List struct {
	parts []Sparse // those that are complete
	scan  rowScanner
	n     int // bytes listed in the part that grows
	size  int // of that part
	rows  int
}

var positions pool.Of[uint32]

// Start makes it an empty list for rows of stride bytes.
func (l *List) Start(stride int) {
	l.Free()
	l.scan.stride = stride
}

// Free gives the memory back.
func (l *List) Free() {
	l.cut()
	for _, p := range l.parts {
		positions.Put(p.Pos)
		pool.Put(p.Val)
	}
	clear(l.parts)
	l.parts, l.rows = l.parts[:0], 0
}

// Memory returns how many bytes it takes.
func (l *List) Memory() int {
	n := cap(l.scan.pos)
	for _, p := range l.parts {
		n += cap(p.Pos)
	}
	return 5 * n
}

// Add appends count rows, which words has like those for Words, behind the one above them.
func (l *List) Add(words []uint64, step, count int) {
	r := &l.scan
	r.words, r.step = words, step
	y := 1
	if l.rows == 0 && count > 0 {
		r.begin(words[step : 2*step])
		l.room(r.stride + 1)
		l.n, l.size = r.scan(r.first, r.stride, tagSub, 0, 0), r.stride+1
		y = 2
	}
	l.rows += count
	for y <= count {
		if l.n > partLimit || l.size >= maxPart {
			l.cut()
		}
		l.room((count + 1 - y) * (r.stride + 1))
		n, done := r.scanMany(y*step, count+1-y, l.n, l.size)
		l.n = n
		l.size += done * (r.stride + 1)
		y += done
	}
	r.words = nil
}

// cut ends the part that grows.
func (l *List) cut() {
	r := &l.scan
	if r.pos != nil {
		l.parts = append(l.parts, Sparse{Pos: r.pos[:l.n], Val: r.val[:l.n], Size: l.size})
	}
	r.pos, r.val, l.n, l.size = nil, nil, 0, 0
}

// room makes room for n more bytes.
func (l *List) room(n int) {
	r := &l.scan
	need := l.n + n + slack
	if need <= len(r.pos) {
		return
	}
	need = max(need, min(2*len(r.pos), partLimit+n+slack))
	pos, val := positions.Get(need)[:need], pool.Get(need)[:need]
	copy(pos, r.pos[:l.n])
	copy(val, r.val[:l.n])
	if r.pos != nil {
		positions.Put(r.pos)
		pool.Put(r.val)
	}
	r.pos, r.val = pos, val
}

// part returns part i.
func (l *List) part(i int) Sparse {
	if i < len(l.parts) {
		return l.parts[i]
	}
	return Sparse{l.scan.pos[:l.n], l.scan.val[:l.n], l.size, true}
}

// Each calls f with the rows, as they were added.
func (l *List) Each(f func(row []uint64)) {
	stride := l.scan.stride
	row := make([]uint64, (stride+7)/8)
	subtract := func(x int, v uint8) {
		shift := 56 - x&7*8
		w := row[x>>3]
		row[x>>3] = w&^(0xff<<shift) | uint64(uint8(w>>shift)-v)<<shift
	}
	for i := 0; i <= len(l.parts) && l.rows > 0; i++ {
		p := l.part(i)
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
	i := -1
	return e.Sparse(dst, l.scan.stride+1, func() Sparse {
		i++
		return l.part(i)
	})
}
