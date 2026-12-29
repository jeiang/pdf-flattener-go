package flate

import (
	"encoding/binary"
	"math"
	"math/bits"
	"unsafe"
)

const (
	hashBits  = 15
	window    = 32768
	minMatch  = 4 // shorter ones rarely pay for themselves
	maxMatch  = 258
	blockSeqs = 1 << 14 // sequences that end a block
	blockSize = 1 << 17 // or input bytes
	maxLitLen = 14      // litlen codeword limit, so that four literals fit one flush
)

// seq is a run of literals followed by a match, or by the end of the block when
// the match length is 0.
type seq struct {
	lits uint32
	size uint16
	dist uint16 // distance minus one
}

// Encoder compresses to DEFLATE. The zero value is ready; reuse avoids allocation.
type Encoder struct {
	table [1 << hashBits]uint32 // input position plus base, per hash
	base  uint32
	seqs  [blockSeqs + 1]seq

	litFreq  [288]uint32
	distFreq [32]uint32
	lit      [288]code
	dist     [32]code
	match    [maxMatch + 1]code // length symbol and extra bits together

	sparse sparseEncoder
	rows   rowScanner
}

// code is a bit-reversed codeword and its length.
type code struct {
	bits uint32
	n    uint32
}

var (
	lengthSym  [maxMatch + 1]uint8 // length symbol minus 257
	distSymLow [256]uint8          // for distances up to 256, by distance minus one
	distSymTop [256]uint8          // above that, by (distance minus one) >> 7
	fixedLit   [288]uint8
	fixedDist  [32]uint8
)

func init() {
	for i := range 29 {
		base, extra := lengthCode(i)
		for l := base; l < base+1<<extra && l <= maxMatch; l++ {
			lengthSym[l] = uint8(i)
		}
	}
	for i := range 30 {
		base, extra := distCode(i)
		for d := base - 1; d < base-1+1<<extra; d++ {
			if d < 256 {
				distSymLow[d] = uint8(i)
			}
			distSymTop[d>>7] = uint8(i)
		}
	}
	for i := range fixedLit {
		switch {
		case i < 144:
			fixedLit[i] = 8
		case i < 256:
			fixedLit[i] = 9
		case i < 280:
			fixedLit[i] = 7
		default:
			fixedLit[i] = 8
		}
	}
	for i := range fixedDist {
		fixedDist[i] = 5
	}
}

func distSym(d uint16) uint8 {
	if d < 256 {
		return distSymLow[d]
	}
	return distSymTop[d>>7]
}

// Zlib appends src to dst as a zlib stream.
func (e *Encoder) Zlib(dst, src []byte) []byte {
	dst = append(dst, 0x78, 0x01)
	dst = e.Deflate(dst, src)
	a := checksum(src)
	return append(dst, byte(a>>24), byte(a>>16), byte(a>>8), byte(a))
}

// Deflate appends src to dst as a raw DEFLATE stream.
func (e *Encoder) Deflate(dst, src []byte) []byte {
	w := bitWriter{out: dst}
	e.blocks(&w, src, true)
	return w.close()
}

// Segment is a part of a stream that was compressed on its own.
type Segment struct {
	Data []byte // blocks that end with a byte
	size int
	sum  uint32
}

// Segment compresses src, which must not be empty, and appends that to dst.
func (e *Encoder) Segment(dst, src []byte) Segment {
	w := bitWriter{out: dst}
	e.blocks(&w, src, false)
	w.put(0, 3) // an empty stored block
	w.align()
	return Segment{append(w.out, 0, 0, 0xff, 0xff), len(src), checksum(src)}
}

// Joiner makes a zlib stream of segments.
type Joiner struct {
	out []byte
	sum uint32
}

// Start appends the header of the stream to dst, which also receives everything after it.
func (j *Joiner) Start(dst []byte) { j.out, j.sum = append(dst, 0x78, 0x01), 1 }

