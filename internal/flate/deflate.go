package flate

import "math/bits"

const maxTokens = 1 << 15 // that end a block

// Encoder compresses to DEFLATE. The zero value is ready; reuse avoids allocation.
type Encoder struct {
	table  [1 << tableBits]uint32
	groups [2]group
	tokens [maxTokens + tokenSlack]token
	freq   [allNine]uint32
	codes  codebook
	header header

	sparse sparseEncoder
	rows   rowScanner
}

// token is a symbol, with the value of the extra bits that follow it above 16 bits.
type token uint32

var (
	lengthTokens [maxMatch + 1]token
	extraBits    [allNine]uint8
	fixedCodes   codebook
)

func init() {
	for i := range 29 {
		base, extra := lengthCode(i)
		extraBits[257+i] = uint8(extra)
		for l := base; l < base+1<<extra && l <= maxMatch; l++ {
			lengthTokens[l] = token(257+i) | token(l-base)<<16
		}
	}
	for i := range 30 {
		_, extra := distCode(i)
		extraBits[distances+i] = uint8(extra)
	}
	for i := range symbols {
		n := uint8(8)
		switch {
		case i >= distances:
			n = 5
		case i >= 256 && i < 280:
			n = 7
		case i >= 144 && i < 256:
			n = 9
		}
		fixedCodes.lens[i] = n
	}
	fixedCodes.assign(&extraBits)
}

// distanceToken returns the token for a distance, of which d is one less.
func distanceToken(d uint32) token {
	extra := uint32(bits.Len32(d|2)) - 2
	return token(distances + 2*extra + d>>extra | d&(1<<extra-1)<<16)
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
	s := e.start(src)
	for {
		size := e.search(&s)
		e.write(w, src[:size], e.tokens[:s.n], final && size == len(src))
		if src = src[size:]; len(src) == 0 {
			return
		}
	}
}

// write writes a block with these tokens, which stand for src, in whichever form is smallest.
func (e *Encoder) write(w *bitWriter, src []byte, tokens []token, final bool) {
	clear(e.freq[:])
	for _, t := range tokens {
		e.freq[t%allNine]++
	}
	h := &e.header
	h.plan(&e.freq, &e.codes)
	dynamic, fixed := h.size, 3
	for i, f := range e.freq[:symbols] {
		dynamic += int(f) * int(e.codes.lens[i]+extraBits[i])
		fixed += int(f) * int(fixedCodes.all[i])
	}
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
		fixedCodes.write(w, tokens)
	} else {
		h.write(w, last)
		e.codes.assign(&extraBits)
		e.codes.write(w, tokens)
	}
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
