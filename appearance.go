package flatten

import (
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// sketch is an appearance being drawn for an annotation that comes without one.
// Only what the page would lose otherwise is drawn: shapes, text, stamps, values of form
// fields, and one icon for all notes.
type sketch struct {
	d     *doc
	v     val // the annotation
	rect  [4]float64
	b     []byte     // content, in the coordinates of the page
	box   [4]float64 // what it covers
	state string     // graphics state that all of it is drawn in
	faces []*face
	lost  bool // some characters could not be shown
	known int  // bytes of b that the document has counted
}

// sketch draws what the annotation a says it looks like.
func (d *doc) sketch(a *annotation) *sketch {
	d.spend(5000)
	s := &sketch{d: d, v: a.v, rect: a.rect, box: a.rect}
	if !a.placed {
		s.box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	}
	switch a.kind {
	case "Line", "PolyLine", "Polygon":
		s.lines(a.kind)
	case "Ink":
		s.ink()
	case "Highlight", "Underline", "StrikeOut", "Squiggly":
		s.markup(a.kind)
	case "Text":
		s.note()
	}
	if a.placed {
		switch a.kind {
		case "Square", "Circle":
			s.shape(a.kind)
		case "FreeText":
			s.freeText()
		case "Stamp":
			s.stamp()
		case "Link":
			s.link()
		case "Widget":
			s.widget()
		}
	}
	return s
}

// finish makes the sketch a form. ok is false if nothing of it shows.
func (s *sketch) finish(w *walker) (g drawing, ok bool) {
	if len(s.b) == 0 || !(s.box[0] < s.box[2] && s.box[1] < s.box[3]) {
		return g, false
	}
	r := w.begin(0, kExtra)
	r.stream = true
	r.job = &job{d: w.d, raw: s.b}
	w.made += len(s.b)
	for i := range s.box {
		s.box[i] = math.Round(s.box[i]*1e3) / 1e3
	}
	w.out = append(w.out, "<</Type/XObject/Subtype/Form/BBox"...)
	w.out = appendRect(w.out, s.box)
	w.out = append(w.out, "/Resources<<"...)
	if s.state != "" {
		w.out = append(append(append(w.out, "/ExtGState<</G0<<"...), s.state...), ">>>>"...)
	}
	if len(s.faces) > 0 {
		w.out = append(w.out, "/Font<<"...)
		for i, f := range s.faces {
			name := "/F" + strconv.Itoa(i)
			if !f.font.isNull() {
				w.entry(name, f.font, kAny)
				continue
			}
			w.out = append(append(w.out, name...), "<</Type/Font/Subtype/Type1/BaseFont/"...)
			w.out = append(w.out, f.base...)
			switch {
			case len(f.extra) > 0:
				w.out = append(w.out, "/Encoding<</BaseEncoding/WinAnsiEncoding/Differences[1"...)
				for _, r := range f.extra {
					w.out = append(append(w.out, '/'), glyphName(r)...)
				}
				// Not every program knows how wide these letters are.
				w.out = append(w.out, "]>>/FirstChar 1/LastChar 255/Widths["...)
				for c := range uint16(255) {
					w.out = append(appendNumber(w.out, f.width(c+1)), ' ')
				}
				w.out[len(w.out)-1] = ']'
			case f.base != "ZapfDingbats":
				w.out = append(w.out, "/Encoding/WinAnsiEncoding"...)
			}
			w.out = append(w.out, ">>"...)
		}
		w.out = append(w.out, ">>"...)
	}
	w.out = append(w.out, ">>"...)
	w.finish(&r)
	w.extras = append(w.extras, r)
	return drawing{num: uint32(len(w.extras) - 1), extra: true, m: matrix{1, 0, 0, 1, 0, 0}}, true
}

func (s *sketch) op(name string, args ...float64) {
	for _, f := range args {
		s.b = append(appendNumber(s.b, math.Round(f*1e4)/1e4), ' ')
	}
	s.b = append(append(s.b, name...), '\n')
	if n := len(s.b) - s.known; n > 1<<16 { // or else it counts at the end
		s.d.spend(2 * n) // since there are two of it when it has to move
		s.known += n
	}
}

// cover makes sure that p is inside the box.
func (s *sketch) cover(p point) {
	s.box = [4]float64{min(s.box[0], p.x), min(s.box[1], p.y), max(s.box[2], p.x), max(s.box[3], p.y)}
}

// to adds a point to the path, with m or l.
func (s *sketch) to(op string, p point) {
	s.op(op, p.x, p.y)
	s.cover(p)
}

func (s *sketch) path(points ...point) {
	op := "m"
	for _, p := range points {
		s.to(op, p)
		op = "l"
	}
}

// grow makes room for lines of the given width around the points drawn so far.
func (s *sketch) grow(width float64) {
	s.box = [4]float64{s.box[0] - width, s.box[1] - width, s.box[2] + width, s.box[3] + width}
}

// ellipse adds the one inside r to the path.
func (s *sketch) ellipse(r [4]float64) {
	const k = 0.5523 // which makes four curves a circle
	x, y, a, b := (r[0]+r[2])/2, (r[1]+r[3])/2, (r[2]-r[0])/2, (r[3]-r[1])/2
	s.op("m", x+a, y)
	s.op("c", x+a, y+k*b, x+k*a, y+b, x, y+b)
	s.op("c", x-k*a, y+b, x-a, y+k*b, x-a, y)
	s.op("c", x-a, y-k*b, x-k*a, y-b, x, y-b)
	s.op("c", x+k*a, y-b, x+a, y-k*b, x+a, y)
	s.op("h")
}

type point struct{ x, y float64 }

func (p point) plus(q point, f float64) point { return point{p.x + q.x*f, p.y + q.y*f} }

// toward returns the vector of length 1 from p to q.
func (p point) toward(q point) point {
	n := math.Hypot(q.x-p.x, q.y-p.y)
	if n == 0 {
		return point{1, 0}
	}
	return point{(q.x - p.x) / n, (q.y - p.y) / n}
}

// turned returns p turned by a quarter to the left.
func (p point) turned() point { return point{-p.y, p.x} }

// mostValues is how many bytes of a text, numbers of a shape, or options of a field are read:
// more than a page has room for.
const mostValues = 1 << 18

// numbers returns those in the array v.
func (d *doc) numbers(v val) (all []float64) {
	for e := range d.deref(v).elems() {
		if len(all) == mostValues {
			break
		}
		f, _ := d.deref(e).number()
		all = append(all, max(-1e6, min(1e6, f)))
	}
	return all
}

func (d *doc) points(v val) (all []point) {
	n := d.numbers(v)
	for i := 0; i+1 < len(n); i += 2 {
		all = append(all, point{n[i], n[i+1]})
	}
	return all
}

// color sets the color that v gives. It returns false if that is none at all.
func (s *sketch) color(v val, stroke bool) bool {
	c := s.d.numbers(v)
	op := map[int]string{1: "g", 3: "rg", 4: "k"}[len(c)]
	if op == "" {
		return false
	}
	if stroke {
		op = map[string]string{"g": "G", "rg": "RG", "k": "K"}[op]
	}
	s.op(op, c...)
	return true
}

// stroke sets the color C of the annotation, black if there is none.
func (s *sketch) stroke() bool {
	c := s.d.get(s.v, "C")
	if !c.isArray() {
		s.op("G", 0)
		return true
	}
	return s.color(c, true)
}

// opacity sets how much the annotation hides of what is below it.
func (s *sketch) opacity(more string) {
	s.state = more
	if a, ok := s.d.get(s.v, "CA").number(); ok && a >= 0 && a < 1 {
		n := string(appendNumber(nil, a))
		s.state += "/CA " + n + "/ca " + n
	}
	if s.state != "" {
		s.b = append(s.b, "/G0 gs\n"...)
	}
}

// border is the line around an annotation.
type border struct {
	width float64
	style byte // S, D, B, I, or U as in a border style dictionary
	dash  []float64
}

func (d *doc) border(v val) border {
	b := border{width: 1, style: 'S'}
	if bs := d.get(v, "BS"); bs.isDict() {
		if f, ok := d.get(bs, "W").number(); ok {
			b.width = f
		}
		if n := d.get(bs, "S").name(); len(n) == 1 {
			b.style = n[0]
		}
		if b.dash = d.numbers(d.get(bs, "D")); len(b.dash) == 0 {
			b.dash = []float64{3}
		}
	} else if old := d.get(v, "Border"); old.isArray() {
		b.width, _ = d.deref(old.elem(2)).number()
		if b.dash = d.numbers(old.elem(3)); len(b.dash) > 0 {
			b.style = 'D'
		}
	}
	total := 0.0
	for _, f := range b.dash {
		if total += f; f < 0 {
			total = math.Inf(-1)
		}
	}
	if b.style == 'D' && !(total > 0) {
		b.style = 'S'
	}
	return b
}

// line sets the width and dashes of b.
func (s *sketch) line(b border) {
	s.op("w", b.width)
	if b.style == 'D' {
		s.b = append(s.b, '[')
		for _, f := range b.dash {
			s.b = append(appendNumber(s.b, f), ' ')
		}
		s.b = append(s.b, "]0 d\n"...)
	}
}

// markup draws the kinds that go with text, on each of its lines.
func (s *sketch) markup(kind string) {
	p := s.d.points(s.v.raw("QuadPoints"))
	if len(p) < 4 {
		r := s.rect
		p = []point{{r[0], r[3]}, {r[2], r[3]}, {r[0], r[1]}, {r[2], r[1]}}
	}
	if kind == "Highlight" {
		s.opacity("/BM/Multiply")
		if !s.color(s.d.get(s.v, "C"), false) {
			s.op("rg", 1, 1, 0)
		}
	} else if s.opacity(""); !s.stroke() {
		s.b = nil
		return
	}
	for ; len(p) >= 4; p = p[4:] {
		tl, tr, bl, br := p[0], p[1], p[2], p[3]
		if (tr.x-tl.x)*(br.x-bl.x)+(tr.y-tl.y)*(br.y-bl.y) < 0 {
			bl, br, tr, tl = p[0], p[1], p[2], p[3] // around the text, as the standard has it
		}
		if kind == "Highlight" {
			s.path(tl, tr, br, bl)
			s.op("f")
			continue
		}
		height, along := math.Hypot(tl.x-bl.x, tl.y-bl.y), point{br.x - bl.x, br.y - bl.y}
		up := point{tl.x - bl.x, tl.y - bl.y}
		s.op("w", 0.07*height)
		switch kind {
		case "Underline":
			s.path(bl.plus(up, 0.075), br.plus(up, 0.075))
		case "StrikeOut":
			s.path(bl.plus(up, 0.375), br.plus(up, 0.375))
		default:
			steps := max(2, min(4096, math.Round(math.Hypot(along.x, along.y)/(0.14*height+0.01))))
			s.to("m", bl.plus(up, 0.02))
			for i := 1.0; i <= steps; i++ {
				s.to("l", bl.plus(along, i/steps).plus(up, 0.02+0.12*math.Mod(i, 2)))
			}
		}
		s.op("S")
		s.grow(0.07 * height)
	}
}

// inner returns the rectangle of the shape, which can be smaller than the annotation's.
func (s *sketch) inner() [4]float64 {
	r := s.rect
	if n := s.d.numbers(s.v.raw("RD")); len(n) == 4 && n[0]+n[2] < r[2]-r[0] && n[1]+n[3] < r[3]-r[1] {
		r = [4]float64{r[0] + n[0], r[1] + n[1], r[2] - n[2], r[3] - n[3]}
	}
	return r
}

// shape draws a square or circle.
func (s *sketch) shape(kind string) {
	b := s.d.border(s.v)
	r := s.inner()
	w := max(0, min(b.width, r[2]-r[0], r[3]-r[1])) / 2
	r = [4]float64{r[0] + w, r[1] + w, r[2] - w, r[3] - w}
	s.opacity("")
	paint := ""
	if s.color(s.d.get(s.v, "IC"), false) {
		paint = "f"
	}
	if w > 0 && s.stroke() {
		s.line(b)
		paint = map[string]string{"": "S", "f": "B"}[paint]
	}
	if paint == "" {
		s.b = nil
		return
	}
	if kind == "Circle" {
		s.ellipse(r)
	} else {
		s.op("re", r[0], r[1], r[2]-r[0], r[3]-r[1])
	}
	s.op(paint)
}

// lines draws a line, or several that are connected.
func (s *sketch) lines(kind string) {
	d, v := s.d, s.v
	b := d.border(v)
	p := d.points(v.raw("Vertices"))
	if kind == "Line" {
		p = d.points(v.raw("L"))
	}
	if len(p) < 2 {
		return
	}
	s.opacity("")
	fill := s.color(d.get(v, "IC"), false)
	visible := (b.width > 0 || kind == "Line") && s.stroke()
	s.line(b)
	if kind == "Polygon" {
		if s.path(p...); fill && visible {
			s.op("b")
		} else if fill {
			s.op("f")
		} else if visible {
			s.op("s")
		} else {
			s.b = nil
		}
		s.grow(2 * b.width)
		return
	}
	if !visible {
		s.b = nil
		return
	}
	last := len(p) - 1
	if lead, _ := d.get(v, "LL").number(); kind == "Line" && lead != 0 {
		// The line is drawn beside the points, and connected to them.
		more, _ := d.get(v, "LLE").number()
		gap, _ := d.get(v, "LLO").number()
		side := p[0].toward(p[1]).turned()
		sign := math.Copysign(1, lead)
		for i := range 2 {
			s.path(p[i].plus(side, sign*gap), p[i].plus(side, sign*(gap+math.Abs(lead)+more)))
			p[i] = p[i].plus(side, sign*(gap+math.Abs(lead)))
		}
	}
	s.path(p...)
	s.op("S")
	if b.style == 'D' {
		s.op("[]0 d")
	}
	ends := d.get(v, "LE")
	s.ending(d.deref(ends.elem(0)), p[0], p[1].toward(p[0]), b.width, fill)
	s.ending(d.deref(ends.elem(1)), p[last], p[last-1].toward(p[last]), b.width, fill)
	s.grow(2 * b.width)
	if kind == "Line" && d.get(v, "Cap").boolean() {
		s.caption(d.text(d.get(v, "Contents")), p[0], p[1])
	}
}

// caption writes text in the middle above the line from p to q.
func (s *sketch) caption(text string, p, q point) {
	if text == "" {
		return
	}
	const size = 9
	codes, width := s.face("Helv", text).encode(text)
	dir := p.toward(q)
	if dir.x < 0 {
		dir = point{-dir.x, -dir.y}
	}
	up := dir.turned()
	at := point{(p.x + q.x) / 2, (p.y + q.y) / 2}.plus(dir, -width*size/2).plus(up, 3)
	if offset := s.d.numbers(s.d.get(s.v, "CO")); len(offset) == 2 {
		at = at.plus(dir, offset[0]).plus(up, offset[1])
	}
	s.b = append(s.b, "BT 0 g /F0 "...)
	s.op("Tf", size)
	s.op("Tm", dir.x, dir.y, -dir.y, dir.x, at.x, at.y)
	s.show(codes)
	s.op("ET")
	for _, end := range [...]point{at, at.plus(dir, width*size)} {
		s.cover(end.plus(up, -size))
		s.cover(end.plus(up, size))
	}
}

// ending draws what the line that arrives at p in the given direction ends with.
func (s *sketch) ending(style val, p, dir point, width float64, fill bool) {
	size := 3 * max(width, 1)
	side := dir.turned()
	open := false
	switch string(style.name()) {
	case "OpenArrow", "ROpenArrow":
		open = true
		fallthrough
	case "ClosedArrow", "RClosedArrow":
		if style.name()[0] == 'R' {
			dir = point{-dir.x, -dir.y}
		}
		back := p.plus(dir, -2.6*size)
		s.path(back.plus(side, 1.5*size), p, back.plus(side, -1.5*size))
	case "Butt":
		open = true
		s.path(p.plus(side, size), p.plus(side, -size))
	case "Slash":
		open = true
		lean := point{side.x*0.866 + dir.x*0.5, side.y*0.866 + dir.y*0.5}
		s.path(p.plus(lean, 1.5*size), p.plus(lean, -1.5*size))
	case "Diamond":
		s.path(p.plus(dir, size), p.plus(side, size), p.plus(dir, -size), p.plus(side, -size))
	case "Square":
		a, b := p.plus(dir, size), p.plus(dir, -size)
		s.path(a.plus(side, size), a.plus(side, -size), b.plus(side, -size), b.plus(side, size))
	case "Circle":
		s.ellipse([4]float64{p.x - size, p.y - size, p.x + size, p.y + size})
		s.cover(point{p.x - size, p.y - size})
		s.cover(point{p.x + size, p.y + size})
	default:
		return
	}
	switch {
	case open:
		s.op("S")
	case fill:
		s.op("b")
	default:
		s.op("s")
	}
}

// ink draws what was drawn by hand.
func (s *sketch) ink() {
	b := s.d.border(s.v)
	if s.opacity(""); b.width <= 0 || !s.stroke() {
		s.b = nil
		return
	}
	s.line(b)
	s.b = append(s.b, "1 J 1 j\n"...)
	for e := range s.d.get(s.v, "InkList").elems() {
		if p := s.d.points(e); len(p) == 1 {
			s.path(p[0], p[0])
		} else {
			s.path(p...)
		}
	}
	s.op("S")
	s.grow(b.width)
}

// link draws the border that a link can have.
func (s *sketch) link() {
	if b := s.d.border(s.v); b.width > 0 && s.stroke() {
		s.frame(b, s.rect, false)
	}
}

// frame strokes the border b on the inside of r.
func (s *sketch) frame(b border, r [4]float64, round bool) {
	w := b.width
	s.line(b)
	in := [4]float64{r[0] + w/2, r[1] + w/2, r[2] - w/2, r[3] - w/2}
	switch {
	case in[0] >= in[2] || in[1] >= in[3]:
		return
	case b.style == 'U':
		s.op("m", r[0], in[1])
		s.op("l", r[2], in[1])
	case round:
		s.ellipse(in)
	default:
		s.op("re", in[0], in[1], in[2]-in[0], in[3]-in[1])
	}
	s.op("S")
}

// style is what a default appearance string says about text.
type style struct {
	font  string
	size  float64 // 0 to choose one that fits
	color string  // operands
	op    string  // and their operator
	align int     // 0 left, 1 center, 2 right
}

func (d *doc) style(v val) style {
	t := style{color: "0 ", op: "g"}
	form := d.form()
	da := d.inherited(v, "DA")
	if da.isNull() {
		da = d.deref(form["DA"])
	}
	align, ok := d.inherited(v, "Q").integer()
	if !ok {
		align, _ = d.deref(form["Q"]).integer()
	}
	t.align = align
	b := d.textIn(da)
	for o := (operators{b: b}); o.next(); {
		switch op := string(b[o.at:o.stop]); {
		case op == "Tf" && o.args >= 2:
			t.font = string(valueAt(b, o.prev).name())
			size, _ := valueAt(b, o.last).number()
			t.size = min(math.Abs(size), 1e4)
		case op == "g" && o.args == 1, op == "rg" && o.args == 3, op == "k" && o.args == 4:
			t.color, t.op = string(b[o.start:o.at]), op
		}
	}
	return t
}

// inherited returns the value of key in the field v, or in the closest field above
// that has it.
func (d *doc) inherited(v val, key string) val {
	e, up := d.get(v, key), v.raw("Parent")
	for i := 0; i < 32 && e.isNull(); i++ {
		f := d.field(d.deref(up))
		if f == nil {
			break
		}
		e, up = d.deref(f[key]), f["Parent"]
	}
	return e
}

// form returns the entries of the document's form that matter to its fields.
func (d *doc) form() map[string]val { return d.field(d.deref(d.field(d.root)["AcroForm"])) }

// field returns the entries of v that matter to the fields below it. They are read once,
// since there can be thousands of those.
func (d *doc) field(v val) map[string]val {
	if !v.isDict() {
		return nil
	}
	if f, ok := d.fields.Load(&v.src.data[v.i]); ok {
		return f.(map[string]val)
	}
	f := make(map[string]val)
	for key, e := range v.entries() {
		switch key := string(decodeName(key)); key {
		case "AcroForm", "DA", "DR", "FT", "Ff", "I", "MaxLen", "NeedAppearances", "Opt", "Parent", "Q", "TI", "V":
			f[key] = e
		}
	}
	d.fields.Store(&v.src.data[v.i], f)
	d.hold(1000)
	return f
}

// face returns the font called name in the resources of the form or of the old
// appearance, or a standard one if there is none or it cannot show text.
func (s *sketch) face(name, text string) *face {
	d := s.d
	var f *face
	for _, res := range [...]val{d.deref(d.form()["DR"]), d.get(d.get(d.get(s.v, "AP"), "N"), "Resources")} {
		font := d.get(res, "Font").raw(name)
		if f == nil && d.deref(font).isDict() {
			f = d.face(font)
		}
	}
	if f == nil {
		f = standardFace(name)
	} else if !f.has(text) {
		f = standardFace(string(d.get(d.deref(f.font), "BaseFont").name()))
	}
	if f.font.isNull() {
		if f.add(text); len(f.extra) > 0 {
			d.hold(1500) // finish writes all widths for each
		}
	}
	s.lost = s.lost || !f.has(text)
	s.faces = append(s.faces, f)
	return f
}

func (s *sketch) show(codes []byte) {
	s.b = append(s.b, '<')
	s.b = hex.AppendEncode(s.b, codes)
	s.b = append(s.b, "> Tj\n"...)
}

// write shows text with its baseline starting at x, y.
func (s *sketch) write(codes []byte, x, y float64) {
	s.op("Tm", 1, 0, 0, 1, x, y)
	s.show(codes)
}

// begin starts a text object in the last face, clipped to r.
func (s *sketch) begin(t style, size float64, r [4]float64) {
	s.op("q")
	s.op("re", r[0], r[1], r[2]-r[0], r[3]-r[1])
	s.b = append(append(append(append(s.b, "W n BT\n"...), t.color...), t.op...), "\n/F"...)
	s.b = strconv.AppendInt(s.b, int64(len(s.faces)-1), 10)
	s.b = append(s.b, ' ')
	s.op("Tf", size)
}

func (s *sketch) end() { s.b = append(s.b, "ET Q\n"...) }

const (
	lineHeight = 1.15 // of the font size, for text of several lines
	ascent     = 0.93
	middle     = 0.36 // half the height of capitals
)

// single writes one line of text into the middle of r.
func (s *sketch) single(text string, t style, r [4]float64, pad float64) {
	f := s.face(t.font, text)
	codes, width := f.encode(text)
	size, room := t.size, r[2]-r[0]-2*pad
	if size == 0 {
		size = 0.7 * (r[3] - r[1])
		if width*size > room {
			size = room / width
		}
		size = max(4, size)
	}
	s.begin(t, size, r)
	s.write(codes, r[0]+pad+float64(t.align)/2*(room-width*size), (r[1]+r[3])/2-middle*size)
	s.end()
}

// several writes text into r from the top, broken into lines that fit. With shrink, the size is
// only the largest, and the last baseline is to be inside.
func (s *sketch) several(text string, t style, r [4]float64, pad float64, shrink bool) {
	f := s.face(t.font, text)
	size, room := t.size, r[2]-r[0]-2*pad
	last, height := ascent, r[3]-r[1]-pad
	if size == 0 {
		size, shrink = 12, true
		last, height = lineHeight, height-pad
	}
	for ; shrink && size > 4 && (float64(len(f.wrap(text, room/size))-1)*lineHeight+last)*size > height; size-- {
		s.d.spend(len(text))
	}
	s.begin(t, size, r)
	y := r[3] - pad - ascent*size
	for _, l := range f.wrap(text, room/size) {
		if y < r[1]-size {
			break
		}
		codes, width := f.encode(l)
		s.write(codes, r[0]+pad+float64(t.align)/2*(room-width*size), y)
		y -= lineHeight * size
	}
	s.end()
}

// comb writes each character of text into one of n cells of the same width.
func (s *sketch) comb(text string, t style, r [4]float64, n int) {
	f := s.face(t.font, text)
	cell := (r[2] - r[0]) / float64(n)
	size := t.size
	if size == 0 {
		size = max(4, min(0.7*(r[3]-r[1]), 1.2*cell))
	}
	s.begin(t, size, r)
	at := t.align * max(0, n-utf8.RuneCountInString(text)) / 2
	for _, c := range text {
		codes, width := f.encode(string(c))
		s.write(codes, r[0]+cell*(float64(at)+0.5)-width*size/2, (r[1]+r[3])/2-middle*size)
		at++
	}
	s.end()
}

func (s *sketch) freeText() {
	d, v := s.d, s.v
	b, t := d.border(v), d.style(v)
	line := t.color + strings.ToUpper(t.op) + "\n"
	for _, key := range [...]string{"DS", "RC"} { // the same text as XHTML and the style it starts with
		if _, css, ok := strings.Cut(d.text(d.get(v, key)), "color:#"); ok && len(css) >= 6 {
			if c, err := hex.DecodeString(css[:6]); err == nil {
				t.color, t.op = fmt.Sprintf("%.3f %.3f %.3f ", float64(c[0])/255, float64(c[1])/255, float64(c[2])/255), "rg"
			}
		}
	}
	r := s.inner()
	s.opacity("")
	if s.color(d.get(v, "C"), false) {
		s.op("re", r[0], r[1], r[2]-r[0], r[3]-r[1])
		s.op("f")
	}
	if intent := string(d.get(v, "IT").name()); b.width > 0 && !strings.EqualFold(intent, "FreeTextTypeWriter") {
		s.b = append(s.b, line...)
		if p := d.points(v.raw("CL")); len(p) >= 2 && intent == "FreeTextCallout" {
			s.line(b)
			s.path(p...)
			s.op("S")
			s.ending(d.get(v, "LE"), p[0], p[1].toward(p[0]), b.width, false)
			s.grow(b.width)
		}
		s.frame(b, r, false)
	}
	if t.size == 0 {
		t.size = 12
	}
	if text := d.text(d.get(v, "Contents")); text != "" {
		s.op("q")
		s.several(text, t, s.upright(d.intOr(v, "Rotate", 0), r), max(b.width, 1)+1, true)
		s.op("Q")
	}
}

// upright turns the coordinates counterclockwise by so many degrees and returns what
// r is in them, with its lower left corner at the origin.
func (s *sketch) upright(degrees int, r [4]float64) [4]float64 {
	turn := degrees / 90 & 3
	m := [4]matrix{
		{1, 0, 0, 1, r[0], r[1]}, {0, 1, -1, 0, r[2], r[1]}, {-1, 0, 0, -1, r[2], r[3]}, {0, -1, 1, 0, r[0], r[3]},
	}[turn]
	s.op("cm", m[:]...)
	if turn&1 != 0 {
		return [4]float64{0, 0, r[3] - r[1], r[2] - r[0]}
	}
	return [4]float64{0, 0, r[2] - r[0], r[3] - r[1]}
}

// note draws a sheet with writing. Only its place comes from the rectangle, which can be empty.
func (s *sketch) note() {
	p := s.d.points(s.v.raw("Rect"))
	if len(p) != 2 {
		return
	}
	x, y := min(p[0].x, p[1].x), max(p[0].y, p[1].y)
	s.opacity("")
	if !s.color(s.d.get(s.v, "C"), false) {
		s.op("rg", 1, 0.8, 0)
	}
	s.op("re", x+3, y-19, 14, 18)
	s.op("B")
	for i := range 4 {
		s.path(point{x + 6, y - 5 - 3.5*float64(i)}, point{x + 14, y - 5 - 3.5*float64(i)})
	}
	s.op("S")
	s.box = [4]float64{x, y - 20, x + 20, y}
}

// stamp draws the name of a rubber stamp in a frame.
func (s *sketch) stamp() {
	name := string(s.d.get(s.v, "Name").name())
	if name == "" || len(name) > mostValues {
		name = "Draft"
	}
	for _, group := range [...]string{"#D", "SB", "SH"} { // of the ones that come with Acrobat
		if rest, ok := strings.CutPrefix(name, group); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			name = rest
			break
		}
	}
	var text []rune
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(text[len(text)-1]) {
			text = append(text, ' ')
		}
		text = append(text, r)
	}
	s.opacity("")
	t := style{font: "HeBo", color: "0.7 0 0 ", op: "rg", align: 1}
	if c := s.d.numbers(s.v.raw("C")); len(c) == 3 {
		t.color = fmt.Sprintf("%.3f %.3f %.3f ", c[0], c[1], c[2])
	}
	s.b = append(append(s.b, t.color...), "RG\n"...)
	b := border{width: 0.05 * min(s.rect[2]-s.rect[0], s.rect[3]-s.rect[1])}
	s.frame(b, s.rect, false)
	s.single(strings.ToUpper(string(text)), t, s.rect, 3*b.width)
}