// Add appends the next segment.
func (j *Joiner) Add(s Segment) {
	j.out = append(j.out, s.Data...)
	const mod = 65521
	a, b := uint64(j.sum&0xffff), uint64(j.sum>>16)
	c, d := uint64(s.sum&0xffff), uint64(s.sum>>16)
	b = (b + d + uint64(s.size)%mod*(a+mod-1)) % mod
	j.sum = uint32(b<<16 | (a+c+mod-1)%mod)
}

// Finish ends the stream and returns the buffer.
func (j *Joiner) Finish() []byte {
	return append(j.out, 3, 0, byte(j.sum>>24), byte(j.sum>>16), byte(j.sum>>8), byte(j.sum))
}

// blocks writes src as blocks, of which the last one ends the stream if final is set.
func (e *Encoder) blocks(w *bitWriter, src []byte, final bool) {
	if e.base > 1<<30 || len(src) > 1<<30 {
		clear(e.table[:])
		e.base = 0
	}
	if e.base == 0 {
		e.base = window + 1
	}
	for pos := 0; ; {
		end := e.parse(src, pos)
		e.write(w, src[pos:end], final && end == len(src))
		if pos = end; pos == len(src) {
			break
		}
	}
	e.base += uint32(len(src)) + window + 1
}

func hash4(v uint32) uint32 { return v * 0x9e3779b1 >> (32 - hashBits) }

// parse finds the sequences of one block starting at pos and returns its end.
func (e *Encoder) parse(src []byte, pos int) int {
	clear(e.litFreq[:])
	clear(e.distFreq[:])
	limit := min(len(src), pos+blockSize)
	n := 0
	lit := pos // start of the pending literals
	s := pos
	base := int(e.base)
	in := unsafe.Pointer(unsafe.SliceData(src))
	last := limit - 8 // last position that may be hashed
	for s <= last && n < blockSeqs {
		v := *(*uint32)(unsafe.Add(in, s))
		h := hash4(v)
		cand := int(e.table[h]) - base
		e.table[h] = uint32(s + base)
		if cand < 0 || s-cand > window || *(*uint32)(unsafe.Add(in, cand)) != v {
			s += 1 + (s-lit)>>6
			continue
		}
		size := 4 + matchLen(in, cand+4, s+4, min(limit, s+maxMatch))
		for s > lit && cand > 0 && size < maxMatch && src[s-1] == src[cand-1] {
			s--
			cand--
			size++
		}
		e.add(src[lit:s], n, size, s-cand)
		n++
		next := s + size
		if next <= last {
			// Index the end of the match, where the next one often continues.
			p := next - 2
			e.table[hash4(*(*uint32)(unsafe.Add(in, p)))] = uint32(p + base)
		}
		s = next
		lit = s
	}
	if n < blockSeqs {
		s = limit
	}
	for _, c := range src[lit:s] {
		e.litFreq[c]++
	}
	e.seqs[n] = seq{lits: uint32(s - lit)}
	e.litFreq[256] = 1
	return s
}

func (e *Encoder) add(lits []byte, n, size, dist int) {
	for _, c := range lits {
		e.litFreq[c]++
	}
	e.seqs[n] = seq{uint32(len(lits)), uint16(size), uint16(dist - 1)}
	e.litFreq[257+int(lengthSym[size])]++
	e.distFreq[distSym(uint16(dist-1))]++
}

// matchLen counts equal bytes at a and b, with b staying below end.
func matchLen(in unsafe.Pointer, a, b, end int) int {
	start := b
	for end-b >= 8 {
		if x := *(*uint64)(unsafe.Add(in, a)) ^ *(*uint64)(unsafe.Add(in, b)); x != 0 {
			return b - start + bits.TrailingZeros64(x)>>3
		}
		a += 8
		b += 8
	}
	for b < end && *(*byte)(unsafe.Add(in, a)) == *(*byte)(unsafe.Add(in, b)) {
		a++
		b++
	}
	return b - start
}

