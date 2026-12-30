//go:build !purego

package jbig2

import (
	"iter"
	"math/bits"
	"sync"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// The pixels of a region depend on one another, those of different images do not. The
// assembly code here decodes 16 regions in step, a pixel of each at a time.
//
// It takes chunks of pixels. After each chunk, a lane skips those that are certain to have
// the color of everything around them. A record of the rows above tells it how far that may
// go. It is made between two rows, which is also when the lanes get other work.

const (
	laneCount = 16
	laneSteps = 12
	laneTable = 1<<16 + 5*64 // from the states of one lane to those of the next
	laneBytes = 66 * 64      // of a row, with 64 pixels before the first one
	laneIdle  = 47           // a state in which decoding changes nothing
)

// lanes has the constants of the assembly code and what it keeps in memory. It must be
// aligned to 64 bytes.
type lanes struct {
	// By state, which is the row of the table, and the more probable symbol in the bit above
	qe    [64]uint16
	next  [64]uint16 // to be added after that symbol, and in the upper byte after the other
	share [64]uint16 // 1<<16 divided by qe
	zeros [64]uint8  // above the highest bit of qe

	steps       [16][16]uint16 // each its number
	turn        [4][64]uint8   // moves pixels of the rows above into the contexts
	mix         [2][32]uint16  // and these to their steps
	around      [32]uint16
	beyond      [32]uint16
	take, upper [32]uint16
	split       [64]uint8
	swap8       [64]uint8
	swap4       [64]uint8

	even, odd, lead       [16]uint32
	c7, c8, c16, cT       [16]uint32
	cffff                 [16]uint32
	few                   [16]uint16 // like zeros for the upper bits of what is left of A
	flip, half, black     [16]uint16
	sixteen, slots        [16]uint16
	put0, put1            [16]uint16
	numbers, eights       [8]uint64
	mirror                [8]uint64
	halves, spread        [64]uint8
	upTo, spread2, pixels [32]uint16
	c512                  [32]uint16

	// Of a chunk
	rows            [16][16]uint16        // contexts of its pixels as far as the rows above go
	contexts        [laneSteps][16]uint16 // without the last pixel, for which there are two states
	pairs           [laneSteps][16]uint16
	changed         [16]uint16 // lanes with new states, by step
	valid, old, run [16]uint16
	above           [2][8]uint64
	tables          [64]uintptr
	place, shift    [16]uint32
	temp            [16]uint32

	// Of the lanes between two chunks
	x, width, pos, end [16]uint32
	differ             [16]uint32 // not 0 if the row does from the one above
	row, record        [16]uint32 // where these begin in engine.rows
	data               [16]uintptr
	a, c               [16]uint16
	d1, d2             [16]uint16 // bits from pos on, and a set one behind them
	last               [16]uint16 // pixels, the last one in bit 0
	busy               uint32     // lanes with work
	_                  [28]uint8

	ones [64]uint8 // data for the others
}

// laneRows is about the row that a lane decodes.
type laneRows struct {
	row    [laneBytes]uint8         // its pixels, and those of the row above behind them
	up     [2][laneBytes / 8]uint64 // that row and the one before it, in turns
	edge   [laneBytes / 8]uint64    // ends the record
	record [4 * laneBytes]uint8
}

// decode16 decodes until some lanes have come to the end of their rows. Lanes in the upper
// half of done have used up their bits instead. All are as they were before the last chunk
// then.
//
//go:noescape
func decode16(l *lanes, tables, rows *uint8) (done uint32)

// laneRow turns the pixels of a row into words, for the first of which there are none. It
// writes these to above, and without the first one to dst, and makes the record for the
// next row.
//
// For every 8 pixels that has these, those in the row before, and those that have others of
// both colors around the third pixel after them. The last byte is half of the number of the
// first such pixel that follows, the lower half and the upper one in turns.
//
//go:noescape
func laneRow(l *lanes, row *uint8, above, before, edge *uint64, record *uint8, dst *uint64, words, vectors int)

// laneStates translates the states of all contexts.
//
//go:noescape
func laneStates(dst, src *uint8, to *[128]uint8)

var toLane, fromLane [128]uint8

func init() {
	for row := range mq.Rows {
		for likely := range uint8(2) {
			s, t := mq.State(row)|likely<<3, uint8(row)|likely<<6
			toLane[s], fromLane[t] = t, s
		}
	}
}

// engine decodes many images at the same time.
type engine struct {
	l      *lanes
	tables []uint8
	rows   *[laneCount]laneRows
	images [laneCount]laneImage
}

// laneImage is an image whose decoding stops at every region that a lane can do.
type laneImage struct {
	d       Decoder
	advance func() (*region, bool)
	r       *region
	vectors int // in a row
	same    int // rows in succession that do not differ from the ones above them
	limit   int // position in the data at which that is exhausted
}

var engines = sync.Pool{New: func() any { return newEngine() }}

func aligned(size uintptr) unsafe.Pointer {
	b := make([]byte, size+63)
	return unsafe.Pointer(&b[-uintptr(unsafe.Pointer(&b[0]))&63])
}

func fill[T any](s []T, v T) {
	for i := range s {
		s[i] = v
	}
}

func newEngine() *engine {
	e := &engine{
		l:      (*lanes)(aligned(unsafe.Sizeof(lanes{}))),
		tables: unsafe.Slice((*uint8)(aligned(laneCount*laneTable)), laneCount*laneTable),
		rows:   (*[laneCount]laneRows)(aligned(laneCount * unsafe.Sizeof(laneRows{}))),
	}
	fill(e.tables, laneIdle)
	l := e.l
	for i := range mq.Rows {
		qe, mps, lps, swap := mq.Row(i)
		up, down := uint8(mps-i), uint8(lps-i)
		if swap {
			down += 1 << 6
		}
		l.qe[i], l.next[i] = uint16(qe), uint16(up)|uint16(down)<<8
		l.share[i], l.zeros[i] = uint16(min(1<<16/qe, 1<<16-1)), uint8(bits.LeadingZeros16(uint16(qe)))
	}
	for i := range l.steps {
		fill(l.steps[i][:], uint16(i))
	}
	for g := range l.turn {
		for i := range l.turn[g] {
			step := 4*g + i>>1&3
			l.turn[g][i] = uint8(24 - step + i&1*34)
		}
	}
	fill(l.around[:], 0x1ffe)
	fill(l.beyond[:], 1<<15)
	for i := range 64 {
		l.split[i] = [16]uint8{12, 8, 4, 0, 13, 9, 5, 1, 14, 10, 6, 2, 7, 11, 15, 0x80}[i&15]
		l.swap8[i], l.swap4[i] = uint8(i&15^7), uint8(i&15^3)
		l.halves[i] = uint8(i>>5*2 + i&1)
		quarter, k, group := i>>4, i>>2&3, i&3
		l.spread[i] = uint8(16*k+4*quarter+group) ^ 7
		l.ones[i] = 0xff
	}
	for i := range 32 {
		quarter, k := i>>3, i>>1&3
		l.spread2[i] = uint16(8*k + 2*quarter + i&1)
		l.upTo[i] = uint16(2<<(i&15) - 1)
		l.pixels[i] = uint16(16*i - 64 + 3)
	}
	fill(l.c512[:], 512)
	for j := range laneCount {
		at := j&7*4 + j>>3*32 // words of the lane in a pair of registers with 64 bits for each
		l.take[j], l.take[16+j], l.upper[j] = uint16(at+3), uint16(at+2), uint16(at+1)
		for step := range 4 {
			l.mix[step>>1][step&1*16+j] = uint16(at + step)
		}
		l.even[j], l.odd[j] = uint32(2*j), uint32(2*j+1)
		l.slots[j] = uint16(j & 7 * 8)
		l.put0[j] = uint16(32+2*j) | uint16(2*j+1)<<8
		l.put1[j] = uint16(2*j) | uint16(32+2*j)<<8
		l.row[j] = uint32(uintptr(j)*unsafe.Sizeof(laneRows{})) + 8
		l.record[j] = uint32(uintptr(j)*unsafe.Sizeof(laneRows{}) + unsafe.Offsetof(laneRows{}.record))
	}
	fill(l.lead[:], 64-3)
	fill(l.c7[:], 7)
	fill(l.c8[:], 8)
	fill(l.c16[:], 16)
	fill(l.cT[:], laneSteps)
	fill(l.cffff[:], 1<<16-1)
	l.few = [16]uint16{3, 3, 2, 2, 1, 1, 1, 1}
	fill(l.flip[:], 1<<6)
	fill(l.half[:], 1<<15)
	fill(l.black[:], 1<<15-1)
	fill(l.sixteen[:], 16)
	for i := range 8 {
		l.numbers[i] = uint64(i)
	}
	fill(l.eights[:], 8)
	fill(l.mirror[:], 0x8040201008040201)
	for i := range l.tables {
		l.tables[i] = uintptr(unsafe.Pointer(e.table(i % laneCount)))
	}
	for j := range laneCount {
		e.rest(j)
	}
	return e
}

func (e *engine) table(j int) *[1 << 16]uint8 { return (*[1 << 16]uint8)(e.tables[j*laneTable:]) }

// rest leaves lane j without work.
func (e *engine) rest(j int) {
	l := e.l
	l.busy &^= 1 << j
	l.a[j], l.c[j], l.d1[j], l.d2[j], l.last[j] = 1<<15, 0, 0, 1, 0
	l.x[j], l.width[j], l.pos[j], l.end[j] = 0, 0, 0, 0
	l.data[j] = uintptr(unsafe.Pointer(&l.ones))
	e.images[j].r = nil
}

// useLanes says whether there is code that decodes many regions at the same time.
func useLanes() bool { return cpu.AVX512 }

func together(most int, next func() func(*Decoder)) {
	e := engines.Get().(*engine)
	another := func() func(*Decoder) {
		held := 0
		for j := range e.images {
			held += e.images[j].d.held()
		}
		if held > most {
			return nil
		}
		return next()
	}
	var stop [laneCount]func()
	whole := false // it has not panicked
	defer func() {
		for j := range e.images {
			if e.images[j].advance = nil; stop[j] != nil {
				quietly(stop[j])
			}
		}
		if whole {
			engines.Put(e)
		}
	}()
	for j := range e.images {
		im := &e.images[j]
		im.advance, stop[j] = iter.Pull(func(yield func(*region) bool) {
			im.d.yield = yield
			defer func() { im.d.yield = nil }()
			for f := another(); f != nil; f = another() {
				f(&im.d)
				im.d.release()
			}
		})
		if !e.start(j) {
			break
		}
	}
	for e.l.busy != 0 {
		done := decode16(e.l, &e.tables[0], &e.rows[0].row[0])
		for set := done >> 16; set != 0; set &= set - 1 {
			e.slowly(bits.TrailingZeros32(set))
		}
		for set := done & 0xffff; set != 0; set &= set - 1 {
			if j := bits.TrailingZeros32(set); !e.proceed(j, true) {
				e.finish(j)
				e.start(j)
			}
		}
	}
	whole = true
}

// quietly ends an image that is under way, which it does with errStopped. That happens after
// a panic in another one, which is the one to be known.
func quietly(stop func()) {
	defer func() { recover() }()
	stop()
}

// start lets lane j have the next region, unless there is none.
func (e *engine) start(j int) bool {
	im := &e.images[j]
	for {
		r, ok := im.advance()
		if !ok {
			return false
		}
		src, limit := r.m.Source()
		w := r.b.W
		im.r, im.limit, im.vectors, im.same = r, limit, (w+64+32+511)/512, 0
		rows, words := &e.rows[j], im.vectors*8
		clear(rows.row[:8*words])
		clear(rows.up[0][:words])
		clear(rows.up[1][:words])
		at := w + 64 - 3
		clear(rows.edge[:at>>6])
		fill(rows.edge[at>>6:words], ^uint64(0))
		rows.edge[at>>6] >>= at & 63
		laneStates(&e.table(j)[0], &r.cx[0], &toLane)
		l := e.l
		l.busy |= 1 << j
		l.width[j], l.end[j] = uint32(w), uint32(8*(len(src)-8))
		l.data[j] = uintptr(unsafe.Pointer(&src[0]))
		e.load(j)
		if e.proceed(j, false) {
			return true
		}
		e.finish(j)
	}
}

// finish gives the region of lane j back, whether or not it is complete.
func (e *engine) finish(j int) {
	e.save(j)
	laneStates(&e.images[j].r.cx[0], &e.table(j)[0], &fromLane)
	e.rest(j)
}

// load takes over the arithmetic decoder of a region, and save gives it back.
func (e *engine) load(j int) {
	a, c, at := e.images[j].r.m.Save()
	l := e.l
	l.a[j], l.c[j], l.d1[j], l.d2[j], l.pos[j] = a, c, 0, 1, uint32(at)
}

func (e *engine) save(j int) { e.images[j].r.m.Load(e.l.a[j], e.l.c[j], e.place(j)) }

// place returns the position of the first bit that is not in l.c yet.
func (e *engine) place(j int) int {
	return int(e.l.pos[j]) + bits.TrailingZeros32(uint32(e.l.d1[j])<<16|uint32(e.l.d2[j]))
}

// bit decodes a symbol outside of the assembly code, between save and load.
func (e *engine) bit(j int, context uint) uint {
	s := &e.table(j)[context]
	state := fromLane[*s&127]
	v := e.images[j].r.m.Bit(&state)
	*s = toLane[state&127]
	return v
}

// proceed begins the next row of lane j, after the end of another one unless it is the first.
// It returns false if there is none, or if too few lanes have work.
func (e *engine) proceed(j int, ended bool) bool {
	l, im, rows := e.l, &e.images[j], &e.rows[j]
	r := im.r
	for {
		dst := rows.edge[:0]
		if ended {
			dst = im.d.line(r.b, r.y)
			r.y++
		}
		if im.same++; l.differ[j] != 0 {
			im.same, l.differ[j] = 0, 0
		}
		if im.same > 1 {
			copy(dst, rows.up[0][1:]) // the two rows above are the same, too
		} else {
			laneRow(l, &rows.row[0], &rows.up[r.y&1][0], &rows.up[r.y&1^1][0], &rows.edge[0], &rows.record[0],
				unsafe.SliceData(dst), len(dst), im.vectors)
		}
		if ended && (r.y == r.b.H || e.place(j) > im.limit || bits.OnesCount32(l.busy) < fewLanes) {
			return false
		}
		if r.typical {
			e.save(j)
			r.repeat ^= e.bit(j, uint(layouts[0].typical))
			e.load(j)
		}
		if r.repeat == 0 {
			l.x[j], l.last[j] = 0, 0
			return true
		}
		ended = true
	}
}

// slowly decodes the pixels of a chunk one by one.
func (e *engine) slowly(j int) {
	l, rows := e.l, &e.rows[j]
	r := e.images[j].r
	above, before := rows.up[r.y&1][:], rows.up[r.y&1^1][:]
	x, last := int(l.x[j]), uint(l.last[j])
	e.save(j)
	for end := min(x+laneSteps, r.b.W); x < end; x++ {
		v := e.bit(j, uint(fetch(before, 64+x-2)>>59<<11|fetch(above, 64+x-3)>>57<<4)|last&15)
		last = last<<1 | v
		at := &rows.row[8+x>>3]
		*at = *at&^(0x80>>(x&7)) | uint8(v)<<(7-x&7)
	}
	e.load(j)
	l.x[j], l.last[j], l.differ[j] = uint32(x), uint16(last), 1
}
