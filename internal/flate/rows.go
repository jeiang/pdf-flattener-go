package flate

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

const (
	maxSkip    = 1024    // the longest way that a single code covers
	skipLimit  = 42      // bits of such a code, so that it fits a flush next to a literal
	leastMatch = 11      // zeros that are more likely to be coded by a match than one by one
	partLimit  = 1 << 16 // bytes listed that end a part
	maxPart    = 1 << 30 // or so many in all
	slack      = 64      // entries that the vector code may write behind the last one

	packedBits = 26 // of a code in packed, with its size on top
	tooLong    = 63 << packedBits
	writeBlock = 64 // bytes that the vector code writes at a time
	writeLimit = 64*writeBlock + 1
	leastRoom  = 1 << 12 // for the codes of as many bytes as surely fit, before the output grows

	tagSub = 1
	tagUp  = 2

	sampleRun  = 32 // bytes counted in a row
	sampleRate = 8  // out of so many times as many, in a large part
	exactLimit = 1 << 12
)

// Sparse is a part of data that is mostly zeros. Val holds the other bytes, and Pos where
// they are, counted from the start of the part.
type Sparse struct {
	Pos  []uint32
	Val  []uint8
	Size int // of the part, in bytes
	Last bool
}

// sparseEncoder compresses data that is mostly zeros. The only matches it makes repeat
// zeros, so each other byte is written as the code for the way to it from the one before,
// and its own.
type sparseEncoder struct {
	codes    codebook
	single   bool                // whether a byte but 0 takes only one bit
	skip     [2 * maxSkip]uint64 // by the distance between two such bytes
	skipBits [2 * maxSkip]uint8
	most     int64               // the longest distance with a code
	packed   [2 * maxSkip]uint32 // by distance: its code, or tooLong
	over     uint32              // the first distance without one

	buf      uint64 // bits that do not fill a byte yet
	n        uint64 // how many
	last     int64  // position of the last such byte
	sum      uint64 // of the bytes written since these two were cleared
	weighted uint64 // of each of them times its position

	freq [maxSkip + 64]uint32 // of these distances

	// For the vector code.
	tables [13 * 64]uint8
	tally  [4*(maxSkip+64) + 4*256]uint16 // zeros
}

// Sparse appends the parts that next returns up to the last one to dst as a zlib stream.
// Bytes that are not zero should be less than width apart. It gives up at a part with so
// many of them that repetitions between them are likely to matter, and returns what may be
// anything behind dst then.
func (e *Encoder) Sparse(dst []byte, width int, next func() Sparse) (out []byte, ok bool) {
	s := &e.sparse
	w := bitWriter{out: append(dst, 0x78, 0x01)}
	s.last = -1
	a, b := uint64(1), uint64(0)
	for {
		p := next()
		if len(p.Pos) > exactLimit && len(p.Pos) > p.Size/2 {
			return w.out, false
		}
		s.count(e, p, width)
		h := &e.header
		h.plan(&e.freq, &s.codes)
		last := uint64(0)
		if p.Last {
			last = 1
		}
		h.write(&w, last)
		s.codes.assign(&extraBits)
		s.pack(width)
		s.buf, s.n = w.buf, uint64(w.n)
		s.sum, s.weighted = 0, 0
		for i := 0; i < len(p.Pos); {
			n := min(len(p.Pos)-i, writeLimit)
			more := int(p.Pos[i+n-1]-p.Pos[i])/64 + 64 // for long ways
			n = min(n, max(cap(w.out)-len(w.out)-more-16, leastRoom)/8)
			w.reserve(8*n + more)
			w.out = s.write(w.out, p.Pos[i:i+n], p.Val[i:i+n])
			i += n
		}
		size := uint64(p.Size)
		b = (b + size*(a+s.sum) - s.weighted) % 65521
		a = (a + s.sum) % 65521
		s.last -= int64(size)
		w.buf, w.n = s.buf, uint(s.n)
		if p.Last {
			for left := -s.last; left > 1; {
				k := min(left, s.most)
				c, n := s.skip[k], uint(s.skipBits[k])
				w.put(c&0xffffffff, min(n, 32))
				if n > 32 {
					w.put(c>>32, n-32)
				}
				left -= k - 1
			}
		}
		w.put(uint64(s.codes.bits[256]), uint(s.codes.lens[256]))
		if p.Last {
			return binary.BigEndian.AppendUint32(w.close(), uint32(b<<16|a)), true
		}
	}
}

