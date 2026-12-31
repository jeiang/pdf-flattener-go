package flatten

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// Annotation flags (ISO 32000, table 167).
const (
	flagHidden   = 1 << 1
	flagPrint    = 1 << 2
	flagNoRotate = 1 << 4
	flagNoView   = 1 << 5
)

// annotation holds the entries of an annotation dictionary that decide about its
// appearance.
type annotation struct {
	v          val
	kind       string
	flags      int
	rect       [4]float64
	placed     bool // rect is usable
	ap, as, oc val
}

// drawing is a form to be drawn over a page.
type drawing struct {
	num   uint32 // the object in the input
	extra bool   // num counts the walker's extra objects instead
	m     matrix // applied after the form's own
}

type matrix [6]float64

// then returns the matrix that applies m first and n after it.
func (m matrix) then(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// bounds returns the smallest rectangle around r transformed by m.
func (m matrix) bounds(r [4]float64) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i := range 4 {
		x, y := r[i&1*2], r[i&2+1]
		x, y = m[0]*x+m[2]*y+m[4], m[1]*x+m[3]*y+m[5]
		b = [4]float64{min(b[0], x), min(b[1], y), max(b[2], x), max(b[3], y)}
	}
	return b
}

func (d *doc) matrixOf(v val) matrix {
	m := matrix{1, 0, 0, 1, 0, 0}
	i := 0
	for e := range d.deref(v).elems() {
		f, ok := d.deref(e).number()
		if !ok || i == 6 {
			return matrix{1, 0, 0, 1, 0, 0}
		}
		m[i] = f
		i++
	}
	if i != 6 {
		return matrix{1, 0, 0, 1, 0, 0}
	}
	return m
}

// annotations returns what the annotations of a page add to its appearance.
func (w *walker) annotations(list val, rotate int) (all []drawing) {
	for e := range w.d.deref(list).elems() {
		w.d.spend(500) // even one that shows nothing takes time
		a, ok := w.d.annotation(e)
		if !ok {
			continue
		}
		form, exists := w.d.appearance(&a)
		if !exists || a.kind == "Widget" && w.d.stale(a.v, form) {
			if s := w.d.sketch(&a); !exists || !s.lost {
				if g, ok := s.finish(w); ok {
					all = append(all, g)
				}
				if s.lost {
					w.lost++
				}
				continue
			}
		}
		if g, ok := w.d.place(&a, form, rotate); ok {
			all = append(all, g)
		}
	}
	return all
}

// stale reports whether the appearance of the field v is not to be used. A document
// can say that they all need to be made again. Then those are that have no room or show
// something else than the value of the field, and buttons that show nothing or always the same.
func (d *doc) stale(v, form val) bool {
	if !d.deref(d.form()["NeedAppearances"]).boolean() {
		return false
	}
	flags, _ := d.inherited(v, "Ff").integer()
	kind := string(d.inherited(v, "FT").name())
	if kind != "Btn" && kind != "Tx" && kind != "Ch" {
		return false
	}
	if _, ok := d.rect(d.deref(form).raw("BBox")); !ok {
		return true
	}
	if kind == "Btn" {
		empty := false
		d.whileDecoded(d.deref(form), func(data []byte, _ error) { empty = len(bytes.TrimSpace(data)) == 0 })
		return empty || d.indistinct(v)
	}
	if d.inherited(v, "V").isNull() {
		return false
	}
	if m := d.matrixOf(d.deref(form).raw("Matrix")); d.intOr(d.get(v, "MK"), "R", 0)/90&1 != 0 && m[1] == 0 {
		return true // it should be turned and is not
	}
	shown, codes, ok := d.shownText(d.deref(form))
	raw := string(d.textIn(d.inherited(v, "V")))
	if !ok || codes == withoutSpace(raw) && !strings.HasPrefix(raw, "\xfe\xff") {
		return false
	}
	want := d.text(d.inherited(v, "V"))
	switch {
	case kind == "Tx" && flags&fieldPassword != 0:
		want = strings.Repeat("*", utf8.RuneCountInString(want))
	case kind == "Ch" && flags&fieldCombo == 0:
		return shown == ""
	case kind == "Ch":
		_, _, want = d.options(v)
	}
	return shown != withoutSpace(want)
}

