// Package flate decodes and encodes DEFLATE and zlib data held entirely in memory.
package flate

import (
	"errors"
	"math/bits"
	"unsafe"
)

var (
	ErrCorrupt  = errors.New("flate: corrupt data")
	ErrTooLarge = errors.New("flate: decoded data exceeds the limit")
)

const (
	litBits      = 12 // main litlen table when compound entries are built
	litSmallBits = 11
	distBits     = 8
	preBits      = 7

	litEnough  = 4382 // worst case for 288 symbols, 12 bits, codewords up to 15
	distEnough = 402  // worst case for 32 symbols, 8 bits, codewords up to 15

	outSlack = 4 + 258 + 40 // most one fast loop round may write, overrun included
	inSlack  = 32           // most one fast loop round may read
)

// Decode table entries. The low byte is always the number of bits to consume,
// extra bits included, and bits 8-11 the codeword length alone.
//
//	literal(s):  bit 31 set; bits 15-22 first, bits 23-30 second; bit 12 set for two
//	length:      bits 16-24 base; bit 13 set when a literal in bits 23-30 precedes it
//	end:         bits 15 and 13
//	subtable:    bits 15 and 14; bits 16-30 start; bits 8-11 index bits
//	distance:    bits 16-31 base
const (
	eLiteral  = 1 << 31
	eExcept   = 1 << 15
	eSub      = 1 << 14
	eEnd      = 1 << 13
	eLitLen   = 1 << 13
	eTwo      = 1 << 12
	lit1Shift = 15
	lit2Shift = 23

	lastShortLen = 280 // highest length symbol that fits an entry next to a literal
)

var (
	litResults  [288]uint32
	distResults [32]uint32
	preResults  [19]uint32
)

var preOrder = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

func init() {
	for i := range 256 {
		litResults[i] = eLiteral | uint32(i)<<lit1Shift
	}
	litResults[256] = eExcept | eEnd
	for i := range 31 {
		base, extra := lengthCode(i)
		litResults[257+i] = uint32(base)<<16 | uint32(extra)
	}
	for i := range distResults {
		base, extra := distCode(min(i, 29))
		distResults[i] = uint32(base)<<16 | uint32(extra)
	}
	for i := range preResults {
		preResults[i] = uint32(i) << 16
	}
}

func lengthCode(i int) (base, extra int) {
	switch {
	case i >= 28:
		return 258, 0
	case i < 8:
		return 3 + i, 0
	}
	extra = i/4 - 1
	return 3 + (4+i%4)<<extra, extra
}

func distCode(i int) (base, extra int) {
	if i < 4 {
		return 1 + i, 0
	}
	extra = i/2 - 1
	return 1 + (2+i%2)<<extra, extra
}

// Decoder holds the decode tables. The zero value is ready; reuse avoids allocation.
type Decoder struct {
	lit    [litEnough]uint32
	dist   [distEnough]uint32
	pre    [1 << preBits]uint32
	lens   [288 + 32 + 138]uint8
	sorted [288]uint16
	lbits  uint
	fixed  bool // tables hold the fixed codes
	loop   loopState
}

// loopState is what the fast loop reads and writes.
type loopState struct {
	in     unsafe.Pointer
	inPos  int
	inEnd  int // the loop stops at or after this input position
	out    unsafe.Pointer
	outPos int
	outEnd int // the loop stops at or after this output position
	buf    uint64
	nbits  uint64 // only the low byte counts
	lit    *[litEnough]uint32
	dist   *[distEnough]uint32
	mask   uint64
}

const (
	loopMore = iota // an input or output margin was reached inside a block
	loopEnd         // the end-of-block symbol was consumed
	loopBad         // a distance reaches before the output
)

// bitReader supplies bits lowest first, and zeros past the end of src.
type bitReader struct {
	src    []byte
	pos    int
	buf    uint64
	n      uint // valid bits in buf, bits above them are zero
	excess int  // zero bytes supplied past the end
}