// Field flags.
const (
	fieldMultiline   = 1 << 12
	fieldPassword    = 1 << 13
	fieldRadio       = 1 << 15
	fieldPushbutton  = 1 << 16
	fieldCombo       = 1 << 17
	fieldMultiSelect = 1 << 21
	fieldComb        = 1 << 24
)

// widget draws a form field with its value.
func (s *sketch) widget() {
	d, v := s.d, s.v
	mk := d.get(v, "MK")
	r := s.upright(d.intOr(mk, "R", 0), s.rect)
	width, height := r[2], r[3]
	empty := len(s.b)

	kind := string(d.inherited(v, "FT").name())
	flags, _ := d.inherited(v, "Ff").integer()
	caption := d.text(d.get(mk, "CA"))
	toggle := kind == "Btn" && flags&fieldPushbutton == 0
	if toggle && caption == "" {
		if caption = "4"; flags&fieldRadio != 0 {
			caption = "l"
		}
	}
	round := toggle && flags&fieldRadio != 0 && caption == "l"
	b := d.border(v)
	b.width = max(0, min(b.width, width/2, height/2))
	if s.color(d.get(mk, "BG"), false) {
		if round {
			s.ellipse(r)
		} else {
			s.op("re", 0, 0, width, height)
		}
		s.op("f")
	}
	if b.width > 0 && (b.style == 'B' || b.style == 'I') && !round {
		s.bevel(b, width, height)
	}
	if b.width > 0 && s.color(d.get(mk, "BC"), true) {
		s.frame(b, r, round)
	}
	in := b.width
	if b.style == 'B' || b.style == 'I' {
		in *= 2
	}
	r = [4]float64{in, in, width - in, height - in}
	if r[0] < r[2] && r[1] < r[3] {
		switch t := d.style(v); kind {
		case "Tx":
			s.value(d.text(d.inherited(v, "V")), t, r, flags)
		case "Ch":
			s.choice(t, r, flags)
		case "Btn":
			if !toggle {
				if t.align = 1; caption != "" {
					s.single(caption, t, r, 1)
				}
			} else if s.checked() {
				s.mark(caption[0], t, r)
			}
		}
	}
	if len(s.b) == empty {
		s.b = nil
	}
}

