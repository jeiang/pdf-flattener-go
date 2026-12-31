package flatten

import (
	"math"
	"strconv"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// page is a leaf of the page tree and the node it inherits from.
type page struct {
	num  uint32 // its object, 0 for one that is written inside the node's Kids
	node int32
	at   int // where it is there
	keys [pageKeys]uint32
}

// The entries of a page's dictionary that matter. keys holds the positions of their values
// from its start on, 0 for those that are absent.
const (
	keyResources = iota
	keyMediaBox
	keyCropBox
	keyRotate
	keyContents
	keyGroup
	keyUserUnit
	keyAnnots
	keyIntents
	pageKeys
)

// find notes where the entries of v are that matter for a page, and returns its Kids.
func (p *page) find(v val) (kids val) {
	p.keys = [pageKeys]uint32{}
	for key, e := range v.entries() {
		at := uint32(e.i - v.i)
		switch string(key) {
		case "Kids":
			kids = e
		case "Resources":
			p.keys[keyResources] = at
		case "MediaBox":
			p.keys[keyMediaBox] = at
		case "CropBox":
			p.keys[keyCropBox] = at
		case "Rotate":
			p.keys[keyRotate] = at
		case "Contents":
			p.keys[keyContents] = at
		case "Group":
			p.keys[keyGroup] = at
		case "UserUnit":
			p.keys[keyUserUnit] = at
		case "Annots":
			p.keys[keyAnnots] = at
		case "OutputIntents":
			p.keys[keyIntents] = at
		}
	}
	return kids
}

// entry returns an entry of the page's dictionary v.
func (p *page) entry(v val, key int) val {
	if p.keys[key] == 0 {
		return val{}
	}
	return v.at(v.i + int(p.keys[key]))
}

// node holds the attributes a page tree node hands down.
type node struct {
	self  uint32 // its object, 0 for one that is written inside its parent's Kids
	up    int32  // its parent
	again bool   // it was in the tree before
	kids  val
	num   uint32 // object that holds a direct Resources, else 0
	res   val
	media val
	crop  val
	rot   val
}

// maxAgain bounds what nodes that are in the tree more than once can add to it.
const maxAgain = 1 << 16

// collectPages lists the pages in order. Damaged branches are passed over. Nodes that are in
// the tree more than once count again until there are as many pages as it says.
func (d *doc) collectPages() ([]page, []node) {
	root := d.get(d.root, "Pages")
	if !root.isDict() {
		return nil, nil
	}
	var (
		pages []page
		nodes = []node{{}}
		stack []page // or nodes
		seen  = make(map[uint32]bool)
		left  = maxAgain
		count = d.intOr(root, "Count", 0)
	)
	expand := func(v val, num uint32, parent int32, kids val, again bool) {
		n := nodes[parent]
		n.self, n.up, n.again, n.kids = num, parent, again, kids
		for key, e := range v.entries() {
			switch string(key) {
			case "Resources":
				n.res, n.num = e, 0
				if e.ref() == 0 {
					n.num = num
				}
			case "MediaBox":
				n.media = e
			case "CropBox":
				n.crop = e
			case "Rotate":
				n.rot = e
			}
		}
		nodes = append(nodes, n)
		d.hold(300)
		at := len(stack)
		for kid := range kids.elems() {
			if num := kid.ref(); num != 0 || kid.isDict() {
				stack = append(stack, page{num: uint32(num), node: int32(len(nodes) - 1), at: kid.i})
				d.hold(100)
			}
			if len(pages)+len(stack) > maxObject {
				panic(ErrTooLarge)
			}
		}
		if again {
			left -= len(stack) - at
		}
		for i, j := at, len(stack)-1; i < j; i, j = i+1, j-1 {
			stack[i], stack[j] = stack[j], stack[i]
		}
	}
	// inside reports whether a node is below itself.
	inside := func(p page) bool {
		for n := p.node; n > 0; n = nodes[n].up {
			if left--; nodes[n].self == p.num {
				return true
			}
		}
		return false
	}
	rootNum := uint32(d.root.raw("Pages").ref())
	seen[rootNum] = true
	only := page{num: rootNum}
	if kids := d.deref(only.find(root)); kids.isArray() {
		expand(root, rootNum, 0, kids, false)
	} else {
		pages = append(pages, only)
	}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v := d.pageDict(&it, nodes)
		if !v.isDict() {
			d.lacking = true
			continue
		}
		again := nodes[it.node].again
		if kids := d.deref(it.find(v)); kids.isArray() {
			if it.num != 0 {
				again = seen[it.num]
				seen[it.num] = true
			}
			if !again || len(pages) < count && left > 0 && !inside(it) {
				expand(v, it.num, it.node, kids, again)
			}
			continue
		}
		if again && len(pages) >= count {
			continue
		}
		pages = append(pages, it)
	}
	return pages, nodes
}

