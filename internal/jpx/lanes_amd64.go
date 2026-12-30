//go:build !purego

package jpx

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// The symbols of a code-block depend on one another, those of different code-blocks do not.
// The assembly code here decodes 16 code-blocks in step, a symbol of each at a time.
//
// It works on units, 8 columns of a stripe each. A set of a unit's 32 coefficients is a
// word with the first one in the order of the scan on top. A window has them and all their
// neighbors: ten columns of six bits, for the rows from the one above the stripe to the one
// below, again from the top. The windows of a stripe overlap in a row of 64 bytes, from its
// end on, six bytes for each unit.

const (
	unitInner = 0x01e79e79e79e7800 // a unit in its window
	unitRow0  = 0x4104104104104100 // the first row of the unit and of its neighbors
	unitRow3  = unitRow0 >> 3
)

// laneBlock is a code-block of at most 64 by 64 coefficients.
type laneBlock struct {
	// Significant coefficients, and the negative ones of them. Each stripe has a row, and
	// there is one more on either side.
	sig, neg [18][8]uint64

	// For the units of each stripe
	units  [16][8]laneUnit
	older  [16][8]laneOlder
	kind   [16][8]laneKind
	planes [16][lanePlanes][8]uint32 // bits of the magnitudes, which end in the last one

	valid [2][8]uint64 // coefficients of a unit in the last stripe, and in the others

	// Decoder between two passes: its registers, the position of the bits after those in c,
	// the end of the data, and the states of the contexts
	a, c, pos, end uint32
	states         [16]uint8
	refine         [4]uint8 // those of the last three contexts, after one that is not used
	kinds          uint32   // chooses the contexts for the sub-band

	// Units with something to be coded at the start of the pass, a byte for each stripe. With
	// open, a significance pass has those that may come to have it. In a cleanup pass these
	// are units where all columns are coded as runs unless a significant coefficient turns
	// up around them, except for the last one of 8 stripes.
	todo, open [16]uint8
	again      [16]uint8 // units with something to be refined

	data    uintptr
	stripes uint32
	plane   uint32    // the one of planes that is being decoded
	weight  [2]uint32 // how much there is to do in the next pass, and in the one after it
	_       [16]uint8 // for a size of whole vectors
}

// lanePlanes is the number of bit planes that a laneBlock has room for. One of them is for
// the bit that puts a value in the middle of its interval.
const lanePlanes = 16

// laneUnit has sets of a unit's coefficients.
type laneUnit struct {
	free uint32 // not significant when the bit plane began
	todo uint32 // to be coded in this pass
}

// laneOlder has those that were significant when the bit plane began.
type laneOlder struct {
	known uint32
	ones  uint32 // their bits, garbage for others
}

// laneKind tells the contexts of those: 14 are in low only, 15 in high only, 16 in both.
type laneKind struct{ high, low uint32 }

// Slots of the contexts in laneBlock.states
const (
	laneSign    = 9
	laneRun     = 14
	laneUniform = 15
)

const (
	laneFlip = 0x40 // in a state, whose other bits are the row of the table: the more probable symbol
	laneIdle = 47   // a state for lanes without work, in which decoding changes nothing
)

// lanes has the constants of the assembly code and what it keeps in memory. It must be
// aligned to 64 bytes.
type lanes struct {
	qe      [64]uint16    // by state
	next    [2][128]uint8 // state after the more probable symbol, and after the other
	slot    [4][64]uint8  // places of the states in the registers
	near    [128]uint8    // from bits of a window to parts of the number of a context
	cross   [128]uint8    // the same for signs
	context [128]uint8    // from these numbers to slots
	high    [32]uint32    // bit of a coefficient in the upper half of a window
	low     [32]uint32    // and in the lower one
	later   [32]uint32    // its neighbors that are scanned after it
	shift   [64]uint8     // moves its neighbors to the top of a window
	flip    [16]uint32
	half    [16]uint32
	still   [16]uint32
	idle    [16]uint32
	lane    [16]uint32
	spent   [16]uint32
	far     [16]uint32
	turnW   [16]uint32
	turnG   [16]uint32
	maskW   [16]uint32
	maskG   [16]uint32
	upper   [16]uint32
	ones    [16]uint32
	upright [16]uint32
	first   [16]uint32
	copy0   [16]uint32
	copy2   [16]uint32
	scant   [16]uint32
	blank   [16]uint32
	column  [16]uint32
	run     [16]uint32
	plain   [16]uint32
	sixteen [64]uint8 // numbers of the bytes in 128 bits
	left    [16]uint32
	two     [16]uint32

	// For all units of a stripe
	rows     [64]uint8 // where the windows are in their row
	even     [64]uint8 // where their columns are
	uneven   [64]uint8
	nibble   [8]uint64
	top      [8]uint64
	window   [8]uint64
	notBelow [8]uint64
	above    [8]uint64

	bytes   [64]uint8 // from eight rows of bits to the bytes of eight coefficients each
	select8 [64]uint8
	signs   [4][64]uint8
	pick    [4][64]uint8
	pickUp  [4][64]uint8
	share   [128]uint64 // 1<<32 divided by qe, if no is the more probable symbol

	spill [2]laneSpill
	regs  [8][16]uint32
	temp  [8]uint64

	// Where each lane is in its code-block
	at     [16]uintptr // the window, or in a refinement pass where the ones go
	before [16]uintptr // where those of the unit before go
	data   [16]uintptr
	block  [16]uintptr
	masks  [16]uintptr // the same, or 8 stripes further on
	unit   [16]uint64  // its number since masks
	units  [16]uint64  // left in these 8 stripes
	later8 [16]uint64  // and in the next ones
	open   [2][16]uint64
	base   [16]uint32 // position of the bits that were last put in the registers
	state  [16]uint32 // of the context for runs
	end    [16]uint32

	offset            [64]uint16 // of the windows
	bit               [16]uint16
	inner, row0, row3 uint64
	jobs, jobsEnd     uintptr
	toggle            uintptr
	odd, busy         uint32
	runs              uint32 // lanes in which a symbol for a whole column is being decoded
	lost              uint32
	spare             [32]uint8 // bits that are set

	none laneBlock // of lanes that have not begun
}

