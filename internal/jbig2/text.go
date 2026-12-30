package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/mq"

type corner uint8

const (
	bottomLeft corner = iota
	topLeft
	bottomRight
	topRight
)

// text describes a text region, or an aggregate symbol built like one.
type text struct {
	huffman    bool
	refine     bool
	transposed bool
	instances  int
	logStrips  uint
	symbols    []*Bitmap
	idBits     int         // arithmetic coding: length of a symbol number
	ids        *prefixCode // Huffman coding: codewords of symbol numbers
	op         op
	corner     corner
	offset     int // added between neighboring symbols

	firstS, deltaS, deltaT                *huffman
	width, height, shiftX, shiftY, length *huffman

	refinement refinement
}

// textContexts are the adaptive states a text region uses besides those for pixels.
type textContexts struct {
	dt, fs, ds, it, ri, rdw, rdh, rdx, rdy intContext
	id                                     []uint8
}

func (c *textContexts) reset(idBits int) {
	id := grow(c.id, 1<<idBits)
	clear(id)
	*c = textContexts{id: id}
}

// text draws the symbol instances of a text region into b. m supplies arithmetic
// coded data, r Huffman coded data.
func (d *Decoder) text(b *Bitmap, t *text, m *mq.Decoder, r *bitReader, c *textContexts, pixels []uint8) error {
	value := func(cx *intContext, h *huffman) (int, bool) {
		if t.huffman {
			return h.read(r)
		}
		return integer(m, cx)
	}
	exhausted := func() bool {
		if t.huffman {
			return r.over
		}
		return m.Exhausted()
	}
	dt, ok := value(&c.dt, t.deltaT)
	if !ok {
		return errCorrupt
	}
	strip := -dt << t.logStrips
	first := 0
	for n := 0; n < t.instances; {
		if dt, ok = value(&c.dt, t.deltaT); !ok {
			return errCorrupt
		}
		strip += dt << t.logStrips
		s := 0
		for start := true; ; start = false {
			if start {
				ds, ok := value(&c.fs, t.firstS)
				if !ok {
					return errCorrupt
				}
				first += ds
				s = first
			} else {
				ds, ok := value(&c.ds, t.deltaS)
				if !ok {
					break
				}
				s += ds + t.offset
			}
			if exhausted() || abs(s) > maxSide || abs(strip) > maxSide {
				return errCorrupt
			}
			if n >= t.instances {
				break // the end of the strip is missing
			}
			if d.work -= 16; d.work < 0 {
				return ErrTooLarge
			}
			at := strip
			if t.logStrips > 0 {
				if t.huffman {
					at += r.bits(int(t.logStrips))
				} else {
					v, _ := integer(m, &c.it)
					at += v
				}
			}
			id := 0
			if t.huffman {
				id = t.ids.read(r)
			} else {
				id = symbolID(m, c.id, t.idBits)
			}
			if id < 0 || id >= len(t.symbols) || t.symbols[id] == nil {
				if exhausted() {
					return errCorrupt
				}
				n++
				continue
			}
			sym := t.symbols[id]
			if t.refine {
				var err error
				if sym, err = d.refinedInstance(sym, t, m, r, c, pixels); err != nil {
					return err
				}
			}
			n++

			// s and at name the reference corner. Along the line of text, s ends up at the
			// far edge of the symbol.
			w, h := sym.W-1, sym.H-1
			x, y := s, at
			if t.transposed {
				x, y = at, s
				if t.corner == bottomLeft || t.corner == bottomRight {
					y += h
				}
				s += h
			} else {
				if t.corner == topRight || t.corner == bottomRight {
					x += w
				}
				s += w
			}
			if t.corner == topRight || t.corner == bottomRight {
				x -= w
			}
			if t.corner == bottomLeft || t.corner == bottomRight {
				y -= h
			}
			if err := d.draw(b, sym, x, y, t.op); err != nil {
				return err
			}
		}
	}
	return nil
}

func abs(v int) int { return max(v, -v) }

// refinedInstance decodes what a symbol instance changes about its symbol.
func (d *Decoder) refinedInstance(sym *Bitmap, t *text, m *mq.Decoder, r *bitReader, c *textContexts, pixels []uint8) (*Bitmap, error) {
	changed := 0
	if t.huffman {
		changed = int(r.bit())
	} else {
		changed, _ = integer(m, &c.ri)
	}
	if changed == 0 {
		return sym, nil
	}
	var dw, dh, dx, dy int
	if t.huffman {
		dw, _ = t.width.read(r)
		dh, _ = t.height.read(r)
		dx, _ = t.shiftX.read(r)
		dy, _ = t.shiftY.read(r)
	} else {
		dw, _ = integer(m, &c.rdw)
		dh, _ = integer(m, &c.rdh)
		dx, _ = integer(m, &c.rdx)
		dy, _ = integer(m, &c.rdy)
	}
	b, err := d.bitmap(sym.W+dw, sym.H+dh)
	if err != nil {
		return nil, err
	}
	if abs(dx) > maxSide || abs(dy) > maxSide {
		return nil, errCorrupt
	}
	dx += dw >> 1
	dy += dh >> 1
	if t.huffman {
		return b, d.refineHuffman(b, sym, dx, dy, r, t.length, pixels, &t.refinement)
	}
	d.refine(b, sym, dx, dy, m, pixels, &t.refinement)
	return b, nil
}

// refineHuffman decodes a refinement bitmap embedded in Huffman coded data.
func (d *Decoder) refineHuffman(b, ref *Bitmap, dx, dy int, r *bitReader, length *huffman, pixels []uint8, f *refinement) error {
	size, ok := length.read(r)
	data := r.rest()
	if !ok || size < 0 || size > len(data) {
		return errCorrupt
	}
	var m mq.Decoder
	d.start(&m, data[:size])
	d.refine(b, ref, dx, dy, &m, pixels, f)
	r.skip(size)
	return nil
}
