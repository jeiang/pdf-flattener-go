package flatten

import (
	"bytes"
	"iter"
	"strconv"
)

// source is a buffer of PDF syntax.
type source struct {
	data []byte
	of   *doc // counts what takes long to read, nil if nothing leads here twice
}

// objKey names the object whose key encrypts strings. The zero one is for plain strings.
type objKey struct {
	num uint32
	gen uint16
}

// val is the position of a value inside a source. The zero val is null. With more than four
// words, the compiler would not keep it in registers.
type val struct {
	src *source
	i   int
	end int // of what may be read there
	key objKey
}

// valueAt is the value at i in b, which is read only once.
func valueAt(b []byte, i int) val { return val{src: &source{data: b}, i: i, end: len(b)} }

// buf returns the buffer that v.i is a position in.
func (v val) buf() []byte {
	if v.src == nil {
		return nil
	}
	return v.src.data[:v.end]
}

func (v val) at(i int) val { v.i = i; return v }

// passed counts the reading of v up to end.
func (v val) passed(end int) {
	if v.src != nil && v.src.of != nil {
		v.src.of.read(end - v.i)
	}
}

func (v val) first() byte {
	if v.src != nil && v.i < v.end {
		return v.src.data[v.i]
	}
	return 0
}

func (v val) isDict() bool {
	return v.first() == '<' && v.i+1 < v.end && v.src.data[v.i+1] == '<'
}

func (v val) isArray() bool { return v.first() == '[' }

func (v val) isNull() bool { return v.i >= v.end || hasAt(v.buf(), v.i, "null") }

// name returns the characters of a name with #xx escapes decoded, nil for other types.
func (v val) name() []byte {
	if v.first() != '/' {
		return nil
	}
	b := v.buf()
	end := regularEnd(b, v.i+1)
	v.passed(end)
	return decodeName(b[v.i+1 : end])
}

func decodeName(n []byte) []byte {
	if bytes.IndexByte(n, '#') < 0 {
		return n
	}
	out := make([]byte, 0, len(n))
	for i := 0; i < len(n); i++ {
		if n[i] == '#' && i+2 < len(n) {
			hi, lo := hexVal(n[i+1]), hexVal(n[i+2])
			if hi|lo < 16 {
				out = append(out, hi<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, n[i])
	}
	return out
}

func hexVal(c byte) byte {
	switch {
	case c-'0' <= 9:
		return c - '0'
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return c | 0x20 - 'a' + 10
	}
	return 0xff
}

// number reads an integer or real, with the leniency viewers show to bad signs.
func (v val) number() (float64, bool) {
	b := v.buf()
	i := v.i
	neg := false
	for i < len(b) && (b[i] == '+' || b[i] == '-') {
		neg = neg || b[i] == '-'
		i++
	}
	start := i
	whole, i := scanUint(b, i)
	f := float64(whole)
	digits := i - start
	if i < len(b) && b[i] == '.' {
		for i++; i < len(b) && isDigit(b[i]); i++ {
			digits++
		}
		if all, err := strconv.ParseFloat(string(b[start:i]), 64); err == nil {
			f = all
		}
	}
	if neg {
		f = -f
	}
	v.passed(i)
	return f, digits > 0
}

func (v val) integer() (int, bool) {
	f, ok := v.number()
	if !ok || f > 1<<53 || f < -(1<<53) {
		return 0, false
	}
	return int(f), true
}

func (v val) boolean() bool { return hasAt(v.buf(), v.i, "true") }

// nextEntry returns the key and the place of the next value in a dictionary from i on, nil
// after the last one, and where to go on.
func nextEntry(b []byte, i int) (key []byte, at, end int) {
	for {
		i = skipSpace(b, spaceEnd(b, i))
		if i < len(b) && b[i] == '/' {
			j := regularEnd(b, i+1)
			at := skipSpace(b, spaceEnd(b, j))
			if end := skipNested(b, at, 0); end > at {
				return b[i+1 : j], at, end
			}
			i = at
			continue
		}
		if i >= len(b) || b[i] == '>' && (i+1 >= len(b) || b[i+1] == '>') || objectEnds(b, i) {
			return nil, i, i
		}
		i = max(skipNested(b, i, 0), i+1)
	}
}

// entries yields the raw key and value of each dictionary entry.
func (v val) entries() iter.Seq2[[]byte, val] {
	return func(yield func([]byte, val) bool) {
		if !v.isDict() {
			return
		}
		b := v.buf()
		key, at, i := nextEntry(b, v.i+2)
		for key != nil && yield(key, v.at(at)) {
			key, at, i = nextEntry(b, i)
		}
		v.passed(i)
	}
}

// elems yields the raw elements of an array.
func (v val) elems() iter.Seq[val] {
	return func(yield func(val) bool) {
		if !v.isArray() {
			return
		}
		b, i := v.buf(), v.i+1
		for {
			i = skipSpace(b, i)
			if i >= len(b) || b[i] == ']' || objectEnds(b, i) {
				break
			}
			j := skipNested(b, i, 0)
			if j == i {
				i++
				continue
			}
			if !yield(v.at(i)) {
				break
			}
			i = j
		}
		v.passed(i)
	}
}

// raw returns the unresolved value of key. The last of duplicate keys wins.
func (v val) raw(key string) val {
	if !v.isDict() {
		return val{}
	}
	b, found := v.buf(), -1
	k, at, i := nextEntry(b, v.i+2)
	for ; k != nil; k, at, i = nextEntry(b, i) {
		if string(k) == key || bytes.IndexByte(k, '#') >= 0 && string(decodeName(k)) == key {
			found = at
		}
	}
	if v.passed(i); found < 0 {
		return val{}
	}
	return v.at(found)
}

// get returns the value of key with references followed.
func (d *doc) get(v val, key string) val { return d.deref(v.raw(key)) }

// deref follows references until it reaches a direct value.
func (d *doc) deref(v val) val {
	for hops := range 32 {
		if !isDigit(v.first()) {
			return v
		}
		num, end, ok := scanRef(v.buf(), v.i)
		d.read(end - v.i)
		if !ok {
			return v
		}
		if hops > 0 {
			d.spend(100)
		}
		v = d.object(num)
	}
	return val{}
}

// ref returns the object number v refers to, or 0.
func (v val) ref() int {
	if !isDigit(v.first()) {
		return 0
	}
	num, _, _ := scanRef(v.buf(), v.i)
	return num
}

// elem returns element i of the array v, null if there is none.
func (v val) elem(i int) val {
	for e := range v.elems() {
		if i == 0 {
			return e
		}
		i--
	}
	return val{}
}