func (r *bitReader) refill() {
	if len(r.src)-r.pos >= 8 {
		r.buf |= load64(r.src, r.pos) << (r.n & 63)
		r.pos += int((63 - r.n) >> 3)
		r.n |= 56
		r.buf &= 1<<(r.n&63) - 1
		return
	}
	r.refillEnd()
}

func (r *bitReader) refillEnd() {
	for r.n < 56 {
		if r.pos < len(r.src) {
			r.buf |= uint64(r.src[r.pos]) << r.n
			r.pos++
		} else {
			r.excess++
		}
		r.n += 8
	}
}

func (r *bitReader) take(n uint) uint {
	v := uint(r.buf & (1<<(n&63) - 1))
	r.buf >>= n & 63
	r.n -= n
	return v
}

// overrun reports whether bits past the end of src have been consumed.
func (r *bitReader) overrun() bool { return r.excess > int(r.n>>3) }

// Zlib appends the decoded form of the zlib stream src to dst, up to limit
// bytes of it (0 means no limit). A wrong header or checksum is tolerated. On
// error it returns what was decoded before the fault.
func (d *Decoder) Zlib(dst, src []byte, limit int) ([]byte, error) {
	if len(src) < 2 {
		return dst, ErrCorrupt
	}
	valid := src[0]&0x0f == 8 && (uint(src[0])<<8|uint(src[1]))%31 == 0
	body := src[2:]
	if valid && src[1]&0x20 != 0 && len(body) >= 4 {
		body = body[4:]
	}
	out, _, err := d.Inflate(dst, body, limit)
	if err != nil && !valid {
		if raw, _, rawErr := d.Inflate(dst, src, limit); rawErr == nil || len(raw) > len(out) {
			return raw, rawErr
		}
		out, _, err = d.Inflate(dst, body, limit)
	}
	return out, err
}

// Inflate appends the decoded form of the raw DEFLATE stream src to dst, up to
// limit bytes of it (0 means no limit), and reports how much of src it used. On
// error it returns what was decoded before the fault.
func (d *Decoder) Inflate(dst, src []byte, limit int) ([]byte, int, error) {
	start := len(dst)
	if limit <= 0 {
		limit = int(^uint(0)>>1) / 2
	}
	if cap(dst)-start < outSlack {
		grown := make([]byte, start, start+max(4*len(src), 1024)+outSlack)
		copy(grown, dst)
		dst = grown
	}
	out, op := dst[:cap(dst)], start
	r := bitReader{src: src}
	for {
		r.refill()
		if r.overrun() {
			return out[:op], r.pos, ErrCorrupt
		}
		final := r.take(1) != 0
		var err error
		switch r.take(2) {
		case 0:
			out, op, err = r.stored(out, op, start+limit)
		case 1:
			if !d.fixed {
				d.loadFixed()
			}
			out, op, err = d.block(&r, out, op, start+limit)
		case 2:
			err = d.readCodes(&r, len(out)-op)
			if err == nil {
				out, op, err = d.block(&r, out, op, start+limit)
			}
		default:
			err = ErrCorrupt
		}
		if err != nil {
			return out[:op], r.pos, err
		}
		if final {
			return out[:op], r.pos - (int(r.n>>3) - r.excess), nil
		}
	}
}

func (r *bitReader) stored(out []byte, op, limit int) ([]byte, int, error) {
	if r.overrun() {
		return out, op, ErrCorrupt
	}
	r.pos -= int(r.n>>3) - r.excess
	r.buf, r.n, r.excess = 0, 0, 0
	rest := r.src[r.pos:]
	if len(rest) < 4 {
		return out, op, ErrCorrupt
	}
	n := int(rest[0]) | int(rest[1])<<8
	if n^0xffff != int(rest[2])|int(rest[3])<<8 {
		return out, op, ErrCorrupt
	}
	rest = rest[4:]
	var err error
	if n > len(rest) {
		n, err = len(rest), ErrCorrupt
	}
	if op+n > limit {
		n, err = limit-op, ErrTooLarge
	}
	if len(out)-op < n+outSlack {
		out = regrow(out, op, n)
	}
	copy(out[op:], rest[:n])
	r.pos += 4 + n
	return out, op + n, err
}