// indistinct reports whether the button v looks the same on and off.
func (d *doc) indistinct(v val) bool {
	states := d.get(d.get(v, "AP"), "N")
	off := d.deref(states.raw("Off"))
	if !d.isStream(off) {
		return false
	}
	for key, e := range states.entries() {
		if on := d.deref(e); string(key) != "Off" && d.isStream(on) {
			a, err := d.decoded(off, mostValues)
			b, _ := d.decoded(on, mostValues)
			same := err == nil && bytes.Equal(a, b) && bytes.Equal(asWritten(off.raw("Resources")), asWritten(on.raw("Resources")))
			pool.Put(a)
			pool.Put(b)
			return same
		}
	}
	return false
}

// asWritten returns the bytes of the input that v is read from.
func asWritten(v val) []byte { return v.buf()[v.i:skipValue(v.buf(), v.i)] }

func withoutSpace(s string) string { return strings.Join(strings.Fields(s), "") }

// shownText returns the text that a form shows, without spaces, and the codes it does
// that with. ok is false if not all of it can be told.
func (d *doc) shownText(form val) (text, codes string, ok bool) {
	b, err := d.decoded(form, mostValues)
	defer pool.Put(b)
	if tooLarge(err) {
		return "", "", false
	}
	var f *face
	var out []rune
	var raw []byte
	for o := (operators{b: b}); o.next(); {
		switch string(b[o.at:o.stop]) {
		case "Do":
			return "", "", false
		case "Tf":
			d.spend(1000)
			if o.args < 2 {
				return "", "", false
			}
			name := string(valueAt(b, o.prev).name())
			font := d.get(d.get(form, "Resources"), "Font").raw(name)
			if font.isNull() {
				font = d.get(d.deref(d.form()["DR"]), "Font").raw(name)
			}
			if d.deref(font).isDict() {
				f = d.face(font)
			} else {
				f = standardFace(name)
			}
		case "Tj", "TJ", "'", "\"":
			strs := valueAt(b, o.last)
			if f == nil || f.own || o.args == 0 {
				return "", "", false
			}
			add := func(s val) bool {
				t, known := f.decode(s.text())
				out, raw = append(out, t...), append(raw, s.text()...)
				return known
			}
			if !strs.isArray() {
				ok = add(strs)
			} else {
				for e := range strs.elems() {
					ok = add(e)
				}
			}
			if !ok {
				return "", "", false
			}
		}
	}
	return withoutSpace(string(out)), withoutSpace(string(raw)), true
}

// annotation reads v, and tells whether it is one that shows on the page.
func (d *doc) annotation(v val) (a annotation, ok bool) {
	a.v = d.deref(v)
	var rect val
	for key, e := range a.v.entries() {
		switch string(key) {
		case "Subtype":
			a.kind = string(d.deref(e).name())
		case "F":
			a.flags, _ = d.deref(e).integer()
		case "AP":
			a.ap = d.deref(e)
		case "AS":
			a.as = d.deref(e)
		case "OC":
			a.oc = e
		case "Rect":
			rect = e
		}
	}
	switch {
	case a.kind == "" || a.kind == "Popup" || a.flags&flagHidden != 0:
		return a, false
	case d.screen && a.flags&flagNoView != 0, !d.screen && a.flags&flagPrint == 0:
		return a, false
	case !a.oc.isNull() && !d.visible(a.oc):
		return a, false
	}
	a.rect, a.placed = d.rect(rect)
	return a, true
}

// appearance returns the normal appearance stream of a, and whether it comes with
// any at all.
func (d *doc) appearance(a *annotation) (form val, exists bool) {
	n := a.ap.raw("N")
	v := d.deref(n)
	if !v.isDict() {
		return val{}, false
	}
	if d.isStream(v) {
		return n, true
	}
	if !v.raw("BBox").isNull() {
		return val{}, false // a form that has lost its data
	}
	// One of several states is meant: the current one, or that of the field.
	state := a.as.name()
	value, up := d.get(a.v, "V"), a.v.raw("Parent")
	for i := 0; i < 32 && state == nil; i++ {
		if s := value.name(); s != nil && !v.raw(string(s)).isNull() {
			state = s
		}
		f := d.field(d.deref(up))
		if f == nil {
			break
		}
		value, up = d.deref(f["V"]), f["Parent"]
	}
	if state == nil {
		state = []byte("Off")
	}
	return v.raw(string(state)), true
}

