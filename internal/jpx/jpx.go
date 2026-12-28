// Package jpx decodes JPEG 2000 images (ITU-T T.800) the way PDF embeds them.
package jpx

import (
	"math"
	"sync"
)

// Image is a parsed JPEG 2000 image whose samples are still encoded.
type Image struct {
	Width, Height int
	Components    []Component
	Color         Color
	cs            *codestream
	stepX, stepY  int // distance of pixels on the reference grid
}

// rowCost is what a row costs beyond its samples, in samples.
const rowCost = 64

// Parse reads everything but the samples of data. Images are refused if decoding
// takes the work of more than limit samples.
func Parse(data []byte, limit int) (*Image, error) {
	im := &Image{}
	code := im.Color.boxes(data)
	cs, rest, err := parseMain(code)
	if err != nil {
		return nil, err
	}
	cs.index(rest)
	im.cs, im.Components = cs, cs.comps
	im.stepX, im.stepY = cs.comps[0].dx, cs.comps[0].dy
	for _, c := range cs.comps {
		im.stepX, im.stepY = min(im.stepX, c.dx), min(im.stepY, c.dy)
	}
	im.Width = ceilDiv(cs.x1, im.stepX) - ceilDiv(cs.x0, im.stepX)
	im.Height = ceilDiv(cs.y1, im.stepY) - ceilDiv(cs.y0, im.stepY)
	if im.Width <= 0 || im.Height <= 0 {
		return nil, ErrFormat
	}
	if im.Width+rowCost > limit/len(cs.comps)/im.Height {
		return nil, ErrTooLarge
	}
	return im, nil
}

// Form selects what Decode delivers.
type Form int

const (
	// Samples are integers from zero up; those of signed components are moved there.
	Samples Form = iota
	// Centered are float32 values around zero on the scale of eight-bit samples.
	Centered
	// Luma is like Centered, with the first three components as Y, Cb, and Cr.
	Luma
)

// Strip is a number of full rows of an image.
type Strip struct {
	Y, Rows int
	Stride  int         // a multiple of eight
	Planes  [][]int32   // samples of each component
	Floats  [][]float32 // the same memory as float32
}

// decoder holds the memory of one decoding.
type decoder struct {
	t1   coder
	join []byte  // a segment that came in several pieces
	slab []int32 // what ints hands out
	used int
}

var decoders = sync.Pool{New: func() any { return new(decoder) }}

// ints returns n values, which are not cleared.
func (d *decoder) ints(n int) []int32 {
	if d.used+n > len(d.slab) {
		d.slab = make([]int32, max(n, 2*len(d.slab), 1<<16))
		d.used = 0
	}
	b := d.slab[d.used : d.used+n : d.used+n]
	d.used += n
	return b
}

// block decodes one code-block into dst.
func (d *decoder) block(t *tile, c *tileComp, b *band, q *block, dst []int32, stride, w, h int) {
	planes := b.planes + c.roi - int(q.missing)
	if planes <= 0 || planes > maxPlanes {
		return
	}
	d.t1.begin(w, h, b.orient, c.style)
	at := q.first
	d.t1.decode(c.style, planes, func(limit int) ([]byte, int) {
		var data []byte
		n, joined := 0, false
		for at >= 0 && n < limit {
			p := &t.pieces[at]
			at = p.next
			part := t.data[p.pos : p.pos+p.size]
			switch {
			case n == 0:
				data = part
			case !joined:
				d.join = append(append(d.join[:0], data...), part...)
				joined = true
			default:
				d.join = append(d.join, part...)
			}
			if joined {
				data = d.join
			}
			n += int(p.passes)
		}
		return data, n
	})
	if c.roi > 0 {
		d.t1.unshift(uint(c.roi))
	}
	if c.reversible {
		d.t1.putInts(dst, stride)
	} else {
		d.t1.putFloats(floats(dst), stride, b.step)
	}
}

// read parses tile number n up to its code-blocks.
func (cs *codestream) read(n int) (*tile, error) {
	parts := &cs.tiles[n]
	if t := parts.read; t != nil {
		parts.read = nil
		return t, nil
	}
	p, headers, err := cs.tileParams(parts)
	if err != nil {
		return nil, err
	}
	t, err := cs.layout(n, p)
	if err != nil {
		return nil, err
	}
	switch len(parts.bodies) {
	case 0:
	case 1:
		t.data = parts.bodies[0]
	default:
		for _, b := range parts.bodies {
			t.data = append(t.data, b...)
		}
	}
	if uint64(len(t.data)) > math.MaxUint32 {
		return nil, ErrTooLarge
	}
	return t, t.packets(cs, headers)
}

