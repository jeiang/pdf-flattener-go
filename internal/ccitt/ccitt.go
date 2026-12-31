// Package ccitt decodes CCITT Group 3 and Group 4 fax data (ITU-T T.4 and T.6).
package ccitt

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

var (
	// ErrCorrupt reports data that stops making sense before the last row.
	ErrCorrupt = errors.New("ccitt: corrupt data")
	// ErrTooLarge reports data that holds more rows than the limit allows.
	ErrTooLarge = errors.New("ccitt: image exceeds the limit")
)

// Params are the parameters of a PDF CCITTFaxDecode filter.
type Params struct {
	K         int // below 0 Group 4, 0 Group 3 one-dimensional, above 0 mixed
	Columns   int
	Rows      int  // rows to produce, 0 for as many as the data holds
	ByteAlign bool // rows start at byte boundaries
	BlackIs1  bool
}

const (
	lead     = 2  // entries before a row's first change, so that looking back needs no check
	ends     = 24 // entries behind its last one, which no step gets past
	modeBits = 10

	leastBlank = 6       // blank rows that search goes on behind
	proof      = 1 << 14 // bits that hardly make sense by chance
	trials     = 64      // how often search may read as much as there is
	mostTrial  = 1 << 28 // bits that it may read for one image, which takes about two seconds
)

// Decoder holds buffers that decoding reuses. The zero value is ready.
type Decoder struct {
	Work int // about how many nanoseconds the last image took, besides some for each byte of its data

	src []byte
	pos int
	buf uint64 // unread bits, highest first
	n   uint   // how many of them are valid
	end bool   // the data has run out

	columns int32
	// Positions where the color changes, starting with the first black pixel, after
	// lead entries of -1 and followed by entries equal to columns.
	ref, cur   []int32
	nref, ncur int
	row        []uint64
	align      bool // rows start at byte boundaries
	trial      int  // bits that search may still read
	odd        int  // Group 3 rows that do not make sense, and 1 if some are missing

	// For Next.
	list   *list
	tables *tables
	count  int  // bytes listed
	at     int  // position in the part of the next row's first byte behind its tag
	size   int  // of the part once it is done
	width  int  // bytes of a row with its tag
	left   int  // rows to go
	first  bool // the first row is to come
	gap    int  // white rows to come before the data goes on
	lost   bool // the gap follows a fault, and its size is not known yet

	spans, listed     int   // how many there are, and how many of them became bytes
	base              int   // position in the part that spans count from
	tagAbove, tagHere int32 // the span for a tag, from the row's first pixel
}

// reset prepares for the rows in src.
func (d *Decoder) reset(src []byte, p Params) {
	*d = Decoder{Work: d.Work, src: src, columns: int32(p.Columns), ref: d.ref, cur: d.cur, row: d.row, list: d.list}
	d.align, d.trial = p.ByteAlign, min(8*trials*len(src), mostTrial)
	size := p.Columns + lead + padding
	if cap(d.ref) < size {
		// The vector code tells colors by the address, for which Go aligns these to 8 bytes.
		d.ref, d.cur = make([]int32, size), make([]int32, size)
	}
	d.ref, d.cur = d.ref[:size], d.cur[:size]
	d.ref[0], d.ref[1], d.cur[0], d.cur[1] = -1, -1, -1, -1
	d.blankAbove()
	words := p.Columns/64 + 1
	if cap(d.row) < words {
		d.row = make([]uint64, words)
	}
	d.row = d.row[:words]
	clear(d.row)
}

func (d *Decoder) blankAbove() {
	d.nref = lead
	d.close(d.ref, lead)
}

func (d *Decoder) refill() {
	if len(d.src)-d.pos >= 8 {
		d.buf |= binary.BigEndian.Uint64(d.src[d.pos:]) >> (d.n & 63)
		d.pos += int((63 - d.n) >> 3)
		d.n |= 56
		return
	}
	for d.n <= 56 {
		if d.pos >= len(d.src) {
			d.end = true
			return
		}
		d.buf |= uint64(d.src[d.pos]) << (56 - d.n)
		d.pos++
		d.n += 8
	}
}

func (d *Decoder) skip(n uint) {
	if n >= d.n { // which can be 64
		d.buf, d.n = 0, 0
		return
	}
	d.buf <<= n & 63
	d.n -= n
}

// nextByte skips the rest of the current one.
func (d *Decoder) nextByte() { d.skip(d.n & 7) }

// What is between two rows, besides an end-of-line code that Group 3 data can have.
const (
	fillBefore = iota // any number of zeros if there is a code, otherwise nothing
	alignFirst        // zeros up to a byte boundary, where the code or the row starts
	alignRow          // zeros behind the code, up to a byte boundary where the row starts
	ways
)