// write emits the block the last parse found, in whichever form is smallest.
func (e *Encoder) write(w *bitWriter, src []byte, final bool) {
	var lens [288 + 32]uint8
	litLens, distLens := lens[:286], lens[286:316]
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

	var extra, dynamic, fixed int
	for i, f := range e.litFreq[:286] {
		dynamic += int(f) * int(litLens[i])
		fixed += int(f) * int(fixedLit[i])
		if i > 264 && i < 285 {
			extra += int(f) * ((i-261)/4 - 0)
		}
	}
	for i, f := range e.distFreq[:30] {
		dynamic += int(f) * int(distLens[i])
		fixed += int(f) * 5
		if i > 3 {
			extra += int(f) * (i/2 - 1)
		}
	}
	dynamic += extra + h.size
	fixed += extra
	stored := 8*len(src) + 40*(len(src)/65535+1)

	w.reserve(min(dynamic, fixed, stored)/8 + 64)
	last := uint64(0)
	if final {
		last = 1
	}
	if stored <= min(dynamic, fixed) {
		for {
			n := min(len(src), 65535)
			b := last
			if n < len(src) {
				b = 0
			}
			w.put(b, 3)
			w.align()
			w.reserve(n + 16)
			w.out = append(w.out, byte(n), byte(n>>8), byte(^n), byte(^n>>8))
			w.out = append(w.out, src[:n]...)
			if src = src[n:]; len(src) == 0 {
				return
			}
		}
	}
	if fixed <= dynamic {
		w.put(last|1<<1, 3)
		assignCodes(fixedLit[:], e.lit[:])
		assignCodes(fixedDist[:], e.dist[:])
	} else {
		w.put(last|2<<1, 3)
		w.put(uint64(nlit-257)|uint64(ndist-1)<<5|uint64(h.n-4)<<10, 14)
		h.write(w)
		assignCodes(litLens, e.lit[:])
		assignCodes(distLens, e.dist[:])
	}
	e.body(w, src)
}

func (e *Encoder) body(w *bitWriter, src []byte) {
	for l := 3; l <= maxMatch; l++ {
		i := int(lengthSym[l])
		base, extra := lengthCode(i)
		c := e.lit[257+i]
		e.match[l] = code{c.bits | uint32(l-base)<<c.n, c.n + uint32(extra)}
	}
	// The block's size is known, so stores need no bounds checks beyond the
	// eight bytes of slack that reserve added.
	buf, n := w.buf, w.n
	out := unsafe.Pointer(unsafe.SliceData(w.out[:cap(w.out)]))
	op := len(w.out)
	in := unsafe.Pointer(unsafe.SliceData(src))
	ip := 0
	for _, s := range e.seqs[:] {
		k := int(s.lits)
		for ; k >= 4; k -= 4 {
			v := *(*uint32)(unsafe.Add(in, ip))
			ip += 4
			a, b, c, d := e.lit[v&0xff], e.lit[v>>8&0xff], e.lit[v>>16&0xff], e.lit[v>>24]
			buf |= uint64(a.bits) << (n & 63)
			n += uint(a.n)
			buf |= uint64(b.bits) << (n & 63)
			n += uint(b.n)
			buf |= uint64(c.bits) << (n & 63)
			n += uint(c.n)
			buf |= uint64(d.bits) << (n & 63)
			n += uint(d.n)
			*(*uint64)(unsafe.Add(out, op)) = buf
			op += int(n >> 3)
			buf >>= n &^ 7 & 63
			n &= 7
		}
		for ; k > 0; k-- {
			c := e.lit[*(*byte)(unsafe.Add(in, ip))]
			ip++
			buf |= uint64(c.bits) << (n & 63)
			n += uint(c.n)
		}
		if s.size == 0 {
			break
		}
		*(*uint64)(unsafe.Add(out, op)) = buf
		op += int(n >> 3)
		buf >>= n &^ 7 & 63
		n &= 7

		m := e.match[s.size]
		buf |= uint64(m.bits) << (n & 63)
		n += uint(m.n)
		sym := distSym(s.dist)
		d := e.dist[sym&31]
		buf |= uint64(d.bits) << (n & 63)
		n += uint(d.n)
		if sym > 3 {
			extra := uint(sym>>1 - 1)
			buf |= uint64(s.dist) & (1<<extra - 1) << (n & 63)
			n += extra
		}
		*(*uint64)(unsafe.Add(out, op)) = buf
		op += int(n >> 3)
		buf >>= n &^ 7 & 63
		n &= 7
		ip += int(s.size)
	}
	w.out = w.out[:op]
	w.buf, w.n = buf, n
	c := e.lit[256]
	w.put(uint64(c.bits), uint(c.n))
}

