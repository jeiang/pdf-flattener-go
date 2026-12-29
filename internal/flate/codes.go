package flate

import (
	"math"
	"math/bits"
	"unsafe"
)

const (
	maxLitLen = 14 // limit for the codes of literals and lengths

	repeats   = 256 // symbols for the lengths of codes start here in the header's own codebook
	distances = 288 // symbols for distances follow those for literals and lengths
	symbols   = distances + 30
	allNine   = 1 << 9 // room for whatever nine bits may name

	restBits = 4 // how many of the bits of a frequency behind the highest one matter
	restMask = 1<<restBits - 1
	oneShift = 16 + restBits // where the number of the highest bit is
	oneBias  = 127           // which is this for a frequency of one
)

// codebook has the codes of symbols.
type codebook struct {
	bits [allNine]uint16 // the first bit is the lowest one
	lens [allNine]uint8
	all  [allNine]uint8 // the same with the extra bits behind the code
}

// assign makes the canonical codes for the lengths.
func (c *codebook) assign(extra *[allNine]uint8) {
	c.assignSome(0, distances, extra)
	c.assignSome(distances, distances+32, extra)
}

// assignCodes does so for some symbols.
func (c *codebook) assignCodes(from, to int, extra *[allNine]uint8) {
	var next [16]uint32
	for _, n := range c.lens[from:to] {
		next[n%16]++
	}
	next[0] = 0
	at := uint32(0)
	for n := range next {
		at, next[n] = at+next[n]<<(16-n), at
	}
	for i := from; i < to; i++ {
		n := c.lens[i%allNine] % 16
		c.all[i%allNine] = n + extra[i%allNine]
		if n == 0 {
			c.bits[i%allNine] = 0
			continue
		}
		v := next[n]
		next[n] = v + 1<<(16-n)
		c.bits[i%allNine] = uint16(bits.Reverse8(uint8(v>>8))) | uint16(bits.Reverse8(uint8(v)))<<8
	}
}

// write writes the tokens. The writer has room for them and eight bytes more.
func (c *codebook) write(w *bitWriter, tokens []token) {
	tokens = c.writeWide(w, tokens)
	buf, n, op := w.buf, w.n, len(w.out)
	out := unsafe.Pointer(unsafe.SliceData(w.out))
	for i, t := range tokens {
		s := t % allNine
		buf |= (uint64(c.bits[s]) | uint64(t>>16)<<(c.lens[s]&63)) << (n & 63)
		n += uint(c.all[s])
		if i&1 != 0 || i == len(tokens)-1 {
			store64(unsafe.Add(out, op), buf)
			op += int(n >> 3)
			buf >>= n &^ 7 & 63
			n &= 7
		}
	}
	w.out, w.buf, w.n = w.out[:op], buf, n
}

// Lengths gives up to distances symbols codes of up to limit bits by their frequencies. At
// least two get one, since some decoders reject incomplete codes.
//
// A code of n bits takes 1/2^n of the space. Each symbol gets that for the highest bit of its
// frequency, as if this and their sum were powers of two. Doubling the space of some, to use
// up the rest, saves a bit each time they occur. So those come first for which that is most
// often for the space it takes, which the bits behind the highest one tell. All codes together
// are about 0.08% longer than the best ones, for which one has to sort.
func Lengths(freq []uint32, lens []uint8, limit int) {
	clear(lens)
	var room [distances + 1]uint32
	n := 0
	for i, f := range freq {
		// As a float, a frequency has the number of its highest bit and then those behind it.
		room[n] = math.Float32bits(float32(f))>>(23-restBits)<<16 | uint32(i)
		if f != 0 {
			n++
		}
	}
	list := room[:n]
	if n < 2 {
		fewLengths(freq, lens)
		return
	}

	sum := uint64(0)
	for _, v := range list {
		sum += 1 << ((v>>oneShift - oneBias) & 63)
	}
	space := bits.Len64(sum - 1) // the binary logarithm of it
	for least := 0; space-least > limit; {
		least = space - limit
		sum = 0
		for i, v := range list {
			if v>>oneShift < uint32(oneBias+least) {
				v = uint32(oneBias+least)<<oneShift | v&0xffff
				list[i] = v
			}
			sum += 1 << ((v>>oneShift - oneBias) & 63)
		}
		space = bits.Len64(sum - 1)
	}

	left := uint64(1)<<(space&63) - sum
	var takes [1 << restBits]uint64
	for _, v := range list {
		takes[v>>16&restMask] += 1 << ((v>>oneShift - oneBias) & 63)
	}
	last := uint32(restMask)
	for ; takes[last&restMask] <= left; last-- {
		left -= takes[last&restMask]
	}
	for _, v := range list {
		more := (last - v>>16&restMask) >> 31
		lens[v&0xffff] = uint8(uint32(space+oneBias) - v>>oneShift - more)
	}
	for _, v := range list {
		if size := uint64(1) << ((v>>oneShift - oneBias) & 63); size <= left && v>>16&restMask == last {
			left -= size
			lens[v&0xffff]--
		}
	}
	for left > 0 {
		// However little is left, the longest codes fit into it.
		for _, v := range list {
			if size := uint64(1) << ((space - int(lens[v&0xffff])) & 63); size <= left {
				left -= size
				lens[v&0xffff]--
			}
		}
	}
}

