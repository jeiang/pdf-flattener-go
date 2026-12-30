// Package pool keeps memory that is not in use for those who need some next. It is for slices
// of elements without pointers that have 1, 2, 4, 8, or 16 bytes each.
package pool

import (
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
	"unsafe"
)

const (
	least  = 10      // bytes of the smallest slices, as a power of two
	most   = 1 << 26 // bytes of the largest ones that are kept, and of all together for each user
	beyond = 4       // sizes further up from which a slice will do if there is none of the right one
	fresh  = 1 << 26 // bytes of new memory until the shelves are searched for what nobody needs
	large  = 1 << 20 // bytes of the smallest ones that are counted
)

// shelf has the free slices of one size.
type shelf struct {
	mu    sync.Mutex
	room  int              // bytes that each has, once there was one
	free  []unsafe.Pointer // the last one is the next to be used
	stale int              // so many have not been since the last call of trim
	loose sync.Pool        // those that the garbage collector may have
}

var (
	shelves [4*(26-3) + 8 + 1]shelf // by number
	users   atomic.Int64
	made    atomic.Int64 // bytes of new slices since the last call of trim
	kept    atomic.Int64 // bytes of the large ones on all shelves
)

// size returns how many bytes the slices for n of them have, and the number of that size.
// There are four sizes for each power of two.
func size(n int) (room, number int) {
	n = max(n, 1<<least)
	shift := bits.Len(uint(n-1)) - 3
	k := (n-1)>>shift + 1
	return k << shift, 4*shift + k
}

// Use has free memory stay in place until done is called, although nothing refers to it but
// the pool. Without that, all of it is gone after two garbage collections.
func Use() (done func()) {
	users.Add(1)
	return func() {
		if users.Add(-1) > 0 || checked {
			return
		}
		for i := range shelves {
			s := &shelves[i]
			s.mu.Lock()
			for _, first := range s.free {
				s.loose.Put(first)
			}
			count(-len(s.free), s.room)
			clear(s.free)
			s.free, s.stale = s.free[:0], 0
			s.mu.Unlock()
		}
	}
}

// trim leaves to the garbage collector what has not been used since the last call.
func trim() {
	if checked {
		return
	}
	for i := range shelves {
		s := &shelves[i]
		s.mu.Lock()
		count(-s.stale, s.room)
		n := copy(s.free, s.free[s.stale:])
		clear(s.free[n:])
		s.free, s.stale = s.free[:n], n
		s.mu.Unlock()
	}
}

// count adds n slices of room bytes to what is on the shelves, and returns how much that is then.
// Small ones do not count, since there are many and all of them together do not take much.
func count(n, room int) int {
	if room < large {
		return 0
	}
	return int(kept.Add(int64(n * room)))
}

// Of returns an empty slice with room for at least n elements, in which there may be anything.
func Of[T any](n int) []T {
	each := int(unsafe.Sizeof(*new(T)))
	room, number := size(n * each)
	if room > most {
		return make([]T, 0, n)
	}
	first, room := take(room, number)
	taken(first, room)
	return unsafe.Slice((*T)(first), room/each)[:0]
}

func take(room, number int) (unsafe.Pointer, int) {
	for i := number; i <= min(number+beyond, len(shelves)-1); i++ {
		s := &shelves[i]
		s.mu.Lock()
		if last := len(s.free) - 1; last >= 0 {
			first := s.free[last]
			s.free[last] = nil
			s.free, s.stale = s.free[:last], min(s.stale, last)
			room = s.room
			s.mu.Unlock()
			count(-1, room)
			return first, room
		}
		s.mu.Unlock()
	}
	if first, _ := shelves[number].loose.Get().(unsafe.Pointer); first != nil {
		return first, room
	}
	if made.Add(int64(room)) > fresh {
		made.Store(0)
		trim()
	}
	return unsafe.Pointer(unsafe.SliceData(make([]uint64, room/8))), room
}

// Put takes back a slice, which nothing may use afterwards. One that is not from here is left
// to the garbage collector.
func Put[T any](s []T) {
	n := cap(s) * int(unsafe.Sizeof(*new(T)))
	room, number := size(n)
	if room != n || room > most {
		return
	}
	first, to := unsafe.Pointer(unsafe.SliceData(s)), &shelves[number]
	given(first, room)
	n = int(users.Load())
	if n == 0 && !checked {
		to.loose.Put(first)
		return
	}
	if count(1, room) > n*most && !checked {
		count(-1, room)
		return
	}
	to.mu.Lock()
	to.free, to.room = append(to.free, first), room
	to.mu.Unlock()
}

// More returns s with room for at least n more elements. That can be another slice, and then
// nothing may use the memory of s afterwards.
func More[T any](s []T, n int) []T { return MoreTo(s, n, math.MaxInt) }

// MoreTo is like More, but does not make room for more than most elements in all beyond what n
// asks for.
func MoreTo[T any](s []T, n, most int) []T {
	if n <= cap(s)-len(s) {
		return s
	}
	return move(s, max(len(s)+n, min(2*cap(s), most)))
}

// Snug returns s in a slice that is not much larger, under the same condition as More.
func Snug[T any](s []T) []T {
	each := int(unsafe.Sizeof(*new(T)))
	if room, _ := size(len(s) * each); room >= cap(s)*each || 3*len(s) >= 2*cap(s) {
		return s
	}
	return move(s, len(s))
}

func move[T any](s []T, n int) []T {
	other := append(Of[T](n), s...)
	Put(s)
	return other
}

// Get is Of for bytes.
func Get(n int) []byte { return Of[byte](n) }

// Pieces is bytes in slices from the pool. They stay where they are when more come after them.
type Pieces [][]byte

// Add puts b behind the others and takes its memory over.
func (p *Pieces) Add(b []byte) {
	const small = 1 << 12
	if last := len(*p) - 1; last >= 0 && len(b) <= cap((*p)[last])-len((*p)[last]) {
		(*p)[last] = append((*p)[last], b...)
		Put(b)
		return
	}
	if len(b) < small {
		b = More(b, 4*small) // for others like it, since many pieces are slow to write
	}
	*p = append(*p, b)
}

// Size returns how many bytes there are.
func (p Pieces) Size() (n int) {
	for _, b := range p {
		n += len(b)
	}
	return n
}

// Memory returns how many bytes they take.
func (p Pieces) Memory() (n int) {
	for _, b := range p {
		n += cap(b)
	}
	return n
}

// Slab hands out parts of slices from the pool.
type Slab[T any] struct {
	held [][]T // each up to what is handed out
}

// Take returns n elements, in which there may be anything, for use until the next call of Free.
// A slice that is new to the slab has room for size elements at least.
func (s *Slab[T]) Take(n, size int) []T {
	last := len(s.held) - 1
	if last < 0 || n > cap(s.held[last])-len(s.held[last]) {
		s.held = append(s.held, Of[T](max(n, size)))
		last++
	}
	at := len(s.held[last])
	s.held[last] = s.held[last][:at+n]
	return s.held[last][at : at+n : at+n]
}

// Memory returns how many bytes the slab has.
func (s *Slab[T]) Memory() int {
	n := 0
	for _, h := range s.held {
		n += cap(h)
	}
	return n * int(unsafe.Sizeof(*new(T)))
}

// Free takes all of them back.
func (s *Slab[T]) Free() {
	for _, h := range s.held {
		Put(h)
	}
	clear(s.held)
	s.held = s.held[:0]
}