// bevel draws the inner edges that make a field look raised or sunken.
func (s *sketch) bevel(b border, width, height float64) {
	o, i := b.width, 2*b.width
	light, dark := 1.0, 0.5
	if b.style == 'I' {
		light, dark = 0.5, 0.75
	}
	s.op("g", light)
	s.path(point{o, o}, point{o, height - o}, point{width - o, height - o}, point{width - i, height - i}, point{i, height - i}, point{i, i})
	s.op("f")
	s.op("g", dark)
	s.path(point{width - o, height - o}, point{width - o, o}, point{o, o}, point{i, i}, point{width - i, i}, point{width - i, height - i})
	s.op("f")
	s.box = s.rect
}

// text returns what the text string or text stream v holds.
func (d *doc) text(v val) (s string) {
	if v.isDict() {
		b, _ := d.decoded(v, mostValues)
		s = decodeText(b)
		pool.Put(b)
	} else {
		b := d.textIn(v)
		s = decodeText(b[:min(len(b), mostValues)])
	}
	d.spend(64 + len(s)) // which a list can have for each byte
	return s
}

func (s *sketch) value(text string, t style, r [4]float64, flags int) {
	if text == "" {
		return
	}
	if flags&fieldPassword != 0 {
		text = string(slices.Repeat([]byte("*"), utf8.RuneCountInString(text)))
	}
	cells, _ := s.d.inherited(s.v, "MaxLen").integer()
	switch {
	case flags&fieldMultiline != 0:
		s.several(text, t, r, max(r[0], 1), false)
	case flags&fieldComb != 0 && cells > 0:
		s.comb(text, t, r, min(cells, 1<<16))
	default:
		s.single(text, t, r, max(r[0], 1))
	}
}

