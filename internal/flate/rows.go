package flate

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"unsafe"
)

const (
	maxSkip    = 1024 // the longest way that a single code covers
	skipLimit  = 42   // bits of such a code, so that it fits a flush next to a literal
	leastMatch = 11   // zeros that are more likely to be coded by a match than one by one
	batchBytes = 1 << 15
	batchLimit = 4096 // bytes that differ, but for the last row's
	slack      = 64   // entries that the vector code may write behind the last one

	tagSub = 1
	tagUp  = 2

	exactRows  = 64 // rows up to which all are counted
	sampleRate = 8  // otherwise one out of so many is
)

// rowEncoder compresses rows that mostly equal the one above, as those of images with two
// colors do. Behind a filter, what is equal is zero, and the only matches made repeat
// zeros. So each byte that is not zero is written as the code for the way to it from the
// one before, and its own.
type rowEncoder struct {
	skip     [maxSkip + 1]uint64 // by the distance between two such bytes
	skipBits [maxSkip + 1]uint8
	byte     [256]uint16
	byteBits [256]uint8
	most     int64 // the longest distance with a code

	// Such bytes of some rows, and their positions counted from the start of the batch.
	pos []uint32
	val []uint8

	buf      uint64 // bits that do not fill a byte yet
	n        uint64 // how many
	last     int64  // position of the last such byte
	sum      uint64 // of the bytes of a batch
	weighted uint64 // of each of them times its position

	freq  [maxSkip + 1]uint32 // of these distances
	first []byte
}

// Rows appends rows of stride bytes each to dst as a zlib stream, for images with two
// colors. Most often the rows carry the filters of PNG, which it reports.
func (e *Encoder) Rows(dst, rows []byte, stride int) (out []byte, filtered bool) {
	r := &e.rows
	count := len(rows) / stride
	if n := batchLimit + stride + 1 + slack; len(r.pos) < n {
		r.pos, r.val = make([]uint32, n), make([]uint8, n)
	}
	// The first row is filtered with itself, moved by a byte.
	r.first = append(append(append(r.first[:0], 0), rows[:stride-1]...), rows[:stride]...)

	if r.sample(e, rows, stride) {
		return e.Zlib(dst, rows), false
	}
	w := bitWriter{out: append(dst, 0x78, 0x01)}
	e.header(&w)
	r.pack(e, stride)
	r.buf, r.n, r.last = w.buf, uint64(w.n), -1

	a, b := uint64(1), uint64(0)
	n := r.scan(r.first, stride, stride, tagSub, 0, 0)
	size := stride + 1
	for y := 1; ; {
		if y < count && n <= batchLimit && size <= batchBytes {
			more, done := r.scanMany(rows, y*stride, stride, min(count-y, (batchBytes-size)/(stride+1)+1), n, size)
			n = more
			y += done
			size += done * (stride + 1)
			continue
		}
		w.reserve(2*size + 64)
		w.out = r.write(w.out, n)
		r.last -= int64(size)
		b = (b + uint64(size)*(a+r.sum) - r.weighted) % 65521
		a = (a + r.sum) % 65521
		if y == count {
			break
		}
		n, size = 0, 0
	}
	w.buf, w.n = r.buf, uint(r.n)
	for left := -r.last; left > 1; {
		k := min(left, r.most)
		c, n := r.skip[k], uint(r.skipBits[k])
		w.put(c&0xffffffff, min(n, 32))
		if n > 32 {
			w.put(c>>32, n-32)
		}
		left -= k - 1
	}
	end := e.lit[256]
	w.put(uint64(end.bits), uint(end.n))
	return binary.BigEndian.AppendUint32(w.close(), uint32(b<<16|a)), true
}

// scanMany lists the bytes of up to count rows that differ from the row above, behind
// those from n on that are listed already. The first row starts at start in rows, and at
// position at in the batch. It returns how many are listed then and how many rows it did.
func (r *rowEncoder) scanMany(rows []byte, start, stride, count, n, at int) (listed, done int) {
	listed, done = r.scanWide(rows, start, stride, count, n, at)
	for ; done < count && listed <= batchLimit; done++ {
		listed = r.scan(rows, start+done*stride, stride, tagUp, listed, at+done*(stride+1))
	}
	return listed, done
}