// place returns the drawing of a's appearance ref, fitted into its rectangle
// (ISO 32000, 12.5.5).
func (d *doc) place(a *annotation, ref val, rotate int) (g drawing, ok bool) {
	form := d.deref(ref)
	box, ok := d.rect(form.raw("BBox"))
	if ref.ref() == 0 || !ok || !a.placed {
		return g, false
	}
	from := d.matrixOf(form.raw("Matrix")).bounds(box)
	sx, sy := 1.0, 1.0
	if from[2] > from[0] {
		sx = (a.rect[2] - a.rect[0]) / (from[2] - from[0])
	}
	if from[3] > from[1] {
		sy = (a.rect[3] - a.rect[1]) / (from[3] - from[1])
	}
	g = drawing{num: uint32(ref.ref()), m: matrix{sx, 0, 0, sy, a.rect[0] - from[0]*sx, a.rect[1] - from[1]*sy}}
	if a.flags&flagNoRotate != 0 && rotate != 0 {
		// It stays upright on the turned page, held at its upper left corner.
		turn := [4]matrix{{1, 0, 0, 1, 0, 0}, {0, 1, -1, 0, 0, 0}, {-1, 0, 0, -1, 0, 0}, {0, -1, 1, 0, 0, 0}}[rotate/90&3]
		x, y := a.rect[0], a.rect[3]
		g.m = g.m.then(matrix{1, 0, 0, 1, -x, -y}).then(turn).then(matrix{1, 0, 0, 1, x, y})
	}
	return g, true
}

// leave ends a path that was never painted, and a clip by the even-odd rule: MuPDF
// carries both over q and Q into the next form and clips it with them.
const leave = "0 0 m W n Q"

// overlay returns the content that draws the forms under names that start with prefix.
func overlay(all []drawing, prefix string) []byte {
	var b []byte
	for i, g := range all {
		b = append(b, "q "...)
		for _, f := range g.m {
			b = strconv.AppendFloat(b, math.Round(f*1e6)/1e6, 'f', -1, 64)
			b = append(b, ' ')
		}
		b = append(b, "cm /"...)
		b = append(b, prefix...)
		b = strconv.AppendInt(b, int64(i), 10)
		b = append(b, " Do "+leave+"\n"...)
	}
	return b
}

// freePrefix returns a prefix that no name in the dictionary v starts with.
func freePrefix(v val) string {
	n := 0
	for key := range v.entries() {
		if rest, ok := strings.CutPrefix(string(decodeName(key)), "Flat"); ok {
			n = max(n, 1+len(rest)-len(strings.TrimLeft(rest, "_")))
		}
	}
	return "Flat" + strings.Repeat("_", n)
}

// resourcesWith writes the resources res with the forms added.
func (w *walker) resourcesWith(res val, all []drawing, prefix string) {
	w.out = append(w.out, "<<"...)
	w.need = false
	var forms val
	for key, e := range w.d.deref(res).entries() {
		if string(key) == "XObject" {
			forms = e
			continue
		}
		if k, act := w.rule(kRes, key); act == keepKey {
			w.entry("/"+string(key), e, k)
		}
	}
	w.out = append(w.out, "/XObject<<"...)
	w.need = false
	for key, e := range w.d.deref(forms).entries() {
		w.entry("/"+string(key), e, kAny)
	}
	for i, g := range all {
		w.out = append(append(w.out, '/'), prefix...)
		w.out = strconv.AppendInt(w.out, int64(i), 10)
		w.need = true
		if g.extra {
			w.refer(g.num, kExtra)
		} else {
			w.refer(g.num, kForm)
		}
	}
	w.out = append(w.out, ">>>>"...)
	w.need = false
}
