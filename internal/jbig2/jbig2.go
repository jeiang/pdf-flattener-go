// Package jbig2 decodes JBIG2 images (ITU-T T.88) as PDF files embed them.
package jbig2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

var (
	errCorrupt = errors.New("jbig2: corrupt data")

	// ErrTooLarge reports an image that takes more memory or time than the limit allows.
	ErrTooLarge = errors.New("jbig2: image exceeds the limit")
)

const (
	maxSide = 1 << 26 // pixels along one side of a bitmap, and the reach of coordinates
	maxArea = 1 << 25 // words in all bitmaps of an image, unless its memory may be more
	maxWork = 1 << 28 // words drawn for one image, some hundred times a large page
	maxSlow = 1 << 28 // pixels decoded one at a time, twice a page at 1200 dpi
	maxIdle = 1 << 12 // empty parts, which cost next to no data
)

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// fields reads a segment's header. After running out of data it yields zeros.
type fields struct {
	b     []byte
	short bool
}

func (f *fields) take(n int) []byte {
	if len(f.b) < n {
		f.short = true
		f.b = nil
		return make([]byte, n)
	}
	b := f.b[:n]
	f.b = f.b[n:]
	return b
}

func (f *fields) u8() uint8   { return f.take(1)[0] }
func (f *fields) u16() uint16 { return binary.BigEndian.Uint16(f.take(2)) }
func (f *fields) u32() uint32 { return be32(f.take(4)) }

func (f *fields) places(at []offset) {
	for i := range at {
		b := f.take(2)
		at[i] = offset{int16(int8(b[0])), int16(int8(b[1]))}
	}
}

type segment struct {
	num  uint32
	kind uint8
	refs []uint32
	data []byte
	rows int // height of a region written without knowing its length, else -1
}

// next splits the first segment off b.
func next(b []byte) (s segment, rest []byte, ok bool) {
	f := fields{b: b}
	s.num = f.u32()
	flags := f.u8()
	s.kind = flags & 63
	var count int
	if len(f.b) > 0 && f.b[0]>>5 == 7 {
		count = int(f.u32() & (1<<29 - 1))
		f.take(min((count+8)/8, len(b)))
	} else {
		count = int(f.u8() >> 5)
	}
	size := 1
	if s.num > 65536 {
		size = 4
	} else if s.num > 256 {
		size = 2
	}
	if count*size > len(f.b) {
		return s, nil, false
	}
	s.refs = make([]uint32, count)
	for i := range s.refs {
		switch size {
		case 1:
			s.refs[i] = uint32(f.u8())
		case 2:
			s.refs[i] = uint32(f.u16())
		default:
			s.refs[i] = f.u32()
		}
	}
	if flags&64 != 0 {
		f.u32()
	} else {
		f.u8()
	}
	length := int(f.u32())
	if f.short {
		return s, nil, false
	}
	s.rows = -1
	if length == 0xffffffff {
		length = unknownLength(f.b)
		if length >= 4 {
			s.rows = int(be32(f.b[length-4:]))
		}
	}
	length = min(length, len(f.b))
	s.data = f.b[:length:length]
	return s, f.b[length:], true
}

// unknownLength finds the end of a generic region written without its length.
func unknownLength(b []byte) int {
	if len(b) < 18 {
		return len(b)
	}
	end := []byte{0xff, 0xac}
	if b[17]&1 != 0 {
		end = []byte{0, 0}
	}
	if i := bytes.Index(b[18:], end); i >= 0 {
		return min(18+i+2+4, len(b))
	}
	return len(b)
}

// result is what other segments may refer to.
type result struct {
	symbols   []*Bitmap
	isSymbols bool
	patterns  []*Bitmap
	table     *huffman
	region    *Bitmap
	gb, gr    []uint8 // states kept for another symbol dictionary
}

// Globals holds segments that several images share. It is not modified by decoding.
type Globals struct {
	Memory  int   // about how many bytes they take
	Work    int   // like that of a Decoder
	Err     error // what is wrong with them, if anything
	results map[uint32]*result
	from    *Decoder // has the memory of the bitmaps
}

// Decoder decodes one image after another, or one set of globals. The zero value is ready.
type Decoder struct {
	Work int // about how many nanoseconds the last image took
	image
	buffers
	yield func(*region) bool // has a region decoded, nil if that is not possible
}