// hidesPages reports whether a table made from the objects themselves leads to more than n pages.
func (d *doc) hidesPages(n int, password string) bool {
	r := newDoc(d.data, d.limit)
	r.screen = d.screen
	defer r.release()
	if r.rebuild(password) != nil {
		return false
	}
	pages, _ := r.collectPages()
	return len(pages) > n
}

func (d *doc) pageDict(p *page, nodes []node) val {
	if p.num == 0 {
		return nodes[p.node].kids.at(p.at)
	}
	return d.object(int(p.num))
}

// loosePages lists every page object in the file, for documents whose tree is unusable.
func (d *doc) loosePages() []page {
	var pages []page
	for num := range d.xref {
		if v := d.object(num); v.isDict() && string(d.get(v, "Type").name()) == "Page" {
			p := page{num: uint32(num)}
			p.find(v)
			pages = append(pages, p)
		}
	}
	return pages
}

// rect reads four numbers and orders them as lower left and upper right corners.
func (d *doc) rect(v val) (r [4]float64, ok bool) {
	n := 0
	for e := range d.deref(v).elems() {
		f, ok := d.deref(e).number()
		if !ok || n == 4 || math.Abs(f) > 1e9 {
			return r, false
		}
		r[n] = f
		n++
	}
	if n != 4 {
		return r, false
	}
	if r[0] > r[2] {
		r[0], r[2] = r[2], r[0]
	}
	if r[1] > r[3] {
		r[1], r[3] = r[3], r[1]
	}
	return r, r[2] > r[0] && r[3] > r[1]
}

func appendNumber(b []byte, f float64) []byte {
	if f == math.Trunc(f) && math.Abs(f) < 1<<52 {
		return strconv.AppendInt(b, int64(f), 10)
	}
	return strconv.AppendFloat(b, f, 'f', -1, 64)
}

func appendRect(b []byte, r [4]float64) []byte {
	for i, f := range r {
		if i == 0 {
			b = append(b, '[')
		} else {
			b = append(b, ' ')
		}
		b = appendNumber(b, f)
	}
	return append(b, ']')
}

var letter = [4]float64{0, 0, 612, 792} // what viewers assume for a page without a size

// page writes the record of one page: only what determines its appearance.
func (w *walker) page(p *page, nodes []node) rec {
	d := w.d
	v := d.pageDict(p, nodes)
	var a node
	if len(nodes) > 0 {
		a = nodes[p.node]
	}
	if e := p.entry(v, keyResources); e.src != nil {
		a.res, a.num = e, 0
	}
	if e := p.entry(v, keyMediaBox); e.src != nil {
		a.media = e
	}
	if e := p.entry(v, keyCropBox); e.src != nil {
		a.crop = e
	}
	if e := p.entry(v, keyRotate); e.src != nil {
		a.rot = e
	}
	contents, annots := p.entry(v, keyContents), p.entry(v, keyAnnots)
	rotate, _ := d.deref(a.rot).integer()
	if rotate = (rotate%360 + 360) % 360; rotate%90 != 0 {
		rotate = 0
	}
	extras := uint32(len(w.extras))
	forms := w.annotations(annots, rotate)
	hidden := d.hiddenProperties(a.res)
	var body settled
	if len(forms) > 0 || hidden != nil {
		d.attempt(0, func(limit int) bool {
			data, whole, ok := d.pageContent(contents, limit)
			defer pool.Put(data)
			if ok {
				if body = settle(data, hidden, "q\n"); !whole && body.data == nil {
					body.data = append([]byte("q\n"), data...) // some programs read nothing behind the damage
				}
			} else if limit == d.limit {
				d.kept.Add(1)
			}
			return ok
		})
	}

	r := w.begin(p.num, kAny)
	r.extra0 = extras
	w.key = v.key
	w.out = append(w.out, "<</Type/Page/Parent 2 0 R/MediaBox"...)
	media, ok := d.rect(a.media)
	if !ok {
		media = letter
	}
	w.out = appendRect(w.out, media)
	if crop, ok := d.rect(a.crop); ok {
		crop = [4]float64{max(crop[0], media[0]), max(crop[1], media[1]), min(crop[2], media[2]), min(crop[3], media[3])}
		if crop != media && crop[0] < crop[2] && crop[1] < crop[3] {
			w.out = append(w.out, "/CropBox"...)
			w.out = appendRect(w.out, crop)
		}
	}
	if rotate != 0 {
		w.out = append(w.out, "/Rotate "...)
		w.out = strconv.AppendInt(w.out, int64(rotate), 10)
	}
	if u, ok := d.deref(p.entry(v, keyUserUnit)).number(); ok && u > 0 && u != 1 {
		w.out = append(w.out, "/UserUnit "...)
		w.out = appendNumber(w.out, u)
	}
	if group := p.entry(v, keyGroup); d.deref(group).isDict() {
		w.entry("/Group", group, kAny)
	}
	w.intents(p.entry(v, keyIntents))
	prefix := ""
	switch {
	case len(forms) > 0:
		prefix = freePrefix(d.get(d.deref(a.res), "XObject"))
		d.spend(2 * len(forms) * len(prefix)) // which can be a long one
		w.out = append(w.out, "/Resources"...)
		w.resourcesWith(a.res, forms, prefix)
	case !d.deref(a.res).isDict():
		w.out = append(w.out, "/Resources<<>>"...)
	case a.num != 0:
		w.out = append(w.out, "/Resources"...)
		w.need = true
		w.refer(a.num, kNodeRes)
	default:
		w.entry("/Resources", a.res, kRes)
	}
	w.out = append(w.out, "/Contents["...)
	w.need = false
	switch {
	case body.data != nil:
		w.content(append(body.data, w.ending(body, forms, prefix)...))
	case len(forms) > 0:
		w.content([]byte("q\n"))
		w.contentRefs(contents)
		w.content(w.ending(body, forms, prefix))
	default:
		w.contentRefs(contents)
	}
	w.out = append(w.out, "]>>"...)
	w.finish(&r)
	return r
}

