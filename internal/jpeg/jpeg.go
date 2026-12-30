// Package jpeg encodes baseline JPEG images from rows of centered samples. Three
// components are taken as luma and chroma, one or four as they are.
package jpeg

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// MaxSize is the largest width or height decoders accept.
const MaxSize = 65500

// settled is how many tokens are gathered before the Huffman tables are made. They
// fit images with fewer exactly, and the rest of larger ones about as well.
const settled = 1 << 18

// Encoder writes one image at a time. Set the exported fields, then call Start, Add for
// all runs from top to bottom, and Finish.
type Encoder struct {
	Width, Height int
	Components    int          // 1, 3, or 4
	Quant         [2][64]uint8 // steps for the first and the other two of three components, row by row

	out     []byte
	full    pool.Pieces // what comes before out
	end     packer      // the bits that go behind it
	dc      [4]int32
	scale   [2][64]float32    // by kind, what to multiply the transform's output by, column by column
	wide    [2][8][16]float32 // the same as stripWide needs it
	begun   atomic.Bool       // codes are settled and the scan has begun
	waiting []*Run            // for that
	count   int               // their tokens
	codes   codebook
	split   splitCodes
}

// codebook has for each table and symbol the code, with room below for the bits that follow,
// and from bit 27 on how many it is with those.
type codebook [1 << tokenBits]uint32

// Run is a number of strips on their way to the encoder. Runs of the same image can be
// filled at the same time.
type Run struct {
	blocks [(group + 2) * 4][64]int16 // for stripWide
	coef   [64]int16                  // quantized coefficients of the current block, column by column
	dc     [4]int32
	first  [4]int32 // the first DC coefficient of each component
	at     [4]int   // the token for it, which depends on the run before
	alone  int      // tokens from here on depend on no other run
	tokens []uint32 // each a table and symbol, and from bit 16 on the bits that follow

	counts  [1 << tokenBits]uint32 // how often there is each table and symbol
	written bool                   // tokens is part of head, and all others have their bits
	head    [4 * 65]uint32         // memory for the others
	bits    []byte
	end     packer // the bits that go behind them
}

var runs = sync.Pool{New: func() any { return new(Run) }}

// NewRun returns an empty run. The encoder that it is added to disposes of it.
func NewRun() *Run {
	r := runs.Get().(*Run)
	r.dc, r.tokens, r.written, r.bits = [4]int32{}, nil, false, nil
	r.end.reset()
	return r
}

// packer makes bytes of bits.
type packer struct {
	acc uint64 // ends with the bits that do not fill a byte
	n   uint32 // how many
	buf [packedSize + 8]byte
}

func (p *packer) reset() { p.acc, p.n = 0, 0 }

const (
	symbolBits = 8
	tokenBits  = 10     // of table and symbol
	acTable    = 1 << 8 // added for coefficients other than the first
	chroma     = 1 << 9 // added for the second kind of component
	endOfBlock = 0x00
	zeros16    = 0xf0

	group      = 32      // how many blocks of each component stripWide takes at a time
	writeSize  = 1 << 12 // how many tokens are written at a time
	packedSize = 1 << 14 // more than the bytes they can take
	pieceSize  = 1 << 18 // of the result
)

// kind returns which quantization and Huffman tables component c uses.
func (e *Encoder) kind(c int) int {
	if e.Components == 3 && c > 0 {
		return 1
	}
	return 0
}

// Start begins with an image.
func (e *Encoder) Start() {
	e.full, e.out = nil, pool.Get(min(e.Width*e.Height*e.Components/32+4096, pieceSize))
	e.dc, e.waiting, e.count = [4]int32{}, e.waiting[:0], 0
	e.end.reset()
	e.begun.Store(false)
	e.out = append(e.out, 0xff, 0xd8)
	if e.Components == 4 {
		// Adobe's marker says that the components are colors as they are.
		e.out = append(e.out, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0)
	} else {
		e.out = append(e.out, 0xff, 0xe0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0)
	}
	for k := range e.kind(1) + 1 {
		e.out = append(e.out, 0xff, 0xdb, 0, 67, byte(k))
		for _, at := range zigzag {
			q := max(1, e.Quant[k][at])
			e.out = append(e.out, q)
			e.scale[k][flip(at)] = float32(1 / (float64(q) * 8 * aan[at>>3] * aan[at&7]))
		}
	}
	e.widen()
	e.out = append(e.out, 0xff, 0xc0, 0, byte(8+3*e.Components), 8,
		byte(e.Height>>8), byte(e.Height), byte(e.Width>>8), byte(e.Width), byte(e.Components))
	for c := range e.Components {
		e.out = append(e.out, byte(c+1), 0x11, byte(e.kind(c)))
	}
}

