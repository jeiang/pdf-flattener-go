package flate

import (
	"encoding/binary"
	"math/bits"
	"unsafe"
)

const (
	tableBits   = 14
	hashFactor  = 0x9e3779b1
	fifthFactor = 0x85ebca77
	frame       = 1 << 16 // input that entries of the table can name
	window      = 1 << 15
	farthest    = window - 1 // that a string is repeated from
	minMatch    = 5          // shorter ones rarely pay for themselves
	maxMatch    = 258
	maxRun      = 128 * maxMatch // as far as a string is followed at once

	groupSize = 256 // positions that are looked up together
	stepSize  = 16  // how many of them the vector code does at a time
	tail      = 48  // bytes behind the last group that it does

	// More than the tokens a group may add, and those the vector code writes behind the last.
	tokenSlack = 2*maxRun/maxMatch + 2*groupSize
)

// search is how far the tokens for an input have come. Positions count from the start of the
// frame, which moves with them.
type search struct {
	in    unsafe.Pointer // that start
	next  int            // the first position that is not looked up
	done  int            // the first byte without a token
	end   int            // of the input
	n     int            // tokens of this block
	group int            // the one that is looked up and not used yet
}

// group is what the table had for some positions in a row.
type group struct {
	seen  [groupSize/64 + 1]uint64 // a bit for those whose bytes have come up, and for the end
	ways  [groupSize]int16         // how far back, which is negative
	start int
	count int
}

// start begins the search in src.
func (e *Encoder) start(src []byte) search {
	clear(e.table[:])
	e.groups[0].start, e.groups[0].count, e.groups[0].seen[0] = 0, 0, 1
	return search{in: unsafe.Pointer(unsafe.SliceData(src)), end: len(src)}
}

// search makes the tokens of the next block and returns how many bytes they stand for.
//
// It looks up the positions of a group before it chooses among those of the one before, so
// neither has to wait for the other. The table has the last position of each five bytes, by
// their hash, and above it 16 more bits of the hash. Where these are the same, so are nearly
// always the bytes.
func (e *Encoder) search(s *search) int {
	s.n = 0
	size := -s.done
	for {
		g, ahead := &e.groups[s.group], &e.groups[s.group^1]
		if s.n+max(0, g.start-s.done) >= maxTokens {
			break
		}
		s.next = max(s.next, s.done)
		for s.next > frame-groupSize {
			e.slide()
			s.in = unsafe.Add(s.in, window)
			s.next -= window
			s.done -= window
			s.end -= window
			g.start -= window
			size += window
		}
		if e.searchWide(s) {
			continue
		}
		e.look(s, ahead)
		e.choose(s, g)
		s.group ^= 1
		if ahead.count == 0 {
			ahead.start = s.end
			break
		}
	}
	e.literals(s, e.groups[s.group].start)
	e.tokens[s.n] = 256
	s.n++
	return size + s.done
}

// slideTable drops the first window of the frame. What was there now seems to be at the start
// of the next one, which does no harm, as strings are compared.
func slideTable(table *[1 << tableBits]uint32) {
	const both = 1<<32 + 1
	for i := 0; i < len(table); i += 2 {
		p := (*uint64)(unsafe.Pointer(&table[i]))
		upper := *p >> 15 & both // whether a position is in the second window
		*p &= (frame-1)<<16*both | upper*(window-1)
	}
}

// literals makes tokens for the bytes up to end, if they have none.
func (e *Encoder) literals(s *search, end int) {
	if end <= s.done {
		return
	}
	bytes := unsafe.Slice((*uint8)(unsafe.Add(s.in, s.done)), end-s.done)
	tokens := e.tokens[s.n:][:len(bytes)]
	for i, v := range bytes {
		tokens[i] = token(v)
	}
	s.n += len(bytes)
	s.done = end
}

// look looks up the next positions, and none if fewer than minMatch bytes are left.
func (e *Encoder) look(s *search, g *group) {
	count := min(groupSize, (s.end-s.next-tail)&^(stepSize-1))
	if count <= 0 {
		count = max(0, s.end-s.next-minMatch+1)
	}
	g.start, g.count = s.next, count
	s.next += count
	for i := 0; i <= count; i += 64 {
		n := min(count-i, 64)
		ways := unsafe.Add(unsafe.Pointer(&g.ways), 2*i)
		g.seen[i/64] = lookSome(&e.table, s.in, g.start+i, ways, n) | 1<<uint(n)
	}
}

// lookSome does so for n positions, up to 64, and returns their bits of seen. The first one may
// be the end of the input, to which there must be no pointer, if n is 0.
func lookSome(table *[1 << tableBits]uint32, in unsafe.Pointer, first int, ways unsafe.Pointer, n int) uint64 {
	seen := uint64(0)
	for i := range n {
		at := first + i
		bytes := (*[minMatch]byte)(unsafe.Add(in, at))
		hash := binary.LittleEndian.Uint32(bytes[:])*hashFactor + uint32(bytes[4])*fifthFactor
		now := hash<<tableBits&^(frame-1) | uint32(at)
		entry := &table[hash>>(32-tableBits)]
		way := *entry - now
		*entry = now
		*(*int16)(unsafe.Add(ways, 2*i)) = int16(way)
		seen += seen + (uint64(way)+farthest)>>32 // which carries for -farthest and above
	}
	return bits.Reverse64(seen) >> (uint(64-n) & 63)
}

// choose makes the tokens up to the last match that begins in g.
func (e *Encoder) choose(s *search, g *group) {
	for i := max(0, s.done-g.start); i < g.count; {
		seen := g.seen[i/64] >> (i % 64)
		if seen == 0 {
			i = (i/64 + 1) * 64
			continue
		}
		if i += bits.TrailingZeros64(seen); i == g.count {
			return
		}
		at, way := g.start+i, int(g.ways[i])
		size := matchLen(s.in, at+way, at, min(s.end, at+maxRun))
		if size < minMatch {
			i++
			continue
		}
		e.literals(s, at)
		s.done += size
		distance := distanceToken(uint32(^way))
		for ; size > maxMatch; size -= maxMatch {
			e.tokens[s.n], e.tokens[s.n+1] = lengthTokens[maxMatch], distance
			s.n += 2
		}
		if size < 3 {
			s.done -= size
		} else {
			e.tokens[s.n], e.tokens[s.n+1] = lengthTokens[size], distance
			s.n += 2
		}
		i = s.done - g.start
	}
}

// matchLen counts equal bytes at a and b, with b staying below end.
func matchLen(in unsafe.Pointer, a, b, end int) int {
	start := b
	for end-b >= 8 {
		if x := load64(unsafe.Add(in, a)) ^ load64(unsafe.Add(in, b)); x != 0 {
			return b - start + bits.TrailingZeros64(x)>>3
		}
		a += 8
		b += 8
	}
	for b < end && *(*byte)(unsafe.Add(in, a)) == *(*byte)(unsafe.Add(in, b)) {
		a++
		b++
	}
	return b - start
}
