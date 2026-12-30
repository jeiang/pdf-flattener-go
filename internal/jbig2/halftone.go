package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/mq"

// patterns decodes a pattern dictionary segment.
func (d *Decoder) patterns(s *segment) (*result, error) {
	f := fields{b: s.data}
	flags := f.u8()
	w, h := int(f.u8()), int(f.u8())
	most := int(f.u32())
	if f.short || w == 0 || h == 0 || most >= maxSide {
		return nil, errCorrupt
	}
	if err := d.charge((most + 1) * perBitmap); err != nil {
		return nil, err
	}
	all, err := d.bitmap((most+1)*w, h)
	if err != nil {
		return nil, err
	}
	if flags&1 != 0 {
		if _, err := d.mmr(all, f.b); err != nil {
			d.warn(err)
		}
	} else {
		g := generic{template: int(flags >> 1 & 3)}
		g.at = g.places()
		g.at[0] = offset{int16(-w), 0}
		var m mq.Decoder
		d.start(&m, f.b)
		d.gb = d.contexts(d.gb, 1<<16)
		d.generic(all, &m, d.gb, &g)
	}
	res := &result{patterns: make([]*Bitmap, most+1)}
	for i := range res.patterns {
		p, err := d.bitmap(w, h)
		if err != nil {
			return nil, err
		}
		p.combine(all, -i*w, 0, opOr)
		res.patterns[i] = p
	}
	return res, nil
}

// halftone decodes a halftone region into b.
func (d *Decoder) halftone(b *Bitmap, f *fields, refs []uint32) error {
	flags := f.u8()
	gw, gh := int(f.u32()), int(f.u32())
	gx, gy := int(int32(f.u32())), int(int32(f.u32()))
	rx, ry := int(f.u16()), int(f.u16())
	var patterns []*Bitmap
	for _, ref := range refs {
		if r := d.result(ref); r != nil && r.patterns != nil {
			patterns = r.patterns
		}
	}
	if f.short || patterns == nil || gw > maxSide || gh > maxSide {
		return errCorrupt
	}
	if gw*gh*(len(patterns[0].pix)+16) > d.work { // which draw takes for them
		return ErrTooLarge
	}
	d.fill(b, uint(flags>>7))
	if gw == 0 || gh == 0 {
		return nil
	}
	pw, ph := patterns[0].W, patterns[0].H
	place := func(m, n int) (int, int) { return (gx + m*ry + n*rx) >> 8, (gy + m*rx - n*ry) >> 8 }

	g := generic{template: int(flags >> 1 & 3)}
	g.at = g.places()
	if flags&8 != 0 {
		skip, err := d.bitmap(gw, gh)
		if err != nil {
			return err
		}
		for m := range gh {
			for n := range gw {
				if x, y := place(m, n); x+pw <= 0 || x >= b.W || y+ph <= 0 || y >= b.H {
					skip.pix[m*skip.stride+n>>6] |= 1 << (63 - n&63)
				}
			}
		}
		g.skip = skip
	}

	// The pattern numbers are Gray coded bit planes, the highest first.
	depth := log2(len(patterns))
	planes := make([]*Bitmap, depth)
	var m mq.Decoder
	data := f.b
	if flags&1 == 0 {
		d.start(&m, data)
		d.gb = d.contexts(d.gb, 1<<16)
	}
	for i := depth - 1; i >= 0; i-- {
		p, err := d.bitmap(gw, gh)
		if err != nil {
			return err
		}
		if flags&1 != 0 {
			used, err := d.mmr(p, data)
			if err != nil {
				return err
			}
			data = data[used:]
		} else {
			d.generic(p, &m, d.gb, &g)
		}
		if i+1 < depth {
			for k, v := range planes[i+1].pix {
				p.pix[k] ^= v
			}
		}
		planes[i] = p
	}
	o := op(flags >> 4 & 7)
	for m := range gh {
		for n := range gw {
			v := 0
			for i := depth - 1; i >= 0; i-- {
				v = v<<1 | int(planes[i].pix[m*planes[i].stride+n>>6]>>(63-n&63))&1
			}
			x, y := place(m, n)
			if err := d.draw(b, patterns[min(v, len(patterns)-1)], x, y, o); err != nil {
				return err
			}
		}
	}
	return nil
}