// Strip adds the next eight rows to r. planes holds a slice for each component, with rows
// stride apart and filled up to the next multiple of eight samples.
func (e *Encoder) Strip(r *Run, planes [][]float32, stride int) {
	r.tokens = pool.More(r.tokens, ((e.Width+7)/8*len(planes)+1)*(64+1))
	if !e.stripWide(r, planes, stride) {
		e.strip(r, planes, stride)
	}
	if e.begun.Load() {
		r.write(e)
	}
}

func (e *Encoder) strip(r *Run, planes [][]float32, stride int) {
	fresh := len(r.tokens) == 0
	for x := 0; x < e.Width; x += 8 {
		for c, p := range planes {
			k := e.kind(c)
			nonzero := transform(&r.coef, p[x:], stride, &e.scale[k])
			if fresh && x == 0 {
				r.first[c], r.at[c] = int32(r.coef[0]), len(r.tokens)
			}
			r.block(nonzero, uint32(k)*chroma, &r.dc[c])
			if fresh && x == 0 {
				r.alone = len(r.tokens)
			}
		}
	}
}

// Write is to be called once r has all its strips. It does the part of the encoding that
// does not depend on other runs.
func (e *Encoder) Write(r *Run) {
	if e.begun.Load() {
		r.finish(e)
	} else {
		r.count()
		r.tokens = pool.Snug(r.tokens) // they have to wait
	}
}

// count counts the symbols, in two tables for the same one twice in a row to be no wait.
func (r *Run) count() {
	var more [1 << tokenBits]uint32
	clear(r.counts[:])
	t := r.tokens
	for ; len(t) >= 2; t = t[2:] {
		r.counts[t[0]&(1<<tokenBits-1)]++
		more[t[1]&(1<<tokenBits-1)]++
	}
	if len(t) > 0 {
		r.counts[t[0]&(1<<tokenBits-1)]++
	}
	for i, n := range more {
		r.counts[i] += n
	}
}

// write replaces the tokens that depend on no other run by their bits.
func (r *Run) write(e *Encoder) {
	for some := range slices.Chunk(r.tokens[r.alone:], writeSize) {
		r.bits = append(pool.More(r.bits, packedSize), r.end.tokens(some, e)...)
	}
	r.tokens = r.tokens[:r.alone]
}

// finish does so for the last time.
func (r *Run) finish(e *Encoder) {
	r.write(e)
	rest := append(r.head[:0], r.tokens...)
	pool.Put(r.tokens)
	r.tokens, r.written = rest, true
}

// Add encodes the strips in r, which must not be used any more.
func (e *Encoder) Add(r *Run) {
	for c := range e.Components {
		size, v := magnitude(r.first[c] - e.dc[c])
		t := &r.tokens[r.at[c]]
		r.counts[*t&(1<<tokenBits-1)]--
		*t = v<<16 | uint32(e.kind(c))*chroma | size
		r.counts[*t&(1<<tokenBits-1)]++
		e.dc[c] = r.dc[c]
	}
	e.waiting = append(e.waiting, r)
	e.count += len(r.tokens)
	if !e.begun.Load() && e.count >= settled {
		e.begin(1)
	}
	if e.begun.Load() {
		e.flush()
	}
}

// Finish ends the image and returns it. It has all call do for every number below n, at the
// same time if possible.
func (e *Encoder) Finish(all func(n int, do func(i int))) pool.Pieces {
	if !e.begun.Load() {
		e.begin(0)
		all(len(e.waiting), func(i int) { e.waiting[i].finish(e) })
	}
	e.flush()
	if left := 8 - e.end.n; left < 8 {
		e.stuff(e.end.bits(1<<left-1, left)) // filled up with ones
	}
	out := append(e.full, pool.Snug(append(e.out, 0xff, 0xd9)))
	e.full, e.out = nil, nil
	return out
}