// readCodes reads a dynamic block's code lengths and builds its tables.
func (d *Decoder) readCodes(r *bitReader, room int) error {
	nlit := int(r.take(5)) + 257
	ndist := int(r.take(5)) + 1
	npre := int(r.take(4)) + 4
	var pre [19]uint8
	pre[preOrder[0]] = uint8(r.take(3))
	r.refill()
	for _, sym := range preOrder[1:npre] {
		pre[sym] = uint8(r.take(3))
	}
	d.fixed = false
	if !d.build(d.pre[:], pre[:], preResults[:], preBits, 7, nil) {
		return ErrCorrupt
	}
	lens := &d.lens
	total := nlit + ndist
	for i := 0; i < total; {
		if r.n < 14 {
			r.refill()
			if r.overrun() {
				return ErrCorrupt
			}
		}
		e := d.pre[r.buf&(1<<preBits-1)]
		r.buf >>= e & 63
		r.n -= uint(e & 63)
		sym := e >> 16
		if sym < 16 {
			lens[i] = uint8(sym)
			i++
			continue
		}
		var n int
		var v uint8
		switch sym {
		case 16:
			if i == 0 {
				return ErrCorrupt
			}
			v = lens[i-1]
			n = 3 + int(r.take(2))
		case 17:
			n = 3 + int(r.take(3))
		default:
			n = 11 + int(r.take(7))
		}
		run := lens[i : i+n]
		for k := range run {
			run[k] = v
		}
		i += n
		if i > total {
			return ErrCorrupt
		}
	}
	// Compound entries cost table space and time, which a short block never earns back.
	lb := uint(litSmallBits)
	if len(r.src)-r.pos >= 1024 && room >= outSlack {
		lb = litBits
	}
	if !d.build(d.dist[:], lens[nlit:total], distResults[:], distBits, 15, nil) ||
		!d.build(d.lit[:], lens[:nlit], litResults[:], lb, 15, &d.lbits) {
		return ErrCorrupt
	}
	return nil
}

// block decodes literals and matches up to and including the end-of-block symbol.
func (d *Decoder) block(r *bitReader, out []byte, op, limit int) ([]byte, int, error) {
	mask := uint64(1)<<(d.lbits&63) - 1
	for {
		if len(out)-op < outSlack {
			out = regrow(out, op, 0)
		}
		if op > limit {
			return out, limit, ErrTooLarge
		}
		if len(r.src)-r.pos > inSlack {
			s := &d.loop
			s.in, s.inPos, s.inEnd = unsafe.Pointer(unsafe.SliceData(r.src)), r.pos, len(r.src)-inSlack
			s.out, s.outPos, s.outEnd = unsafe.Pointer(unsafe.SliceData(out)), op, len(out)-outSlack+1
			s.buf, s.nbits, s.mask = r.buf, uint64(r.n), mask
			s.lit, s.dist = &d.lit, &d.dist
			res := loop(s)
			r.n, r.pos, op = uint(s.nbits&63), s.inPos, s.outPos
			r.buf = s.buf & (1<<r.n - 1)
			s.in, s.out = nil, nil
			switch res {
			case loopEnd:
				if op > limit {
					return out, limit, ErrTooLarge
				}
				return out, op, nil
			case loopBad:
				return out, min(op, limit), ErrCorrupt
			}
			continue
		}

		r.refill()
		e := d.lit[r.buf&mask]
		if e&(eLiteral|eSub) == eSub {
			r.take(uint(e & 63))
			e = d.lit[uint64(e>>16)+r.buf&(1<<(e>>8&15)-1)]
		}
		saved := r.buf
		r.take(uint(e & 63))
		if e&(eLiteral|eExcept) == eExcept {
			if r.overrun() {
				return out, op, ErrCorrupt
			}
			return out, min(op, limit), nil
		}
		if e&eLiteral != 0 {
			if r.overrun() {
				return out, op, ErrCorrupt
			}
			out[op] = byte(e >> lit1Shift)
			op++
			if e&eTwo != 0 {
				out[op] = byte(e >> lit2Shift)
				op++
			}
			continue
		}
		n := int(e >> 16)
		if e&eLitLen != 0 {
			out[op] = byte(e >> lit2Shift)
			op++
			n &= 0x7f
		}
		n += int(saved&(1<<(e&63)-1)) >> (e >> 8 & 15)
		r.refill()
		e = d.dist[r.buf&(1<<distBits-1)]
		if e&eExcept != 0 {
			r.take(distBits)
			e = d.dist[uint64(e>>16)+r.buf&(1<<(e>>8&15)-1)]
		}
		dist := int(e>>16) + int(r.take(uint(e&63)))>>(e>>8&15)
		if dist > op || r.overrun() {
			return out, op, ErrCorrupt
		}
		for i := range n {
			out[op+i] = out[op+i-dist]
		}
		op += n
	}
}