// Fits reports whether there can be such rows, and whether they take no more than limit bytes.
func (p Params) Fits(limit int) bool {
	return p.Columns > 0 && p.Columns <= 1<<20 && p.Rows >= 0 && p.Rows <= 1<<24 && p.Rows*((p.Columns+7)/8) <= limit
}

// Decode appends the rows in src to dst, each padded to whole bytes, up to limit bytes.
// It returns the position in src after the last row. When the data ends before
// p.Rows rows, the missing ones are white.
func (d *Decoder) Decode(dst, src []byte, p Params, limit int) (out []byte, used int, err error) {
	d.Work = 0
	if !p.Fits(limit) {
		return dst, 0, ErrCorrupt
	}
	way := fillBefore
	if p.ByteAlign {
		way = alignFirst
	}
	out, used, err = d.decode(dst, src, p, limit, way)
	if p.K < 0 || d.odd == 0 {
		return out, used, err
	}
	// Encoders disagree on what ByteAlign means for end-of-line codes, and some data does not
	// keep to it. The way that makes the most sense of the rows is right.
	least, best := d.odd, way
	for other := range ways {
		if other != way {
			if out, _, _ = d.decode(out[:len(dst)], src, p, limit, other); d.odd < least {
				least, best = d.odd, other
			}
		}
	}
	return d.decode(out[:len(dst)], src, p, limit, best)
}

func (d *Decoder) decode(dst, src []byte, p Params, limit, way int) (out []byte, used int, err error) {
	d.reset(src, p)
	stride := (p.Columns + 7) / 8
	white := ^uint64(0)
	if p.BlackIs1 {
		white = 0
	}
	start := len(dst)
	defer func() { d.Work += 4 * (len(out) - start) }()
	dst = pool.More(dst, p.Rows*stride+8*len(d.row)+8)
	most := p.Rows
	if most == 0 {
		most = limit/stride + 1 // of which the last one says that there are more
	}
	rows := 0
	with, without := 0, 0 // rows before an end-of-line code, and the other ones except the last
	twoDim := p.K < 0
	if p.K >= 0 {
		d.eol()
		twoDim = p.K > 0 && !d.tag()
	}
	for rows < most {
		d.refill()
		if d.n == 0 {
			break
		}
		if p.K < 0 && d.nref == lead && d.buf>>63 != 0 && rows > 0 && !p.ByteAlign {
			// Blank rows below a blank row take one bit each.
			k := min(uint(bits.LeadingZeros64(^d.buf)), d.n, uint(most-rows))
			d.skip(k)
			dst = pool.More(dst, int(k)*stride)
			for range k {
				dst = append(dst, dst[len(dst)-stride:]...)
			}
			rows += int(k)
			continue
		}
		var ok, same bool
		if twoDim {
			ok, same = d.row2D()
		} else {
			ok = d.row1D()
		}
		if !ok && d.ncur == lead && d.atEnd() {
			break
		}
		if same && rows > 0 {
			dst = pool.More(dst, stride)
			dst = append(dst, dst[len(dst)-stride:]...)
		} else {
			dst = d.emit(dst, stride, white)
			d.ref, d.cur, d.nref = d.cur, d.ref, d.ncur
		}
		rows++
		if !ok {
			err = ErrCorrupt
			d.odd++
			if p.K < 0 && p.Rows > 0 {
				gap := d.search(p.Rows - rows)
				for range gap * stride {
					dst = append(dst, byte(white))
				}
				rows += gap
			} else if p.K < 0 || !d.resync() {
				break
			}
		} else if way == alignFirst {
			d.nextByte()
		}
		if p.K >= 0 {
			code := d.eol()
			if code {
				with++
			} else if rows < most {
				without++
			}
			twoDim = p.K > 0 && !d.tag()
			if way == alignRow {
				d.nextByte()
			}
			if code && d.returnToControl() {
				break
			}
		}
	}
	if p.K < 0 {
		// The code that ends the data belongs to it, even where the row count is enough.
		if d.refill(); d.buf>>(64-24) == 0x001001 && d.n >= 24 {
			d.skip(24)
		}
	}
	if p.Rows == 0 && rows == most {
		return dst[:len(dst)-stride], d.pos, ErrTooLarge
	}
	d.odd += min(with, without) // all rows end alike
	if missing := p.Rows - rows; missing > 0 {
		d.odd++
		at := len(dst)
		dst = dst[:start+p.Rows*stride]
		for i := at; i < len(dst); i++ {
			dst[i] = byte(white)
		}
	}
	return dst, max(d.pos-int(d.n/8), 0), err
}

// close ends the list of changes at n with entries no position can pass.
func (d *Decoder) close(list []int32, n int) {
	for i := range ends {
		list[n+i] = d.columns
	}
}