type bitWriter struct {
	out []byte
	buf uint64
	n   uint
}

func (w *bitWriter) reserve(n int) {
	if cap(w.out)-len(w.out) < n+16 {
		bigger := make([]byte, len(w.out), 2*cap(w.out)+n+16)
		copy(bigger, w.out)
		w.out = bigger
	}
}

// put writes the low n bits of v, n up to 32.
func (w *bitWriter) put(v uint64, n uint) {
	w.buf |= v << (w.n & 63)
	w.n += n
	for w.n >= 8 {
		w.out = append(w.out, byte(w.buf))
		w.buf >>= 8
		w.n -= 8
	}
}

func (w *bitWriter) align() {
	if w.n > 0 {
		w.out = append(w.out, byte(w.buf))
		w.buf, w.n = 0, 0
	}
}

func (w *bitWriter) close() []byte {
	w.align()
	return w.out
}

// assignCodes derives the canonical codewords for lens.
func assignCodes(lens []uint8, out []code) {
	var count, next [16]uint32
	for _, l := range lens {
		count[l&15]++
	}
	count[0] = 0
	c := uint32(0)
	for l := 1; l < 16; l++ {
		c = (c + count[l-1]) << 1
		next[l] = c << (16 - l)
	}
	out = out[:len(lens)]
	for i, l := range lens {
		if l == 0 {
			out[i] = code{}
			continue
		}
		c := next[l&15]
		next[l&15] = c + 1<<(16-l&31)
		out[i] = code{uint32(bits.Reverse8(uint8(c>>8))) | uint32(bits.Reverse8(uint8(c)))<<8, uint32(l)}
	}
}

// Lengths computes optimal codeword lengths for freq, then shortens any
// above limit at the least cost. At least two symbols get a codeword, since some
// decoders reject incomplete codes.
func Lengths(freq []uint32, lens []uint8, limit int) {
	clear(lens)
	var a [289]uint64 // frequency above, symbol below
	n := 0
	for i, f := range freq {
		a[n] = uint64(f)<<16 | uint64(i)
		if f != 0 {
			n++
		}
	}
	for i := 0; n < 2; i++ {
		if freq[i] == 0 {
			a[n] = 1<<16 | uint64(i)
			n++
		}
	}
	sortSymbols(a[:n])
	if n == 2 {
		lens[a[0]&0xffff], lens[a[1]&0xffff] = 1, 1
		return
	}

	// Merge the two lightest of leaves and inner nodes until one is left. Both
	// queues are already in order of weight, with an end that is never lighter.
	var weight [289]uint64
	var parent [576]uint16
	a[n], weight[0] = math.MaxUint64, math.MaxUint64
	leaf, inner, made := 0, 0, 0
	for ; made < n-1; made++ {
		sum := uint64(0)
		for range 2 {
			if w := a[leaf] >> 16; w <= weight[inner] {
				sum += w
				parent[leaf] = uint16(made)
				leaf++
			} else {
				sum += weight[inner]
				parent[288+inner] = uint16(made)
				inner++
			}
		}
		weight[made], weight[made+1] = sum, math.MaxUint64
	}
	var depth [288]uint8
	var count [64]int
	for i := made - 2; i >= 0; i-- {
		depth[i] = depth[parent[288+i]] + 1
	}
	for i := range n {
		count[min(int(depth[parent[i]])+1, 63)]++
	}

	// Move codewords that are too long up to the limit, paying with longer
	// codewords just below it until the code fits again.
	over := 0
	for l := 63; l > limit; l-- {
		over += count[l]
		count[limit] += count[l]
		count[l] = 0
	}
	if over > 0 {
		total := 0
		for l := limit; l > 0; l-- {
			total += count[l] << (limit - l)
		}
		for ; total > 1<<limit; total-- {
			l := limit - 1
			for count[l] == 0 {
				l--
			}
			count[l]--
			count[l+1] += 2
			count[limit]--
		}
	}
	i := 0
	for l := limit; l > 0; l-- {
		for range count[l] {
			lens[a[i]&0xffff] = uint8(l)
			i++
		}
	}
}

