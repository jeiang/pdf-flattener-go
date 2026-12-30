//go:build !purego

package jpx

import (
	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// arith is the arithmetic decoder of the assembly code. In JPEG 2000 most symbols move
// its registers, so here a symbol always goes the whole way, without a branch.
type arith struct {
	// The registers of the standard, with the 16 bits that are compared on top. Below
	// the last bit of c that is known there is one that is set.
	a, c   uint64
	src    []byte
	pos    int
	states [ctxUniform + 1]uint64
	edges  [4]edge
	zero   [512]uint8 // a copy of coder.zero
}

// edge tells where a significant coefficient shows up outside its stripe, by its row.
type edge struct {
	away int64  // bytes from its column's flags to those in the other stripe
	bits uint64 // for the column to the right; twice that at it, four times to the left
}

// A state of a context is the interval of the less probable symbol in its upper 16
// bits, the more probable symbol below, and the offset of its successors in next in
// the lower 16.
type blockTables struct {
	next  [2 * mq.Rows][4]uint64 // after the more probable symbol, after the other, and 1<<32 / interval
	ahead [64]uint64             // the neighbors of a coefficient that are scanned after it
	row3  [64]uint8              // three times its row
	sign  [256]uint8             // the context of a sign
	flip  [256]uint8             // 1 if it is flipped
}

var tables blockTables

func packState(row int, likely uint64) uint64 {
	qe, _, _, _ := mq.Row(row)
	return uint64(qe)<<48 | likely<<47 | (uint64(row)*2+likely)*32
}

func initWide() {
	for i := range mq.Rows {
		qe, mps, lps, swap := mq.Row(i)
		for likely := range uint64(2) {
			after := likely
			if swap {
				after ^= 1
			}
			tables.next[2*uint64(i)+likely] = [4]uint64{packState(mps, likely), packState(lps, after), 1<<32/uint64(qe) + 1}
		}
	}
	for i := range 64 {
		tables.ahead[i] = ahead[i&3] << (i &^ 3)
		tables.row3[i] = uint8(3 * (i & 3))
	}
	for i, s := range signCoding {
		tables.sign[i], tables.flip[i] = s&31, s>>7
	}
}

// useWide says whether the assembly code decodes blocks.
func useWide() bool { return cpu.AVX2 }

func (t *coder) beginWide() {
	stripe := int64(t.cols) * 8
	// The two rows in the middle have no such neighbors: they change nothing two
	// stripes on.
	t.arith.edges = [4]edge{{-stripe, 1 << 15 & t.below}, {2 * stripe, 0}, {2 * stripe, 0}, {stripe, 1}}
	t.arith.zero = *t.zero
}

func (t *coder) resetWide() {
	for i := range t.arith.states {
		t.arith.states[i] = packState(0, 0)
	}
	t.arith.states[0] = packState(4, 0)
	t.arith.states[ctxRun] = packState(3, 0)
	t.arith.states[ctxUniform] = packState(46, 0)
}

// whole returns how many words of every stripe go to dst in vectors.
func (t *coder) whole(dst []int32, stride int, wide bool) int {
	n := t.words
	switch {
	case !t.wide:
		return 0
	case !wide:
		n = t.w >> 4
	}
	if n > 0 {
		_ = dst[(4*t.stripes-1)*stride+16*n-1]
	}
	return n
}

func (t *coder) putIntsWide(dst []int32, stride int, wide bool) int {
	n := t.whole(dst, stride, wide)
	if n > 0 {
		putIntsAVX2(t, &dst[0], stride, n)
	}
	return n
}

func (t *coder) putFloatsWide(dst []int32, stride int, wide bool, step float32) int {
	n := t.whole(dst, stride, wide)
	if n > 0 {
		putFloatsAVX2(t, &dst[0], stride, n, step)
	}
	return n
}

// start begins with what tile.segment made.
func (r *arith) start(src []byte) {
	r.a, r.c, r.src, r.pos = 1<<63, 1<<62, src, 0
}

//go:noescape
func significanceAVX2(t *coder, one uint32)

//go:noescape
func refinementAVX2(t *coder, half uint32)

//go:noescape
func cleanupAVX2(t *coder, one uint32)

// symbolAVX2 decodes one symbol.
//
//go:noescape
func symbolAVX2(t *coder, context int) uint

// putIntsAVX2 and putFloatsAVX2 write the first words of every stripe.
//
//go:noescape
func putIntsAVX2(t *coder, dst *int32, stride, words int)

//go:noescape
func putFloatsAVX2(t *coder, dst *int32, stride, words int, step float32)

func (t *coder) putWordsWide(dst []int16, stride, shift int) bool {
	if !t.wide {
		return false
	}
	_ = dst[(4*t.stripes-1)*stride+16*t.words-1]
	putWordsAVX2(t, &dst[0], stride, t.words, shift)
	return true
}

// putWordsAVX2 writes all words of every stripe without the last shift bits.
//
//go:noescape
func putWordsAVX2(t *coder, dst *int16, stride, words, shift int)