var decoders = sync.Pool{New: func() any { return new(Decoder) }}

// NewDecoder returns a decoder, which may have been in use before.
func NewDecoder() *Decoder { return decoders.Get().(*Decoder) }

// Close ends the use of the decoder and of its last image.
func (d *Decoder) Close() {
	d.release()
	decoders.Put(d)
}

// image is the state that belongs to one image.
type image struct {
	globals *Globals
	results map[uint32]*result
	page    *Bitmap // without pixels until something is drawn
	w, h    int     // size of a page without information
	grows   bool    // the page's height is not known yet
	used    int     // rows of a growing page that are complete
	early   early
	lists   bool // a bitmap may get a list
	listed  int  // words that are counted for the list that one of them has
	room    int  // words of memory that the image may still have
	area    int  // words that new bitmaps may still have, whether that takes memory or not
	widest  int  // words in a row for which the rest of what a region needs is counted
	work    int  // words that may still be drawn, against small symbols used absurdly often
	slow    int  // pixels that may still be decoded one at a time
	time    int  // about how many nanoseconds the rest took
	pixel   uint // default pixel value
	err     error
}

// early is a region that is decoded before its turn.
type early struct {
	data []byte // of the segment, nil if there is none
	b    *Bitmap
	err  error
}

// buffers is memory that the next image uses again.
type buffers struct {
	words    pool.Slab[uint64] // of small bitmaps
	pages    [][]uint64        // of large ones
	list     flate.List
	bitmaps  slab
	known    []*Bitmap // symbols that a segment may use
	blank    []uint64
	lines    lines
	refining *refining
	ccitt    ccitt.Decoder
	bits     []byte // what the arithmetic decoder reads
	gb       []uint8
	gr       []uint8
	tc       textContexts
}

// slab hands out bitmaps.
type slab struct {
	chunks []*[256]Bitmap
	n      int // how many are taken
}

func (s *slab) take() *Bitmap {
	const size = len(s.chunks[0])
	i := s.n / size
	if i == len(s.chunks) {
		s.chunks = append(s.chunks, new([size]Bitmap))
	}
	s.n++
	return &s.chunks[i][(s.n-1)%size]
}

// reset takes all back, and lets go of most if they are many.
func (s *slab) reset() {
	const kept = 2
	if len(s.chunks) > kept {
		clear(s.chunks[kept:])
		s.chunks = s.chunks[:kept]
	}
	s.n = 0
}

// forget has the next segment use the memory of a list again.
func (d *Decoder) forget(symbols []*Bitmap) {
	clear(symbols)
	d.known = symbols[:0]
}

func (d *Decoder) warn(err error) {
	if d.err == nil || err == ErrTooLarge {
		d.err = err
	}
}

// slowly counts the pixels of b as decoded one at a time, which takes ten times as long as
// the usual way. It returns false if that would be too many.
func (d *Decoder) slowly(b *Bitmap) bool {
	if d.slow -= b.W * b.H; d.slow < 0 {
		d.warn(ErrTooLarge)
		return false
	}
	return true
}

// toil returns about how many nanoseconds the image has taken since start.
func (d *Decoder) toil(start *image) int {
	return d.time + start.work - d.work + 8*(start.slow-max(d.slow, 0))
}

// usually counts the pixels of b as decoded in the usual way. Most take less than a tenth of
// a nanosecond, but those that are hard to skip up to two.
func (d *Decoder) usually(b *Bitmap) { d.time += b.W * b.H / 4 }

func (d *Decoder) result(num uint32) *result {
	if r := d.results[num]; r != nil {
		return r
	}
	if d.globals != nil {
		return d.globals.results[num]
	}
	return nil
}

func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// start has m decode the data in src.
func (d *Decoder) start(m *mq.Decoder, src []byte) {
	var b mq.Bits
	b.Start(d.bits[:0])
	b.Add(src)
	d.bits = b.End()
	m.Reset(d.bits)
}

// contexts returns n adaptive states in their initial condition.
func (d *Decoder) contexts(s []uint8, n int) []uint8 {
	s = grow(s, n)
	clear(s)
	return s
}