// ending returns the content that follows b and draws the forms.
func (w *walker) ending(b settled, forms []drawing, prefix string) []byte {
	end := []byte("\n")
	if b.text {
		end = append(end, "ET "...)
	}
	end = append(end, leave...)
	for range b.open {
		end = append(end, " Q"...)
	}
	return append(append(end, '\n'), overlay(forms, prefix)...)
}

// content writes a reference to a new stream that holds b.
func (w *walker) content(b []byte) {
	w.extra(&job{d: w.d, raw: b, tail: []byte("<<")})
}

// contentRefs writes references to the content streams of a page. Some programs show nothing of
// it if there is anything else in the list.
func (w *walker) contentRefs(v val) {
	add := func(e val) {
		if num := e.ref(); num != 0 && w.d.isStream(w.d.deref(e)) {
			w.refer(uint32(num), kAny)
		}
	}
	list := w.d.deref(v)
	if !list.isArray() {
		add(v)
	}
	for e := range list.elems() {
		add(e)
	}
}

// pageContent returns the decoded content streams of a page as one in a pooled buffer. whole is
// false if one is damaged, and ok if that is not less than limit bytes.
func (d *doc) pageContent(v val, limit int) (all []byte, whole, ok bool) {
	whole, ok = true, true
	add := func(e val) {
		if s := d.deref(e); ok && s.isDict() {
			data, err := d.decoded(s, limit)
			ok = !tooLarge(err) && len(all)+len(data) < limit
			whole = whole && (err == nil || data == nil)
			if ok && all == nil {
				all, data = data, nil
			} else if ok {
				all = append(pool.More(all, len(data)+1), data...)
			}
			all = append(pool.More(all, 1), '\n')
			pool.Put(data)
		}
	}
	list := d.deref(v)
	if !list.isArray() {
		add(v)
	}
	for e := range list.elems() {
		add(e)
	}
	return all, whole, ok
}

// catalog writes the record of the document's root.
func (w *walker) catalog() rec {
	r := w.begin(0, kAny)
	w.out = append(w.out, "<</Type/Catalog/Pages 2 0 R"...)
	w.intents(w.d.root.raw("OutputIntents"))
	w.out = append(w.out, ">>"...)
	w.finish(&r)
	return r
}

// intents writes the output intents of list that come with a profile, which is
// what gives device colors their meaning.
func (w *walker) intents(list val) {
	start := len(w.out)
	for e := range w.d.deref(list).elems() {
		e = w.d.deref(e)
		profile := e.raw("DestOutputProfile")
		if !w.d.deref(profile).isDict() || e.raw("S").isNull() {
			continue
		}
		if len(w.out) == start {
			w.out = append(w.out, "/OutputIntents["...)
		}
		w.out = append(w.out, "<</Type/OutputIntent"...)
		w.entry("/S", e.raw("S"), kAny)
		w.entry("/OutputConditionIdentifier", e.raw("OutputConditionIdentifier"), kAny)
		w.entry("/DestOutputProfile", profile, kAny)
		w.out = append(w.out, ">>"...)
	}
	if len(w.out) > start {
		w.out = append(w.out, ']')
	}
	w.need = false
}
