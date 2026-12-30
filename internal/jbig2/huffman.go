package jbig2

import "math/bits"

// bitReader reads the Huffman coded parts of a segment.
type bitReader struct {
	src  []byte
	pos  int // in bits
	over bool
}

func (r *bitReader) bit() uint {
	if r.pos>>3 >= len(r.src) {
		r.over = true
		return 0
	}
	b := uint(r.src[r.pos>>3]>>(7-r.pos&7)) & 1
	r.pos++
	return b
}

func (r *bitReader) bits(n int) int {
	v := 0
	for range n {
		v = v<<1 | int(r.bit())
	}
	return v
}

// rest returns the data from the next byte boundary on.
func (r *bitReader) rest() []byte {
	r.pos = (r.pos + 7) &^ 7
	return r.src[min(r.pos>>3, len(r.src)):]
}

func (r *bitReader) skip(n int) { r.pos += 8 * n }

const maxPrefix = 32

// prefixCode assigns codewords to symbols by their lengths, as in Annex B.3.
type prefixCode struct {
	first   [maxPrefix + 2]int // first codeword of each length
	start   [maxPrefix + 2]int // and its place in symbols
	longest int
	symbols []int // by codeword
}

func newPrefixCode(lengths []uint8) *prefixCode {
	p := new(prefixCode)
	var count [maxPrefix + 2]int
	for _, l := range lengths {
		if l > 0 && l <= maxPrefix {
			count[l]++
			p.longest = max(p.longest, int(l))
		}
	}
	for l := 1; l <= maxPrefix; l++ {
		p.first[l] = (p.first[l-1] + count[l-1]) << 1
		p.start[l] = p.start[l-1] + count[l-1]
	}
	p.start[maxPrefix+1] = p.start[maxPrefix] + count[maxPrefix]
	p.symbols = make([]int, p.start[maxPrefix+1])
	next := p.start
	for i, l := range lengths {
		if l > 0 && l <= maxPrefix {
			p.symbols[next[l]] = i
			next[l]++
		}
	}
	return p
}

// read decodes one symbol, -1 when no codeword matches.
func (p *prefixCode) read(r *bitReader) int {
	code := 0
	for l := 1; l <= p.longest; l++ {
		code = code<<1 | int(r.bit())
		if k := code - p.first[l]; k >= 0 && k < p.start[l+1]-p.start[l] {
			return p.symbols[p.start[l]+k]
		}
	}
	r.over = true
	return -1
}

// line is a row of a Huffman table: a range of values that share a codeword.
type line struct {
	low    int
	prefix uint8
	extra  uint8 // bits after the codeword that select a value
	kind   lineKind
}

type lineKind uint8

const (
	normal lineKind = iota
	lower           // extra bits count down from low
	outOfBand
)

type huffman struct {
	lines []line
	code  *prefixCode
}

func newHuffman(lines []line) *huffman {
	lengths := make([]uint8, len(lines))
	for i, l := range lines {
		lengths[i] = l.prefix
	}
	return &huffman{lines, newPrefixCode(lengths)}
}

// read decodes a value. ok is false for the out-of-band value and for bad data.
func (h *huffman) read(r *bitReader) (v int, ok bool) {
	i := h.code.read(r)
	if i < 0 {
		return 0, false
	}
	l := h.lines[i]
	switch l.kind {
	case outOfBand:
		return 0, false
	case lower:
		return l.low - r.bits(int(l.extra)), true
	}
	return l.low + r.bits(int(l.extra)), true
}

// codeTable reads a code table segment, as in Annex B.2.
func (d *Decoder) codeTable(data []byte) (*huffman, error) {
	if len(data) < 9 {
		return nil, errCorrupt
	}
	flags := data[0]
	low, high := int(int32(be32(data[1:]))), int(int32(be32(data[5:])))
	prefix, extra := int(flags>>1&7)+1, int(flags>>4&7)+1
	r := &bitReader{src: data[9:]}
	var lines []line
	for at := low; at < high; {
		l := line{low: at, prefix: uint8(r.bits(prefix)), extra: uint8(r.bits(extra))}
		if l.extra > 32 || r.over {
			return nil, errCorrupt
		}
		if err := d.charge(perLine); err != nil {
			return nil, err
		}
		lines = append(lines, l)
		at += 1 << l.extra
	}
	lines = append(lines, line{low: low - 1, prefix: uint8(r.bits(prefix)), extra: 32, kind: lower})
	lines = append(lines, line{low: high, prefix: uint8(r.bits(prefix)), extra: 32})
	if flags&1 != 0 {
		lines = append(lines, line{prefix: uint8(r.bits(prefix)), kind: outOfBand})
	}
	if r.over {
		return nil, errCorrupt
	}
	return newHuffman(lines), nil
}

// log2 returns the bits needed to tell n things apart.
func log2(n int) int { return bits.Len(uint(max(n, 1) - 1)) }