// sortSymbols sorts by frequency, and by symbol where that is the same.
func sortSymbols(a []uint64) {
	// Each pass counts those below 256, or 16 times as many as the last one did, and leaves the
	// others behind them. What a pass takes for the same is put right at the end.
	var tmp [288]uint64
	for shift, rest := uint(16), a; len(rest) > 32; shift += 4 {
		var at [257]uint16
		for _, v := range rest {
			at[min(v>>shift, 256)]++
		}
		sum := uint16(0)
		for i, n := range at {
			at[i] = sum
			sum += n
		}
		last := at[256]
		for _, v := range rest {
			k := min(v>>shift, 256)
			tmp[at[k]] = v
			at[k]++
		}
		copy(rest, tmp[:len(rest)])
		rest = rest[last:]
	}
	for i := 1; i < len(a); i++ {
		v, k := a[i], i
		for ; k > 0 && a[k-1] > v; k-- {
			a[k] = a[k-1]
		}
		a[k] = v
	}
}

// headerCode is the run-length and Huffman coded form of a block's code lengths.
type headerCode struct {
	syms  [286 + 30]uint16 // symbol, extra bits above
	count int
	freq  [19]uint32
	lens  [19]uint8
	codes [19]code
	n     int // code length code lengths sent
	size  int // bits, without the block type
}

func (h *headerCode) add(sym, extra int) {
	h.syms[h.count] = uint16(sym | extra<<5)
	h.count++
	h.freq[sym]++
}

func (h *headerCode) build(lens []uint8) {
	for i := 0; i < len(lens); {
		v := lens[i]
		run := 1
		for i+run < len(lens) && lens[i+run] == v {
			run++
		}
		i += run
		if v == 0 {
			for run >= 11 {
				n := min(run, 138)
				h.add(18, n-11)
				run -= n
			}
			if run >= 3 {
				h.add(17, run-3)
				run = 0
			}
		} else {
			h.add(int(v), 0)
			run--
			for run >= 3 {
				n := min(run, 6)
				h.add(16, n-3)
				run -= n
			}
		}
		for ; run > 0; run-- {
			h.add(int(v), 0)
		}
	}
	Lengths(h.freq[:], h.lens[:], 7)
	h.n = 19
	for h.n > 4 && h.lens[preOrder[h.n-1]] == 0 {
		h.n--
	}
	h.size = 14 + 3*h.n + 2*int(h.freq[16]) + 3*int(h.freq[17]) + 7*int(h.freq[18])
	for i, f := range h.freq {
		h.size += int(f) * int(h.lens[i])
	}
}

// repeatBits is what follows each symbol of a code's lengths, in bits.
var repeatBits = [32]uint8{16: 2, 17: 3, 18: 7}

func (h *headerCode) write(w *bitWriter) {
	for _, sym := range preOrder[:h.n] {
		w.put(uint64(h.lens[sym]), 3)
	}
	assignCodes(h.lens[:], h.codes[:])
	w.reserve(2 * h.count)
	buf, n, op := w.buf, w.n, len(w.out)
	out := w.out[:cap(w.out)]
	for _, s := range h.syms[:h.count] {
		sym := s & 31
		c := h.codes[sym]
		buf |= uint64(c.bits) << (n & 63)
		n += uint(c.n)
		buf |= uint64(s>>5) << (n & 63)
		n += uint(repeatBits[sym])
		binary.LittleEndian.PutUint64(out[op:], buf)
		op += int(n >> 3)
		buf >>= n &^ 7 & 63
		n &= 7
	}
	w.out, w.buf, w.n = out[:op], buf, n
}
