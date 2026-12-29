//go:build !purego

package jpeg

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

//go:noescape
func transformAVX2(dst *[64]int16, src *float32, stride int, scale *[64]float32) uint64

func transformWide(dst *[64]int16, src []float32, stride int, scale *[64]float32) (uint64, bool) {
	if !cpu.AVX2 {
		return 0, false
	}
	return transformAVX2(dst, &src[0], stride, scale), true
}

// pairsAVX512 transforms 2n blocks that lie side by side from src on, and puts them step
// bytes apart, in zigzag order. Of the last two, it reads the columns that last has.
//
//go:noescape
func pairsAVX512(dst *[64]int16, step int, src *float32, stride int, scale *[8][16]float32, n int, last uint32)

// tokensAVX512 writes the tokens of the n blocks from the one given on, which take turns
// among the components. That of the first one is at. The blocks before them have to be
// there for their DC coefficients. It stops at a block with more than 15 zeros in a row
// and returns how many blocks are left and how many tokens there are. There must be room
// for 64 more than those.
//
//go:noescape
func tokensAVX512(out *uint32, block *[64]int16, n, components, at, other int, k *kindSymbols) (left, size int)

// kindSymbols holds what to add for each kind of component to 16 times the way from the
// coefficient before: to those of the first and of the second half of a block.
type kindSymbols struct {
	first, second [32]uint16
	end           uint32 // the token for the end of a block
	_             [60]byte
}

var symbols [2]kindSymbols

func init() {
	for k := range symbols {
		s := &symbols[k]
		s.end = uint32(k*chroma + acTable + endOfBlock)
		for i := range s.first {
			s.first[i] = uint16(s.end) - 16
			s.second[i] = uint16(s.end) - 16
		}
		s.first[0] = uint16(k * chroma) // the DC coefficient, which has no way
	}
}

// widen arranges scale the way that pairsAVX512 has its coefficients.
func (e *Encoder) widen() {
	for k := range e.wide {
		for i := range 128 {
			e.wide[k][i/16][i%16] = e.scale[k][i/16*8+i/8%2*4+i%4]
		}
	}
}

// stripWide does the work of Strip if the machine is one for it.
func (e *Encoder) stripWide(r *Run, planes [][]float32, stride int) bool {
	if !cpu.AVX512 {
		return false
	}
	n, width := len(planes), (e.Width+7)/8
	fresh := len(r.tokens) == 0
	other := 0
	if e.kind(1) == 1 {
		other = int(unsafe.Sizeof(symbols[0]))
	}
	for x := 0; x < width; x += group {
		m := min(group, width-x)
		last := uint32(0xffff)
		if m%2 != 0 {
			last = 0xff
		}
		for c, p := range planes {
			r.blocks[c][0] = int16(r.dc[c])
			p = p[8*x : 8*(x+m)+7*stride]
			pairsAVX512(&r.blocks[n+c], n*128, &p[0], stride, &e.wide[e.kind(c)], (m+1)/2, last)
			r.dc[c] = int32(r.blocks[n*m+c][0])
		}
		for i := 0; i < n*m; {
			todo := n*m - i
			if fresh && x == 0 && i < n {
				r.first[i], r.at[i], todo = int32(r.blocks[n+i][0]), len(r.tokens), 1
			}
			t := r.tokens[len(r.tokens):cap(r.tokens)][:64*todo+64]
			left, size := tokensAVX512(&t[0], &r.blocks[n+i], todo, n, i%n, other, &symbols[0])
			r.tokens = r.tokens[:len(r.tokens)+size]
			if i += todo - left; left > 0 {
				nonzero := uint64(0)
				for z, v := range r.blocks[n+i] {
					r.coef[columns[z]] = v
					if v != 0 {
						nonzero |= 1 << columns[z]
					}
				}
				dc := int32(r.blocks[i][0])
				r.block(nonzero, uint32(e.kind(i%n))*chroma, &dc)
				i++
			}
			if fresh && x == 0 && i <= n {
				r.alone = len(r.tokens)
			}
		}
	}
	return true
}

// splitCodes has most of the codebook in the form that writeAVX512 needs. The place of a symbol
// is its lower half times 16 plus its upper half. Where there are none, behind 0, are those for
// first coefficients. There is no place for others of more than 7 bits.
type splitCodes struct {
	low, high [2][128]uint8 // halves of the codes
	size      [2][128]uint8 // or more than 127 if it does not fit into 16 bits
}

func (s *splitCodes) set(codes *codebook) {
	if !cpu.AVX512 {
		return
	}
	for kind := range 2 {
		for i := range 128 {
			symbol := acTable + i%16<<4 + i>>4
			if i > 0 && i < 15 {
				symbol = i - 1
			}
			c := codes[kind*chroma+symbol]
			size := c >> 27
			if size > 16 {
				size = 0xff
			}
			s.low[kind][i], s.high[kind][i], s.size[kind][i] = uint8(c), uint8(c>>8), uint8(size)
		}
	}
}

// writeAVX512 writes the codes for blocks of 64 tokens to the start of p.buf, and up to 64
// bytes more.
//
//go:noescape
func writeAVX512(p *packer, e *Encoder, tokens *uint32, blocks int) (size int)

// wide does so for most tokens. It returns how many bytes they take and how many there are.
func (p *packer) wide(tokens []uint32, e *Encoder) (size, done int) {
	blocks := len(tokens) / 64
	if blocks == 0 || !cpu.AVX512 {
		return 0, 0
	}
	return writeAVX512(p, e, &tokens[0], blocks), 64 * blocks
}
