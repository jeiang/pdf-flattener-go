package flatten

import (
	"bytes"
	"iter"
	"strconv"
)

// val is the position of a value inside a buffer of PDF syntax. The zero val is null.
type val struct {
	b   []byte
	i   int
	num uint32 // object whose key encrypts strings here, 0 when they are plain
	gen uint16
}

func (v val) at(i int) val { v.i = i; return v }

func (v val) first() byte {
	if v.i < len(v.b) {
		return v.b[v.i]
	}
	return 0
}

func (v val) isDict() bool {
	return v.first() == '<' && v.i+1 < len(v.b) && v.b[v.i+1] == '<'
}

func (v val) isArray() bool { return v.first() == '[' }

func (v val) isNull() bool { return v.b == nil || v.i >= len(v.b) || hasAt(v.b, v.i, "null") }

// name returns the characters of a name with #xx escapes decoded, nil for other types.
func (v val) name() []byte {
	if v.first() != '/' {
		return nil
	}
	return decodeName(v.b[v.i+1 : regularEnd(v.b, v.i+1)])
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
	b := v.b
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
		scale := 0.1
		for i++; i < len(b) && isDigit(b[i]); i++ {
			f += float64(b[i]-'0') * scale
			scale /= 10
			digits++
		}
		if digits > 0 && digits < 17 {
			if exact, err := strconv.ParseFloat(string(b[start:i]), 64); err == nil {
				f = exact
			}
		}
	}
	if neg {
		f = -f
	}
	return f, digits > 0
}

func (v val) integer() (int, bool) {
	f, ok := v.number()
	if !ok || f > 1<<53 || f < -(1<<53) {
		return 0, false
	}
	return int(f), true
}

func (v val) boolean() bool { return hasAt(v.b, v.i, "true") }

// next returns the key and the place of the next value in a dictionary from i on, nil after
// the last one, and where to go on.
func (v val) next(i int) (key []byte, at, end int) {
	b := v.b
	for {
		i = skipSpace(b, i)
		if i >= len(b) || b[i] == '>' && (i+1 >= len(b) || b[i+1] == '>') || hasAt(b, i, "endobj") {
			return nil, i, i
		}
		if b[i] != '/' {
			i = max(skipNested(b, i, 0), i+1)
			continue
		}
		j := regularEnd(b, i+1)
		at := skipSpace(b, j)
		if end := skipNested(b, at, 0); end > at {
			return b[i+1 : j], at, end
		}
		i = at
	}
}

// entries yields the raw key and value of each dictionary entry.
func (v val) entries() iter.Seq2[[]byte, val] {
	return func(yield func([]byte, val) bool) {
		if !v.isDict() {
			return
		}
		for key, at, i := v.next(v.i + 2); key != nil && yield(key, v.at(at)); {
			key, at, i = v.next(i)
		}
	}
}

// elems yields the raw elements of an array.
func (v val) elems() iter.Seq[val] {
	return func(yield func(val) bool) {
		if !v.isArray() {
			return
		}
		b, i := v.b, v.i+1
		for {
			i = skipSpace(b, i)
			if i >= len(b) || b[i] == ']' || hasAt(b, i, "endobj") {
				return
			}
			j := skipNested(b, i, 0)
			if j == i {
				i++
				continue
			}
			if !yield(v.at(i)) {
				return
			}
			i = j
		}
	}
}

// raw returns the unresolved value of key. The last of duplicate keys wins.
func (v val) raw(key string) val {
	found, _ := v.find(key)
	return found
}

// find is raw, and also returns how long the dictionary is.
func (v val) find(key string) (found val, size int) {
	if !v.isDict() {
		return val{}, 0
	}
	k, at, i := v.next(v.i + 2)
	for ; k != nil; k, at, i = v.next(i) {
		if string(k) == key || bytes.IndexByte(k, '#') >= 0 && string(decodeName(k)) == key {
			found = v.at(at)
		}
	}
	return found, i - v.i
}

// get returns the value of key with references followed.
func (d *doc) get(v val, key string) val {
	found, size := v.find(key)
	if size > 4096 {
		d.hold(size) // for the time it takes, which can be over and over
	}
	return d.deref(found)
}

// deref follows references until it reaches a direct value.
func (d *doc) deref(v val) val {
	for range 32 {
		if v.i >= len(v.b) || !isDigit(v.b[v.i]) {
			return v
		}
		num, _, ok := scanRef(v.b, v.i)
		if !ok {
			return v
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
	num, _, _ := scanRef(v.b, v.i)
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
