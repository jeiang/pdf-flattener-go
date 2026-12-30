package jbig2

import (
	"bytes"

	"github.com/jeiang/pdf-flattener-go/internal/mq"
)

// symbols decodes a symbol dictionary segment.
func (d *Decoder) symbols(s *segment) (*result, error) {
	f := fields{b: s.data}
	flags := f.u16()
	huff, aggregate := flags&1 != 0, flags&2 != 0
	g := generic{template: int(flags >> 10 & 3)}
	refinement := refinement{template: int(flags >> 12 & 1), at: nominalRefinement}
	if !huff {
		f.places(g.at[:g.adaptives()])
	}
	if aggregate && refinement.template == 0 {
		f.places(refinement.at[:])
	}
	exported, count := int(f.u32()), int(f.u32())
	if f.short {
		return nil, errCorrupt
	}

	if count > 8*len(f.b)*64+64 {
		return nil, errCorrupt // more than any data of this size could describe
	}
	if err := d.charge(perSymbol * count); err != nil {
		return nil, err
	}

	known := d.known[:0] // input symbols, then those of this dictionary
	defer func() { d.forget(known) }()
	var tables []*huffman
	var last *result
	for _, ref := range s.refs {
		switch r := d.result(ref); {
		case r == nil:
		case r.table != nil:
			tables = append(tables, r.table)
		case r.isSymbols:
			if err := d.charge(perSymbol * len(r.symbols)); err != nil {
				return nil, err
			}
			known = append(known, r.symbols...)
			last = r
		}
	}
	inputs := len(known)
	custom := func(use bool, otherwise int) *huffman {
		if !use {
			return standard[otherwise]
		}
		if len(tables) == 0 {
			return nil
		}
		t := tables[0]
		tables = tables[1:]
		return t
	}
	var dhTable, dwTable, sizeTable, countTable *huffman
	if huff {
		dhTable = custom(flags>>2&3 == 3, 4+int(flags>>2&1))
		dwTable = custom(flags>>4&3 == 3, 2+int(flags>>4&1))
		sizeTable = custom(flags>>6&1 != 0, 1)
		countTable = custom(flags>>7&1 != 0, 1)
		if dhTable == nil || dwTable == nil || sizeTable == nil || countTable == nil {
			return nil, errCorrupt
		}
	}
	res := &result{isSymbols: true}
	d.gb = d.contexts(d.gb, 1<<16)
	d.gr = d.refineStates(d.gr)
	if flags>>8&1 != 0 && last != nil {
		copy(d.gb, last.gb)
		copy(d.gr, last.gr)
	}
	var m mq.Decoder
	r := &bitReader{src: f.b}
	if !huff {
		d.start(&m, f.b)
	}
	var cdh, cdw, cex, cai intContext
	idBits := log2(inputs + count)
	t := text{
		huffman: huff, refine: true, idBits: idBits, corner: topLeft, refinement: refinement,
		firstS: standard[6], deltaS: standard[8], deltaT: standard[11],
		width: standard[15], height: standard[15], shiftX: standard[15], shiftY: standard[15], length: standard[1],
	}
	if huff && aggregate {
		idBits = max(idBits, 1)
		t.idBits = idBits
		lengths := make([]uint8, inputs+count)
		for i := range lengths {
			lengths[i] = uint8(idBits)
		}
		t.ids = newPrefixCode(lengths)
	}
	tc := &d.tc
	tc.reset(idBits)
	value := func(cx *intContext, h *huffman) (int, bool) {
		if huff {
			return h.read(r)
		}
		return integer(&m, cx)
	}

	height, idle := 0, 0
	var widths []int
	for len(known)-inputs < count {
		before := len(known)
		dh, ok := value(&cdh, dhTable)
		height += dh
		if !ok || height < 0 || height > maxSide {
			return nil, errCorrupt
		}
		width, total := 0, 0
		widths = widths[:0]
		for {
			dw, ok := value(&cdw, dwTable)
			if !ok {
				break
			}
			width += dw
			total += width
			if width < 0 || width > maxSide || total > maxSide || len(known)+len(widths)-inputs >= count ||
				r.over || m.Exhausted() {
				return nil, errCorrupt
			}
			if huff && !aggregate {
				widths = append(widths, width)
				continue
			}
			b, err := d.outline(width, height)
			if err != nil {
				return nil, err
			}
			if !aggregate {
				d.prepare(b, &g, len(f.b))
				d.generic(b, &m, d.gb, &g)
				known = append(known, b)
				continue
			}
			d.fill(b, 0)
			parts, ok := value(&cai, countTable)
			if !ok || parts < 1 {
				return nil, errCorrupt
			}
			t.symbols = known
			if parts > 1 {
				t.instances = parts
				err = d.text(b, &t, &m, r, tc, d.gr)
			} else {
				err = d.refinedSymbol(b, &t, &m, r, tc)
			}
			if err != nil {
				return nil, err
			}
			known = append(known, b)
		}
		if r.over || m.Exhausted() {
			return nil, errCorrupt
		}
		if huff && !aggregate {
			strip, err := d.collective(total, height, r, sizeTable)
			if err != nil {
				return nil, err
			}
			x := 0
			for _, w := range widths {
				b, err := d.bitmap(w, height)
				if err != nil {
					return nil, err
				}
				b.combine(strip, -x, 0, opOr)
				known = append(known, b)
				x += w
			}
		}
		if len(known) == before {
			if idle++; idle > maxIdle {
				return nil, errCorrupt
			}
		}
	}

	export := false
	for i := 0; i < len(known); export = !export {
		n, ok := value(&cex, standard[1])
		if n == 0 {
			idle++
		}
		if !ok || n < 0 || n > len(known)-i || r.over || m.Exhausted() || idle > maxIdle {
			return nil, errCorrupt
		}
		if export {
			res.symbols = append(res.symbols, known[i:i+n]...)
		}
		i += n
	}
	if len(res.symbols) != exported {
		d.warn(errCorrupt)
	}
	if flags>>9&1 != 0 {
		if err := d.charge((len(d.gb) + len(d.gr)) / 8); err != nil {
			return nil, err
		}
		res.gb, res.gr = bytes.Clone(d.gb), bytes.Clone(d.gr)
	}
	return res, nil
}

