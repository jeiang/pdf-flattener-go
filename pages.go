package flatten

import (
	"math"
	"strconv"
)

// page is a leaf of the page tree and the node it inherits from.
type page struct {
	num  uint32
	node int32
}

// node holds the attributes a page tree node hands down.
type node struct {
	num   uint32 // object that holds a direct Resources, else 0
	res   val
	media val
	crop  val
	rot   val
}

// collectPages lists the pages in order. Damaged branches are passed over.
func (d *doc) collectPages() ([]page, []node) {
	root := d.get(d.root, "Pages")
	if !root.isDict() {
		return nil, nil
	}
	type item struct {
		num    uint32
		parent int32
	}
	var (
		pages []page
		nodes = []node{{}}
		stack []item
		seen  = make(map[uint32]bool)
	)
	expand := func(v val, num uint32, parent int32, kids val) {
		n := nodes[parent]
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
		at := len(stack)
		for kid := range kids.elems() {
			if num := kid.ref(); num != 0 {
				stack = append(stack, item{uint32(num), int32(len(nodes) - 1)})
			}
		}
		for i, j := at, len(stack)-1; i < j; i, j = i+1, j-1 {
			stack[i], stack[j] = stack[j], stack[i]
		}
	}
	rootNum := uint32(d.root.raw("Pages").ref())
	seen[rootNum] = true
	if kids := d.get(root, "Kids"); kids.isArray() {
		expand(root, rootNum, 0, kids)
	} else {
		pages = append(pages, page{num: rootNum})
	}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v := d.object(int(it.num))
		if !v.isDict() {
			continue
		}
		if kids := d.get(v, "Kids"); kids.isArray() {
			if !seen[it.num] {
				seen[it.num] = true
				expand(v, it.num, it.parent, kids)
			}
			continue
		}
		pages = append(pages, page{it.num, it.parent})
	}
	return pages, nodes
}

// loosePages lists every page object in the file, for documents whose tree is unusable.
func (d *doc) loosePages() []page {
	var pages []page
	for num := range d.xref {
		if v := d.object(num); v.isDict() && string(d.get(v, "Type").name()) == "Page" {
			pages = append(pages, page{num: uint32(num)})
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
func (w *walker) page(p page, nodes []node) rec {
	d := w.d
	v := d.object(int(p.num))
	var a node
	if len(nodes) > 0 {
		a = nodes[p.node]
	}
	var contents, group, unit val
	for key, e := range v.entries() {
		switch string(key) {
		case "Resources":
			a.res, a.num = e, 0
		case "MediaBox":
			a.media = e
		case "CropBox":
			a.crop = e
		case "Rotate":
			a.rot = e
		case "Contents":
			contents = e
		case "Group":
			group = e
		case "UserUnit":
			unit = e
		}
	}
	r := w.begin(p.num, kAny)
	w.num, w.gen = v.num, v.gen
	w.out = append(w.out, "<</Type/Page/Parent 2 0 R/MediaBox"...)
	media, ok := d.rect(a.media)
	if !ok {
		media = letter
	}
	w.out = appendRect(w.out, media)
	if crop, ok := d.rect(a.crop); ok && crop != media {
		w.out = append(w.out, "/CropBox"...)
		w.out = appendRect(w.out, crop)
	}
	if rot, ok := d.deref(a.rot).integer(); ok && rot%360 != 0 && rot%90 == 0 {
		w.out = append(w.out, "/Rotate "...)
		w.out = strconv.AppendInt(w.out, int64((rot%360+360)%360), 10)
	}
	if u, ok := d.deref(unit).number(); ok && u > 0 && u != 1 {
		w.out = append(w.out, "/UserUnit "...)
		w.out = appendNumber(w.out, u)
	}
	if d.deref(group).isDict() {
		w.out = append(w.out, "/Group"...)
		w.need = true
		w.value(group.b, group.i, kAny, 1)
	}
	w.out = append(w.out, "/Resources"...)
	w.need = true
	switch {
	case !d.deref(a.res).isDict():
		w.out = append(w.out, "<<>>"...)
	case a.num != 0:
		w.refer(a.num, kNodeRes)
	default:
		w.num, w.gen = a.res.num, a.res.gen
		w.value(a.res.b, a.res.i, kRes, 1)
	}
	w.contents(contents)
	w.out = append(w.out, ">>"...)
	w.finish(&r)
	return r
}

// contents writes the page's content streams.
func (w *walker) contents(v val) {
	if !w.d.deref(v).isArray() {
		if num := v.ref(); num != 0 && w.d.exists(num) {
			w.out = append(w.out, "/Contents"...)
			w.need = true
			w.refer(uint32(num), kAny)
		}
		return
	}
	w.out = append(w.out, "/Contents["...)
	w.need = false
	for e := range w.d.deref(v).elems() {
		if num := e.ref(); num != 0 && w.d.exists(num) {
			w.refer(uint32(num), kAny)
		}
	}
	w.out = append(w.out, ']')
	w.need = false
}

func (d *doc) exists(num int) bool {
	return num < len(d.xref) && d.xref[num].kind() >= entryOffset
}
