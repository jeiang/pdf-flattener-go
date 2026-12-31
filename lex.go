package flatten

import "bytes"

// Character classes of PDF syntax.
const (
	chRegular = iota
	chSpace
	chDelim
	chComment // the delimiter that starts one, which has the bit of chSpace
)

var class = func() (t [256]uint8) {
	for _, c := range "\x00\t\n\f\r " {
		t[c] = chSpace
	}
	for _, c := range "()<>[]{}/" {
		t[c] = chDelim
	}
	t['%'] = chComment
	return
}()

func isDigit(c byte) bool { return c-'0' <= 9 }

// spaceEnd returns the end of the run of white space starting at i.
func spaceEnd(b []byte, i int) int {
	for i < len(b) && class[b[i]] == chSpace {
		i++
	}
	return i
}

// skipSpace returns the position of the next token at or after i, passing comments. It is
// inlined, and calls nothing from a spaceEnd on, unless there is a comment.
func skipSpace(b []byte, i int) int {
	if i < len(b) && class[b[i]]&chSpace != 0 {
		return skipComments(b, i)
	}
	return i
}

func skipComments(b []byte, i int) int {
	for i < len(b) && class[b[i]]&chSpace != 0 {
		if b[i] == '%' {
			i, _ = textEnd(b, i)
		} else {
			i++
		}
	}
	return i
}

// skipNear is skipSpace for what has to follow closely: a file can be full of comments.
func skipNear(b []byte, i int) int { return skipSpace(b[:min(i+longText, len(b))], i) }

// regularEnd returns the end of the run of regular characters starting at i.
func regularEnd(b []byte, i int) int {
	for i < len(b) && class[b[i]] == chRegular {
		i++
	}
	return i
}

// numberEnd is regularEnd for a number, which can have the "obj" of the next object right behind.
func numberEnd(b []byte, i int) int {
	end := regularEnd(b, i)
	if end > i+3 && string(b[end-3:end]) == "obj" {
		return end - 3
	}
	return end
}

// hasAt reports whether word stands at i, not continued by a regular character.
func hasAt(b []byte, i int, word string) bool {
	return len(b)-i >= len(word) && string(b[i:i+len(word)]) == word &&
		(i+len(word) == len(b) || class[b[i+len(word)]] != chRegular)
}

// beginsAt reports whether a word at i is one of its own and not the rest of another or of a name.
func beginsAt(b []byte, i int) bool { return class[b[i-1]] != chRegular && b[i-1] != '/' }

// objectEnds reports whether the object that goes on at i ends there, with endobj or because
// the "obj" of the next one stands there.
func objectEnds(b []byte, i int) bool {
	switch b[i] {
	case 'e':
		return hasAt(b, i, "endobj")
	case 'o':
		if len(b)-i >= 3 && string(b[i:i+3]) == "obj" {
			_, _, _, ok := headerBefore(b, i)
			return ok
		}
	}
	return false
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

// scanRef reads "N G R" at i. If that is not there, end is how far it looked.
func scanRef(b []byte, i int) (num, end int, ok bool) {
	num, j := scanUint(b, i)
	if j == i || j >= len(b) || class[b[j]] != chSpace {
		return 0, j, false
	}
	k := skipSpace(b, spaceEnd(b, j))
	_, j = scanUint(b, k)
	if j == k {
		return 0, k, false
	}
	k = skipSpace(b, spaceEnd(b, j))
	if k == j || !hasAt(b, k, "R") {
		return 0, k, false
	}
	return num, k + 1, true
}

// longText is how much of a string or comment is passed before the end of its object is
// looked for in there, which it hides if nothing closes it.
const longText = 4 << 10

// textEnd returns the position after the string or comment that starts at i, and whether
// something closes it. If nothing does, it ends with its object: a file can be full of them.
func textEnd(b []byte, i int) (end int, closed bool) {
	kind, depth := b[i], 0
	for i < len(b) {
		from, s := i, b[:min(i+longText, len(b))]
		switch kind {
		case '(':
			for ; i < len(s); i++ {
				switch s[i] {
				case '\\':
					i++
				case '(':
					depth++
				case ')':
					if depth--; depth == 0 {
						return i + 1, true
					}
				}
			}
		case '<':
			if n := bytes.IndexByte(s[i:], '>'); n >= 0 {
				return i + n + 1, true
			}
			i = len(s)
		default:
			for ; i < len(s); i++ {
				if s[i] == '\n' || s[i] == '\r' {
					return i + 1, true
				}
			}
		}
		if at := objectEnd(b, from, len(s)); at >= 0 {
			return at, false
		}
	}
	return len(b), false
}

// objectEnd returns the first place in b[i:end] where an object ends or the next one starts,
// or else -1.
func objectEnd(b []byte, i, end int) int {
	for ; ; i += 3 {
		n := bytes.Index(b[i:min(end+2, len(b))], []byte("obj"))
		if n < 0 {
			return -1
		}
		i += n
		if bytes.HasSuffix(b[:i], []byte("end")) {
			return i - 3
		}
		if _, _, start, ok := headerBefore(b, i); ok {
			return start
		}
	}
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
	case '(', '<':
		if c == '<' && i+1 < len(b) && b[i+1] == '<' {
			return skipUntilClose(b, i+2, '>', depth)
		}
		end, _ := textEnd(b, i)
		return end
	case '[':
		return skipUntilClose(b, i+1, ']', depth)
	case ')', '>', ']', '{', '}':
		return i
	}
	if _, end, ok := scanRef(b, i); ok {
		return end
	}
	if isDigit(b[i]) {
		return numberEnd(b, i)
	}
	return regularEnd(b, i)
}

// notable marks the characters that skipUntilClose has to look at: all that open or close
// something, the one that starts a comment, and the last ones of obj and endstream.
var notable = func() (t [256]bool) {
	for _, c := range "()<>[]%jm" {
		t[c] = true
	}
	return
}()

// skipUntilClose returns the position behind the closer of what was opened before i. If
// the object ends first, that is at endobj, endstream, or the next one.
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
		case 'j':
			i++
			if at := i - len("obj"); at >= start && string(b[at:i]) == "obj" {
				if _, _, next, ok := headerBefore(b, at); ok {
					return next
				}
				if at -= len("end"); at >= start && hasAt(b, at, "endobj") && beginsAt(b, at) {
					return at
				}
			}
		case 'm':
			i++
			if at := i - len("endstream"); at >= start && hasAt(b, at, "endstream") && beginsAt(b, at) {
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
