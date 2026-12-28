package flatten

import "bytes"

// Character classes of PDF syntax.
const (
	chRegular = iota
	chSpace
	chDelim
)

var class = func() (t [256]uint8) {
	for _, c := range "\x00\t\n\f\r " {
		t[c] = chSpace
	}
	for _, c := range "()<>[]{}/%" {
		t[c] = chDelim
	}
	return
}()

func isDigit(c byte) bool { return c-'0' <= 9 }

// skipSpace returns the position of the next token at or after i, passing comments.
func skipSpace(b []byte, i int) int {
	for i < len(b) {
		c := b[i]
		if class[c] == chSpace {
			i++
			continue
		}
		if c != '%' {
			return i
		}
		for i < len(b) && b[i] != '\n' && b[i] != '\r' {
			i++
		}
	}
	return i
}

// regularEnd returns the end of the run of regular characters starting at i.
func regularEnd(b []byte, i int) int {
	for i < len(b) && class[b[i]] == chRegular {
		i++
	}
	return i
}

// hasAt reports whether word stands at i, not continued by a regular character.
func hasAt(b []byte, i int, word string) bool {
	return len(b)-i >= len(word) && string(b[i:i+len(word)]) == word &&
		(i+len(word) == len(b) || class[b[i+len(word)]] != chRegular)
}

// scanUint reads the digits at i. It returns end == i when there are none, and
// saturates instead of overflowing.
func scanUint(b []byte, i int) (v, end int) {
	for i < len(b) && isDigit(b[i]) {
		if v < 1<<55 {
			v = v*10 + int(b[i]-'0')
		}
		i++
	}
	return v, i
}

// scanRef reads "N G R" at i.
func scanRef(b []byte, i int) (num, end int, ok bool) {
	num, j := scanUint(b, i)
	if j == i || j >= len(b) || class[b[j]] != chSpace {
		return 0, i, false
	}
	k := skipSpace(b, j)
	_, j = scanUint(b, k)
	if j == k {
		return 0, i, false
	}
	k = skipSpace(b, j)
	if k == j || !hasAt(b, k, "R") {
		return 0, i, false
	}
	return num, k + 1, true
}

// scanHeader reads "N G obj" at i and returns the position after it.
func scanHeader(b []byte, i int) (num, gen, end int, ok bool) {
	i = skipSpace(b, i)
	num, j := scanUint(b, i)
	if j == i {
		return 0, 0, i, false
	}
	k := skipSpace(b, j)
	gen, j = scanUint(b, k)
	if j == k {
		return 0, 0, i, false
	}
	k = skipSpace(b, j)
	if len(b)-k < 3 || string(b[k:k+3]) != "obj" {
		return 0, 0, i, false
	}
	return num, gen, k + 3, true
}

// stringEnd returns the position after the literal string that opens at i.
func stringEnd(b []byte, i int) int {
	depth := 0
	for i < len(b) {
		switch b[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return len(b)
}

func hexStringEnd(b []byte, i int) int {
	if n := bytes.IndexByte(b[i:], '>'); n >= 0 {
		return i + n + 1
	}
	return len(b)
}

const maxDepth = 256 // nesting beyond this is treated as the end of the object

// skipValue returns the position after the value at i, or i when there is none.
func skipValue(b []byte, i int) int { return skipNested(b, skipSpace(b, i), 0) }

func skipNested(b []byte, i, depth int) int {
	if i >= len(b) {
		return i
	}
	switch c := b[i]; c {
	case '/':
		return regularEnd(b, i+1)
	case '(':
		return stringEnd(b, i)
	case '<':
		if i+1 >= len(b) || b[i+1] != '<' {
			return hexStringEnd(b, i)
		}
		return skipUntilClose(b, i+2, '>', depth)
	case '[':
		return skipUntilClose(b, i+1, ']', depth)
	case ')', '>', ']', '{', '}':
		return i
	}
	if _, end, ok := scanRef(b, i); ok {
		return end
	}
	return regularEnd(b, i)
}

// notable marks the characters that skipUntilClose has to look at: all that open or close
// something, the one that starts a comment, and the last ones of endobj and endstream.
var notable = func() (t [256]bool) {
	for _, c := range "()<>[]%jm" {
		t[c] = true
	}
	return
}()

// skipUntilClose returns the position behind the closer of what was opened before i. If
// the object ends first, that is where it does.
func skipUntilClose(b []byte, i int, closer byte, depth int) int {
	if depth > maxDepth {
		return len(b)
	}
	start := i
	for {
		for i < len(b) && !notable[b[i]] {
			i++
		}
		if i >= len(b) {
			return len(b)
		}
		switch c := b[i]; c {
		case closer:
			if c == ']' {
				return i + 1
			}
			if i+1 < len(b) && b[i+1] == '>' {
				return i + 2
			}
			i++
		case 'j', 'm':
			i++
			word := "endobj"
			if c == 'm' {
				word = "endstream"
			}
			if at := i - len(word); at >= start && hasAt(b, at, word) && class[b[at-1]] != chRegular && b[at-1] != '/' {
				return at
			}
		case '%':
			i = skipSpace(b, i)
		case '(', '<', '[':
			i = skipNested(b, i, depth+1)
		default:
			i++
		}
	}
}
