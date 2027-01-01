// Package brotli decodes Brotli data (RFC 7932) held entirely in memory, that
// with a large window (RFC 9841) included.
package brotli

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/jeiang/pdf-flattener-go/internal/lsb"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

var (
	// ErrCorrupt reports data that stops making sense before its end.
	ErrCorrupt = errors.New("brotli: corrupt data")
	// ErrTooLarge reports data that unpacks to more than the limit allows.
	ErrTooLarge = errors.New("brotli: decoded data exceeds the limit")
)

const (
	rootBits   = 8                // of the first table of a prefix code
	slack      = 64               // most that a command may write behind the end of its meta-block
	maxSymbols = 16 + 120 + 62<<4 // of the distances in a large window
)

// Entries of the tables of a prefix code: the low byte is the number of bits to
// consume, and the high half the symbol. With eSub it is where a further table
// starts instead, which the number of bits in bits 8-11 selects from.
const eSub = 1 << 15

// Decoder holds the tables of a meta-block. The zero value is ready; reuse avoids allocation.
type Decoder struct {
	tables   []uint32 // of all prefix codes
	lens     [maxSymbols]uint8
	sorted   [maxSymbols]uint16
	literal  [256 << 6]uint32 // where the table is for a block type and context
	distance [256 << 2]uint32
	command  [256]uint32
	mode     [256]uint8 // context mode of a block type
	same     [256]bool  // all contexts of the block type share a table
	recent   [4]int     // distances, the last one first
}

// Decode appends the decoded form of src to dst, up to limit bytes of it. On
// error it returns what was decoded before the fault.
func (d *Decoder) Decode(dst, src []byte, limit int) ([]byte, error) {
	r := lsb.Reader{Src: src}
	r.Refill()
	window, large := windowSize(&r)
	if window == 0 {
		return dst, ErrCorrupt
	}
	start, op := len(dst), len(dst)
	out := dst[:cap(dst)]
	d.recent = [4]int{4, 11, 15, 16}
	for {
		r.Refill()
		last := r.Take(1) != 0
		if last && r.Take(1) != 0 {
			break
		}
		nibbles := 4 + r.Take(2)
		if nibbles == 7 {
			r.Take(1)
			skip := 0
			if n := r.Take(2); n != 0 {
				skip = int(r.Take(8*n)) + 1
			}
			if r.Overrun() || skip > len(src)-r.Used() {
				return out[:op], ErrCorrupt
			}
			r.Align()
			r.Pos += skip
			if last {
				break
			}
			continue
		}
		n := int(r.Take(4*nibbles)) + 1
		stored := !last && r.Take(1) != 0
		if r.Overrun() {
			return out[:op], ErrCorrupt
		}
		if n > limit-(op-start) {
			return out[:op], ErrTooLarge
		}
		if len(out)-op < n+slack {
			out = pool.MoreTo(out[:op], n+slack, start+limit+slack)
			out = out[:cap(out)]
		}
		if stored {
			r.Align()
			k := copy(out[op:op+n], src[r.Pos:])
			op += k
			r.Pos += k
			if k < n {
				return out[:op], ErrCorrupt
			}
			continue
		}
		m := metaBlock{Decoder: d, Reader: &r, window: window}
		if !m.header(large) || r.Overrun() {
			return out[:op], ErrCorrupt
		}
		var ok bool
		if op, ok = m.body(out[start:], op-start, op-start+n); !ok {
			return out[:start+op], ErrCorrupt
		}
		op += start
		if last {
			break
		}
	}
	if r.Overrun() {
		return out[:op], ErrCorrupt
	}
	return out[:op], nil
}

// windowSize reads the stream header. The size is 0 if that is wrong.
func windowSize(r *lsb.Reader) (size int, large bool) {
	n := uint(16)
	if r.Take(1) != 0 {
		if n = r.Take(3); n != 0 {
			n += 17
		} else if n = r.Take(3); n == 0 {
			n = 17
		} else if n > 1 {
			n += 8
		} else {
			r.Take(1)
			if n = r.Take(6); n < 10 || n > 30 {
				return 0, false
			}
			large = true
		}
	}
	return 1<<n - 16, large
}

// metaBlock is the state while a meta-block is read.
type metaBlock struct {
	*Decoder
	*lsb.Reader
	window                       int
	literals, inserts, distances blocks
	postfix                      uint
	direct                       int // distances with a symbol of their own
}