// scan does so for a single row, whose tag comes first.
func (r *rowEncoder) scan(rows []byte, start, stride int, tag uint8, n, at int) int {
	cur, prev := rows[start:start+stride], rows[start-stride:start]
	pos, val := r.pos, r.val
	pos[n], val[n] = uint32(at), tag
	n++
	at++
	x := 0
	for ; x+8 <= stride; x += 8 {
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
	for ; x < stride; x++ {
		if d := cur[x] - prev[x]; d != 0 {
			pos[n], val[n] = uint32(at+x), d
			n++
		}
	}
	return n
}

// write appends the codes of the first n bytes listed to out, which has room for them.
func (r *rowEncoder) write(out []byte, n int) []byte {
	if n, ok := r.writeWide(out, n); ok {
		return out[:n]
	}
	buf, bits, last := r.buf, uint(r.n), int(r.last)
	op := len(out)
	p := unsafe.Pointer(unsafe.SliceData(out))
	sum, weighted := uint64(0), uint64(0)
	flush := func() {
		*(*uint64)(unsafe.Add(p, op)) = buf
		op += int(bits >> 3)
		buf >>= bits &^ 7 & 63
		bits &= 7
	}
	for i, v := range r.val[:n] {
		at := int(r.pos[i])
		sum += uint64(v)
		weighted += uint64(v) * uint64(at)
		way := at - last
		last = at
		for way > int(r.most) {
			buf |= r.skip[r.most] << (bits & 63)
			bits += uint(r.skipBits[r.most])
			flush()
			way -= int(r.most) - 1
		}
		buf |= r.skip[way] << (bits & 63)
		bits += uint(r.skipBits[way])
		buf |= uint64(r.byte[v]) << (bits & 63)
		bits += uint(r.byteBits[v])
		flush()
	}
	r.buf, r.n, r.last, r.sum, r.weighted = buf, uint64(bits), int64(last), sum, weighted
	return out[:op]
}

// sample sets the frequencies of the symbols, from some of the rows if there are many. It
// reports whether the rows hold patterns of dots, which need matches with more than the
// row above.
func (r *rowEncoder) sample(e *Encoder, rows []byte, stride int) (dotted bool) {
	clear(r.freq[:])
	clear(e.litFreq[:])
	count := len(rows) / stride
	step, weight, least := 1, uint32(1), uint32(0)
	if count > exactRows {
		step, weight, least = sampleRate, sampleRate, 1
	}
	tail := 1
	add := func(n int) {
		last := -tail
		for i, v := range r.val[:n] {
			at := int(r.pos[i])
			r.freq[min(at-last, maxSkip)]++
			e.litFreq[v]++
			last = at
		}
		tail = stride + 1 - last
	}
	add(r.scan(r.first, stride, stride, tagSub, 0, 0))
	seen, repeated := 0, 0
	for y := 1; y < count; y += step {
		n, _ := r.scanMany(rows, y*stride, stride, 1, 0, 0)
		add(n)
		seen++
		if n > stride/2 {
			row := rows[y*stride:][:stride]
			for back := 2; back <= min(y, 8); back *= 2 {
				if bytes.Equal(row, rows[(y-back)*stride:][:stride]) {
					repeated++
					break
				}
			}
		}
	}
	if repeated*16 > seen {
		return true
	}
	r.freq[min(tail, maxSkip)]++
	for i := range e.litFreq[:256] {
		e.litFreq[i] = e.litFreq[i]*weight + least
	}
	for i := range 29 {
		e.litFreq[257+i] = 1 // pack needs them all
	}
	for way, f := range r.freq {
		if f == 0 {
			continue
		}
		f *= weight
		n := way - 1
		if n < leastMatch {
			e.litFreq[0] += f * uint32(n)
			continue
		}
		e.litFreq[0] += f
		for n--; n > 0; {
			size := matchSize(n)
			e.litFreq[257+int(lengthSym[size])] += f
			n -= size
		}
	}
	e.litFreq[0]++
	e.litFreq[256] = 1
	clear(e.distFreq[:])
	e.distFreq[0] = 1
	return false
}

// matchSize returns the size of the first match that repeats a byte n times, at least 3.
func matchSize(n int) int {
	if n > maxMatch && n < maxMatch+3 {
		return n - 3
	}
	return min(n, maxMatch)
}

// pack fills the tables of codes from those of the symbols, for rows of stride bytes.
func (r *rowEncoder) pack(e *Encoder, stride int) {
	for i := range r.byte {
		r.byte[i], r.byteBits[i] = uint16(e.lit[i].bits), uint8(e.lit[i].n)
	}
	var match [maxSkip]uint64 // code for so many zeros after another one
	var size [maxSkip]uint32
	zero, dist := e.lit[0], e.dist[0]
	plain, bits := uint64(0), uint32(0)
	r.most = 1
	for way := 2; way <= min(stride+1, maxSkip); way++ {
		if bits += zero.n; bits <= skipLimit {
			plain |= uint64(zero.bits) << (bits - zero.n)
		}
		best, code := bits, plain
		if n := way - 2; n >= 3 {
			k := matchSize(n)
			i := int(lengthSym[k])
			base, extra := lengthCode(i)
			c := e.lit[257+i]
			at := c.n + uint32(extra)
			v := uint64(c.bits) | uint64(k-base)<<c.n | uint64(dist.bits)<<at
			at += dist.n
			v |= match[n-k] << (at & 63)
			at += size[n-k]
			match[n], size[n] = v, at
			if at+zero.n < best {
				best, code = at+zero.n, v<<zero.n|uint64(zero.bits)
			}
		}
		if best > skipLimit {
			break
		}
		r.skip[way], r.skipBits[way] = code, uint8(best)
		r.most = int64(way)
	}
}

// header writes that of a last block with codes for the current frequencies.
func (e *Encoder) header(w *bitWriter) {
	var lens [286 + 30]uint8
	litLens, distLens := lens[:286], lens[286:]
	Lengths(e.litFreq[:286], litLens, maxLitLen)
	Lengths(e.distFreq[:30], distLens, 15)
	nlit, ndist := 286, 30
	for nlit > 257 && litLens[nlit-1] == 0 {
		nlit--
	}
	for ndist > 1 && distLens[ndist-1] == 0 {
		ndist--
	}
	var all [286 + 30]uint8
	copy(all[:], litLens[:nlit])
	copy(all[nlit:], distLens[:ndist])
	var h headerCode
	h.build(all[:nlit+ndist])
	w.put(1|2<<1, 3)
	w.put(uint64(nlit-257)|uint64(ndist-1)<<5|uint64(h.n-4)<<10, 14)
	h.write(w)
	assignCodes(litLens, e.lit[:])
	assignCodes(distLens, e.dist[:])
}
