//go:build !purego

package flate

import (
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

const (
	tokenGroup  = 32 // tokens that the vector code writes at a time
	leastGroups = 2  // for which it is worthwhile
)

// lengths does what Lengths does for a multiple of 32 symbols.
func lengths(freq []uint32, lens []uint8, limit int) {
	if !cpu.AVX512 {
		Lengths(freq, lens, limit)
	} else if lengthsAVX512(&freq[0], &lens[0], len(freq)/32, limit) < 2 {
		fewLengths(freq, lens)
	}
}

// assignSome does what assignCodes does for a multiple of 32 symbols.
func (c *codebook) assignSome(from, to int, extra *[allNine]uint8) {
	if !cpu.AVX512 {
		c.assignCodes(from, to, extra)
		return
	}
	assignAVX512(&c.lens[from], &c.bits[from], &c.all[from], &extra[from], (to-from)/32)
}

// writeWide writes most of the tokens and returns the rest.
func (c *codebook) writeWide(w *bitWriter, tokens []token) []token {
	if !cpu.AVX2 {
		return tokens
	}
	out, size := unsafe.Pointer(unsafe.SliceData(w.out)), len(w.out)
	if n := len(tokens) / tokenGroup; cpu.AVX512 && n >= leastGroups {
		if k := tokensAVX512(w, c, &tokens[0], n, unsafe.Add(out, size)); k > 0 {
			size += k
			tokens = tokens[n*tokenGroup:]
		}
	}
	if n := len(tokens) / 2; n > 0 {
		size += tokensBMI2(w, c, &tokens[0], n, unsafe.Add(out, size))
		tokens = tokens[2*n:]
	}
	w.out = w.out[:size]
	return tokens
}

// tokensBMI2 writes pairs of tokens to out and returns how many bytes they fill.
//
//go:noescape
func tokensBMI2(w *bitWriter, codes *codebook, tokens *token, pairs int, out unsafe.Pointer) int

// tokensAVX512 does so for groups of 32 tokens, and nothing if there is a code of one bit.
// It writes up to 64 bytes behind the last.
//
//go:noescape
func tokensAVX512(w *bitWriter, codes *codebook, tokens *token, groups int, out unsafe.Pointer) int

// lengthsAVX512 sets the lengths for groups of 32 symbols if at least two occur, and returns
// how many do. limit is up to 15, or 14 for more than one group.
//
//go:noescape
func lengthsAVX512(freq *uint32, lens *uint8, groups, limit int) (used int)

// assignAVX512 sets bits and all for groups of 32 symbols, no more than 9.
//
//go:noescape
func assignAVX512(lens *uint8, bits *uint16, all, extra *uint8, groups int)
