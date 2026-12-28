// Package jpeg encodes baseline JPEG images from rows of centered samples. Three
// components are taken as luma and chroma, one or four as they are.
package jpeg

import (
	"math/bits"
	"slices"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/flate"
)

// MaxSize is the largest width or height decoders accept.
const MaxSize = 65500

// settled is how many tokens are gathered before the Huffman tables are made. They
// fit images with fewer exactly, and the rest of larger ones about as well.
const settled = 1 << 20

// Encoder writes one image at a time. Set the exported fields, then call Start, Add for
// all runs from top to bottom, and Finish.
type Encoder struct {
	Width, Height int
	Components    int          // 1, 3, or 4
	Quant         [2][64]uint8 // steps for the first and the other two of three components, row by row

	out     []byte
	acc     uint64 // bits not written yet, from the top
	n       uint   // how many
	dc      [4]int32
	scale   [2][64]float32 // by kind, what to multiply the transform's output by, column by column
	begun   bool           // codes are settled and the scan has begun
	waiting []*Run         // for that
	count   int            // their tokens
	codes   [1024]uint32   // by table and symbol: a code, shifted left by eight, and its length
}

// Run is a number of strips on their way to the encoder. Runs of the same image can be
// filled at the same time.
type Run struct {
	coef   [64]int16 // quantized coefficients of the current block, column by column
	dc     [4]int32
	first  [4]int32 // the first DC coefficient of each component
	at     [4]int   // the token for it, which depends on the run before
	tokens []uint32 // each a table and symbol, and above them the bits that follow
}

var runs = sync.Pool{New: func() any { return new(Run) }}

// NewRun returns an empty run. The encoder that it is added to disposes of it.
func NewRun() *Run {
	r := runs.Get().(*Run)
	r.dc, r.tokens = [4]int32{}, r.tokens[:0]
	return r
}

const (
	symbolBits = 8
	tokenBits  = 10     // of table and symbol
	acTable    = 1 << 8 // added for coefficients other than the first
	chroma     = 1 << 9 // added for the second kind of component
	endOfBlock = 0x00
	zeros16    = 0xf0
)

// kind returns which quantization and Huffman tables component c uses.
func (e *Encoder) kind(c int) int {
	if e.Components == 3 && c > 0 {
		return 1
	}
	return 0
}

// Start appends the headers to dst, which also receives everything after them.
func (e *Encoder) Start(dst []byte) {
	e.out, e.acc, e.n = dst, 0, 0
	e.dc, e.begun, e.waiting, e.count = [4]int32{}, false, e.waiting[:0], 0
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
	e.out = append(e.out, 0xff, 0xc0, 0, byte(8+3*e.Components), 8,
		byte(e.Height>>8), byte(e.Height), byte(e.Width>>8), byte(e.Width), byte(e.Components))
	for c := range e.Components {
		e.out = append(e.out, byte(c+1), 0x11, byte(e.kind(c)))
	}
}

// Strip adds the next eight rows to r. planes holds a slice for each component, with rows
// stride apart and filled up to the next multiple of eight samples.
func (e *Encoder) Strip(r *Run, planes [][]float32, stride int) {
	fresh := len(r.tokens) == 0
	r.tokens = slices.Grow(r.tokens, (e.Width+7)/8*len(planes)*(64+1))
	for x := 0; x < e.Width; x += 8 {
		for c, p := range planes {
			k := e.kind(c)
			nonzero := transform(&r.coef, p[x:], stride, &e.scale[k])
			if fresh && x == 0 {
				r.first[c], r.at[c] = int32(r.coef[0]), len(r.tokens)
			}
			r.block(nonzero, uint32(k)*chroma, &r.dc[c])
		}
	}
}

// Add encodes the strips in r, which must not be used any more.
func (e *Encoder) Add(r *Run) {
	for c := range e.Components {
		size, v := magnitude(r.first[c] - e.dc[c])
		r.tokens[r.at[c]] = v<<tokenBits | uint32(e.kind(c))*chroma | size
		e.dc[c] = r.dc[c]
	}
	e.waiting = append(e.waiting, r)
	e.count += len(r.tokens)
	if !e.begun && e.count >= settled {
		e.begin(1)
	}
	if e.begun {
		e.flush()
	}
}

// Finish ends the image and returns the buffer.
func (e *Encoder) Finish() []byte {
	if !e.begun {
		e.begin(0)
	}
	e.flush()
	if e.n > 0 {
		e.acc |= 1<<(64-e.n) - 1 // the last byte is filled up with ones
		for i := uint(0); i < e.n; i += 8 {
			b := byte(e.acc >> (56 - i))
			if e.out = append(e.out, b); b == 0xff {
				e.out = append(e.out, 0)
			}
		}
	}
	return append(e.out, 0xff, 0xd9)
}

// block appends the tokens of r.coef. nonzero has a bit for each coefficient that
// is not zero.
func (r *Run) block(nonzero uint64, table uint32, dc *int32) {
	t := r.tokens[:cap(r.tokens)]
	n := len(r.tokens)
	size, v := magnitude(int32(r.coef[0]) - *dc)
	*dc = int32(r.coef[0])
	t[n] = v<<tokenBits | table | size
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
		t[n] = v<<tokenBits | table | run<<4 | size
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
	e.begun = true
	var counts [1024]uint32
	for _, r := range e.waiting {
		for _, t := range r.tokens {
			counts[t&(1<<tokenBits-1)]++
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
		e.define(byte(table>>1|table&1<<4), lens[1:], e.codes[at:at+256])
	}
	e.out = append(e.out, 0xff, 0xda, 0, byte(6+2*e.Components), byte(e.Components))
	for c := range e.Components {
		e.out = append(e.out, byte(c+1), byte(e.kind(c)*0x11))
	}
	e.out = append(e.out, 0, 63, 0)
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
				codes[s] = code<<8 | uint32(l)
				code++
				e.out[start+5+n]++
				e.out = append(e.out, byte(s))
			}
		}
	}
	size := len(e.out) - start - 2
	e.out[start+2], e.out[start+3] = byte(size>>8), byte(size)
}

// flush writes the codes of all runs that wait.
func (e *Encoder) flush() {
	for _, r := range e.waiting {
		for tokens := range slices.Chunk(r.tokens, 1<<12) {
			e.write(tokens)
		}
		runs.Put(r)
	}
	clear(e.waiting)
	e.waiting, e.count = e.waiting[:0], 0
}

func (e *Encoder) write(tokens []uint32) {
	e.out = slices.Grow(e.out, 8*len(tokens)+8) // no token takes more than 27 bits, twice as much with stuffing
	out, acc, n := e.out, e.acc, e.n
	for _, t := range tokens {
		c, size := e.codes[t&(1<<tokenBits-1)], uint(t&15)
		n += uint(c&0xff) + size
		acc |= (uint64(c>>8)<<size | uint64(t>>tokenBits)) << ((64 - n) & 63)
		if n < 32 {
			continue
		}
		w := uint32(acc >> 32)
		acc <<= 32
		n -= 32
		if (^w-0x01010101)&w&0x80808080 == 0 {
			out = append(out, byte(w>>24), byte(w>>16), byte(w>>8), byte(w))
			continue
		}
		for range 4 { // a 0xFF is followed by a zero to tell it from a marker
			b := byte(w >> 24)
			w <<= 8
			if out = append(out, b); b == 0xff {
				out = append(out, 0)
			}
		}
	}
	e.out, e.acc, e.n = out, acc, n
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