// block appends the tokens of r.coef. nonzero has a bit for each coefficient that
// is not zero.
func (r *Run) block(nonzero uint64, table uint32, dc *int32) {
	t := r.tokens[:cap(r.tokens)]
	n := len(r.tokens)
	size, v := magnitude(int32(r.coef[0]) - *dc)
	*dc = int32(r.coef[0])
	t[n] = v<<16 | table | size
	n++
	table |= acTable
	last := uint32(0)
	for m := scanOrder(nonzero) &^ 1; m != 0; m &= m - 1 {
		i := uint32(bits.TrailingZeros64(m))
		run := i - last - 1
		last = i
		for ; run > 15; run -= 16 {
			t[n] = table | zeros16
			n++
		}
		size, v := magnitude(int32(r.coef[columns[i&63]&63]))
		t[n] = v<<16 | table | run<<4 | size
		n++
	}
	if last != 63 {
		t[n] = table | endOfBlock
		n++
	}
	r.tokens = t[:n]
}

// magnitude returns the size category of v and the bits that select it there.
func magnitude(v int32) (size, code uint32) {
	sign := v >> 31
	size = uint32(bits.Len32(uint32((v ^ sign) - sign)))
	return size, uint32(v+sign) & (1<<size - 1)
}

// begin settles the codes and starts the scan. With spare, symbols that have not
// come up yet get codes too.
func (e *Encoder) begin(spare uint32) {
	var counts [1 << tokenBits]uint32
	for _, r := range e.waiting {
		for i, n := range &r.counts {
			counts[i] += n
		}
	}
	kinds := e.kind(1) + 1
	for table := range 2 * kinds {
		// The first place is for the code of all ones, which JPEG does not allow.
		freq, lens := [257]uint32{1}, [257]uint8{}
		at := table << symbolBits
		for s, n := range counts[at : at+256] {
			ac := table&1 != 0
			if size := s & 15; s < 12 && !ac || ac && (size > 0 && size < 11 || s == endOfBlock || s == zeros16) {
				n += spare
			}
			freq[1+s] = n
		}
		flate.Lengths(freq[:], lens[:], 16)
		for i, n := range lens {
			if n > lens[0] {
				lens[0], lens[i] = n, lens[0] // that code is one of the longest
			}
		}
		e.define(byte(table>>1|table&1<<4), lens[1:], e.codes[at:at+256])
	}
	e.split.set(&e.codes)
	e.out = append(e.out, 0xff, 0xda, 0, byte(6+2*e.Components), byte(e.Components))
	for c := range e.Components {
		e.out = append(e.out, byte(c+1), byte(e.kind(c)*0x11))
	}
	e.out = append(e.out, 0, 63, 0)
	e.begun.Store(true)
}

// define writes the Huffman table with the given lengths and fills codes from it.
func (e *Encoder) define(id byte, lens []uint8, codes []uint32) {
	start := len(e.out)
	e.out = append(e.out, 0xff, 0xc4, 0, 0, id)
	e.out = append(e.out, make([]byte, 16)...)
	code := uint32(0)
	for n := range 16 {
		code <<= 1
		for s, l := range lens {
			if int(l) == n+1 {
				size := uint32(s & 15)
				codes[s] = code<<size | (uint32(l)+size)<<27
				code++
				e.out[start+5+n]++
				e.out = append(e.out, byte(s))
			}
		}
	}
	size := len(e.out) - start - 2
	e.out[start+2], e.out[start+3] = byte(size>>8), byte(size)
}

// flush writes the bits of all runs that wait.
func (e *Encoder) flush() {
	for _, r := range e.waiting {
		for some := range slices.Chunk(r.tokens, writeSize) {
			e.stuff(e.end.tokens(some, e))
		}
		for b := range slices.Chunk(r.bits, packedSize) {
			e.stuff(e.end.bytes(b))
		}
		e.stuff(e.end.bits(r.end.acc, r.end.n))
		if pool.Put(r.bits); !r.written {
			pool.Put(r.tokens)
		}
		runs.Put(r)
	}
	clear(e.waiting)
	e.waiting, e.count = e.waiting[:0], 0
}