// fewLengths is for no more than one symbol that occurs.
func fewLengths(freq []uint32, lens []uint8) {
	clear(lens)
	other := 1
	for i, f := range freq {
		if f != 0 {
			other = max(i, 1)
		}
	}
	lens[0], lens[other] = 1, 1
}

// header is that of a block with codes of its own.
type header struct {
	lits, dists int // how many lengths are sent of either kind

	tokens [symbols + 4]token // which stand for the lengths
	count  int
	freq   [32]uint32 // of their symbols
	codes  codebook
	sent   int // for how many of these the length is sent
	size   int // of all this in bits
}

// repeatBits is how many bits follow the symbols for lengths.
var repeatBits = [allNine]uint8{repeats + 16: 2, repeats + 17: 3, repeats + 18: 7}

// sameLengths has four tokens for each length.
var sameLengths [32][4]token

func init() {
	for n := range sameLengths {
		t := token(repeats + n)
		sameLengths[n] = [4]token{t, t, t, t}
	}
}

// plan chooses the lengths of all codes for these frequencies, among them that of the end of
// the block, and what the header says about them.
func (h *header) plan(freq *[allNine]uint32, codes *codebook) {
	lengths(freq[:distances], codes.lens[:distances], maxLitLen)
	lengths(freq[distances:distances+32], codes.lens[distances:distances+32], 15)
	h.lits, h.dists = 286, 30
	for codes.lens[h.lits-1] == 0 {
		h.lits--
	}
	for codes.lens[distances+h.dists-1] == 0 {
		h.dists--
	}
	h.count = 0
	clear(h.freq[:])
	h.shorten(&codes.lens, 0, h.lits)
	h.shorten(&codes.lens, distances, distances+h.dists)
	lens := h.codes.lens[repeats:][:32]
	lengths(h.freq[:], lens, 7)
	h.sent = 19
	for h.sent > 4 && lens[preOrder[h.sent-1]] == 0 {
		h.sent--
	}
	h.size = 17 + 3*h.sent
	for i, f := range h.freq[:19] {
		h.size += int(f) * int(lens[i]+repeatBits[repeats+i])
	}
}

// shorten makes the tokens for the lengths up to the end, where there is another one.
func (h *header) shorten(lens *[allNine]uint8, from, end int) {
	const every = 0x0101010101010101
	count := h.count
	for at := from; at < end; at += 64 {
		ends := uint64(0) // a bit for each that is not the same as the next one
		for i := 0; i < 64; i += 8 {
			p := unsafe.Add(unsafe.Pointer(lens), at+i)
			other := (load64(p) ^ load64(unsafe.Add(p, 1)) + 0x7f*every) >> 7 & every
			ends |= other * 0x0102040810204080 >> 56 << i
		}
		for ends &= 1<<uint(end-at) - 1; ends != 0; ends &= ends - 1 {
			last := at + bits.TrailingZeros64(ends)
			n := last + 1 - from
			from = last + 1
			v := lens[last%allNine] % 32
			if n > 3 || n == 3 && v == 0 {
				count = h.repeat(count, v, n)
				continue
			}
			*(*[4]token)(unsafe.Add(unsafe.Pointer(&h.tokens), 4*count)) = sameLengths[v]
			h.freq[v] += uint32(n)
			count += n
		}
	}
	h.count = count
}

// repeat makes the tokens for n times the same length, which are at least 4, or 3 for 0. It
// returns how many tokens there are then.
func (h *header) repeat(count int, length uint8, n int) int {
	add := func(symbol, extra int) {
		h.tokens[count] = token(repeats + symbol | extra<<16)
		h.freq[symbol%32]++
		count++
	}
	least, most, symbol := 3, 6, 16
	if length == 0 {
		least, most, symbol = 11, 138, 18
	} else {
		add(int(length), 0)
		n--
	}
	for ; n >= least; n -= min(n, most) {
		add(symbol, min(n, most)-least)
	}
	if length == 0 && n > 2 {
		add(17, n-3)
		n = 0
	}
	for ; n > 0; n-- {
		add(int(length), 0)
	}
	return count
}

// write writes the header. last is 1 if the block ends the stream.
func (h *header) write(w *bitWriter, last uint64) {
	w.reserve(h.size/8 + 64)
	w.put(last|2<<1, 3)
	w.put(uint64(h.lits-257)|uint64(h.dists-1)<<5|uint64(h.sent-4)<<10, 14)
	for _, i := range preOrder[:h.sent] {
		w.put(uint64(h.codes.lens[repeats+int(i)]), 3)
	}
	h.codes.assignSome(repeats, repeats+32, &repeatBits)
	h.codes.write(w, h.tokens[:h.count])
}