// regrow returns out with room for n more bytes and the fast loop's margin after op.
func regrow(out []byte, op, n int) []byte {
	bigger := make([]byte, max(2*len(out), op+n+outSlack+1024))
	copy(bigger, out[:op])
	return bigger
}

func (d *Decoder) loadFixed() {
	l := d.lens[:320]
	for i := range l {
		switch {
		case i < 144:
			l[i] = 8
		case i < 256:
			l[i] = 9
		case i < 280:
			l[i] = 7
		case i < 288:
			l[i] = 8
		default:
			l[i] = 5
		}
	}
	d.build(d.dist[:], l[288:320], distResults[:], distBits, 15, nil)
	d.build(d.lit[:], l[:288], litResults[:], litSmallBits, 15, &d.lbits)
	d.fixed = true
}

// build fills table for the canonical code described by lens and reports whether
// that code is valid. With bitsOut the main table shrinks to the code, and a
// tbits of litBits asks for compound entries.
func (d *Decoder) build(table []uint32, lens []uint8, results []uint32, tbits, maxLen uint, bitsOut *uint) bool {
	var count [16]uint32
	for _, l := range lens {
		count[l&15]++
	}
	for maxLen > 1 && count[maxLen&15] == 0 {
		maxLen--
	}
	var offs [17]uint32
	var used uint32
	for l := uint(1); l <= maxLen; l++ {
		offs[l+1] = offs[l] + count[l]
		used = used<<1 + count[l]
	}
	sorted := &d.sorted
	for sym, l := range lens {
		if l != 0 {
			sorted[offs[l]] = uint16(sym)
			offs[l]++
		}
	}
	if used > 1<<maxLen {
		return false
	}
	if used < 1<<maxLen {
		// Only the empty code and a lone one-bit codeword may be incomplete.
		sym := uint16(0)
		if used != 0 {
			if maxLen != 1 {
				return false
			}
			sym = sorted[0]
		}
		if bitsOut != nil {
			tbits = 1
			*bitsOut = 1
		}
		e := results[sym] + 1<<8 + 1
		for i := range table[:1<<tbits] {
			table[i] = e
		}
		return true
	}

	var pairs *pairSet
	if bitsOut != nil {
		if tbits == litBits {
			pairs = new(pairSet)
		} else {
			tbits = min(tbits, maxLen)
		}
		*bitsOut = tbits
	}

	// Codewords are bit-reversed, so entries repeat every 1<<length slots: grow the
	// table by doubling and each codeword needs a single store.
	var word uint32
	next := 0
	l := uint(1)
	for count[l] == 0 {
		l++
	}
	n := count[l]
	end := uint32(1) << l
	for l <= tbits {
		for ; n > 0; n-- {
			sym := sorted[next]
			next++
			table[word] = results[sym] + uint32(l)<<8 + uint32(l)
			if pairs != nil {
				pairs.add(sym, word, l)
			}
			if word == end-1 {
				for {
					if pairs != nil {
						pairs.fill(table, l)
					}
					if l == tbits {
						return true
					}
					copy(table[end:2*end], table[:end])
					end <<= 1
					l++
				}
			}
			bit := uint32(1) << (bits.Len32(word^(end-1)) - 1)
			word = word&(bit-1) | bit
		}
		for {
			if pairs != nil && l <= tbits {
				pairs.fill(table, l)
			}
			l++
			if l <= tbits {
				copy(table[end:2*end], table[:end])
				end <<= 1
			}
			if n = count[l]; n != 0 {
				break
			}
		}
	}

	// Codewords longer than the main table go to subtables behind it.
	end = 1 << tbits
	prefix := ^uint32(0)
	var start uint32
	for {
		if p := word & (1<<tbits - 1); p != prefix {
			prefix = p
			start = end
			sub := l - tbits
			used := n
			for used < 1<<sub {
				sub++
				used = used<<1 + count[tbits+sub]
			}
			end = start + 1<<sub
			table[prefix] = start<<16 | eExcept | eSub | uint32(sub)<<8 | uint32(tbits)
		}
		e := results[sorted[next]] + uint32(l-tbits)<<8 + uint32(l-tbits)
		next++
		for i := start + word>>tbits; i < end; i += 1 << (l - tbits) {
			table[i] = e
		}
		if word == 1<<l-1 {
			return true
		}
		bit := uint32(1) << (bits.Len32(word^(1<<l-1)) - 1)
		word = word&(bit-1) | bit
		for n--; n == 0; {
			l++
			n = count[l]
		}
	}
}