// tokens adds the codes for up to writeSize tokens. Like the others, it returns the bytes
// that are full, which are good until the next call.
func (p *packer) tokens(tokens []uint32, e *Encoder) []byte {
	size, done := p.wide(tokens, e)
	return p.rest(size, tokens[done:], &e.codes)
}

// rest adds those for the tokens that are left behind the first bytes in the buffer.
func (p *packer) rest(size int, tokens []uint32, codes *codebook) []byte {
	acc, n, at := p.acc, p.n, uint(size)
	for ; len(tokens) >= 2; tokens = tokens[2:] {
		a, b := tokens[0], tokens[1]
		x, y := codes[a&(1<<tokenBits-1)], codes[b&(1<<tokenBits-1)]
		pair := uint64(x&(1<<27-1)|a>>16)<<(y>>27) | uint64(y&(1<<27-1)|b>>16)
		size := x>>27 + y>>27
		acc = acc<<(size&63) | pair
		n += size
		binary.BigEndian.PutUint64(p.buf[at%packedSize:][:8], acc<<(-n&63))
		at += uint(n >> 3)
		n &= 7
	}
	for _, t := range tokens {
		x := codes[t&(1<<tokenBits-1)]
		acc = acc<<(x>>27) | uint64(x&(1<<27-1)|t>>16)
		n += x >> 27
		binary.BigEndian.PutUint64(p.buf[at%packedSize:][:8], acc<<(-n&63))
		at += uint(n >> 3)
		n &= 7
	}
	p.acc, p.n = acc, n
	return p.buf[:at]
}

// bytes adds up to packedSize whole bytes.
func (p *packer) bytes(b []byte) []byte {
	acc, at := p.acc, 0
	for ; len(b)-at >= 8; at += 8 {
		v := binary.BigEndian.Uint64(b[at:])
		binary.BigEndian.PutUint64(p.buf[at%packedSize:][:8], acc<<1<<(63-p.n&63)|v>>(p.n&63))
		acc = v
	}
	for ; at < len(b); at++ {
		acc = acc<<8 | uint64(b[at])
		p.buf[at] = byte(acc >> p.n)
	}
	p.acc = acc
	return p.buf[:at]
}

// bits adds the last n bits of v, up to eight.
func (p *packer) bits(v uint64, n uint32) []byte {
	p.acc = p.acc<<n | v&(1<<n-1)
	if p.n += n; p.n < 8 {
		return nil
	}
	p.n -= 8
	p.buf[0] = byte(p.acc >> p.n)
	return p.buf[:1]
}

// stuff appends b with a zero behind each 0xFF, to tell those from markers.
func (e *Encoder) stuff(b []byte) {
	if n := 2*len(b) + 2; n > cap(e.out)-len(e.out) { // with room for the end of the image
		e.full = append(e.full, e.out)
		e.out = pool.Get(max(n, min(e.Width*e.Height*e.Components/8, pieceSize)))
	}
	for {
		i := bytes.IndexByte(b, 0xff) + 1
		if i == 0 {
			e.out = append(e.out, b...)
			return
		}
		e.out = append(append(e.out, b[:i]...), 0)
		b = b[i:]
	}
}

// scanOrder permutes the bits of m from column by column to zigzag order.
func scanOrder(m uint64) (z uint64) {
	for i := 0; m != 0; i, m = i+1, m>>8 {
		z |= spread[i&7][m&0xff]
	}
	return z
}

// flip swaps rows and columns.
func flip(at uint8) uint8 { return at>>3 | at&7<<3 }

var (
	columns [64]uint8 // like zigzag for positions column by column
	spread  [8][256]uint64
)

func init() {
	for z, at := range zigzag {
		at = flip(at)
		columns[z] = at
		for b := range 256 {
			if b>>(at&7)&1 != 0 {
				spread[at>>3][b] |= 1 << z
			}
		}
	}
}
