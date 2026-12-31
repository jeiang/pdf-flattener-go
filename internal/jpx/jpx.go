// Package jpx decodes JPEG 2000 images (ITU-T T.800) the way PDF embeds them.
package jpx

import (
	"math"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// Image is a parsed JPEG 2000 image whose samples are still encoded.
type Image struct {
	Width, Height int
	Components    []Component
	Color         Color
	Parsed        int // about how many bytes it takes, apart from the data
	Memory        int // about how many more it takes while it is decoded
	Work          int // about how many nanoseconds it takes to decode without any data
	cs            *codestream
	stepX, stepY  int // distance of pixels on the reference grid
}

// What one component of a tile costs beyond its samples, in samples.
const (
	rowCost   = 64  // for each row
	levelCost = 256 // for each resolution
)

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
	cs.limit = limit
	im.Parsed = 80 * len(cs.tiles)
	row, levels := im.Width+rowCost*cs.across, cs.levels(&cs.main)
	if row > limit/len(cs.comps)/im.Height || levels > limit {
		return nil, ErrTooLarge
	}
	im.Work = len(cs.comps)*im.Height*row + levels
	im.Memory = cs.memory(&cs.main)
	for _, c := range cs.main.comps {
		im.Memory += 4 * im.Width * min(im.Height, 128+4<<c.cbh) // for the coefficients
	}
	return im, nil
}

// Extra returns about how many nanoseconds decoding the image has taken so far for parts that
// neither its size nor its data tell of.
func (im *Image) Extra() int { return int(im.cs.extra.Load()) }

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
	many manyBlocks
	data []byte // a codeword segment
	slab pool.Slab[int32]
}

// ints returns n values, which are not cleared, for use until the slab is freed.
func (d *decoder) ints(n int) []int32 { return d.slab.Take(n, 1<<14) }

// decode does the jobs.
func (d *decoder) decode(jobs []job) {
	if useLanes() {
		d.many.decode(jobs)
	}
	for i := range jobs {
		j := &jobs[i]
		switch {
		case j.row == nil:
			continue
		case j.passes == 0:
			j.clear()
		default:
			d.block(j)
		}
		j.done()
	}
}

// block decodes one code-block.
func (d *decoder) block(j *job) {
	d.t1.begin(j.w, j.h, j.orient, j.style)
	at := j.first
	d.t1.decode(j.style, j.planes, func(limit int) (data []byte, passes int) {
		d.data, at, passes = j.t.segment(d.data[:0], at, limit)
		return d.data, passes
	})
	if j.roi > 0 {
		d.t1.unshift(j.roi)
	}
	switch {
	case j.words != nil && j.reversible:
		d.t1.putWords(j.words, j.stride, 1)
	case j.words != nil:
		d.t1.putWords(j.words, j.stride, j.below)
	case j.reversible:
		d.t1.putInts(j.dst, j.stride, j.wide)
	default:
		d.t1.putFloats(j.dst, j.stride, j.wide, j.step)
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
		n := 0
		for _, b := range parts.bodies {
			n += len(b)
		}
		t.data, t.joined = pool.Get(n), true
		for _, b := range parts.bodies {
			t.data = append(t.data, b...)
		}
	}
	if uint64(len(t.data)) > math.MaxUint32 {
		return nil, ErrTooLarge
	}
	return t, t.packets(cs, headers)
}

// row is one component of an open tile: a source of rows and the current one.
type row struct {
	src  source
	data []int32
	y    int // number of data, in the component's own coordinates
	c    *tileComp
}

// advance moves to row y.
func (r *row) advance(y int) {
	for ; r.y < y; r.y++ {
		r.data = r.src.next()[:r.c.x1-r.c.x0]
	}
}

// Decode calls emit with the image from top to bottom, in strips of the given number
// of rows. If part of the image cannot be decoded, the rest is still delivered and
// the error is ErrTruncated.
func (im *Image) Decode(form Form, height int, emit func(*Strip)) error {
	d := im.Open(form, height, im.Height)
	r := d.Reader()
	defer r.Close()
	for i := range d.Slabs() {
		r.Slab(i, emit)
	}
	return d.Err()
}

// stretch fills dst with the pixels from (left, y) on of component i.
func (im *Image) stretch(dst []int32, r *row, left, y, i int) {
	dx := im.Components[i].dx
	r.advance(im.compRow(i, r.c, y))
	if dx == im.stepX {
		copy(dst, r.data)
		return
	}
	left += ceilDiv(im.cs.x0, im.stepX)
	for x := range dst {
		at := (left+x)*im.stepX/dx - r.c.x0
		dst[x] = r.data[min(max(at, 0), len(r.data)-1)]
	}
}
