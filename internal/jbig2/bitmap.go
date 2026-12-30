package jbig2

import (
	"encoding/binary"

	"github.com/jeiang/pdf-flattener-go/internal/flate"
)

// Bitmap is a bilevel image in which 1 is black. A row takes stride words of 64
// pixels, the leftmost in the highest bit. Bits past the width are 0.
type Bitmap struct {
	W, H   int
	stride int
	pix    []uint64
	shared bool        // pix is that of another bitmap
	list   *flate.List // has the rows instead of pix, which only holds some from top on
	top    int
}

func (b *Bitmap) row(y int) []uint64 {
	y -= b.top
	return b.pix[y*b.stride : (y+1)*b.stride]
}

// at returns the pixel at x, y, which is 0 outside the image.
func (b *Bitmap) at(x, y int) uint {
	if uint(x) >= uint(b.W) || uint(y) >= uint(b.H) {
		return 0
	}
	return uint(b.pix[y*b.stride+x>>6]>>(63-x&63)) & 1
}

func (b *Bitmap) fill(v uint) {
	if v == 0 {
		clear(b.pix)
		return
	}
	last := lastMask(b.W)
	for y := range b.H {
		r := b.row(y)
		for i := range r {
			r[i] = ^uint64(0)
		}
		if len(r) > 0 {
			r[len(r)-1] = last
		}
	}
}

// lastMask covers the pixels in the last word of a row of width w.
func lastMask(w int) uint64 { return ^uint64(0) << (-w & 63) }

// covers reports whether b has the same size as page and lies right on top of it.
func (b *Bitmap) covers(page *Bitmap, x, y int) bool {
	return x == 0 && y == 0 && b.W == page.W && b.H == page.H
}

// op is a combination operator.
type op uint8

const (
	opOr op = iota
	opAnd
	opXor
	opXnor
	opReplace
)

// fetch returns the 64 pixels of row starting at bit offset off, which may be
// negative or reach past the end.
func fetch(row []uint64, off int) uint64 {
	k, r := off>>6, uint(off&63)
	var hi, lo uint64
	if uint(k) < uint(len(row)) {
		hi = row[k]
	}
	if uint(k+1) < uint(len(row)) {
		lo = row[k+1]
	}
	return hi<<r | lo>>1>>(63-r)
}

// combine draws src into b with its upper left corner at x, y.
func (b *Bitmap) combine(src *Bitmap, x, y int, o op) {
	if src.list != nil {
		line := Bitmap{W: src.W, H: 1, stride: src.stride}
		src.list.Each(func(row []uint64) {
			line.pix = row
			b.combine(&line, x, y, o)
			y++
		})
		return
	}
	x0, x1 := max(x, 0), min(x+src.W, b.W)
	y0, y1 := max(y, 0), min(y+src.H, b.H)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	first, last := x0>>6, (x1-1)>>6
	if o == opOr && src.stride == 1 && x >= 0 && x+src.W <= b.W {
		// The usual symbol: a word per row, landing in one or two words.
		s := src.pix[y0-y : y1-y]
		r := uint(x & 63)
		at := y0*b.stride + first
		if first == last {
			for _, v := range s {
				b.pix[at] |= v >> r
				at += b.stride
			}
			return
		}
		for _, v := range s {
			d := b.pix[at : at+2 : at+2]
			d[0] |= v >> r
			d[1] |= v << (64 - r)
			at += b.stride
		}
		return
	}
	firstMask, endMask := ^uint64(0)>>(x0&63), lastMask(x1)
	for yy := y0; yy < y1; yy++ {
		s, d := src.row(yy-y), b.row(yy)
		if o == opOr && last > first {
			d[first] |= fetch(s, first<<6-x) & firstMask
			d[last] |= fetch(s, last<<6-x) & endMask
			orShifted(d[first+1:last], s, (first+1)<<6-x)
			continue
		}
		for i := first; i <= last; i++ {
			mask := ^uint64(0)
			if i == first {
				mask = firstMask
			}
			if i == last {
				mask &= endMask
			}
			v := fetch(s, i<<6-x) & mask
			switch o {
			case opOr:
				d[i] |= v
			case opAnd:
				d[i] &= v | ^mask
			case opXor:
				d[i] ^= v
			case opXnor:
				d[i] ^= ^v & mask
			default:
				d[i] = d[i]&^mask | v
			}
		}
	}
}

// orShifted draws the pixels of src from bit offset off on over dst. src has all of them.
func orShifted(dst, src []uint64, off int) {
	if len(dst) == 0 {
		return
	}
	src = src[off>>6:]
	r := uint(off & 63)
	if r == 0 {
		src = src[:len(dst)]
		for i, v := range src {
			dst[i] |= v
		}
		return
	}
	v := src[0]
	src = src[1:][:len(dst)]
	for i, next := range src {
		dst[i] |= v<<r | next>>(64-r)
		v = next
	}
}

// Zlib appends the image to dst as a zlib stream of rows with the filters of PNG. It gives up
// like flate.Encoder.Words.
func (b *Bitmap) Zlib(e *flate.Encoder, dst []byte) (out []byte, ok bool) {
	if b.list != nil {
		return e.List(dst, b.list)
	}
	return e.Words(dst, b.pix, b.stride, (b.W+7)/8)
}

// Append appends the image to dst as rows of whole bytes in which 0 is black, cut or
// extended with white to w by h pixels.
func (b *Bitmap) Append(dst []byte, w, h int) []byte {
	stride := (w + 7) / 8
	at := len(dst)
	need := stride*h + 8
	if cap(dst)-at < need {
		dst = append(make([]byte, 0, at+need), dst...)
	}
	out := dst[at : at+need]
	rows := min(h, b.H)
	words := min(b.stride, (w+63)/64)
	put := func(y int, row []uint64) {
		o := out[y*stride:]
		for i, v := range row[:words] {
			binary.BigEndian.PutUint64(o[8*i:], ^v)
		}
		for i := 8 * words; i < stride; i++ {
			o[i] = 0xff
		}
	}
	if b.list == nil {
		for y := range rows {
			put(y, b.row(y))
		}
	} else {
		y := 0
		b.list.Each(func(row []uint64) {
			if y < rows {
				put(y, row)
			}
			y++
		})
	}
	for i := rows * stride; i < h*stride; i++ {
		out[i] = 0xff
	}
	return dst[:at+stride*h]
}