// laneSpill has registers for the scalar code to read. It does so in the next step, so
// there are two of them.
type laneSpill struct {
	whi, wlo, ghi, glo, dhi, dlo [16]uint32
	a, c, last, at               [16]uint32 // only written in cleanup passes
}

func newLanes() *lanes {
	b := make([]byte, unsafe.Sizeof(lanes{})+64)
	l := (*lanes)(unsafe.Pointer(&b[-uintptr(unsafe.Pointer(&b[0]))&63]))
	for i := range 128 {
		row, likely := i&63, i>>6
		l.next[0][i], l.next[1][i] = laneIdle, laneIdle
		if row < mq.Rows {
			qe, mps, lps, swap := mq.Row(row)
			l.qe[row] = uint16(qe)
			after := likely
			if swap {
				after ^= 1
			}
			l.next[0][i], l.next[1][i] = uint8(mps|likely<<6), uint8(lps|after<<6)
			if likely == 0 {
				l.share[i] = 1<<32/uint64(qe) + 1
			}
		}
	}
	for i := range 64 {
		for j := range 4 {
			l.slot[j][i] = uint8(j<<6 | i)
		}
		l.offset[i] = uint16((i>>3+1)*64 + 56 - 6*(i&7))
	}
	fill := func(v *[16]uint32, x uint32) {
		for i := range v {
			v[i] = x
		}
	}
	fill(&l.flip, laneFlip)
	fill(&l.half, 1<<31)
	fill(&l.still, laneIdle*0x01010101)
	fill(&l.spent, 1<<17-1)
	fill(&l.scant, 1<<13-1)
	fill(&l.blank, 0xffffc000)
	fill(&l.column, 0xf0000000)
	fill(&l.run, 0x08083006) // the last kind, and no sign
	fill(&l.far, 22)         // the shifts of these coefficients and of those after them are 32 or more
	fill(&l.upper, 0xffff0000)
	fill(&l.two, 0x02020202)
	fill(&l.ones, 0x01010101)
	fill(&l.first, 1<<31)
	for i := range uint32(16) {
		l.lane[i] = i * 4 * 0x01010101
		l.idle[i] = l.lane[i] | uint32(laneSlot(laneUniform))*0x01010101
		l.left[i] = (i & 3) * 0x04040404
		l.plain[i] = l.lane[i] | uint32(laneSlot(laneSign))*0x01010101
		l.copy0[i] = (i&3)*0x04040404 + 0x00000000
		l.copy2[i] = (i&3)*0x04040404 + 0x02020202
		l.bit[i] = 1 << i
		// The neighbors come in the upper bits, from left to right, and each column from top
		// to bottom, six bits apart. Two bytes take them for significance: up and those on the
		// left, down and those on the right. The other two take the four direct neighbors,
		// also from the negative ones, whose bits come next to theirs.
		odd := (i & 1) * 0x20202020
		l.turnW[i], l.turnG[i] = 0x12191119+odd, 0x11180000+odd
	}
	fill(&l.maskW, 0x21214771)
	fill(&l.maskG, 0x42420000)
	fill(&l.upright, 0x00200000)
	for i := range 32 {
		x, y := i>>2, i&3
		p := 6*x + y
		l.shift[i] = uint8(p)
		w := uint64(1) << (63 - 7 - p)
		l.high[i], l.low[i] = uint32(w>>32), uint32(w)
		for dx := range 2 {
			for dy := -1; dy <= 1; dy++ {
				if x+dx < 8 && y+dy >= 0 && y+dy < 4 && (dx > 0 || dy > 0) {
					l.later[i] |= 1 << (31 - (4*(x+dx) + y + dy))
				}
			}
		}
	}
	l.tables()
	l.stripes()
	l.inner, l.row0, l.row3, l.odd = unitInner, unitRow0, unitRow3, 0xaaaaaaaa
	l.toggle = uintptr(unsafe.Pointer(&l.spill[0])) ^ uintptr(unsafe.Pointer(&l.spill[1]))
	return l
}