// write appends the codes of the bytes listed to out, which has room for them.
func (s *sparseEncoder) write(out []byte, pos []uint32, val []uint8) []byte {
	if n, ok := s.writeWide(out, pos, val); ok {
		return out[:n]
	}
	buf, bits, last := s.buf, uint(s.n), int(s.last)
	op := len(out)
	p := unsafe.Pointer(unsafe.SliceData(out))
	sum, weighted := s.sum, s.weighted
	flush := func() {
		store64(unsafe.Add(p, op), buf)
		op += int(bits >> 3)
		buf >>= bits &^ 7 & 63
		bits &= 7
	}
	for i, v := range val {
		at := int(pos[i])
		sum += uint64(v)
		weighted += uint64(v) * uint64(at)
		way := at - last
		last = at
		for way > int(s.most) {
			buf |= s.skip[s.most] << (bits & 63)
			bits += uint(s.skipBits[s.most])
			flush()
			way -= int(s.most) - 1
		}
		buf |= s.skip[way] << (bits & 63)
		bits += uint(s.skipBits[way])
		buf |= uint64(s.codes.bits[v]) << (bits & 63)
		bits += uint(s.codes.lens[v])
		flush()
	}
	s.buf, s.n, s.last, s.sum, s.weighted = buf, uint64(bits), int64(last), sum, weighted
	return out[:op]
}

// count sets the frequencies of the symbols, from some of the bytes if there are many.
func (s *sparseEncoder) count(e *Encoder, p Sparse, width int) {
	width = min(width, maxSkip)
	clear(s.freq[:max(width, leastMatch)+2])
	clear(e.freq[:])
	step, weight, least := sampleRun, uint32(1), uint32(0)
	if len(p.Pos) > exactLimit {
		step, weight, least = sampleRun*sampleRate, sampleRate, 1
	}
	last := uint32(s.last)
	for i := 0; i < len(p.Pos); i += step {
		if i > 0 {
			i += step * s.tallyWide(&e.freq, p.Pos[i-1:], p.Val[i:], step, width)
			if i >= len(p.Pos) {
				break
			}
			last = p.Pos[i-1]
		}
		pos := p.Pos[i:min(i+sampleRun, len(p.Pos))]
		val := p.Val[i:][:len(pos)]
		for k, at := range pos {
			s.freq[min(at-last, uint32(width)+1)%uint32(len(s.freq))]++
			e.freq[val[k]]++
			last = at
		}
	}
	if p.Last {
		end := p.Size - int(s.last)
		if n := len(p.Pos); n > 0 {
			end = p.Size - int(p.Pos[n-1])
		}
		s.freq[min(max(end, 1), width+1)]++
	}
	if weight > 1 {
		for i := range e.freq[:256] {
			e.freq[i] = e.freq[i]*weight + least
		}
	}
	for i := range 29 {
		e.freq[257+i] = 1 // pack needs them all
	}
	zeros := uint32(0)
	for n := 1; n < leastMatch; n++ {
		zeros += s.freq[n+1] * uint32(n)
	}
	for way := leastMatch + 1; way <= min(width, maxMatch+2); way++ {
		f := s.freq[way]
		zeros += f
		e.freq[lengthTokens[way-2]%allNine] += f * weight
	}
	for way := maxMatch + 3; way <= width; way++ {
		f := s.freq[way]
		if f == 0 {
			continue
		}
		zeros += f
		for n := way - 2; n > 0; {
			size := matchSize(n)
			e.freq[lengthTokens[size]%allNine] += f * weight
			n -= size
		}
	}
	e.freq[0] += zeros*weight + 1
	e.freq[256] = 1
	e.freq[distances] = 1
}