// emit appends the current row to dst as pixels.
func (d *Decoder) emit(dst []byte, stride int, white uint64) []byte {
	row := d.row
	for _, x := range d.cur[lead : d.ncur+d.ncur&1] {
		row[x>>6] ^= ^uint64(0) >> (x & 63)
	}
	at := len(dst)
	dst = pool.More(dst, 8*len(row)+8)
	out := dst[at : at+8*len(row)]
	color := uint64(0) // all ones while black
	for i, w := range row {
		w ^= color
		color = -(w & 1)
		binary.BigEndian.PutUint64(out[8*i:], w^white)
		row[i] = 0
	}
	return dst[:at+stride]
}

// modes maps the next bits to a run of vertical codes: their count in bits 8-15,
// the bits they take in 0-7, and their offsets from bit 16 on. When the first code
// is another one, the count is 0 and bits 16-23 hold its kind.
var modes [1 << modeBits]uint64

const (
	modePass = 1 + iota
	modeHorizontal
)

const maxVertical = 6 // offsets per entry of modes

func init() {
	vertical := []struct {
		code string
		off  int8
	}{{"1", 0}, {"011", 1}, {"010", -1}, {"000011", 2}, {"000010", -2}, {"0000011", 3}, {"0000010", -3}}
	for i := range modes {
		var e uint64
		used, count := 0, 0
	next:
		for count < maxVertical {
			for _, v := range vertical {
				n := len(v.code)
				if used+n <= modeBits && i>>(modeBits-used-n)&(1<<n-1) == parse(v.code) {
					e |= uint64(uint8(v.off)) << (16 + 8*count)
					used += n
					count++
					continue next
				}
			}
			break
		}
		if count == 0 {
			switch {
			case i>>(modeBits-4) == 1:
				e, used = modePass<<16, 4
			case i>>(modeBits-3) == 1:
				e, used = modeHorizontal<<16, 3
			}
		}
		modes[i] = e | uint64(count)<<8 | uint64(used)
	}
}

// verticalBits is the length of the vertical code for an offset, indexed by offset+3.
var verticalBits = [7]uint8{7, 6, 3, 1, 3, 6, 7}

// row2D decodes a row coded relative to the previous one into cur. It reports
// whether the codes were valid, and whether the row equals the previous one.
func (d *Decoder) row2D() (ok, same bool) {
	ref, cur, columns := d.ref, d.cur[:len(d.ref)], d.columns
	n, bi := lead, lead
	a0 := int32(-1)
	same = true
	for a0 < columns {
		if d.n < 32 {
			d.refill()
		}
		e := modes[d.buf>>(64-modeBits)]
		count := e >> 8 & 0xff
		if count == 0 {
			if uint(e&0xff) > d.n {
				e = 0
			}
			d.skip(uint(e & 0xff))
			switch e >> 16 {
			case modePass:
				a0 = ref[bi+1]
				if a0 < columns {
					bi += 2
				}
				same = false
				continue
			case modeHorizontal:
				first, ok1 := d.run(n & 1)
				second, ok2 := d.run(n&1 ^ 1)
				if !ok1 {
					return d.fail(n), false
				}
				same = false
				a0 = min(max(a0, 0)+first, columns)
				n = add(cur, n, a0)
				if !ok2 {
					return d.fail(n), false
				}
				a0 = min(a0+second, columns)
				n = add(cur, n, a0)
				if a0 == 0 && n == lead {
					a0 = -1 // some encoders start rows with runs of no pixels
				}
				for ref[bi] <= a0 && ref[bi] < columns {
					bi += 2
				}
				continue
			}
			return d.fail(n), false
		}
		used := uint(e & 0xff)
		offs := e >> 16
		if offs&(1<<(8*count)-1) != 0 {
			same = false
		}
		for i := range count {
			a1 := ref[bi] + int32(int8(offs))
			if a1 <= a0 || a1 >= columns {
				if a1 < a0 || a1 < 0 {
					return d.fail(n), false
				}
				if a1 >= columns {
					// The row is complete. Give back the codes after this one.
					a0 = columns
					used = 0
					for k := range i + 1 {
						used += uint(verticalBits[int8(e>>(16+8*k))+3])
					}
					n = add(cur, n, columns)
					break
				}
			}
			offs >>= 8
			n = add(cur, n, a1)
			a0 = a1
			bi++
			if ref[bi-2] > a0 {
				bi -= 2
			}
			for ref[bi] <= a0 && ref[bi] < columns {
				bi += 2
			}
		}
		if used > d.n {
			return d.fail(n), false
		}
		d.skip(used)
	}
	d.finish(n)
	return true, same && d.ncur == d.nref
}

// add appends a change at x. Two changes at the same place cancel out.
func add(cur []int32, n int, x int32) int {
	if cur[n-1] == x {
		return n - 1
	}
	cur[n] = x
	return n + 1
}

