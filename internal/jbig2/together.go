package jbig2

import (
	"errors"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// Together calls the functions that next returns, each with a Decoder, until there are none
// left and next returns nil. While one is waiting for its image, others go on, up to 16 of
// them, or fewer if the bitmaps of all take more than most bytes. Large regions of their
// images are then decoded at the same time, if the processor has what that takes.
func Together(most int, next func() func(*Decoder)) {
	if useLanes() {
		together(most, next)
		return
	}
	d := decoders.Get().(*Decoder)
	for f := next(); f != nil; f = next() {
		f(d)
	}
	d.release()
	decoders.Put(d)
}

// Enough returns from how many images on it is worthwhile to decode them together, and 0 if
// it never is.
func Enough() int {
	if useLanes() {
		return fewLanes
	}
	return 0
}

var decoders = sync.Pool{New: func() any { return new(Decoder) }}

var errStopped = errors.New("jbig2: stopped by a panic elsewhere")

// region is a generic region that can be decoded at the same time as others. It has
// template 0 with the adaptive pixels in their nominal places.
type region struct {
	b       *Bitmap
	m       *mq.Decoder
	cx      *[1 << 16]uint8
	typical bool
	y       int  // rows that are decoded
	repeat  uint // whether the last one is like the one before it, or would be
}

const (
	fewLanes  = 6         // regions that take no longer one after the other
	laneWidth = 1<<15 - 1 // most pixels in a row
	laneArea  = 1 << 16   // fewest in a region
)

// held estimates how many bytes the large bitmaps of the image take, when the region is done
// that it is waiting for.
func (d *Decoder) held() int {
	n := 0
	for _, p := range d.pages {
		n += 8 * cap(p)
	}
	return n + max(d.list.Memory(), d.listed)
}

// share has a region decoded with others as far as that is worthwhile. It returns the number
// of rows that are done.
func (d *Decoder) share(b *Bitmap, m *mq.Decoder, cx *[1 << 16]uint8, typical bool) (y int, repeat uint) {
	if d.yield == nil || b.W > laneWidth || b.W*b.H < laneArea {
		return 0, 0
	}
	r := &region{b: b, m: m, cx: cx, typical: typical}
	if !d.yield(r) {
		panic(errStopped)
	}
	return r.y, r.repeat
}