// Words that things take besides the pixels
const (
	perBitmap = 16 // including its place in a dictionary
	perSymbol = 4  // that a segment may use: its place in a list, codewords, and states
	perResult = 24
	perLine   = 4  // of a code table
	perColumn = 24 // for the widest row: what is known about it and the rows above
)

// charge counts n words of memory. It panics with ErrTooLarge if there is not so much left, which
// ends the image.
func (d *Decoder) charge(n int) {
	if n > d.room {
		panic(ErrTooLarge)
	}
	d.room -= n
	d.time += n
}

// guarded calls f and has the image fail if charge panics.
func (d *Decoder) guarded(f func()) {
	defer func() {
		if r := recover(); r == ErrTooLarge {
			d.warn(ErrTooLarge)
		} else if r != nil {
			panic(r)
		}
	}()
	f()
}

// outline returns a bitmap without pixels.
func (d *Decoder) outline(w, h int) (*Bitmap, error) {
	if w < 0 || h < 0 || w > maxSide || h > maxSide {
		return nil, errCorrupt
	}
	stride := (w + 63) / 64
	if d.area -= stride * h; d.area < 0 {
		return nil, ErrTooLarge
	}
	wider := max(stride-d.widest, 0)
	d.charge(perBitmap + wider*perColumn)
	d.widest += wider
	b := d.bitmaps.take()
	*b = Bitmap{W: w, H: h, stride: stride}
	return b, nil
}

// bitmap returns a white bitmap.
func (d *Decoder) bitmap(w, h int) (*Bitmap, error) {
	b, err := d.outline(w, h)
	if err == nil {
		d.fill(b, 0)
	}
	return b, err
}

// large is how many words a bitmap has at least for memory of its own.
const large = 1 << 14

// alloc gives a bitmap memory, in which there may be anything.
func (d *Decoder) alloc(b *Bitmap) { b.pix, b.shared = d.memory(b.stride*b.H), false }

func (d *Decoder) memory(n int) []uint64 {
	d.charge(n)
	if n < large {
		return d.words.Take(n, 1<<12)
	}
	p := pool.Of[uint64](n)[:n]
	d.pages = append(d.pages, p)
	return p
}

// free takes back the memory of a large bitmap that nothing will use any more. Small ones keep
// theirs until the next image.
func (d *Decoder) free(b *Bitmap) {
	if b.shared {
		return
	}
	if b.list != nil {
		d.dropList()
	}
	if len(b.pix) < large {
		return
	}
	for i, p := range d.pages {
		if &p[0] == &b.pix[0] {
			d.room += len(p)
			pool.Put(p)
			d.pages = slices.Delete(d.pages, i, i+1)
			return
		}
	}
}

// release takes the memory of all bitmaps back.
func (d *Decoder) release() {
	d.words.Free()
	d.bitmaps.reset()
	for _, p := range d.pages {
		pool.Put(p)
	}
	clear(d.pages)
	d.pages = d.pages[:0]
	d.list.Free()
}

// fill gives a bitmap pixels of one color.
func (d *Decoder) fill(b *Bitmap, v uint) {
	d.alloc(b)
	b.fill(v)
}

// canvas returns b for drawing on it. Before, it may have no pixels, which stands for some
// of color v, or have those of another bitmap or a list.
func (d *Decoder) canvas(b *Bitmap, v uint) *Bitmap {
	if b.pix == nil {
		d.fill(b, v)
	} else if b.list != nil {
		d.unlist(b)
	} else if b.shared {
		pix := b.pix
		d.alloc(b)
		copy(b.pix, pix)
	}
	return b
}

// ParseGlobals decodes the segments of a JBIG2Globals stream. limit bounds the
// memory for decoded data in bytes.
func ParseGlobals(data []byte, limit int) *Globals {
	d := NewDecoder()
	d.image = limited(limit)
	start := d.image
	d.guarded(func() { d.run(data) })
	g := &Globals{8 * (start.room - d.room), d.toil(&start), d.err, d.results, d}
	d.image = image{}
	return g
}

// Close ends the use of the globals and of the images that were decoded with them.
func (g *Globals) Close() { g.from.Close() }

// limited returns the state of an image before the first segment.
func limited(limit int) image {
	return image{room: limit / 8, area: min(2*limit, max(limit/8, maxArea)), work: maxWork, slow: maxSlow}
}

