package flatten

// loadLayers settles which optional content groups are hidden (ISO 32000, 8.11):
// by the default configuration, then by what applies when the document is printed,
// or shown on a screen.
func (d *doc) loadLayers() {
	d.off = nil
	all := d.get(d.root, "OCProperties")
	config := d.get(all, "D")
	if !config.isDict() {
		return
	}
	off := make(map[uint32]bool)
	set := func(groups val, hide bool) {
		for g := range groups.elems() {
			if hide {
				off[uint32(g.ref())] = true
			} else {
				delete(off, uint32(g.ref()))
			}
		}
	}
	if string(d.get(config, "BaseState").name()) == "OFF" {
		set(d.get(all, "OCGs"), true)
		set(d.get(config, "ON"), false)
	}
	set(d.get(config, "OFF"), true)
	event := "Print"
	if d.screen {
		event = "View"
	}
	for e := range d.get(config, "AS").elems() {
		as := d.deref(e)
		if string(d.get(as, "Event").name()) != event {
			continue
		}
		for g := range d.get(as, "OCGs").elems() {
			usage := d.get(d.deref(g), "Usage")
			said, hide := false, false
			for c := range d.get(as, "Category").elems() {
				category := string(d.deref(c).name())
				switch string(d.get(d.get(usage, category), category+"State").name()) {
				case "OFF":
					said, hide = true, true
				case "ON":
					said = true
				}
			}
			if said {
				if delete(off, uint32(g.ref())); hide {
					off[uint32(g.ref())] = true
				}
			}
		}
	}
	delete(off, 0)
	if len(off) > 0 {
		d.off = off
	}
}

// visible tells whether content that belongs to v, a group or a membership
// dictionary, is shown.
func (d *doc) visible(v val) bool {
	if d.off == nil {
		return true
	}
	if d.off[uint32(v.ref())] {
		return false
	}
	m := d.deref(v)
	if string(d.get(m, "Type").name()) != "OCMD" {
		return true
	}
	if e := d.get(m, "VE"); e.isArray() {
		return d.express(e, 0)
	}
	groups := m.raw("OCGs")
	on, hidden := 0, 0
	count := func(g val) {
		switch {
		case d.off[uint32(g.ref())]:
			hidden++
		case d.deref(g).isDict():
			on++
		}
	}
	if list := d.deref(groups); list.isArray() {
		for g := range list.elems() {
			count(g)
		}
	} else {
		count(groups)
	}
	if on+hidden == 0 {
		return true
	}
	switch string(d.get(m, "P").name()) {
	case "AllOn":
		return hidden == 0
	case "AnyOff":
		return hidden > 0
	case "AllOff":
		return on == 0
	}
	return on > 0
}

// express evaluates a visibility expression.
func (d *doc) express(v val, depth int) bool {
	if e := d.deref(v); e.isArray() && depth < 32 {
		op := string(d.deref(e.elem(0)).name())
		i := 0
		for x := range e.elems() {
			if i++; i == 1 {
				continue
			}
			switch shown := d.express(x, depth+1); op {
			case "Not":
				return !shown
			case "And":
				if !shown {
					return false
				}
			case "Or":
				if shown {
					return true
				}
			}
		}
		return op != "Or"
	}
	return !d.off[uint32(v.ref())]
}

// hiddenProperties returns the names under which the resources res have layers that
// are hidden.
func (d *doc) hiddenProperties(res val) (names []string) {
	if d.off == nil {
		return nil
	}
	for key, e := range d.get(d.deref(res), "Properties").entries() {
		if !d.visible(e) {
			names = append(names, string(decodeName(key)))
		}
	}
	return names
}