// options returns what the choice field v offers, which of it is chosen, in order, and the
// text of the choice.
func (d *doc) options(v val) (items []string, marked []int, text string) {
	chosen := make(map[string]bool)
	value := d.inherited(v, "V")
	text = d.text(value)
	if value.isArray() {
		for e := range value.elems() {
			if len(chosen) == mostValues {
				break
			}
			chosen[d.text(d.deref(e))] = true
		}
	} else {
		chosen[text] = true
	}
	for e := range d.inherited(v, "Opt").elems() {
		if len(items) == mostValues {
			break
		}
		e = d.deref(e)
		export, shown := e, e
		if e.isArray() {
			export, shown = d.deref(e.elem(0)), d.deref(e.elem(1))
		}
		if chosen[d.text(export)] {
			marked = append(marked, len(items))
		}
		items = append(items, d.text(shown))
	}
	var index []int
	seen := make([]bool, len(marked))
	for e := range d.inherited(v, "I").elems() {
		i, ok := d.deref(e).integer()
		if at, chosen := slices.BinarySearch(marked, i); ok && chosen && !seen[at] {
			seen[at] = true
			index = append(index, i) // which tells apart those with the same value
		}
	}
	if len(index) > 0 {
		marked = index
	}
	if flags, _ := d.inherited(v, "Ff").integer(); flags&fieldMultiSelect == 0 && len(marked) > 1 {
		marked = marked[:1]
	}
	if len(marked) > 0 {
		text = items[marked[0]]
	}
	slices.Sort(marked)
	return items, marked, text
}