// Decode decodes the image in data. An image without page information takes the size
// w by h. After an error the image holds what could be decoded; it is nil when that
// is nothing, or if it takes more than limit bytes on the way. It can be used until the next call.
func (d *Decoder) Decode(data []byte, g *Globals, w, h, limit int) (*Bitmap, error) {
	d.release()
	d.image = limited(limit)
	d.globals, d.w, d.h, d.lists = g, w, h, true
	if g != nil {
		d.err = g.Err
	}
	start := d.image
	defer func() { d.Work, d.image = d.toil(&start), image{} }()
	d.guarded(func() {
		d.run(data)
		d.finish()
	})
	if d.page == nil && d.err == nil {
		d.err = errCorrupt
	}
	if d.err == ErrTooLarge {
		return nil, d.err
	}
	return d.page, d.err
}

// finish gives the page the size that it turned out to have, and pixels if it is blank.
func (d *Decoder) finish() {
	if d.page == nil {
		return
	}
	if d.grows {
		rows := d.used
		if rows == 0 {
			rows = d.h
		}
		d.resize(min(rows, max(d.page.H, d.h)))
	}
	if d.page.pix == nil {
		d.fill(d.page, d.pixel)
	}
}

// draw combines src into b, which is a canvas on white, as part of a region with many such
// parts.
func (d *Decoder) draw(b, src *Bitmap, x, y int, o op) error {
	if d.work -= src.stride*src.H + 16; d.work < 0 {
		return ErrTooLarge
	}
	if b.pix == nil && src.covers(b, x, y) && o != opAnd && o != opXnor {
		b.pix, b.shared, b.list, b.top = src.pix, true, src.list, src.top
		return nil
	}
	d.canvas(b, 0).combine(src, x, y, o)
	return nil
}

func (d *Decoder) run(data []byte) {
	d.results = make(map[uint32]*result)
	data = data[fileHeader(data):]
	for len(data) > 0 {
		s, rest, ok := next(data)
		if !ok {
			break
		}
		data = rest
		d.time += 1000
		d.charge(perResult)
		if err := d.segment(&s); err != nil {
			d.warn(err)
		} else if s.kind == 48 && !d.grows {
			d.lookAhead(data)
		}
		if s.kind == 49 || s.kind == 51 {
			break
		}
	}
}

// lookAhead decodes the first generic region that covers the page. If that has to wait for the
// regions of other images, there are no other bitmaps of this one in memory yet.
func (d *Decoder) lookAhead(data []byte) {
	for {
		s, rest, ok := next(data)
		if !ok || s.kind == 49 || s.kind == 51 {
			return
		}
		data = rest
		if s.kind != 38 && s.kind != 39 {
			continue
		}
		f := fields{b: s.data}
		a := s.area(&f)
		if a.h = min(a.h, d.page.H); f.short || a.x != 0 || a.y != 0 || a.w != d.page.W || a.h != d.page.H {
			continue
		}
		if b, err := d.outline(a.w, a.h); err == nil {
			d.early = early{data: s.data, b: b}
			d.early.err = d.genericRegion(b, &f, true)
		}
		return
	}
}

// fileHeader returns the length of a file header, which embedded data should not have.
func fileHeader(b []byte) int {
	if !bytes.HasPrefix(b, []byte("\x97JB2\r\n\x1a\n")) || len(b) < 13 {
		return 0
	}
	if b[8]&2 != 0 {
		return 9
	}
	return 13
}

func (d *Decoder) segment(s *segment) error {
	var err error
	var r *result
	switch s.kind {
	case 0:
		r, err = d.symbols(s)
	case 16:
		r, err = d.patterns(s)
	case 53:
		r = new(result)
		r.table, err = d.codeTable(s.data)
	case 4, 6, 7, 20, 22, 23, 36, 38, 39, 40, 42, 43:
		return d.region(s)
	case 48:
		return d.pageInfo(s)
	case 50:
		if len(s.data) >= 4 {
			d.used = int(be32(s.data)) + 1
		}
	}
	if err == nil && r != nil {
		d.results[s.num] = r
	}
	return err
}