// Numbers that stand for contexts: 0 for none, then those for significance by the neighbors
// in the row, in the column, and diagonal ones, those in the sub-band with high-pass rows
// and columns, one for a run, and those for signs, around the one without neighbors.
const (
	codeNear   = 1
	codeHigh   = codeNear + 45
	codeRun    = codeHigh + 25
	codeCross  = 96
	codeNoSign = 120
)

// Kinds of sub-bands in laneBlock.kinds
const (
	kindAcross = iota // the row counts more
	kindDown          // the column does
	kindHigh
	kindRun // not a sub-band, but four coefficients at once
)

// stripes sets the constants for the code that has all units of a stripe at once.
func (l *lanes) stripes() {
	for i := range 64 {
		unit, b := i>>3, i&7
		l.sixteen[i] = uint8(i & 15)
		l.rows[i] = uint8(56 - 6*unit + b)
		l.even[i] = uint8(13 + 12*(b&3))
		l.uneven[i] = uint8(11 + 12*(b&3))
		// The rows come in pairs of qwords, each for two units: the first one with the fifth,
		// and so on. Byte b of a qword of the result is from row b.
		l.bytes[i] = uint8(16*(b&3) + 8*(b>>2) + unit>>2*4 + 3 - unit&3)
		l.select8[i] = 0x80 >> b
		for row := range 4 {
			l.signs[row][i] = uint8(31 - 4*b - row)
			l.pick[row][i], l.pickUp[row][i] = 0x80, 0x80
			switch i & 3 {
			case 0:
				l.pick[row][i] = uint8(i&15 + row)
			case 1:
				l.pickUp[row][i] = uint8(i&15 - 1 + row)
			}
		}
	}
	for i := range 8 {
		l.nibble[i] = 0xf0f0f0f0f0f0f0f0
		l.top[i] = 0xffffffff00000000
		l.window[i] = ^uint64(15)
		l.notBelow[i] = ^uint64(0x0410410410410410)
		l.above[i] = 0x8208208208208200
	}
	for i := range l.spare {
		l.spare[i] = 0xff
	}
}

func (l *lanes) tables() {
	for i := range 128 {
		bit := func(n int) int { return i >> n & 1 }
		if bit(3) == 1 {
			direct, side, corners := bit(5), bit(0), bit(4)+bit(6) // left, up, and diagonal
			l.near[i] = [4]uint8{
				uint8(codeNear + 15*direct + 5*side + corners), uint8(codeNear + 5*direct + 15*side + corners),
				uint8(codeHigh + 5*(direct+side) + corners), codeRun,
			}[i>>1&3]
		} else {
			direct, side, corners := bit(1), bit(6), bit(0)+bit(2) // right, down, and diagonal
			l.near[i] = [4]uint8{
				uint8(15*direct + 5*side + corners), uint8(5*direct + 15*side + corners), uint8(5*(direct+side) + corners), 0,
			}[i>>4&3]
		}
		one := func(n int) int { return bit(n) * (1 - 2*bit(n+1)) }
		switch {
		case bit(3) == 1:
			l.cross[i] = codeNoSign / 2
		case bit(2) == 0:
			l.cross[i] = uint8(codeCross/2 + 5*one(5) + one(0)) // left, up
		default:
			l.cross[i] = uint8(codeCross/2 + 5*one(0) + one(5)) // right, down
		}
	}
	for i := range l.context {
		l.context[i] = laneSlot(laneUniform)
	}
	for i := range 45 {
		l.context[codeNear+i] = laneSlot(contextOf(0, i/15, i/5%3, i%5))
	}
	for i := range 25 {
		l.context[codeHigh+i] = laneSlot(contextOf(3, min(i/5, 2), i/5-min(i/5, 2), i%5))
	}
	l.context[codeRun] = laneSlot(laneRun)
	for h := -2; h <= 2; h++ {
		for v := -2; v <= 2; v++ {
			x, y := max(-1, min(1, h)), max(-1, min(1, v))
			if x < 0 || x == 0 && y < 0 {
				x, y = -x, -y
			}
			l.context[codeCross+5*h+v] = laneSlot(uint8(laneSign + 3*x + y))
		}
	}
}

