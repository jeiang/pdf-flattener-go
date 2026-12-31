package ccitt

import (
	"strings"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

const (
	partLimit = 1 << 16   // bytes listed that end a part
	spanLimit = 1 << 10   // spans that rowsWide stops at
	widest    = 1<<16 - 8 // columns that Start accepts
	padding   = 64        // entries behind a row's that the vector code may touch

	tagSub = 1
	tagUp  = 2
)

// Part is some rows behind the filters of PNG: a tag comes before each, and a byte that
// equals the one above is zero. Val holds the bytes that are not, and Pos where they are,
// counted from the start of the part.
type Part struct {
	Pos  []uint32
	Val  []uint8
	Size int // of the part, in bytes
	Last bool
}

// Append appends the pixels of the rows, of stride bytes each, to those of the parts before.
func (p Part) Append(dst []byte, stride int) []byte {
	pos, val := p.Pos, p.Val[:len(p.Pos)]
	for i := 0; i < len(pos); {
		tag, from, start := val[i], int(pos[i])+1, len(dst)
		i++
		if tag == tagSub {
			last := uint8(0)
			for x := range stride {
				if i < len(pos) && int(pos[i]) == from+x {
					last += val[i]
					i++
				}
				dst = append(dst, last)
			}
			continue
		}
		dst = append(dst, dst[start-stride:]...)
		row := dst[start:]
		for ; i < len(pos) && int(pos[i])-from < len(row); i++ {
			row[int(pos[i])-from] += val[i]
		}
	}
	return dst
}

// list holds the bytes of a part, and what is to become some of them: spans of pixels that
// differ from those above, in order. A span lies between a change above and one in its row.
// The pixels are black in the row if its change comes first and is one to black, or if
// neither is the case. The tag before a row takes the form of a span.
type list struct {
	pos [partLimit + widest/8 + padding]uint32
	val [partLimit + widest/8 + padding]uint8

	above [spanLimit + widest + padding]uint32
	here  [spanLimit + widest + padding]uint32
	sides [spanLimit + widest + padding]uint32
}

const (
	sideWhite = 4 // set in sides if the change is one to white
	sideTag   = 1
)

// Start prepares Next for Group 4 data. It reports whether Next can deal with it, which
// it can unless the number of rows is unknown or they are very wide.
func (d *Decoder) Start(src []byte, p Params) bool {
	stride := (p.Columns + 7) / 8
	if p.K >= 0 || p.Columns <= 0 || p.Columns > widest || p.Rows <= 0 {
		return false
	}
	d.Work = 16 * p.Rows // even those that are not in the data
	d.reset(src, p)
	if d.list == nil {
		d.list = new(list)
	}
	buildTables()
	d.tables = &rowTables[0]
	if !p.BlackIs1 {
		d.tables = &rowTables[1]
	}
	d.width, d.left, d.first, d.gap, d.lost = stride+1, p.Rows, true, 0, false
	d.at, d.size, d.spans, d.listed = 1, 0, 0, 0
	d.tagAbove, d.tagHere = -1, -2
	if !p.BlackIs1 {
		d.tagAbove, d.tagHere = -2, -1
	}
	return true
}

// Next returns the next rows. Those missing in the data are white.
func (d *Decoder) Next() Part {
	l := d.list
	d.at -= d.size
	d.count, d.size = 0, 0
	for {
		if d.listed < d.spans {
			if !d.listSpans() {
				return Part{l.pos[:d.count], l.val[:d.count], d.size, false}
			}
			continue
		}
		if d.left == 0 || d.count > partLimit {
			d.size = d.at - 1
			return Part{l.pos[:d.count], l.val[:d.count], d.size, d.left == 0}
		}
		if d.first || d.gap > 0 || !d.rowsWide() {
			d.nextRow()
		}
	}
}

// listSpans lists the bytes of the spans up to the last one, or to the end of the row that
// fills the part. It reports whether it did all.
func (d *Decoder) listSpans() bool {
	l := d.list
	for d.listed < d.spans {
		d.spansWide()
		if d.listed < d.spans {
			above, here, side := l.above[d.listed], l.here[d.listed], l.sides[d.listed]
			if side == sideTag && d.count > partLimit {
				d.size = d.base + int(here>>3)
				d.base = -int(here >> 3)
				return false
			}
			black := (side&sideWhite == 0) == (here < above)
			d.pixels(d.base, int(min(above, here)), int(max(above, here)), black)
			d.listed++
		}
	}
	return true
}

func (d *Decoder) nextRow() {
	d.ncur = lead
	d.close(d.cur, lead)
	lost := d.lost
	if d.gap > 0 {
		d.gap--
	} else if d.refill(); d.n == 0 {
		d.gap = d.left
	} else if ok, _ := d.row2D(); !ok {
		d.gap, d.lost = d.left, true
	} else if d.align {
		d.nextByte()
	}
	if d.first {
		d.listFirst()
		d.first = false
	} else {
		d.put(d.at-1, tagUp)
		d.compare()
	}
	d.ref, d.cur, d.nref = d.cur, d.ref, d.ncur
	d.at += d.width
	d.left--
	if lost {
		// The first row of the gap is done, so the one above it is not needed any more.
		d.gap, d.lost = d.search(d.left+1)-1, false
	}
}

// put adds v to the byte at position p, which is not before the last one listed.
func (d *Decoder) put(p int, v uint8) {
	l, n := d.list, d.count
	if n > 0 && int(l.pos[n-1]) == p {
		l.val[n-1] += v
		return
	}
	l.pos[n], l.val[n] = uint32(p), v
	d.count++
}

// compare lists the bytes in which the current row differs from the one above.
func (d *Decoder) compare() {
	ref, cur := d.ref, d.cur
	for i, j := lead, lead; ; {
		x := min(ref[i], cur[j])
		if x >= d.columns {
			return
		}
		if ref[i] == x {
			i++
		}
		if cur[j] == x {
			j++
		}
		if (i^j)&1 != 0 {
			d.pixels(d.at, int(x), int(min(ref[i], cur[j])), j&1 != 0)
		}
	}
}

// pixels lists the bytes from base on with the pixels from lo up to hi, which are either
// black or only black above.
func (d *Decoder) pixels(base, lo, hi int, black bool) {
	sign := 8
	if black {
		sign = 0
	}
	p, last := lo>>3, (hi-1)>>3
	a, b := lo&7, (hi-1)&7<<4
	for ; p < last; p++ {
		d.put(base+p, d.tables.piece[7<<4|sign|a])
		a = 0
	}
	d.put(base+p, d.tables.piece[b|sign|a])
}

// listFirst lists the bytes of the first row, filtered with itself moved by a byte.
func (d *Decoder) listFirst() {
	white := uint64(0)
	if d.tables == &rowTables[1] {
		white = ^white
	}
	d.put(d.at-1, tagSub)
	last, row := uint8(0), d.emit(nil, d.width-1, white)
	for i, v := range row {
		if v != last {
			d.put(d.at+i, v-last)
			last = v
		}
	}
	pool.Put(row)
}

// tables hold what the vector code looks up, for one value of black.
//
// A step takes the codes that say that a change is right below one of the row above, and
// the next other one. If that is not complete, the last of the former takes its place.
type tables struct {
	bits  [1 << stepBits]uint8 // of all codes of the step
	skip  [1 << stepBits]uint8 // codes of the first kind
	kind  [1 << stepBits]uint8 // of the last one
	move  [1 << stepBits]int8  // pixels from the change above to the one here
	spans [1 << stepBits]uint8 // 0 if nothing differs

	// What pixels that turn black add to their byte, by the last one times 16 plus the
	// first, and 8 if they turn white.
	piece [8 * 16]uint8

	// Runs of white, then of black, as run<<8 | bits. The index is the next 13 bits below
	// 1<<9, otherwise the next 9 bits plus 1<<9. Codes for more pixels hold 64 plus how
	// many times 64.
	runs [2 << 10]uint16
}

const (
	stepBits = 10

	kindVertical   = 0
	kindPass       = 1
	kindHorizontal = 2
	kindFault      = 3

	runMore  = 64 << 8
	runFault = 0xffff
)

var rowTables [2]tables // for black 1 and black 0

var buildTables = sync.OnceFunc(func() {
	for i := range rowTables {
		rowTables[i].build(i == 0)
	}
})

func (t *tables) build(blackIs1 bool) {
	codes := []struct {
		code string
		kind uint8
		move int8
	}{{"011", kindVertical, 1}, {"010", kindVertical, -1}, {"000011", kindVertical, 2}, {"000010", kindVertical, -2},
		{"0000011", kindVertical, 3}, {"0000010", kindVertical, -3}, {"0001", kindPass, 0}, {"001", kindHorizontal, 0}}
	for i := range t.bits {
		same := 0
		for same < 8 && i>>(stepBits-1-same)&1 != 0 {
			same++
		}
		t.kind[i] = kindFault
		if same > 0 {
			t.bits[i], t.skip[i], t.kind[i] = uint8(same), uint8(same-1), kindVertical
		}
		for _, c := range codes {
			n := len(c.code)
			if same+n > stepBits || i>>(stepBits-same-n)&(1<<n-1) != parse(c.code) {
				continue
			}
			t.bits[i], t.skip[i], t.kind[i] = uint8(same+n), uint8(same), c.kind
			t.move[i], t.spans[i] = c.move, 1
		}
	}
	for i := range t.piece {
		last, first, white := i>>4, i&7, i&8 != 0
		v := 0xff >> first &^ (0x7f >> last)
		if white == blackIs1 {
			v = -v
		}
		t.piece[i] = uint8(v)
	}
	for i := range t.runs {
		t.runs[i] = runFault
	}
	for color, words := range [2]string{whiteShort + " " + whiteMakeUp, blackShort + " " + blackMakeUp} {
		runs := t.runs[color<<10:][:1<<10]
		for i, code := range strings.Fields(words + " " + sharedMakeUp) {
			if i >= 64 {
				i++ // a run of 64 comes first
			}
			from, width := 0, 13
			if !strings.HasPrefix(code, "0000") {
				from, width = 1<<9, 9
			}
			free := width - len(code)
			for k := range 1 << free {
				runs[from+parse(code)<<free+k] = uint16(i<<8 | len(code))
			}
		}
	}
}
