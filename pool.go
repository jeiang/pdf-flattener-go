package flatten

import (
	"math/bits"
	"sync"
	"unsafe"
)

const (
	minPooled = 10 // smallest pooled buffer, as a power of two
	maxPooled = 26 // larger buffers go back to the garbage collector
)

var bufPools [maxPooled + 1]sync.Pool

// getBuf returns an empty buffer with room for at least n bytes. Its memory is not zeroed.
func getBuf(n int) []byte {
	c := max(bits.Len(uint(max(n, 1)-1)), minPooled)
	if c > maxPooled {
		return make([]byte, 0, n)
	}
	if p, _ := bufPools[c].Get().(unsafe.Pointer); p != nil {
		return unsafe.Slice((*byte)(p), 1<<c)[:0]
	}
	return make([]byte, 0, 1<<c)
}

// putBuf recycles b, which nothing may use afterwards. Any buffer is accepted;
// those that did not come from getBuf are kept only when their capacity fits a class.
func putBuf(b []byte) {
	c := bits.Len(uint(cap(b))) - 1
	if c < minPooled || c > maxPooled || cap(b) != 1<<c {
		return
	}
	bufPools[c].Put(unsafe.Pointer(unsafe.SliceData(b[:1])))
}