// laneSlot returns where the registers have the state of a context, which is the byte of the
// lane's element and, in the upper bits, the number of the register.
func laneSlot(context uint8) uint8 { return context>>2<<6 | context&3 }

// contextOf returns the context for significance in a sub-band by the number of significant
// neighbors in the row, in the column, and diagonal ones.
func contextOf(orient, h, v, d int) uint8 {
	f := min(h, 1)<<3 | h>>1<<5 | min(v, 1)<<1 | v>>1<<7
	for i, at := range [4]int{0, 2, 6, 8} {
		if i < d {
			f |= 1 << at
		}
	}
	return zeroCoding[orient][f]
}

// kindsOf returns laneBlock.kinds for a sub-band.
func kindsOf(orient uint8) uint32 {
	kind := [4]uint32{kindAcross, kindDown, kindAcross, kindHigh}[orient]
	return 0x08 | kind<<1 | kind<<12 | 0x04<<24
}

// begin prepares the block for its first pass. The data is a segment that tile.segment made.
func (b *laneBlock) begin(orient uint8, data []byte) {
	b.kinds = kindsOf(orient)
	b.states = [16]uint8{0: 4, laneRun: 3, laneUniform: laneIdle}
	b.refine = [4]uint8{0: laneIdle}
	b.a = 1 << 31
	b.c = uint32(peek(data, 0) >> 33)
	b.pos, b.end = 31, uint32(8*(len(data)-mq.Ones))
	b.data = uintptr(unsafe.Pointer(&data[0]))
}

// validIn returns the coefficients of unit u in stripe s that are in a block of w by h.
func validIn(w, h, s, u int) uint32 {
	columns := max(0, min(8, w-8*u))
	v := uint32(uint64(0xffffffff) << (32 - 4*columns))
	if rows := h - 4*s; rows < 4 {
		v &= 0x11111111 * (15 &^ (15 >> rows))
	}
	return v
}

// rest leaves all lanes without work.
func (l *lanes) rest(blocks []*laneBlock) {
	none := uintptr(unsafe.Pointer(&l.none))
	for i := range l.base {
		l.at[i], l.block[i], l.masks[i] = none+64, none, none
		l.units[i], l.later8[i], l.open[0][i], l.open[1][i] = 0, 0, 0, 0
		l.base[i], l.end[i], l.data[i] = 0, 0, uintptr(unsafe.Pointer(&l.spare))
	}
	l.busy = 0xffff
	l.jobs = uintptr(unsafe.Pointer(&blocks[0]))
	l.jobsEnd = l.jobs + uintptr(len(blocks))*unsafe.Sizeof(blocks[0])
}

// significance16, refinement16, and cleanup16 decode a pass of each block.
//
//go:noescape
func significance16(l *lanes, blocks **laneBlock)

//go:noescape
func refinement16(l *lanes, blocks **laneBlock)

//go:noescape
func cleanup16(l *lanes, blocks **laneBlock)

func (l *lanes) significance(blocks []*laneBlock) {
	l.rest(blocks)
	significance16(l, &blocks[0])
}

func (l *lanes) cleanup(blocks []*laneBlock) {
	l.rest(blocks)
	cleanup16(l, &blocks[0])
}

func (l *lanes) refinement(blocks []*laneBlock) {
	l.rest(blocks)
	for i := range l.at {
		l.at[i], l.before[i] = uintptr(unsafe.Pointer(&l.lost)), uintptr(unsafe.Pointer(&l.lost))
	}
	refinement16(l, &blocks[0])
}

// beforeSignificance ends a bit plane of each block and prepares the next one.
//
//go:noescape
func beforeSignificance(l *lanes, blocks **laneBlock, n int)

// afterSignificance prepares the other two passes of a bit plane.
//
//go:noescape
func afterSignificance(l *lanes, blocks **laneBlock, n int)

// laneInts and laneFloats write a block to dst. With half, its last pass was a significance
// pass, and with deep it uses the first half of the bit planes.
//
//go:noescape
func laneInts(l *lanes, b *laneBlock, dst *int32, stride, columns int, half, deep, shift uint64)

//go:noescape
func laneFloats(l *lanes, b *laneBlock, dst *int32, stride, columns int, half, deep uint64, scale float32)

// laneWords is like laneInts for 16 bits.
//
//go:noescape
func laneWords(l *lanes, b *laneBlock, dst *int16, stride, columns int, half, deep, shift uint64)