func (d *Decoder) pageInfo(s *segment) error {
	f := fields{b: s.data}
	w, h := int(f.u32()), int(f.u32())
	f.take(8)
	flags := f.u8()
	stripes := int(f.u16())
	if f.short || d.page != nil {
		return errCorrupt
	}
	if h == 0xffffffff {
		d.grows = true
		h = stripes & 0x7fff
	}
	d.pixel = uint(flags >> 2 & 1)
	page, err := d.outline(w, h)
	if err != nil {
		return err
	}
	d.page = page
	return nil
}

// resize changes the height of the page.
func (d *Decoder) resize(h int) {
	p := d.canvas(d.page, d.pixel)
	if h <= p.H {
		p.H, p.pix = h, p.pix[:h*p.stride]
		return
	}
	b, err := d.outline(p.W, max(h, 2*p.H))
	if err != nil {
		d.warn(err)
		return
	}
	d.fill(b, d.pixel)
	copy(b.pix, p.pix)
	d.free(p)
	d.page = b
}

// area is where a region goes on the page, and how.
type area struct {
	w, h, x, y int
	op         op
}

func (s *segment) area(f *fields) area {
	a := area{int(f.u32()), int(f.u32()), int(int32(f.u32())), int(int32(f.u32())), op(f.u8() & 7)}
	if s.rows >= 0 {
		a.h = min(a.h, s.rows)
	}
	return a
}

func (d *Decoder) region(s *segment) error {
	f := fields{b: s.data}
	a := s.area(&f)
	if d.page == nil {
		d.warn(errCorrupt)
		var err error
		if d.page, err = d.outline(d.w, d.h); err != nil {
			return err
		}
	}
	if f.short {
		return errCorrupt
	}
	passing := s.kind&3 == 0 // only for another region to use, not for the page
	if !passing {
		rows := a.h // down to the end of the page
		if !d.grows {
			rows = min(a.h, d.page.H-a.y)
		}
		if rows <= 0 || a.y+a.h <= 0 || a.x >= d.page.W || a.x+a.w <= 0 {
			return nil
		}
		if s.kind != 22 && s.kind != 23 { // the data of halftones can depend on the size
			a.h = rows
		}
	}
	b, err := d.early.b, d.early.err
	if b == nil || &d.early.data[0] != &s.data[0] {
		if b, err = d.outline(a.w, a.h); err != nil {
			return err
		}
		switch s.kind {
		case 4, 6, 7:
			err = d.textRegion(b, &f, s.refs)
		case 20, 22, 23:
			err = d.halftone(b, &f, s.refs)
		case 36, 38, 39:
			err = d.genericRegion(b, &f, false)
		default:
			err = d.refinementRegion(b, &f, s.refs, a.x, a.y)
		}
	}
	if b.pix == nil {
		d.fill(b, 0)
	}
	if passing {
		d.results[s.num] = &result{region: b}
		return err
	}
	if d.grows && a.y+a.h > d.page.H {
		d.resize(a.y + a.h)
	}
	if p := d.page; p.pix == nil && d.pixel == 0 && b.covers(p, a.x, a.y) && a.op != opAnd && a.op != opXnor {
		d.page = b // the same as drawing it on a white page
		return err
	}
	d.canvas(d.page, d.pixel).combine(b, a.x, a.y, a.op)
	d.free(b)
	return err
}

// genericRegion decodes one into b, which is the whole page or a part of it.
func (d *Decoder) genericRegion(b *Bitmap, f *fields, whole bool) error {
	flags := f.u8()
	if flags&1 != 0 {
		d.fill(b, 0)
		_, err := d.mmr(b, f.b)
		return err
	}
	g := generic{template: int(flags >> 1 & 3), typical: flags&8 != 0, extended: flags&16 != 0 && flags&6 == 0}
	f.places(g.at[:g.adaptives()])
	if f.short {
		return errCorrupt
	}
	if whole {
		d.prepare(b, &g, len(f.b))
	} else {
		d.alloc(b)
	}
	var m mq.Decoder
	d.start(&m, f.b)
	d.gb = d.contexts(d.gb, 1<<16)
	d.generic(b, &m, d.gb, &g)
	if m.Exhausted() {
		return errCorrupt
	}
	return nil
}