// pairSet collects the symbols short enough to share a litlen entry, by codeword length.
type pairSet struct {
	lits   [256]uint32 // codeword in the low half, symbol above
	lens   [24]uint32
	nl, nn int
	litEnd [litBits + 1]int
	lenEnd [litBits + 1]int
}

func (p *pairSet) add(sym uint16, word uint32, l uint) {
	switch {
	case l >= litBits:
	case sym < 256:
		p.lits[p.nl] = word | uint32(sym)<<16
		p.nl++
	case sym > 256 && sym <= lastShortLen:
		p.lens[p.nn] = word | uint32(sym)<<16
		p.nn++
	}
}

// fill writes the entries that decode a literal plus a second symbol whose
// codewords total exactly n bits. The table spans n bits at this point.
func (p *pairSet) fill(table []uint32, n uint) {
	p.litEnd[n], p.lenEnd[n] = p.nl, p.nn
	for l1 := uint(1); l1 < n; l1++ {
		firsts := p.lits[p.litEnd[l1-1]:p.litEnd[l1]]
		if len(firsts) == 0 {
			continue
		}
		l2 := n - l1
		for _, b := range p.lits[p.litEnd[l2-1]:p.litEnd[l2]] {
			base := eLiteral | eTwo | b>>16<<lit2Shift | uint32(n)
			row := table[b&0xffff<<l1:]
			for _, a := range firsts {
				row[a&0xffff] = base | a>>16<<lit1Shift
			}
		}
		for _, b := range p.lens[p.lenEnd[l2-1]:p.lenEnd[l2]] {
			base := litResults[b>>16] + uint32(n)<<8 + uint32(n) | eLitLen
			row := table[b&0xffff<<l1:]
			for _, a := range firsts {
				row[a&0xffff] = base | a>>16<<lit2Shift
			}
		}
	}
}

func load64(b []byte, i int) uint64 {
	return *(*uint64)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(b)), i))
}