// choice draws a combo box, or a list box with its selection.
func (s *sketch) choice(t style, r [4]float64, flags int) {
	d := s.d
	items, marked, text := d.options(s.v)
	if flags&fieldCombo != 0 {
		s.value(text, t, r, 0)
		return
	}
	top, _ := d.inherited(s.v, "TI").integer()
	if t.size == 0 {
		t.size = 12
	}
	y := r[3]
	step := lineHeight * t.size
	for i := max(0, top); i < len(items) && y > r[1]; i++ {
		line := [4]float64{r[0], max(r[1], y-step), r[2], y}
		if _, chosen := slices.BinarySearch(marked, i); chosen {
			s.op("rg", 0.6, 0.757, 0.855)
			s.op("re", line[0], line[1], line[2]-line[0], line[3]-line[1])
			s.op("f")
		}
		if items[i] != "" {
			f := s.face(t.font, items[i])
			codes, width := f.encode(items[i])
			s.begin(t, t.size, line)
			s.write(codes, r[0]+2+float64(t.align)/2*(r[2]-r[0]-4-width*t.size), y-ascent*t.size)
			s.end()
		}
		y -= step
	}
}

// checked reports whether the check box or radio button is on.
func (s *sketch) checked() bool {
	state := s.d.get(s.v, "AS").name()
	if state == nil {
		state = s.d.inherited(s.v, "V").name()
		if n := s.d.get(s.d.get(s.v, "AP"), "N"); n.isDict() && n.raw(string(state)).isNull() {
			return false // another button of the group has this state
		}
	}
	return state != nil && string(state) != "Off"
}

// mark draws a character of ZapfDingbats in the middle of r.
func (s *sketch) mark(c byte, t style, r [4]float64) {
	width, ok := map[byte]float64{'4': 0.755, '8': 0.76, 'l': 0.791, 'u': 0.788, 'n': 0.761, 'H': 0.816}[c]
	if !ok {
		width = 0.788
	}
	size := t.size
	if size == 0 {
		size = min(r[2]-r[0], r[3]-r[1])
	}
	s.faces = append(s.faces, &face{base: "ZapfDingbats"})
	s.begin(t, size, r)
	s.write([]byte{c}, (r[0]+r[2]-width*size)/2, (r[1]+r[3])/2-0.346*size)
	s.end()
}
