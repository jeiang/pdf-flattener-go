package jpx

import (
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// Contexts of the arithmetic decoder. The first nine code significance.
const (
	ctxSign    = 9
	ctxRefine  = 14
	ctxRun     = 17
	ctxUniform = 18
)

// Code-block styles.
const (
	styleBypass = 1 << iota
	styleReset
	styleTerminate
	styleCausal
	stylePredictable
	styleSegmented
	styleHT
)

const (
	maxWords = 258*3 + 4 // the most mask words a code-block takes, with their border and a vector
	maxFlags = 259 * 18  // the most flag words, with a stripe that beginWide adds
	maxCoefs = 256 * 64

	row0 = 0x1111111111111111
	row3 = 0x8888888888888888

	maxPlanes = 30 // bit planes that fit a coefficient next to its fraction and sign
)

// coder decodes code-blocks (Annex D).
//
// Coefficients are kept in the order they are scanned. A word stands for 16 columns
// of a stripe of four rows, so bit i of its masks is coefficient i, scanning is
// counting trailing zeros, and a pass costs time only for what it codes.
//
// Contexts come from flags, one word for each column of a stripe: bits 0 to 17 say
// which coefficients in rows -1 to 4 of the columns before, at, and after it are
// significant, and bits 32 to 49 which of those are negative. Shifting by three
// times the row lines up the same nine neighbors for every row.
type coder struct {
	wide    bool // the assembly code decodes this block, with arith instead of m and cx
	arith   arith
	m       mq.Decoder
	cx      [32]uint8
	zero    *[512]uint8 // context for significance by neighbors
	w, h    int
	words   int // per stripe
	stripes int
	pitch   int // between the words of neighboring stripes
	cols    int // between the flags of neighboring stripes
	right   uint64
	bottom  uint64
	full    int    // stripes with all four rows
	below   uint64 // zero when contexts must not look at the next stripe

	sig     [maxWords]uint64 // significant
	seen    [maxWords]uint64 // coded in this bit plane's significance pass
	refined [maxWords]uint64 // refined at least once
	near    [maxWords]uint64 // with a significant neighbor, for the assembly code
	flags   [maxFlags]uint64
	coef    [maxCoefs]uint32 // sign, and magnitude with one bit of fraction
}

// begin sets up for a block of w by h coefficients.
func (t *coder) begin(w, h int, orient uint8, style uint8) {
	t.w, t.h, t.words, t.stripes = w, h, (w+15)>>4, (h+3)>>2
	t.pitch, t.cols = t.words+2, t.words*16+2
	t.full = h >> 2
	t.right, t.bottom = ^uint64(0), ^uint64(0)
	if n := w & 15; n != 0 {
		t.right = 1<<(4*n) - 1
	}
	if n := h & 3; n != 0 {
		t.bottom = row0 * (1<<n - 1)
	}
	t.below = ^uint64(0)
	if style&styleCausal != 0 {
		t.below = 0
	}
	n := (t.stripes + 2) * t.pitch
	clear(t.sig[:n])
	clear(t.seen[:n])
	clear(t.refined[:n])
	clear(t.flags[:(t.stripes+2)*t.cols])
	t.zero = &zeroCoding[orient]
	if t.wide = useWide(); t.wide {
		t.beginWide()
	}
	t.resetContexts()
}

func (t *coder) resetContexts() {
	if t.wide {
		t.resetWide()
		return
	}
	t.cx = [32]uint8{0: mq.State(4), ctxRun: mq.State(3), ctxUniform: mq.State(46)}
}

func (t *coder) valid(stripe, word int) uint64 {
	v := ^uint64(0)
	if stripe >= t.full {
		v = t.bottom
	}
	if word == t.words-1 {
		v &= t.right
	}
	return v
}

// column adds to c the coefficients above and below its own, given the words of
// the stripes above and below.
func column(c, above, below uint64) uint64 {
	return c | c<<1&^row0 | c>>1&^row3 | above>>3&row0 | below<<3&row3
}

// around returns the coefficients of word k that have a significant neighbor.
func (t *coder) around(k int) uint64 {
	up := (*[3]uint64)(t.sig[k-t.pitch-1:])
	at := (*[3]uint64)(t.sig[k-1:])
	dn := (*[3]uint64)(t.sig[k+t.pitch-1:])
	below := dn[1] & t.below
	own := at[1]<<1&^row0 | at[1]>>1&^row3 | up[1]>>3&row0 | below<<3&row3
	c := at[1] | own
	l := column(at[0], up[0], dn[0]&t.below)
	r := column(at[2], up[2], dn[2]&t.below)
	return own | c<<4 | c>>4 | l>>60 | r<<60
}

// mark tells the neighbors of the coefficient in row r of the column with flags
// index at that it became significant. m is 1, plus 1<<32 if it is negative.
func (t *coder) mark(at int, r uint, m uint64) {
	f := (*[3]uint64)(t.flags[at-1:])
	f[0] |= m << (3*r + 5)
	f[1] |= m << (3*r + 4)
	f[2] |= m << (3*r + 3)
	switch {
	case r == 0 && t.below != 0:
		f = (*[3]uint64)(t.flags[at-1-t.cols:])
		f[0] |= m << 17
		f[1] |= m << 16
		f[2] |= m << 15
	case r == 3:
		f = (*[3]uint64)(t.flags[at-1+t.cols:])
		f[0] |= m << 2
		f[1] |= m << 1
		f[2] |= m
	}
}

// signIndex gathers the four direct neighbors in f: significance and sign of each.
func signIndex(f uint64) uint8 { return uint8(f&0xaa | f>>33&0x55) }

// significance decodes the coefficients that have significant neighbors. Newly
// significant ones get the value one.
func (t *coder) significance(one uint32) {
	if t.wide {
		significanceAVX2(t, one)
		return
	}
	m := &t.m
	d := m.D
	for s := range t.stripes {
		for j := range t.words {
			k := (s+1)*t.pitch + j + 1
			c := t.sig[k]
			valid := t.valid(s, j)
			todo := t.around(k) &^ c & valid
			if todo == 0 {
				continue
			}
			base := (s+1)*t.cols + j*16 + 1
			fl := (*[16]uint64)(t.flags[base:])
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			seen := uint64(0)
			for todo != 0 {
				i := uint(bits.TrailingZeros64(todo)) & 63
				todo &= todo - 1
				seen |= 1 << i
				f := fl[i>>2] >> (3 * (i & 3))
				cx := &t.cx[t.zero[f&0x1ff]&31]
				d -= mq.Qe(*cx)
				bit := mq.Likely(*cx)
				if d < 0 {
					d, bit = m.Slow(d, cx)
				}
				if bit == 0 {
					continue
				}
				sc := signCoding[signIndex(f)]
				cx = &t.cx[sc&31]
				d -= mq.Qe(*cx)
				bit = mq.Likely(*cx)
				if d < 0 {
					d, bit = m.Slow(d, cx)
				}
				bit ^= uint(sc >> 7)
				co[i] = uint32(bit)<<31 | one
				c |= 1 << i
				todo |= ahead[i&3] << (i &^ 3) &^ c & valid
				t.mark(base+int(i>>2), i&3, 1|uint64(bit)<<32)
			}
			t.sig[k], t.seen[k] = c, seen
		}
	}
	m.D = d
}

// ahead holds, for a coefficient in each row of a word's first column, the
// neighbors that are scanned after it.
var ahead = [4]uint64{0x32, 0x74, 0xe8, 0xc0}

// refinement decodes one more bit of the coefficients that were significant before
// this bit plane.
func (t *coder) refinement(half uint32) {
	if t.wide {
		refinementAVX2(t, half)
		return
	}
	m := &t.m
	d := m.D
	for s := range t.stripes {
		for j := range t.words {
			k := (s+1)*t.pitch + j + 1
			todo := t.sig[k] &^ t.seen[k]
			if todo == 0 {
				continue
			}
			first := todo &^ t.refined[k]
			t.refined[k] |= todo
			var near uint64
			if first != 0 {
				near = t.around(k)
			}
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			for todo != 0 {
				i := uint(bits.TrailingZeros64(todo)) & 63
				todo &= todo - 1
				cx := &t.cx[ctxRefine+2]
				if first>>i&1 != 0 {
					cx = &t.cx[ctxRefine+near>>i&1]
				}
				d -= mq.Qe(*cx)
				bit := mq.Likely(*cx)
				if d < 0 {
					d, bit = m.Slow(d, cx)
				}
				co[i] += half * uint32(2*bit-1)
			}
		}
	}
	m.D = d
}

// cleanup decodes everything the other two passes left.
func (t *coder) cleanup(one uint32) {
	if t.wide {
		cleanupAVX2(t, one)
		return
	}
	m := &t.m
	d := m.D
	for s := range t.stripes {
		for j := range t.words {
			k := (s+1)*t.pitch + j + 1
			c, seen := t.sig[k], t.seen[k]
			valid := t.valid(s, j)
			todo := valid &^ (c | seen)
			if todo == 0 {
				continue
			}
			// The first row of columns that cannot be coded as a run.
			busy := uint64(row0)
			if s < t.full {
				busy = t.around(k) | c | seen | ^valid
				busy |= busy >> 1
				busy = (busy | busy>>2) & row0
			}
			base := (s+1)*t.cols + j*16 + 1
			fl := (*[16]uint64)(t.flags[base:])
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			for todo != 0 {
				i := uint(bits.TrailingZeros64(todo)) & 63
				var f uint64
				if busy>>(i&^3)&1 == 0 {
					cx := &t.cx[ctxRun]
					if mq.Likely(*cx) == 0 {
						blank := (bits.TrailingZeros64(busy>>i) + 3) >> 2
						blank = min(blank, 16-int(i>>2))
						var n int
						if d, n = mq.Run(d, *cx, blank); n > 0 {
							todo &^= (1<<(4*uint(n)) - 1) << i
							continue
						}
					}
					d -= mq.Qe(*cx)
					bit := mq.Likely(*cx)
					if d < 0 {
						d, bit = m.Slow(d, cx)
					}
					if bit == 0 {
						todo &^= 15 << i
						continue
					}
					m.D = d
					cx = &t.cx[ctxUniform]
					r := m.Bit(cx) << 1
					r |= m.Bit(cx)
					d = m.D
					todo &^= (2<<r - 1) << i
					i |= r
					f = fl[i>>2] >> (3 * (i & 3))
				} else {
					todo &= todo - 1
					f = fl[i>>2] >> (3 * (i & 3))
					cx := &t.cx[t.zero[f&0x1ff]&31]
					d -= mq.Qe(*cx)
					bit := mq.Likely(*cx)
					if d < 0 {
						d, bit = m.Slow(d, cx)
					}
					if bit == 0 {
						continue
					}
				}
				sc := signCoding[signIndex(f)]
				cx := &t.cx[sc&31]
				d -= mq.Qe(*cx)
				bit := mq.Likely(*cx)
				if d < 0 {
					d, bit = m.Slow(d, cx)
				}
				bit ^= uint(sc >> 7)
				co[i] = uint32(bit)<<31 | one
				c |= 1 << i
				busy |= 0x11 << (i &^ 3)
				t.mark(base+int(i>>2), i&3, 1|uint64(bit)<<32)
			}
			t.sig[k] = c
		}
	}
	m.D = d
}

// rawBits reads the segments that bypass the arithmetic decoder.
type rawBits struct {
	b  []byte
	at int
}

func (r *rawBits) bit() uint {
	if r.at>>3 >= len(r.b) {
		return 1
	}
	v := uint(r.b[r.at>>3]>>(^r.at&7)) & 1
	r.at++
	return v
}

func (t *coder) rawSignificance(r *rawBits, one uint32) {
	for s := range t.stripes {
		for j := range t.words {
			k := (s+1)*t.pitch + j + 1
			c := t.sig[k]
			valid := t.valid(s, j)
			todo := t.around(k) &^ c & valid
			seen := uint64(0)
			for todo != 0 {
				i := uint(bits.TrailingZeros64(todo)) & 63
				todo &= todo - 1
				seen |= 1 << i
				if r.bit() == 0 {
					continue
				}
				neg := r.bit()
				t.coef[(s*t.words+j)*64+int(i)] = uint32(neg)<<31 | one
				c |= 1 << i
				todo |= ahead[i&3] << (i &^ 3) &^ c & valid
				t.mark((s+1)*t.cols+j*16+1+int(i>>2), i&3, 1|uint64(neg)<<32)
			}
			t.sig[k], t.seen[k] = c, seen
		}
	}
}

func (t *coder) rawRefinement(r *rawBits, half uint32) {
	for s := range t.stripes {
		for j := range t.words {
			k := (s+1)*t.pitch + j + 1
			todo := t.sig[k] &^ t.seen[k]
			t.refined[k] |= todo
			for ; todo != 0; todo &= todo - 1 {
				i := bits.TrailingZeros64(todo)
				t.coef[(s*t.words+j)*64+i] += half * uint32(2*r.bit()-1)
			}
		}
	}
}

// segmentPasses returns how many passes from pass number at on share one codeword
// segment.
func segmentPasses(style uint8, at int) int {
	switch {
	case style&styleTerminate != 0:
		return 1
	case style&styleBypass == 0:
		return 1 << 10
	case at < 10:
		return 10 - at
	case at%3 == 1:
		return 2
	}
	return 1
}

// decode runs the coding passes of a block whose first coded bit plane is number
// planes-1. next returns what tile.segment does for each segment, and its number of passes.
func (t *coder) decode(style uint8, planes int, next func(limit int) ([]byte, int)) {
	pass := 0
	for {
		data, n := next(segmentPasses(style, pass))
		if n == 0 {
			return
		}
		raw := style&styleBypass != 0 && pass >= 10 && pass%3 != 0
		var r rawBits
		switch {
		case raw:
			r.b = data
		case t.wide:
			t.arith.start(data)
		default:
			t.m.Reset(data)
		}
		for ; n > 0; n-- {
			plane := planes - 1 - (pass+2)/3
			if plane < 0 {
				return
			}
			half := uint32(1) << plane
			switch pass % 3 {
			case 0:
				t.cleanup(3 * half)
				clear(t.seen[:(t.stripes+2)*t.pitch])
				if style&styleSegmented != 0 {
					for range 4 {
						if t.wide {
							symbolAVX2(t, ctxUniform)
						} else {
							t.m.Bit(&t.cx[ctxUniform])
						}
					}
				}
			case 1:
				if raw {
					t.rawSignificance(&r, 3*half)
				} else {
					t.significance(3 * half)
				}
			case 2:
				if raw {
					t.rawRefinement(&r, half)
				} else {
					t.refinement(half)
				}
			}
			if style&styleReset != 0 {
				t.resetContexts()
			}
			pass++
		}
	}
}

// putInts writes the block to dst, whose rows are stride apart. There is room for whole
// stripes, and with wide also for whole words.
func (t *coder) putInts(dst []int32, stride int, wide bool) {
	from := t.putIntsWide(dst, stride, wide)
	for s := range t.stripes {
		for j := from; j < t.words; j++ {
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			at := 4*s*stride + 16*j
			t.clear(dst, stride, s, j)
			for m := t.sig[(s+1)*t.pitch+j+1]; m != 0; m &= m - 1 {
				i := bits.TrailingZeros64(m) & 63
				v := co[i]
				sign := int32(v) >> 31
				dst[at+i&3*stride+i>>2] = (int32(v&0x7fffffff>>1) ^ sign) - sign
			}
		}
	}
}

// putFloats is like putInts with float32 values, scaled by step.
func (t *coder) putFloats(dst []int32, stride int, wide bool, step float32) {
	step *= 0.5
	signed, f := [2]float32{step, -step}, floats(dst)
	from := t.putFloatsWide(dst, stride, wide, step)
	for s := range t.stripes {
		for j := from; j < t.words; j++ {
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			at := 4*s*stride + 16*j
			t.clear(dst, stride, s, j)
			for m := t.sig[(s+1)*t.pitch+j+1]; m != 0; m &= m - 1 {
				i := bits.TrailingZeros64(m) & 63
				v := co[i]
				f[at+i&3*stride+i>>2] = float32(int32(v&0x7fffffff)) * signed[v>>31]
			}
		}
	}
}

// putWords is like putInts with 16 bits for each coefficient, without the last shift ones of
// those that coef has. There is room for whole words.
func (t *coder) putWords(dst []int16, stride, shift int) {
	if t.putWordsWide(dst, stride, shift) {
		return
	}
	for y := range t.h {
		clear(dst[y*stride:][:t.w])
	}
	for s := range t.stripes {
		for j := range t.words {
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			at := 4*s*stride + 16*j
			for m := t.sig[(s+1)*t.pitch+j+1]; m != 0; m &= m - 1 {
				i := bits.TrailingZeros64(m) & 63
				v := co[i]
				sign := int32(v) >> 31
				dst[at+i&3*stride+i>>2] = int16((int32(v&0x7fffffff>>shift) ^ sign) - sign)
			}
		}
	}
}

// clear writes zeros where word j of stripe s goes.
func (t *coder) clear(dst []int32, stride, s, j int) {
	for y := 4 * s; y < min(4*s+4, t.h); y++ {
		clear(dst[y*stride+16*j:][:min(16, t.w-16*j)])
	}
}

// unshift undoes the scaling of a region of interest (Annex H): what lies above
// the background's bit planes was moved up by shift.
func (t *coder) unshift(shift uint) {
	for s := range t.stripes {
		for j := range t.words {
			co := (*[64]uint32)(t.coef[(s*t.words+j)*64:])
			for m := t.sig[(s+1)*t.pitch+j+1]; m != 0; m &= m - 1 {
				i := bits.TrailingZeros64(m) & 63
				if v := co[i] & 0x7fffffff; v >= 2<<shift {
					co[i] = co[i]&(1<<31) | v>>shift
				}
			}
		}
	}
}

// zeroCoding is table D.1 by sub-band and the significance of the neighbors:
// NW, N, NE, W, the coefficient itself, E, SW, S, SE from bit 0 on.
var zeroCoding [4][512]uint8

// signCoding is table D.3 by signIndex, with the bit to flip the sign by on top.
var signCoding [256]uint8

func init() {
	for f := range 512 {
		bit := func(n int) int { return f >> n & 1 }
		h, v := bit(3)+bit(5), bit(1)+bit(7)
		d := bit(0) + bit(2) + bit(6) + bit(8)
		low := func(h, v int) uint8 {
			switch {
			case h == 2:
				return 8
			case h == 1 && v >= 1:
				return 7
			case h == 1 && d >= 1:
				return 6
			case h == 1:
				return 5
			case v > 0:
				return uint8(2 + v)
			}
			return uint8(min(d, 2))
		}
		zeroCoding[0][f] = low(h, v)
		zeroCoding[1][f] = low(v, h)
		zeroCoding[2][f] = low(h, v)
		n := h + v
		switch d {
		case 0:
			zeroCoding[3][f] = uint8(min(n, 2))
		case 1:
			zeroCoding[3][f] = uint8(3 + min(n, 2))
		case 2:
			zeroCoding[3][f] = uint8(6 + min(n, 1))
		default:
			zeroCoding[3][f] = 8
		}
	}
	for x := range 256 {
		// Bits 1, 3, 5, 7 are the significance of N, W, E, S; the bit below each is its sign.
		of := func(n int) int { return x >> n & 1 * (1 - 2*(x>>(n-1)&1)) }
		h := max(-1, min(1, of(3)+of(5)))
		v := max(-1, min(1, of(1)+of(7)))
		var flip uint8
		if h < 0 || h == 0 && v < 0 {
			h, v, flip = -h, -v, 0x80
		}
		signCoding[x] = uint8(ctxSign+3*h+v) | flip
	}
	initWide()
}
