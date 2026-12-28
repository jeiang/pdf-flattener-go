//go:build !purego

package ccitt

import (
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

// rowsWide finds the spans of the next rows, up to one that needs care or that brings
// enough of them. It reports whether it did any.
func (d *Decoder) rowsWide() bool {
	if !cpu.AVX2 || len(d.src)-d.pos < 8 {
		return false
	}
	left := d.left
	if rowsAVX2(d) {
		d.ref, d.cur = d.cur, d.ref
	}
	d.base, d.listed = d.at-1, 0
	d.at += (left - d.left) * d.width
	return d.left != left
}

// spansWide lists the bytes of the spans unless the part gets full.
func (d *Decoder) spansWide() {
	if !cpu.AVX2 || d.count == 0 || d.count > partLimit-16 {
		return
	}
	flip := uint32(0)
	if d.tagAbove < d.tagHere {
		flip = 1 << 31
	}
	d.listed, d.count = spansAVX2(d.list, &keep, uint32(d.base), flip, d.listed, d.spans, d.count)
}

// keep holds the places of the bits that are not set in the index, lowest first.
var keep [256][8]uint8

func init() {
	for i := range keep {
		for k, n := ^uint8(i), 0; k != 0; k &= k - 1 {
			keep[i][n] = uint8(bits.TrailingZeros8(k))
			n++
		}
	}
}

// rowsAVX2 does the work of rowsWide while 8 bytes can be read at once, which must be the
// case at first. It reports whether ref and cur have to change places.
//
//go:noescape
func rowsAVX2(d *Decoder) (swapped bool)

// spansAVX2 lists the bytes of the spans from one up to another behind the count that are
// listed, at least one. It stops early if the part gets full.
//
//go:noescape
func spansAVX2(l *list, keep *[256][8]uint8, base, flip uint32, from, to, count int) (done, listed int)
