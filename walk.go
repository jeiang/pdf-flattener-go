package flatten

import (
	"encoding/hex"
	"math"
	"strconv"
	"sync/atomic"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// kind says how the keys of a dictionary are to be read. An object reached as two
// kinds is written once for each, so the output does not depend on visiting order.
type kind uint8

const (
	kAny     kind = iota // keys that carry no page content are dropped
	kRes                 // a resource dictionary
	kMap                 // keys are names the content refers to, never dropped
	kProps               // marked-content property lists by name
	kNodeRes             // the Resources entry inside a page tree node
	kForm                // a stream to be drawn as a form, even if it does not say so
	numKinds

	kExtra // an object made for the record that holds the reference, by index
)

// ref is a reference still without its new object number.
type ref struct {
	pos  uint32 // where it belongs in the arena
	num  uint32
	kind kind
}

// rec is one object of the output: a span of its walker's arena, plus stream data.
type rec struct {
	num        uint32 // object number in the input
	kind       kind
	stream     bool
	pos, end   uint32 // arena span; a stream's dictionary is left open
	ref0, ref1 uint32
	extra0     uint32 // extra objects, in the walker's extras
	extra1     uint32
	data       []byte // stream data copied as it is
	job        *job   // or what will produce it
}

type target struct {
	num  uint32
	kind kind
}

// walker copies the objects that pages need into its arena.
type walker struct {
	d      *doc
	mark   []uint32 // per input object, a bit for each kind already claimed
	shared bool     // other walkers work on mark

	out    []byte
	refs   []ref
	recs   []rec
	extras []rec
	stack  []target

	need bool    // the next token needs a space before it if it is regular
	key  objKey  // of what is being copied
	jpx  jpxKeys // for the dictionary of a JPEG 2000 image that will be decoded
	lost int     // drawn annotations with text that is not complete
	made int     // bytes of stream data, in the input or not
	held int     // bytes that the document knows of
	from int     // size of what there was before the record in progress, and of what was counted of it
}

// jpxKeys says which entries of an image dictionary give way to new ones.
type jpxKeys uint8

const (
	jpxNone jpxKeys = iota
	jpxKeepDecode
	jpxDropDecode
)

func (w *walker) reset(d *doc, mark []uint32, shared bool) {
	w.d, w.mark, w.shared = d, mark, shared
	w.out, w.refs, w.stack = w.out[:0], w.refs[:0], w.stack[:0]
	clear(w.recs)
	clear(w.extras)
	w.recs, w.extras = w.recs[:0], w.extras[:0]
	w.lost, w.made, w.held = 0, 0, 0
}

// weigh tells the document how much the walker holds, if that is over so many bytes more than
// it knows of.
func (w *walker) weigh(over int) {
	n := w.size() + 100*len(w.recs) + 1000*len(w.extras) + w.made
	if n > w.held+over {
		w.d.hold(n - w.held)
		w.held = n
	}
	if len(w.out) > math.MaxUint32 {
		panic(ErrTooLarge) // positions have 32 bits
	}
}

// size is what the walker has written.
func (w *walker) size() int { return len(w.out) + 12*len(w.refs) }

// swell counts a record that becomes large while it is written, as nothing else does before the
// end of it.
func (w *walker) swell() {
	if n := w.size() - w.from; n > 1<<20 {
		w.d.spend(n)
		w.from += n
	}
}

// claim queues object num unless some walker already has it as this kind.
func (w *walker) claim(num uint32, k kind) {
	if int(num) >= len(w.d.xref) || w.d.xref[num].kind() < entryOffset {
		return
	}
	bit := uint32(1) << k
	p := &w.mark[num]
	if w.shared {
		if atomic.LoadUint32(p)&bit != 0 || atomic.OrUint32(p, bit)&bit != 0 {
			return
		}
	} else {
		if *p&bit != 0 {
			return
		}
		*p |= bit
	}
	w.stack = append(w.stack, target{num, k})
}

// begin opens a record at the end of the arena.
func (w *walker) begin(num uint32, k kind) rec {
	w.need, w.from = false, w.size()
	return rec{num: num, kind: k, pos: uint32(len(w.out)), ref0: uint32(len(w.refs)), extra0: uint32(len(w.extras))}
}

// finish closes r and claims everything it refers to.
func (w *walker) finish(r *rec) {
	r.end, r.ref1, r.extra1 = uint32(len(w.out)), uint32(len(w.refs)), uint32(len(w.extras))
	for _, x := range w.refs[r.ref0:r.ref1] {
		if x.kind < numKinds {
			w.claim(x.num, x.kind)
		}
	}
	w.weigh(1 << 20)
}

// drain copies claimed objects until none are left.
func (w *walker) drain() {
	for len(w.stack) > 0 {
		t := w.stack[len(w.stack)-1]
		w.stack = w.stack[:len(w.stack)-1]
		w.copyObject(t.num, t.kind)
	}
}

func (w *walker) copyObject(num uint32, k kind) {
	r := w.begin(num, k)
	v := w.d.object(int(num))
	if k == kNodeRes {
		v, k = w.d.get(v, "Resources"), kRes
	}
	w.key = v.key
	if v.isDict() {
		w.object(v, k, &r)
	} else {
		w.value(v.buf(), v.i, k, 0)
	}
	w.finish(&r)
	w.recs = append(w.recs, r)
}

// held collects the entries of an object's own dictionary that are written only
// once it is known whether the object is a stream.
type held struct {
	v                                         val
	typ, length, filter, parms, oc, kind, res int // positions of the values, 0 when absent
}

func (h *held) val(i int) val {
	if i == 0 {
		return val{}
	}
	return h.v.at(i)
}

func (w *walker) object(v val, k kind, r *rec) {
	h := held{v: v}
	end := w.dict(v.buf(), v.i+2, k, 0, &h)
	if k == kRes { // whatever else the object is: some are streams or nodes of the page tree
		w.out = append(w.out, ">>"...)
		return
	}
	var raw []byte
	if raw, r.stream = w.d.rawStream(v.buf(), end, h.val(h.length)); r.stream {
		if h.oc != 0 && !w.d.visible(h.val(h.oc)) {
			w.out, w.refs = append(w.out[:r.pos], "<</Type/XObject/Subtype/Form/BBox[0 0 0 0]"...), w.refs[:r.ref0]
			return
		}
		if k == kForm && h.kind == 0 {
			w.out = append(w.out, "/Subtype/Form"...)
		}
		if h.res == 0 {
			if k == kForm {
				w.entry("/Resources", w.d.deref(w.d.form()["DR"]), kRes)
			}
		} else if hidden := w.d.hiddenProperties(h.val(h.res)); hidden != nil {
			if data, err := w.d.streamBytes(v); tooLarge(err) {
				w.d.kept.Add(1)
			} else if data != nil {
				s := settle(data, hidden, "")
				pool.Put(data)
				if s.data != nil {
					w.made += len(s.data)
					r.job = &job{d: w.d, raw: s.data}
					return
				}
			}
		}
		w.stream(raw, &h, k, r)
		return
	}
	switch string(w.d.deref(h.val(h.typ)).name()) {
	case "Page", "Pages", "Catalog":
		// Nothing a page draws refers to these; following one would copy the whole document.
		w.out = w.out[:r.pos]
		w.refs = w.refs[:r.ref0]
		w.null()
		return
	}
	for _, e := range [...]struct {
		key string
		at  int
	}{{"/Length", h.length}, {"/Filter", h.filter}, {"/DecodeParms", h.parms}} {
		if e.at != 0 {
			w.out = append(w.out, e.key...)
			w.need = true
			w.value(v.buf(), e.at, kAny, 1)
		}
	}
	w.out = append(w.out, ">>"...)
}

type hold uint8

const (
	keepKey hold = iota
	dropKey
	holdLength
	holdFilter
	holdParms
	holdOC
	noteKind
	noteRes
)

// rule says what becomes of a dictionary entry and how its value is to be read.
func (w *walker) rule(k kind, key []byte) (kind, hold) {
	switch k {
	case kMap:
		return kAny, keepKey
	case kRes:
		switch string(key) {
		case "XObject", "Font", "ColorSpace", "Pattern", "Shading", "ExtGState":
			return kMap, keepKey
		case "Properties":
			return kProps, keepKey
		}
		return kAny, dropKey
	}
	switch string(key) {
	case "Metadata", "PieceInfo", "LastModified", "StructParent", "StructParents", "Parent",
		"OPI", "Alternates", "AF", "Measure", "PtData":
		return kAny, dropKey
	case "Resources":
		return kRes, noteRes
	case "CharProcs", "Colorants":
		return kMap, keepKey
	case "OC":
		return kAny, holdOC
	case "Subtype":
		return kAny, noteKind
	case "Width", "Height", "ColorSpace", "BitsPerComponent", "SMaskInData":
		if w.jpx != jpxNone {
			return kAny, dropKey
		}
	case "Decode":
		if w.jpx == jpxDropDecode {
			return kAny, dropKey
		}
	}
	return kAny, keepKey
}

// dict copies the entries of the dictionary whose first one is at or after i and
// returns the position after it. With h set, the closing brackets are left out.
func (w *walker) dict(b []byte, i int, k kind, depth int, h *held) int {
	w.out = append(w.out, "<<"...)
	w.need = false
	for depth <= maxDepth {
		i = skipSpace(b, spaceEnd(b, i))
		if i >= len(b) {
			break
		}
		if b[i] == '>' {
			if i+1 >= len(b) || b[i+1] == '>' {
				i += 2
				break
			}
			i++
			continue
		}
		if b[i] != '/' {
			if objectEnds(b, i) || hasAt(b, i, "stream") {
				break
			}
			i = max(skipNested(b, i, 0), i+1)
			continue
		}
		j := regularEnd(b, i+1)
		key := b[i+1 : j]
		child, act := w.rule(k, key)
		if h != nil {
			switch string(key) {
			case "Type":
				h.typ = skipSpace(b, j)
			case "Length":
				act = holdLength
			case "Filter":
				act = holdFilter
			case "DecodeParms":
				act = holdParms
			}
		}
		at := skipSpace(b, spaceEnd(b, j))
		if at >= len(b) || b[at] == '>' && at+1 < len(b) && b[at+1] == '>' {
			i = at
			continue
		}
		if act != keepKey && (h != nil || act == dropKey || act == holdOC) {
			if h != nil {
				switch act {
				case holdLength:
					h.length = at
				case holdFilter:
					h.filter = at
				case holdParms:
					h.parms = at
				case holdOC:
					h.oc = at
				case noteKind:
					h.kind = at
				case noteRes:
					h.res = at
				}
			}
			if act != noteKind && act != noteRes {
				i = max(skipNested(b, at, depth), at+1)
				continue
			}
		}
		mark := len(w.out)
		w.out = append(w.out, b[i:j]...)
		w.need = true
		if k == kProps {
			i = max(w.property(b, at, depth), at+1)
		} else {
			i = max(w.value(b, at, child, depth+1), at+1)
		}
		if string(w.out[mark+len(key)+1:]) == " null" {
			w.out = w.out[:mark]
		}
	}
	if h == nil {
		w.out = append(w.out, ">>"...)
	}
	w.need = false
	return min(i, len(b))
}

// entry writes a dictionary entry whose value is v, or nothing if that is null.
func (w *walker) entry(key string, v val, k kind) {
	if v.isNull() {
		return
	}
	w.out = append(w.out, key...)
	w.need = true
	before := w.key
	w.key = v.key
	v.passed(w.value(v.buf(), v.i, k, 1))
	w.key = before
}

// property copies one marked-content property list. Layers become empty lists:
// their visibility is already settled.
func (w *walker) property(b []byte, i, depth int) int {
	v := valueAt(b, i)
	v.key = w.key
	v = w.d.deref(v)
	switch string(w.d.get(v, "Type").name()) {
	case "OCG", "OCMD":
		w.out = append(w.out, "<<>>"...)
		w.need = false
		return skipNested(b, i, depth)
	}
	return w.value(b, i, kAny, depth+1)
}

func (w *walker) null() {
	w.word("null")
	w.swell()
}

func (w *walker) word(s string) {
	if w.need {
		w.out = append(w.out, ' ')
	}
	w.out = append(w.out, s...)
	w.need = true
}

// refer writes a place for a reference to object num.
func (w *walker) refer(num uint32, k kind) {
	if w.need {
		w.out = append(w.out, ' ')
	}
	w.refs = append(w.refs, ref{uint32(len(w.out)), num, k})
	w.need = true
	w.swell()
}

// value copies the value at i and returns the position after it.
func (w *walker) value(b []byte, i int, k kind, depth int) int {
	if i >= len(b) || depth > maxDepth {
		w.null()
		return len(b)
	}
	switch c := b[i]; c {
	case '/':
		j := regularEnd(b, i+1)
		w.out = append(w.out, b[i:j]...)
		w.need = true
		return j
	case '(', '<':
		if c == '<' && i+1 < len(b) && b[i+1] == '<' {
			return w.dict(b, i+2, k, depth, nil)
		}
		return w.text(b, i)
	case '[':
		return w.array(b, i+1, k, depth)
	case 't':
		if hasAt(b, i, "true") {
			w.word("true")
			return i + 4
		}
	case 'f':
		if hasAt(b, i, "false") {
			w.word("false")
			return i + 5
		}
	}
	if isDigit(b[i]) {
		if num, end, ok := scanRef(b, i); ok {
			w.refer(uint32(min(num, maxObject+1)), k)
			return end
		}
	}
	j := regularEnd(b, i)
	if c := b[i]; isDigit(c) || c == '-' || c == '+' || c == '.' {
		w.numeral(b, i, j)
		return j
	}
	w.null()
	return j
}

// numeral copies a number, rewriting the malformed ones viewers put up with.
func (w *walker) numeral(b []byte, i, j int) {
	if w.need {
		w.out = append(w.out, ' ')
	}
	w.need = true
	k, dots := i, 0
	if b[k] == '-' || b[k] == '+' {
		k++
	}
	for k < j && (isDigit(b[k]) || b[k] == '.' && dots == 0) {
		if b[k] == '.' {
			dots++
		}
		k++
	}
	if k == j && isDigitOrDot(b[j-1]) {
		w.out = append(w.out, b[i:j]...)
		return
	}
	f, _ := valueAt(b, i).number()
	w.out = strconv.AppendFloat(w.out, f, 'f', -1, 64)
}

func isDigitOrDot(c byte) bool { return isDigit(c) || c == '.' }

// text copies a string, writing it anew if it is encrypted or not well-formed.
func (w *walker) text(b []byte, i int) int {
	j, whole := textEnd(b, i)
	for k := i + 1; whole && b[i] == '<' && k < j-1; k++ {
		whole = hexVal(b[k]) <= 15 || class[b[k]] == chSpace
	}
	w.need = false
	if encrypted := w.d.crypt != nil && w.key.num != 0; whole && !encrypted {
		w.out = append(w.out, b[i:j]...)
		return j
	}
	t := valueAt(b, i)
	t.key = w.key
	w.out = append(w.out, '<')
	w.out = hex.AppendEncode(w.out, w.d.textIn(t))
	w.out = append(w.out, '>')
	return j
}

func (w *walker) array(b []byte, i int, k kind, depth int) int {
	w.out = append(w.out, '[')
	w.need = false
	// Arena positions of the last two integers, which an R turns into a reference.
	a1, a2 := -1, -1
	for {
		i = skipSpace(b, spaceEnd(b, i))
		if i >= len(b) {
			break
		}
		c := b[i]
		if c == ']' {
			i++
			break
		}
		if isDigit(c) {
			if w.need {
				w.out = append(w.out, ' ')
				w.need = false
			}
			at := len(w.out)
			j := i + 1
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			if j == len(b) || class[b[j]] != chRegular {
				w.out = append(w.out, b[i:j]...)
				w.need = true
				a1, a2 = a2, at
				i = j
				continue
			}
			j = numberEnd(b, i)
			w.numeral(b, i, j)
			a1, a2 = -1, -1
			i = j
			continue
		}
		if c == 'R' && a1 >= 0 && hasAt(b, i, "R") {
			num, _ := scanUint(w.out, a1)
			w.out = w.out[:a1]
			w.need = false
			w.refer(uint32(min(num, maxObject+1)), k)
			a1, a2 = -1, -1
			i++
			continue
		}
		a1, a2 = -1, -1
		if c == '>' || objectEnds(b, i) || c == 'e' && hasAt(b, i, "endstream") {
			break // the closing bracket is missing
		}
		if c == ')' || c == '{' || c == '}' {
			i++
			continue
		}
		i = max(w.value(b, i, k, depth+1), i+1)
	}
	w.out = append(w.out, ']')
	w.need = false
	return i
}