// refinedSymbol decodes a symbol that is a changed copy of a single other one.
func (d *Decoder) refinedSymbol(b *Bitmap, t *text, m *mq.Decoder, r *bitReader, c *textContexts) error {
	var id, dx, dy int
	if t.huffman {
		id = r.bits(t.idBits)
		dx, _ = t.shiftX.read(r)
		dy, _ = t.shiftY.read(r)
	} else {
		id = symbolID(m, c.id, t.idBits)
		dx, _ = integer(m, &c.rdx)
		dy, _ = integer(m, &c.rdy)
	}
	if id >= len(t.symbols) || abs(dx) > maxSide || abs(dy) > maxSide {
		return errCorrupt
	}
	if t.huffman {
		return d.refineHuffman(b, t.symbols[id], dx, dy, r, t.length, d.gr, &t.refinement)
	}
	d.refine(b, t.symbols[id], dx, dy, m, d.gr, &t.refinement)
	return nil
}

// collective decodes the symbols of a height class, which follow as one bitmap.
func (d *Decoder) collective(w, h int, r *bitReader, sizes *huffman) (*Bitmap, error) {
	size, ok := sizes.read(r)
	data := r.rest()
	b, err := d.bitmap(w, h)
	if err != nil {
		return nil, err
	}
	if !ok || size < 0 {
		return nil, errCorrupt
	}
	if size == 0 {
		stride := (w + 7) / 8
		if size = stride * h; size > len(data) {
			return nil, errCorrupt
		}
		b.load(data, stride)
	} else {
		if size > len(data) {
			return nil, errCorrupt
		}
		if _, err := d.mmr(b, data[:size]); err != nil {
			d.warn(err)
		}
	}
	r.skip(size)
	return b, nil
}