// open prepares tile number n and the rows of its components.
func (d *decoder) open(cs *codestream, n int) (*tile, []row, error) {
	t, err := cs.read(n)
	if err != nil {
		return nil, nil, err
	}
	rows := make([]row, len(t.comps))
	for i := range t.comps {
		c := &t.comps[i]
		if c.x0 >= c.x1 || c.y0 >= c.y1 {
			continue
		}
		var src source
		for r := range c.res {
			res := &c.res[r]
			var bands [3]source
			for n := range res.bands {
				b := &res.bands[n]
				stride := (b.x1 - b.x0 + 2 + 15) &^ 15
				bands[n] = &bandRows{
					d: d, t: t, c: c, res: res, n: n,
					buf: d.ints(stride * (min(b.y1-b.y0, 1<<res.cbh))), stride: stride, y: b.y0, end: b.y0,
				}
			}
			if r == 0 {
				src = bands[0]
			} else {
				src = newSynth(res, c.reversible, src, bands[0], bands[1], bands[2], d)
			}
		}
		rows[i] = row{src: src, y: c.y0 - 1, c: c}
	}
	return t, rows, nil
}

// row is one component of an open tile: a source of rows and the current one.
type row struct {
	src  source
	data []int32 // without the border
	y    int     // number of data, in the component's own coordinates
	c    *tileComp
}

// advance moves to row y, or the nearest there is.
func (r *row) advance(y int) {
	for y = min(max(y, r.c.y0), r.c.y1-1); r.y < y; r.y++ {
		b := r.src.next()
		r.data = b[1 : 1+r.c.x1-r.c.x0]
	}
}

// Decode calls emit with the image from top to bottom, in strips of the given number
// of rows. If part of the image cannot be decoded, the rest is still delivered and
// the error is ErrTruncated.
func (im *Image) Decode(form Form, height int, emit func(*Strip)) error {
	d := decoders.Get().(*decoder)
	defer decoders.Put(d)
	d.used = 0
	cs := im.cs
	s := &Strip{Stride: (im.Width + 7) &^ 7}
	for range cs.comps {
		p := make([]int32, height*s.Stride)
		s.Planes, s.Floats = append(s.Planes, p), append(s.Floats, floats(p))
	}
	damaged := !cs.complete
	x0, y0 := ceilDiv(cs.x0, im.stepX), ceilDiv(cs.y0, im.stepY)
	tiles := make([][]row, cs.across)
	for n := range cs.down {
		d.used = 0
		for col := range tiles {
			t, rows, err := d.open(cs, n*cs.across+col)
			tiles[col] = rows
			damaged = damaged || err != nil || t.truncated
		}
		top := ceilDiv(max(cs.ty0+n*cs.th, cs.y0), im.stepY)
		bottom := ceilDiv(min(cs.ty0+(n+1)*cs.th, cs.y1), im.stepY)
		for y := top; y < bottom; y++ {
			line := y - y0 - s.Y
			for col, rows := range tiles {
				left := ceilDiv(max(cs.tx0+col*cs.tw, cs.x0), im.stepX)
				right := ceilDiv(min(cs.tx0+(col+1)*cs.tw, cs.x1), im.stepX)
				for i := range s.Planes {
					dst := s.Planes[i][line*s.Stride+left-x0:][:right-left]
					if rows == nil || rows[i].src == nil {
						clear(dst)
						continue
					}
					im.stretch(dst, &rows[i], left, y, i)
				}
				if rows != nil {
					im.finish(form, s, rows, line*s.Stride+left-x0, right-left)
				}
			}
			if s.Rows = line + 1; s.Rows == height {
				emit(s)
				s.Y += height
				s.Rows = 0
			}
		}
	}
	if s.Rows > 0 {
		emit(s)
	}
	if damaged {
		return ErrTruncated
	}
	return nil
}

// stretch fills dst with the pixels from (left, y) on of component i.
func (im *Image) stretch(dst []int32, r *row, left, y, i int) {
	dx, dy := im.Components[i].dx, im.Components[i].dy
	r.advance(y * im.stepY / dy)
	if dx == im.stepX {
		copy(dst, r.data)
		return
	}
	for x := range dst {
		at := (left+x)*im.stepX/dx - r.c.x0
		dst[x] = r.data[min(max(at, 0), len(r.data)-1)]
	}
}