// finish ends the row in cur, whose first n entries are set.
func (d *Decoder) finish(n int) {
	if n > lead && d.cur[n-1] == d.columns {
		n--
	}
	d.close(d.cur, n)
	d.ncur = n
}

// fail ends a row at a fault, leaving the rest of it white.
func (d *Decoder) fail(n int) bool {
	if n&1 != 0 {
		n-- // drop the black run that was open
	}
	d.finish(n)
	return false
}

func (d *Decoder) row1D() bool {
	cur, columns := d.cur, d.columns
	n := lead
	at := int32(0)
	for color := 0; at < columns; color ^= 1 {
		r, ok := d.run(color)
		if !ok {
			return d.fail(n)
		}
		if at += r; at > columns {
			at = columns
			d.odd++
		}
		n = add(cur, n, at)
	}
	d.finish(n)
	return true
}

// run reads the length of a white (0) or black (1) run. All that are longer than a row
// count as one pixel more than it.
func (d *Decoder) run(color int) (int32, bool) {
	total := int32(0)
	for {
		if d.n < 13 {
			d.refill()
		}
		var e uint16
		if color == 0 {
			if e = whiteCodes[d.buf>>(64-9)]; e == 0 && d.buf>>(64-7) == 0 {
				e = longCodes[d.buf>>(64-12)&31]
			}
		} else {
			if e = blackCodes[d.buf>>(64-7)]; e == 0 && d.buf>>(64-4) == 0 {
				e = blackLong[d.buf>>(64-13)&511]
			}
		}
		n := uint(e & 15)
		if n == 0 || n > d.n {
			return 0, false
		}
		d.skip(n)
		r := int32(e >> 4)
		total = min(total+r, d.columns+1)
		if r < 64 {
			return total, true
		}
	}
}

// eol skips fill bits and an end-of-line code, if there is one.
func (d *Decoder) eol() bool {
	for {
		d.refill()
		zeros := uint(bits.LeadingZeros64(d.buf))
		if zeros >= d.n {
			if d.end || d.n < 11 {
				return false
			}
			d.skip(d.n - 11)
			continue
		}
		if zeros < 11 {
			return false
		}
		d.skip(zeros + 1)
		return true
	}
}

// tag reads the bit that marks the next row as one-dimensional.
func (d *Decoder) tag() bool {
	d.refill()
	one := d.buf>>63 != 0
	d.skip(1)
	return one
}

// atEnd reports whether only padding or an end-of-block code is left.
func (d *Decoder) atEnd() bool {
	d.refill()
	return d.buf == 0 && d.end || d.buf>>(64-12) == 1 && d.n >= 12
}

// returnToControl reports whether another end-of-line code follows one, which ends the data.
// No row starts with as many zeros.
func (d *Decoder) returnToControl() bool {
	d.refill()
	return d.buf>>(64-11) == 0 && d.n >= 12
}

// search looks for Group 4 data that makes sense behind a fault. As the row above is not
// known, it tries to go on behind blank rows. It returns how many white rows come first if
// so many are left: at least one, and all if there is no such data.
func (d *Decoder) search(left int) int {
	if left < 2 || d.align || d.atEnd() {
		return left
	}
	ones := 0
	for at := 8*d.pos - int(d.n); at < 8*len(d.src) && d.trial > 0; at++ {
		if d.src[at>>3]<<(at&7)&0x80 != 0 {
			ones++
			continue
		}
		if ones >= leastBlank {
			if rows := d.try(at, left); rows > 0 {
				d.seek(at)
				return left - rows
			}
		}
		ones = 0
	}
	d.blankAbove()
	return left
}

// seek goes to a bit where a row starts below a blank one.
func (d *Decoder) seek(at int) {
	d.pos, d.buf, d.n, d.end = at>>3, 0, 0, false
	d.refill()
	d.skip(uint(at & 7))
	d.blankAbove()
}

// try returns how many rows there are from a bit up to the end of the data, 0 if they are
// too many. If a fault comes first, it returns left-1 if the codes made sense for long
// before it, otherwise 0.
func (d *Decoder) try(at, left int) int {
	d.seek(at)
	defer func() {
		read := 8*d.pos - int(d.n) - at
		d.trial -= read
		d.Work += 8 * read
	}()
	for rows := range left {
		if d.refill(); d.n == 0 {
			return rows
		}
		if ok, _ := d.row2D(); !ok {
			if d.ncur == lead && d.atEnd() {
				return rows
			}
			if 8*d.pos-int(d.n)-at >= proof {
				return left - 1
			}
			return 0
		}
		d.ref, d.cur, d.nref = d.cur, d.ref, d.ncur
	}
	return 0
}

// resync looks for the next end-of-line code without passing it.
func (d *Decoder) resync() bool {
	for {
		d.refill()
		if d.n < 12 {
			return false
		}
		if d.buf>>(64-12) == 1 {
			return true
		}
		d.skip(1)
	}
}
