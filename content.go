package flatten

import (
	"bytes"
	"slices"
	"strconv"
)

// operators goes through a content stream. All but b is about the operator that next has read.
type operators struct {
	b          []byte
	start, end int // span with operands, and with the data of an inline image
	at, stop   int // span of the operator itself
	last, prev int // the last two operands
	args       int // number of operands
	ei         int // the next EI after a space, see imageEnd
}

// next reads the next operator, together with the data of an inline image, or only sets start
// if there is no complete one left.
func (o *operators) next() bool {
	b := o.b
	i := skipSpace(b, spaceEnd(b, o.end))
	o.start = i
	last, prev, args := 0, 0, 0
	for i < len(b) {
		c := b[i]
		at := i
		switch {
		case c == '/' || c == '(' || c == '[' || c == '<':
			i = skipNested(b, i, 0)
		case class[c] == chDelim:
			i = skipSpace(b, i+1) // which cannot be right here
			continue
		case isDigit(c) || c == '.' || c == '-' || c == '+':
			for i++; i < len(b) && (isDigit(b[i]) || b[i] == '.' || b[i] == '-'); i++ {
			}
		default:
			i = regularEnd(b, i)
			word := string(b[at:i])
			if word != "true" && word != "false" && word != "null" {
				o.at, o.stop = at, i
				o.last, o.prev, o.args = last, prev, args
				if word == "BI" {
					i = o.imageEnd(i)
				}
				o.end = i
				return true
			}
		}
		prev, last = last, at
		args++
		i = skipSpace(b, spaceEnd(b, i))
	}
	return false
}

// imageEnd returns the position after the inline image whose dictionary starts at i.
func (o *operators) imageEnd(i int) int {
	b := o.b
	for i = skipSpace(b, i); i < len(b) && !hasAt(b, i, "ID"); i = skipSpace(b, i) {
		i = max(skipNested(b, i, 0), i+1)
	}
	i = min(i+3, len(b))
	if o.ei < i { // else it is still the next one, which can be far away from many images
		o.ei = findEI(b, i, true)
	}
	at := o.ei
	if at == len(b) {
		at = findEI(b, i, false) // some leave out the space before it
	}
	return min(at+2, len(b))
}

// findEI returns where the first EI in b[i:] is that can end an image, or the length of b.
func findEI(b []byte, i int, strict bool) int {
	for ; i < len(b); i += 2 {
		n := bytes.Index(b[i:], []byte("EI"))
		if n < 0 {
			break
		}
		i += n
		end := i + 2
		if strict && class[b[i-1]] != chSpace || end < len(b) && class[b[end]] != chSpace {
			continue
		}
		// The two letters can come up in the data. What follows the real ones is text.
		text := true
		for _, c := range b[end:min(end+12, len(b))] {
			text = text && (c >= ' ' && c < 0x7f || class[c] == chSpace && c != 0)
		}
		if text {
			return i
		}
	}
	return len(b)
}

// editor makes a changed copy of a content stream.
type editor struct {
	src, out []byte
	start    string // what comes first
	from     int    // what comes before is done
}

// replace puts text in the place of src[a:b].
func (e *editor) replace(a, b int, text string) {
	if e.out == nil {
		e.out = append(make([]byte, 0, len(e.src)+1024), e.start...)
	}
	e.out = append(append(e.out, e.src[e.from:a]...), text...)
	e.from = b
}

// settled is a content stream prepared for having more content put after it.
type settled struct {
	data []byte // nil if it stays as it is
	open int    // states saved and not restored
	text bool   // it ends inside a text object
}

// settle removes from the content stream b what belongs to the marked content of
// the hidden layers, and whatever would keep it from standing on its own.
//
// Hidden operators must still have the effects that last: a path can set the clip,
// and text moves the position for text after it. Such text is kept, without paint,
// only if there is some that depends on it.
//
// If there is something to change, the result begins with start.
func settle(b []byte, hidden []string, start string) settled {
	e := editor{src: b, start: start}
	var (
		marks   []bool // for each open marked content whether it is a hidden layer
		depth   int    // how many of them are
		modes   []byte // text rendering modes saved by q
		mode    = byte('0')
		text    bool
		skipped []byte // hidden text since the last operator that set a position
	)
	o := operators{b: b}
	for o.next() {
		op := string(b[o.at:min(o.stop, o.at+8)])
		switch op {
		case "q":
			modes = append(modes, mode)
		case "Q":
			if len(modes) == 0 {
				e.replace(o.start, o.end, "")
				continue
			}
			mode, modes = modes[len(modes)-1], modes[:len(modes)-1]
		case "BT":
			text, skipped = true, skipped[:0]
		case "ET":
			text, skipped = false, skipped[:0]
		case "BMC", "BDC":
			hide := false
			if op == "BDC" && o.args == 2 && len(hidden) > 0 && hasAt(b, o.prev, "/OC") {
				hide = slices.Contains(hidden, string(val{b: b, i: o.last}.name()))
			}
			marks = append(marks, hide)
			if hide {
				depth++
			}
		case "EMC":
			if n := len(marks) - 1; n >= 0 {
				if marks[n] {
					depth--
				}
				marks = marks[:n]
			}
		case "Tr":
			if o.args > 0 && b[o.last] <= '7' && b[o.last] >= '0' {
				mode = b[o.last]
			}
		case "Td", "TD", "Tm", "T*":
			skipped = skipped[:0]
		}
		show := op == "Tj" || op == "TJ" || op == "'" || op == "\""
		if depth == 0 {
			if show && len(skipped) > 0 {
				if op == "Tj" || op == "TJ" {
					e.replace(o.start, o.start, "3 Tr\n"+string(skipped)+string(mode)+" Tr\n")
				}
				skipped = skipped[:0]
			} else if len(skipped) > 0 {
				skipped = append(append(skipped, b[o.start:o.end]...), '\n')
			}
			continue
		}
		switch op {
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
			e.replace(o.at, o.end, "n")
		case "Do", "sh", "BI":
			e.replace(o.start, o.end, "")
		case "Tj", "TJ":
			skipped = append(append(skipped, b[o.start:o.end]...), '\n')
			e.replace(o.start, o.end, "")
		case "'", "\"":
			spacing := ""
			if op == "\"" && o.args == 3 {
				first := val{b: b, i: o.start}
				word, _ := first.number()
				char, _ := first.at(o.prev).number()
				spacing = strconv.FormatFloat(word, 'f', -1, 64) + " Tw " + strconv.FormatFloat(char, 'f', -1, 64) + " Tc "
			}
			if skipped = skipped[:0]; o.args > 0 {
				skipped = append(append(skipped, b[o.last:o.at]...), " Tj\n"...)
			}
			e.replace(o.start, o.end, spacing+"T*")
		default:
			if len(skipped) > 0 {
				skipped = append(append(skipped, b[o.start:o.end]...), '\n')
			}
		}
	}
	if o.start < len(b) {
		e.replace(o.start, len(b), "") // operands without an operator
	}
	if e.out != nil {
		e.out = append(e.out, b[e.from:]...)
		if cap(e.out) > 2*len(e.out)+4096 {
			e.out = bytes.Clone(e.out) // it has to wait
		}
	}
	return settled{data: e.out, open: len(modes), text: text}
}
