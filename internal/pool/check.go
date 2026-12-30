//go:build poolcheck

package pool

import (
	"fmt"
	"sync"
	"unsafe"
)

// checked says that every slice is looked at when it comes back and when it is taken again.
// Nothing is left to the garbage collector then.
const checked = true

const (
	idleWord  = 0xa5a5a5a5a5a5a5a5
	takenWord = 0x5b5b5b5b5b5b5b5b
)

var (
	idleMu sync.Mutex
	idle   = map[unsafe.Pointer]bool{} // what is in the pool
)

// given marks memory that comes back. It panics if that is in the pool already.
func given(first unsafe.Pointer, room int) {
	idleMu.Lock()
	twice := idle[first]
	idle[first] = true
	idleMu.Unlock()
	if twice {
		panic("pool: memory comes back twice")
	}
	for i := range words(first, room) {
		words(first, room)[i] = idleWord
	}
}

// taken panics if the memory has been written to since it came back.
func taken(first unsafe.Pointer, room int) {
	idleMu.Lock()
	used := idle[first]
	delete(idle, first)
	idleMu.Unlock()
	for i, v := range words(first, room) {
		if used && v != idleWord {
			panic(fmt.Sprintf("pool: %x written at %d of %d bytes that nobody had", v, 8*i, room))
		}
		words(first, room)[i] = takenWord
	}
}

func words(first unsafe.Pointer, room int) []uint64 { return unsafe.Slice((*uint64)(first), room/8) }