// blocks tells which type of block the next symbol of a category belongs to.
type blocks struct {
	types     int
	left      int // symbols before the next switch
	cur, prev int
	kind      uint32 // table for types
	count     uint32 // table for lengths
}

func (m *metaBlock) header(large bool) bool {
	m.tables = m.tables[:0]
	for _, b := range []*blocks{&m.literals, &m.inserts, &m.distances} {
		m.Refill()
		*b = blocks{types: m.number(), left: 1 << 62, prev: 1}
		if b.types == 1 {
			continue
		}
		var ok1, ok2 bool
		b.kind, ok1 = m.prefixCode(b.types + 2)
		b.count, ok2 = m.prefixCode(len(countStart))
		if !ok1 || !ok2 {
			return false
		}
		b.left = m.blockCount(b)
	}
	m.Refill()
	m.postfix = m.Take(2)
	m.direct = int(m.Take(4)) << m.postfix
	for i := range m.literals.types {
		m.Refill()
		m.mode[i] = uint8(m.Take(2))
	}

	var literal [256 << 6]uint8
	var distance [256 << 2]uint8
	nl, ok1 := m.contextMap(literal[:m.literals.types<<6])
	nd, ok2 := m.contextMap(distance[:m.distances.types<<2])
	if !ok1 || !ok2 {
		return false
	}
	var at [256]uint32
	ok := true
	for i := range nl {
		at[i], ok1 = m.prefixCode(256)
		ok = ok && ok1
	}
	for i := range m.literals.types {
		m.same[i] = true
		for j, t := range literal[i<<6 : (i+1)<<6] {
			m.literal[i<<6+j] = at[t]
			m.same[i] = m.same[i] && t == literal[i<<6]
		}
	}
	for i := range m.inserts.types {
		m.command[i], ok1 = m.prefixCode(len(commands))
		ok = ok && ok1
	}
	size := 16 + m.direct + 24<<(m.postfix+1)
	if large {
		size = 16 + m.direct + 62<<(m.postfix+1)
	}
	for i := range nd {
		at[i], ok1 = m.prefixCode(size)
		ok = ok && ok1
	}
	for i, t := range distance[:m.distances.types<<2] {
		m.distance[i] = at[t]
	}
	return ok
}

// number reads a count from 1 to 256.
func (m *metaBlock) number() int {
	if m.Take(1) == 0 {
		return 1
	}
	n := m.Take(3)
	return 1 + 1<<n + int(m.Take(n))
}

// contextMap reads which prefix code each context uses, and how many there are.
func (m *metaBlock) contextMap(codes []uint8) (int, bool) {
	m.Refill()
	n := m.number()
	if n == 1 {
		return 1, true
	}
	runs := 0 // symbols for runs of zeros
	if m.Take(1) != 0 {
		runs = int(m.Take(4)) + 1
	}
	table, ok := m.prefixCode(n + runs)
	if !ok {
		return 0, false
	}
	for i := 0; i < len(codes); {
		m.Refill()
		s := m.symbol(table)
		if s > runs {
			codes[i] = uint8(s - runs)
			i++
			continue
		}
		i += 1<<s + int(m.Take(uint(s)))
		if i > len(codes) {
			return 0, false
		}
	}
	m.tables = m.tables[:table]
	if m.Take(1) != 0 {
		var front [256]uint8
		for i := range front {
			front[i] = uint8(i)
		}
		for i, at := range codes {
			c := front[at]
			copy(front[1:], front[:at])
			front[0] = c
			codes[i] = c
		}
	}
	return n, true
}

var lengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// prefixCode reads a prefix code for an alphabet of n symbols and returns where its table is.
func (m *metaBlock) prefixCode(n int) (uint32, bool) {
	lens := m.lens[:n]
	clear(lens)
	m.Refill()
	skip := m.Take(2)
	if skip == 1 {
		return m.simpleCode(lens)
	}
	var pre [18]uint8
	left, used := 32, 0
	for _, s := range lengthOrder[skip:] {
		m.Refill()
		var l uint8
		switch v := m.Buf & 15; {
		case v&3 == 0:
			m.Take(2)
			continue
		case v&3 == 2:
			m.Take(2)
			l = 3
		case v&3 == 1:
			m.Take(2)
			l = 4
		case v&7 == 3:
			m.Take(3)
			l = 2
		case v == 7:
			m.Take(4)
			l = 1
		default:
			m.Take(4)
			l = 5
		}
		pre[s] = l
		used++
		if left -= 32 >> l; left <= 0 {
			break
		}
	}
	if left != 0 && used != 1 {
		return 0, false
	}
	table := m.build(pre[:], 5)
	codes := m.tables[table:]

	left = 1 << 15
	prev, repeated := uint8(8), uint8(0)
	repeat := 0
	for i := 0; i < n && left > 0; {
		m.Refill()
		e := codes[m.Buf&31]
		m.Take(uint(e & 63))
		s := uint8(e >> 16)
		if s < 16 {
			lens[i] = s
			i++
			repeat = 0
			if s != 0 {
				prev = s
				left -= 1 << 15 >> s
			}
			continue
		}
		l, extra := uint8(0), uint(3)
		if s == 16 {
			l, extra = prev, 2
		}
		if l != repeated {
			repeat, repeated = 0, l
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += 3 + int(m.Take(extra))
		k := repeat - old
		if k > n-i {
			return 0, false
		}
		if l != 0 {
			for j := range k {
				lens[i+j] = l
			}
			left -= k << (15 - l)
		}
		i += k
	}
	m.tables = m.tables[:table]
	if left != 0 {
		return 0, false
	}
	return m.build(lens, rootBits), true
}

// simpleCode reads a code of up to four symbols.
func (m *metaBlock) simpleCode(lens []uint8) (uint32, bool) {
	n := int(m.Take(2)) + 1
	var s [4]uint
	for i := range n {
		s[i] = m.Take(uint(bits.Len(uint(len(lens) - 1))))
		if s[i] >= uint(len(lens)) {
			return 0, false
		}
		for _, other := range s[:i] {
			if s[i] == other {
				return 0, false
			}
		}
	}
	shape := [4]uint8{1}
	switch {
	case n == 2:
		shape = [4]uint8{1, 1}
	case n == 3:
		shape = [4]uint8{1, 2, 2}
	case n == 4 && m.Take(1) == 0:
		shape = [4]uint8{2, 2, 2, 2}
	case n == 4:
		shape = [4]uint8{1, 2, 3, 3}
	}
	for i := range n {
		lens[s[i]] = shape[i]
	}
	return m.build(lens, rootBits), true
}

// build adds the table for a complete canonical code, or one of a single symbol
// that takes no bits.
func (d *Decoder) build(lens []uint8, root int) uint32 {
	var count, next [17]int
	for _, l := range lens {
		count[l]++
	}
	used := 0
	for l := 1; l <= 15; l++ {
		next[l] = used
		used += count[l]
	}
	for s, l := range lens {
		if l != 0 {
			d.sorted[next[l]] = uint16(s)
			next[l]++
		}
	}
	base := len(d.tables)
	d.tables = extend(d.tables, 1<<root)
	t := d.tables[base:]
	if used == 1 {
		for i := range t {
			t[i] = uint32(d.sorted[0]) << 16
		}
		return uint32(base)
	}

	// Codewords are bit-reversed, so entries repeat every 1<<length places.
	word, symbols := 0, d.sorted[:used]
	for l := 1; l <= root; l++ {
		copy(t[1<<(l-1):1<<l], t[:1<<(l-1)])
		for range count[l] {
			t[word] = uint32(symbols[0])<<16 | uint32(l)
			symbols = symbols[1:]
			word = after(word, l)
		}
	}
	prefix, start, size := -1, 0, 0
	for l := root + 1; len(symbols) > 0; l++ {
		for left := count[l]; left > 0; left-- {
			if p := word & (1<<root - 1); p != prefix {
				prefix = p
				start += size
				if start == 0 {
					start = 1 << root
				}
				sub, room := l-root, left
				for room < 1<<sub {
					sub++
					room = room<<1 + count[root+sub]
				}
				size = 1 << sub
				d.tables = extend(d.tables, size)
				t = d.tables[base:]
				t[prefix] = uint32(start)<<16 | eSub | uint32(sub)<<8 | uint32(root)
			}
			for i := word >> root; i < size; i += 1 << (l - root) {
				t[start+i] = uint32(symbols[0])<<16 | uint32(l-root)
			}
			symbols = symbols[1:]
			word = after(word, l)
		}
	}
	return uint32(base)
}

// after returns the bit-reversed codeword of l bits that follows word, or 0 after the last.
func after(word, l int) int {
	bit := 1 << l >> 1
	for word&bit != 0 {
		word ^= bit
		bit >>= 1
	}
	return word | bit
}

func extend(t []uint32, n int) []uint32 {
	if cap(t)-len(t) < n {
		t = append(make([]uint32, 0, 2*cap(t)+n+4096), t...)
	}
	return t[:len(t)+n]
}

// symbol decodes one symbol of at most 15 bits, which Buf must hold.
func (m *metaBlock) symbol(table uint32) int {
	t := m.tables[table:]
	e := t[m.Buf&(1<<rootBits-1)]
	if e&eSub != 0 {
		m.Take(rootBits)
		e = t[uint64(e>>16)+m.Buf&(1<<(e>>8&15)-1)]
	}
	m.Take(uint(e & 63))
	return int(e >> 16)
}

func (m *metaBlock) blockCount(b *blocks) int {
	m.Refill()
	s := m.symbol(b.count)
	return countStart[s] + int(m.Take(uint(countBits[s])))
}

// swap goes on to the next block of the category b.
func (m *metaBlock) swap(b *blocks) {
	b.left = 1 << 62
	if b.types == 1 {
		return
	}
	m.Refill()
	s := m.symbol(b.kind)
	switch s {
	case 0:
		s = b.prev
	case 1:
		if s = b.cur + 1; s == b.types {
			s = 0
		}
	default:
		s -= 2
	}
	b.prev, b.cur = b.cur, s
	b.left = m.blockCount(b)
}

// body decodes commands until out is filled up to end. Unless it can do that, it
// returns how far it came.
func (m *metaBlock) body(out []byte, op, end int) (int, bool) {
	for {
		if m.inserts.left == 0 {
			m.swap(&m.inserts)
		}
		m.inserts.left--
		m.Refill()
		c := &commands[m.symbol(m.command[m.inserts.cur])]
		insert := int(c.insert) + int(m.Take(uint(c.insertBits)))
		m.Refill()
		n := int(c.copied) + int(m.Take(uint(c.copiedBits)))
		if insert > end-op {
			return op, false
		}
		for insert > 0 {
			if m.literals.left == 0 {
				m.swap(&m.literals)
			}
			k := min(insert, m.literals.left)
			got := m.insert(out, op, k)
			op += got
			if got < k {
				return op, false
			}
			m.literals.left -= k
			insert -= k
		}
		if op == end {
			return op, true
		}

		dist, s := m.recent[0], 0
		if !c.again {
			if m.distances.left == 0 {
				m.swap(&m.distances)
			}
			m.distances.left--
			m.Refill()
			s = m.symbol(m.distance[m.distances.cur<<2+int(c.context)])
			dist = m.resolve(s)
		}
		if m.Overrun() {
			return op, false
		}
		if most := min(op, m.window); dist > most {
			var ok bool
			if op, ok = word(out, op, end, n, dist-most-1); !ok {
				return op, false
			}
		} else {
			if dist <= 0 || n > end-op {
				return op, false
			}
			if s != 0 {
				copy(m.recent[1:], m.recent[:3])
				m.recent[0] = dist
			}
			repeat(out, op, dist, n)
			op += n
		}
		if op == end {
			return op, true
		}
	}
}

// resolve returns the distance the symbol s means.
func (m *metaBlock) resolve(s int) int {
	switch {
	case s < 4:
		return m.recent[s]
	case s < 16:
		i := (s - 4) / 6 // of the last or the one before
		return m.recent[i] + [6]int{-1, 1, -2, 2, -3, 3}[(s-4)%6]
	case s < 16+m.direct:
		return s - 15
	}
	s -= 16 + m.direct
	extra := uint(1 + s>>(m.postfix+1))
	if extra > 30 {
		return -1
	}
	high := s >> m.postfix
	m.Refill()
	from := (2+high&1)<<extra - 4
	return (from+int(m.Take(extra)))<<m.postfix + s&(1<<m.postfix-1) + m.direct + 1
}

// insert decodes n literals of one block to out[op:], or fewer if the input ends.
func (m *metaBlock) insert(out []byte, op, n int) int {
	types := (*[64]uint32)(m.literal[m.literals.cur<<6:])
	contexts := &contexts[m.mode[m.literals.cur]&3]
	var last, before uint8
	if op > 0 {
		last = out[op-1]
	}
	if op > 1 {
		before = out[op-2]
	}
	out = out[op : op+n]
	for len(out) > 0 {
		// A literal takes less than two bytes, so that these need no look at the end.
		fast := min(len(out), (len(m.Src)-m.Pos)/2-8)
		if fast <= 0 {
			m.Refill()
			s := uint8(m.symbol(types[(contexts[last]|contexts[256+int(before)])&63]))
			if m.Overrun() {
				return n - len(out)
			}
			last, before = s, last
			out[0] = s
			out = out[1:]
			continue
		}
		buf, bits, pos := m.Buf, m.N, m.Pos
		if m.same[m.literals.cur] {
			t := m.tables[types[0]:]
			root := (*[1 << rootBits]uint32)(t)
			for i := range out[:fast] {
				if bits < 15 {
					buf |= binary.LittleEndian.Uint64(m.Src[pos:]) << (bits & 63)
					pos += int((63 - bits) >> 3)
					bits |= 56
				}
				e := root[uint8(buf)]
				if e&eSub != 0 {
					buf >>= rootBits
					bits -= rootBits
					e = t[uint64(e>>16)+buf&(1<<(e>>8&15)-1)]
				}
				buf >>= e & 63
				bits -= uint(e & 63)
				out[i] = uint8(e >> 16)
			}
			m.Buf, m.N, m.Pos = buf&(1<<bits-1), bits, pos
			out = out[fast:]
			continue
		}
		for i := range out[:fast] {
			buf |= binary.LittleEndian.Uint64(m.Src[pos:]) << (bits & 63)
			pos += int((63 - bits) >> 3)
			bits |= 56
			t := m.tables[types[(contexts[last]|contexts[256+int(before)])&63]:]
			e := t[buf&(1<<rootBits-1)]
			if e&eSub != 0 {
				buf >>= rootBits
				bits -= rootBits
				e = t[uint64(e>>16)+buf&(1<<(e>>8&15)-1)]
			}
			buf >>= e & 63
			bits -= uint(e & 63)
			last, before = uint8(e>>16), last
			out[i] = last
		}
		m.Buf, m.N, m.Pos = buf&(1<<bits-1), bits, pos
		out = out[fast:]
	}
	return n
}

// repeat copies the n bytes that start dist before op to op. It may write up to
// 16 bytes more.
func repeat(out []byte, op, dist, n int) {
	from := out[op-dist:]
	to := out[op:]
	switch {
	case dist >= 16 && n <= 64:
		for i := 0; i < n; i += 16 {
			copy(to[i:i+16], from[i:i+16])
		}
	case dist >= n:
		copy(to[:n], from)
	default:
		for k := 0; k < n; {
			k += copy(to[k:n], from[:dist+k])
		}
	}
}

// word writes a word of the dictionary to out[op:], in the form that id asks for.
func word(out []byte, op, end, n, id int) (int, bool) {
	if n < 4 || n > 24 {
		return op, false
	}
	form := id >> wordBits[n]
	if form >= len(transforms) {
		return op, false
	}
	t := &transforms[form]
	at := wordStart[n] + (id&(1<<wordBits[n]-1))*n
	w := dictionary[at : at+n]
	switch {
	case t.kind > dropLast:
		w = w[:max(n-int(t.kind-dropLast), 0)]
	case t.kind > dropFirst:
		w = w[min(int(t.kind-dropFirst), n):]
	}
	if len(t.prefix)+len(w)+len(t.suffix) > end-op {
		return op, false
	}
	op += copy(out[op:], t.prefix)
	b := out[op : op+copy(out[op:], w)]
	op += len(b)
	switch t.kind {
	case upperFirst:
		upper(b)
	case upperAll:
		for len(b) > 0 {
			b = b[min(upper(b), len(b)):]
		}
	}
	return op + copy(out[op:], t.suffix), true
}

// upper changes the case of the first character of b, roughly, and returns its length.
func upper(b []byte) int {
	switch c := b[0]; {
	case c < 192:
		if 'a' <= c && c <= 'z' {
			b[0] ^= 32
		}
		return 1
	case c < 224:
		if len(b) > 1 {
			b[1] ^= 32
		}
		return 2
	}
	if len(b) > 2 {
		b[2] ^= 5
	}
	return 3
}