func (d *Decoder) refinementRegion(b *Bitmap, f *fields, refs []uint32, x, y int) error {
	flags := f.u8()
	r := refinement{template: int(flags & 1), typical: flags&2 != 0, at: nominalRefinement}
	if r.template == 0 {
		f.places(r.at[:])
	}
	if f.short {
		return errCorrupt
	}
	var ref *Bitmap
	for _, num := range refs {
		if res := d.result(num); res != nil && res.region != nil {
			ref = res.region
		}
	}
	if ref == nil {
		var err error
		if ref, err = d.bitmap(b.W, b.H); err != nil {
			return err
		}
		ref.combine(d.canvas(d.page, d.pixel), -x, -y, opOr)
	}
	d.fill(b, 0)
	var m mq.Decoder
	d.start(&m, f.b)
	d.gr = d.refineStates(d.gr)
	d.refine(b, ref, 0, 0, &m, d.gr, &r)
	if m.Exhausted() {
		return errCorrupt
	}
	return nil
}

func (d *Decoder) textRegion(b *Bitmap, f *fields, refs []uint32) error {
	flags := f.u16()
	t := text{
		huffman: flags&1 != 0, refine: flags&2 != 0, logStrips: uint(flags >> 2 & 3), corner: corner(flags >> 4 & 3),
		transposed: flags&64 != 0, op: op(flags >> 7 & 3), offset: int(int16(flags<<1) >> 11),
		refinement: refinement{template: int(flags >> 15), at: nominalRefinement},
	}
	if flags>>9&1 != 0 {
		d.fill(b, 1)
	}
	var choice uint16
	if t.huffman {
		choice = f.u16()
	}
	if t.refine && t.refinement.template == 0 {
		f.places(t.refinement.at[:])
	}
	t.instances = int(f.u32())
	if f.short {
		return errCorrupt
	}
	var tables []*huffman
	t.symbols = d.known[:0]
	defer func() { d.forget(t.symbols) }()
	for _, ref := range refs {
		switch r := d.result(ref); {
		case r == nil:
			d.warn(errCorrupt)
		case r.table != nil:
			tables = append(tables, r.table)
		default:
			d.charge(perSymbol * len(r.symbols))
			t.symbols = append(t.symbols, r.symbols...)
		}
	}
	d.gr = d.refineStates(d.gr)
	if !t.huffman {
		t.idBits = log2(len(t.symbols))
		d.tc.reset(t.idBits)
		var m mq.Decoder
		d.start(&m, f.b)
		return d.text(b, &t, &m, nil, &d.tc, d.gr)
	}
	for _, c := range []struct {
		dst   **huffman
		shift uint
		mask  uint16
		first int
	}{{&t.firstS, 0, 3, 6}, {&t.deltaS, 2, 3, 8}, {&t.deltaT, 4, 3, 11}, {&t.width, 6, 3, 14}, {&t.height, 8, 3, 14},
		{&t.shiftX, 10, 3, 14}, {&t.shiftY, 12, 3, 14}, {&t.length, 14, 1, 1}} {
		v := choice >> c.shift & c.mask
		if v != c.mask {
			*c.dst = standard[min(c.first+int(v), 15)]
			continue
		}
		if len(tables) == 0 {
			return errCorrupt
		}
		*c.dst = tables[0]
		tables = tables[1:]
	}
	r := &bitReader{src: f.b}
	if t.ids = symbolCodes(r, len(t.symbols)); t.ids == nil {
		return errCorrupt
	}
	r = &bitReader{src: r.rest()}
	return d.text(b, &t, nil, r, &d.tc, d.gr)
}

// symbolCodes reads the codewords for n symbol numbers, as in 7.4.3.1.7.
func symbolCodes(r *bitReader, n int) *prefixCode {
	var runs [35]uint8
	for i := range runs {
		runs[i] = uint8(r.bits(4))
	}
	code := newPrefixCode(runs[:])
	lengths := make([]uint8, 0, n)
	for len(lengths) < n {
		v := code.read(r)
		if r.over {
			return nil
		}
		repeat, l := 1, uint8(0)
		switch v {
		case 32:
			if len(lengths) == 0 {
				return nil
			}
			repeat, l = r.bits(2)+3, lengths[len(lengths)-1]
		case 33:
			repeat = r.bits(3) + 3
		case 34:
			repeat = r.bits(7) + 11
		default:
			l = uint8(v)
		}
		for range min(repeat, n-len(lengths)) {
			lengths = append(lengths, l)
		}
	}
	return newPrefixCode(lengths)
}