// matchSize returns the size of the first match that repeats a byte n times, at least 3.
func matchSize(n int) int {
	if n > maxMatch && n < maxMatch+3 {
		return n - 3
	}
	return min(n, maxMatch)
}

// pack fills the tables of codes from those of the symbols.
func (s *sparseEncoder) pack(width int) {
	c := &s.codes
	s.single = bytes.IndexByte(c.lens[1:256], 1) >= 0

	// Write a zero and repeat it.
	zero, zeroBits, dist := uint64(c.bits[0]), c.lens[0], c.lens[distances]
	width = min(width, maxSkip)
	for i := range 29 {
		base, extra := lengthCode(i)
		first := zeroBits + c.lens[257+i]
		n := first + uint8(extra) + dist
		code := zero | uint64(c.bits[257+i])<<zeroBits | uint64(c.bits[distances])<<(n-dist)
		for way := base + 2; way < min(base+2+1<<extra, maxMatch+3, width+1); way++ {
			s.setSkip(way, code, n)
			code += 1 << first
		}
	}
	for way := maxMatch + 3; way <= width; way++ {
		k := matchSize(way-2) + 2
		rest, n := way-k+2, s.skipBits[k]
		code := s.skip[k] | s.skip[rest]>>zeroBits<<n
		if n += s.skipBits[rest] - zeroBits; n > skipLimit {
			width = way - 1
			break
		}
		s.setSkip(way, code, n)
	}

	// If there are few, write them all.
	code, n := zero, zeroBits
	for way := 2; way <= width && n <= skipLimit; way++ {
		if way < 5 || n <= s.skipBits[way] {
			s.setSkip(way, code, n)
		}
		code |= zero << n
		n += zeroBits
	}
	s.setSkip(1, 0, 0)
	s.most = int64(width)
	for way := width + 1; way < max(width+2, 64); way++ {
		s.packed[way] = tooLong
	}
	s.over = uint32(width + 1)
}

// setSkip sets the code for a way, also in one word for the vector code.
func (s *sparseEncoder) setSkip(way int, code uint64, n uint8) {
	s.skip[way%len(s.skip)], s.skipBits[way%len(s.skipBits)] = code, n
	v := uint32(code) | uint32(n)<<packedBits
	if n > packedBits {
		v = tooLong
	}
	s.packed[way%len(s.packed)] = v
}

// rowScanner lists the bytes in which rows of an image differ from the row above.
type rowScanner struct {
	rows     []byte
	words    []uint64 // instead of rows
	step     int      // from one row to the next in either
	stride   int      // bytes of a row
	y, count int
	first    []byte // the first row filtered with itself, behind which it is
	pos      []uint32
	val      []uint8
}

// Rows appends rows of stride bytes each to dst as a zlib stream, for images with two
// colors, whose rows mostly equal the one above. If so, they carry the filters of PNG.
func (e *Encoder) Rows(dst, rows []byte, stride int) (out []byte, filtered bool) {
	r := &e.rows
	r.rows, r.step, r.count = rows, stride, len(rows)/stride
	r.first = append(append(append(r.first[:0], 0), rows[:stride-1]...), rows[:stride]...)
	start := len(dst)
	if out, filtered = e.scanned(dst, stride); !filtered {
		out = e.Zlib(out[:start], rows)
	}
	return out, filtered
}

// Words is like Rows for the rows of stride bytes that words has inverted, step words
// each with the first byte on top. Bytes behind a row do not matter if all rows have the
// same. It gives up like Sparse if filters are no use.
func (e *Encoder) Words(dst []byte, words []uint64, step, stride int) (out []byte, ok bool) {
	r := &e.rows
	r.words, r.step, r.stride, r.count = words, step, stride, len(words)/step
	r.begin(words[:step])
	return e.scanned(dst, stride)
}

