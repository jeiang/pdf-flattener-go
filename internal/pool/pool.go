// Package pool keeps memory that is not in use for those who need some next.
package pool

import (
	"math/bits"
	"sync"
	"unsafe"
)

const (
	least = 10      // elements of the smallest slices, as a power of two
	most  = 1 << 26 // bytes of the largest ones that are kept
)

// Of hands out slices of T. The zero value is ready.
type Of[T any] struct{ kept [4 * 32]sync.Pool } // by size

// size returns how many elements the slices for n of them have, and the number of that size.
// There are four sizes for each power of two.
func size(n int) (room, number int) {
	n = max(n, 1<<least)
	shift := bits.Len(uint(n-1)) - 3
	k := (n-1)>>shift + 1
	return k << shift, 4*shift + k
}

// Get returns an empty slice with room for at least n elements, in which there may be anything.
func (p *Of[T]) Get(n int) []T {
	room, number := size(n)
	if room*int(unsafe.Sizeof(*new(T))) > most {
		return make([]T, 0, n)
	}
	if first, _ := p.kept[number].Get().(unsafe.Pointer); first != nil {
		return unsafe.Slice((*T)(first), room)[:0]
	}
	return make([]T, 0, room)
}

// Put takes back a slice, which nothing may use afterwards. One that is not from Get is
// left to the garbage collector.
func (p *Of[T]) Put(s []T) {
	if room, number := size(cap(s)); room == cap(s) && room*int(unsafe.Sizeof(*new(T))) <= most {
		p.kept[number].Put(unsafe.Pointer(unsafe.SliceData(s)))
	}
}

var buffers Of[byte]

// Get returns an empty buffer with room for at least n bytes, in which there may be anything.
func Get(n int) []byte { return buffers.Get(n) }

// Put takes back a buffer, which nothing may use afterwards.
func Put(b []byte) { buffers.Put(b) }

// More returns b with room for at least n more bytes. That can be another buffer, and then
// nothing may use the memory of b afterwards.
func More(b []byte, n int) []byte {
	if n <= cap(b)-len(b) {
		return b
	}
	return move(b, max(len(b)+n, 2*cap(b)))
}

// Snug returns b in a buffer that is not much larger, under the same condition as More.
func Snug(b []byte) []byte {
	if room, _ := size(len(b)); room >= cap(b) || 3*len(b) >= 2*cap(b) {
		return b
	}
	return move(b, len(b))
}

func move(b []byte, n int) []byte {
	other := append(Get(n), b...)
	Put(b)
	return other
}