// begin sets the first row.
func (r *rowScanner) begin(row []uint64) {
	r.first = append(r.first[:0], make([]byte, 2*r.stride+8)...)
	for i, v := range row {
		if 8*i < r.stride {
			binary.BigEndian.PutUint64(r.first[r.stride+8*i:], ^v)
		}
	}
	copy(r.first[1:r.stride], r.first[r.stride:])
}

func (e *Encoder) scanned(dst []byte, stride int) (out []byte, ok bool) {
	r := &e.rows
	n := min(partLimit, r.count*(stride+1)) + stride + 1 + slack
	r.pos, r.val = pool.Of[uint32](n)[:n], pool.Get(n)[:n]
	r.stride, r.y = stride, 0
	out, ok = e.Sparse(dst, stride+1, r.next)
	pool.Put(r.pos)
	pool.Put(r.val)
	r.rows, r.words, r.pos, r.val = nil, nil, nil, nil
	return out, ok
}

func (r *rowScanner) next() Sparse {
	n, size := 0, 0
	if r.y == 0 {
		n = r.scan(r.first, r.stride, tagSub, 0, 0)
		r.y, size = 1, r.stride+1
	}
	for r.y < r.count && n <= partLimit && size < maxPart {
		listed, done := r.scanMany(r.y*r.step, min(r.count-r.y, maxPart/r.stride), n, size)
		n = listed
		r.y += done
		size += done * (r.stride + 1)
	}
	return Sparse{r.pos[:n], r.val[:n], size, r.y == r.count}
}

// scanMany lists the bytes of up to count rows that differ from the row above, behind the
// n that are listed already. The first row starts at start in its slice, and at position
// at in the part. It returns how many are listed then and how many rows it did.
func (r *rowScanner) scanMany(start, count, n, at int) (listed, done int) {
	listed, done = r.scanWide(start, count, n, at)
	for ; done < count && listed <= partLimit; done++ {
		if from, to := start+done*r.step, at+done*(r.stride+1); r.words != nil {
			listed = r.scanWords(from, listed, to)
		} else {
			listed = r.scan(r.rows, from, tagUp, listed, to)
		}
	}
	return listed, done
}

// scanWords does so for a single row in words.
func (r *rowScanner) scanWords(start, n, at int) int {
	r.pos[n], r.val[n] = uint32(at), tagUp
	n++
	cur, prev := r.words[start:start+r.step], r.words[start-r.step:start]
	for i, v := range cur {
		w := prev[i]
		if v == w {
			continue
		}
		for k := 1; k <= 8; k++ {
			v, w = bits.RotateLeft64(v, 8), bits.RotateLeft64(w, 8)
			if d := uint8(w) - uint8(v); d != 0 {
				r.pos[n], r.val[n] = uint32(at+8*i+k), d
				n++
			}
		}
	}
	return n
}

// scan does so for a single row in bytes.
func (r *rowScanner) scan(rows []byte, start int, tag uint8, n, at int) int {
	cur, prev := rows[start:start+r.stride], rows[start-r.stride:start]
	pos, val := r.pos, r.val
	pos[n], val[n] = uint32(at), tag
	n++
	at++
	x := 0
	for ; x+8 <= r.stride; x += 8 {
		v := binary.LittleEndian.Uint64(cur[x:]) ^ binary.LittleEndian.Uint64(prev[x:])
		if v == 0 {
			continue
		}
		for m := (v&0x7f7f7f7f7f7f7f7f + 0x7f7f7f7f7f7f7f7f | v) & 0x8080808080808080; m != 0; m &= m - 1 {
			i := x + bits.TrailingZeros64(m)>>3
			pos[n], val[n] = uint32(at+i), cur[i]-prev[i]
			n++
		}
	}
	for ; x < r.stride; x++ {
		if d := cur[x] - prev[x]; d != 0 {
			pos[n], val[n] = uint32(at+x), d
			n++
		}
	}
	return n
}
