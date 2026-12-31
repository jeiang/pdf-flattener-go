package flatten

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/codec"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/jpeg"
	"github.com/jeiang/pdf-flattener-go/internal/jpx"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// picture is a JPEG 2000 image on its way to a form that every reader can show.
type picture struct {
	once    sync.Once
	im      *jpx.Image
	open    func() (im *jpx.Image, data []byte) // has im anew if its data is not in memory, or nil
	memory  int                                 // bytes that this or decoding im takes
	limit   int                                 // for the samples that Flate gets
	colors  []jpx.Source
	alpha   []jpx.Source // the one that becomes a soft mask, if any
	exact   bool         // samples are looked up or compared, so none may change
	indexed bool         // samples are numbers of colors in a table
	index   []uint16     // what to replace them by, nil if they stay
	mask    bool         // a stencil mask, which has one bit for each sample
	ycc     bool         // the image has luma and chroma where the output has colors

	main, soft coded
}

// coded is the data of a stream and the dictionary entries that describe it.
type coded struct {
	data pool.Pieces
	tail []byte
}

// jpxImage finishes the record of the JPEG 2000 image v, whose dictionary is
// written anew: much of what it needs to say is inside the image.
func (w *walker) jpxImage(v val, raw []byte, c chain, k kind, r *rec) {
	d := w.d
	p := &picture{limit: d.limit, mask: d.get(v, "ImageMask").boolean()}
	parse := func(limit int) error {
		im, data, owned, err := d.parseJPX(raw, v, c, limit)
		if err != nil {
			return err
		}
		w.made += len(data) + im.Parsed
		p.im = im
		if p.memory = im.Memory; limit > usual {
			p.memory = max(p.memory, limit)
		}
		if owned {
			im.Color.ICC = bytes.Clone(im.Color.ICC) // nothing else that is needed of im is part of data
			pool.Put(data)
			p.open = func() (*jpx.Image, []byte) {
				im, data, _, _ := d.parseJPX(raw, v, c, limit)
				return im, data
			}
		}
		return nil
	}
	d.attempt(0, func(limit int) bool { return !tooLarge(parse(limit)) })
	im := p.im
	if im == nil {
		r.job = &job{d: d, v: v, raw: raw, chain: c}
		return
	}

	space := v.raw("ColorSpace")
	n, indexed := d.colorants(space)
	if indexed || p.mask {
		n = 1
		p.colors = []jpx.Source{{}}
	} else {
		p.colors, p.alpha = im.Channels()
	}
	if n > len(p.colors) || n == 0 || n < len(p.colors) && p.colors[0].Column != nil {
		space, n = val{}, im.Colorants(len(p.colors))
	}
	if n < len(p.colors) {
		if p.alpha == nil && im.Color.Channels == nil {
			p.alpha = p.colors[n : n+1]
		}
		p.colors = p.colors[:n]
	}
	inData := d.intOr(v, "SMaskInData", 0)
	if v.raw("ColorSpace").isNull() && len(im.Components) == 2 && im.Color.Channels == nil {
		inData = 1 // no space with two colors can be meant
	}
	if inData != 1 && inData != 2 || p.mask || !v.raw("SMask").isNull() {
		p.alpha = nil
	}
	size := im.Width * im.Height * len(p.colors)
	if len(p.colors) > len(im.Components) { // through a palette
		p.memory += 2 * min(size, 128*im.Width*len(p.colors))
		if size > max(d.limit, 256*len(raw)) || p.memory > max(d.limit, usual) {
			r.job = &job{d: d, v: v, raw: raw, chain: c}
			return
		}
	}
	for _, s := range p.colors {
		size += 3 << min(im.Components[s.Component].Depth, 15) // for the table that scales samples
	}
	d.toil(im.Work + size)
	decode := d.get(v, "Decode")
	lo, _ := d.deref(decode.elem(0)).number()
	hi, _ := d.deref(decode.elem(1)).number()
	numbers := indexed || p.colors[0].Column != nil && max(lo, hi) > 1 // Decode is for what is looked up
	var table []byte
	if p.alpha == nil && !indexed && (numbers || d.standard(decode)) {
		if table = p.palette(); table != nil {
			p.colors = []jpx.Source{{Component: p.colors[0].Component}}
		}
	}
	if numbers && (indexed || table != nil) {
		p.index = d.indexes(decode, im.Components[p.colors[0].Component].Depth)
	}
	p.indexed = indexed || table != nil
	p.exact = p.indexed || p.mask || d.get(v, "Mask").isArray()
	p.ycc = n == 3 && im.Color.Enum == 18 && table == nil

	w.out, w.refs = w.out[:r.pos], w.refs[:r.ref0]
	w.jpx = jpxKeepDecode
	if numbers || table != nil {
		w.jpx = jpxDropDecode
	}
	w.dict(v.buf(), v.i+2, k, 0, &held{v: v})
	w.jpx = jpxNone
	w.out = append(w.out, p.size()...)
	if !p.mask {
		w.out = append(w.out, "/ColorSpace"...)
		w.need = true
		if table != nil {
			w.out = append(w.out, "[/Indexed"...)
		}
		switch {
		case !space.isNull():
			w.value(space.buf(), space.i, kAny, 1)
		case iccColorants(im.Color.ICC) == n:
			head := strconv.AppendInt([]byte("<</N "), int64(n), 10)
			w.out = append(w.out, "[/ICCBased"...)
			w.extra(&job{d: d, raw: im.Color.ICC, tail: head})
			w.out = append(w.out, ']')
			w.need = false
		case im.Color.Enum == 14:
			w.out = append(w.out, "[/Lab<</WhitePoint[.9642 1 .8249]/Range[-85 85 -75 125]>>]"...)
			w.need = false
		default:
			w.out = append(w.out, map[int]string{1: "/DeviceGray", 3: "/DeviceRGB", 4: "/DeviceCMYK"}[n]...)
		}
		if table != nil {
			w.word(strconv.Itoa(im.Color.Palette.Entries - 1))
			w.out = append(w.out, '<')
			w.out = hex.AppendEncode(w.out, table)
			w.out = append(w.out, ">]"...)
			w.need = false
		}
	}
	if p.alpha != nil {
		head := append([]byte("<</Type/XObject/Subtype/Image/ColorSpace/DeviceGray"), p.size()...)
		if inData == 2 { // the colors are blended with black, or with what an unofficial entry says
			matte := d.get(v, "Matte")
			head = append(head, "/Matte["...)
			for i := range n {
				f, _ := d.deref(matte.elem(i)).number()
				head = strconv.AppendFloat(append(head, ' '), f, 'f', -1, 64)
			}
			head = append(head, ']')
		}
		w.out = append(w.out, "/SMask"...)
		w.need = true
		w.extra(&job{d: d, pic: p, soft: true, tail: head})
	}
	r.job = &job{d: d, raw: raw, pic: p}
}

// parseJPX undoes the filters in front of the one for JPEG 2000 and parses what is behind them.
// With owned, the image depends on data, a pooled buffer.
func (d *doc) parseJPX(raw []byte, v val, c chain, limit int) (im *jpx.Image, data []byte, owned bool, err error) {
	data, owned = d.decrypt(raw, v, &c)
	for c.n > 1 {
		out, e := d.step(c.f[0], data, v, false, limit, nil)
		if out == nil {
			err = e
			break
		}
		if owned {
			pool.Put(data)
		}
		data, owned = d.unpredict(c.f[0], out), true
		c.drop(1)
	}
	if err == nil {
		// Rows are converted as they are decoded, so what counts is the time that takes.
		im, err = jpx.Parse(data, max(d.limit, 256*len(data)))
	}
	if err == nil && im.Memory > max(d.limit, usual) {
		err = jpx.ErrTooLarge
	}
	if err != nil && owned {
		pool.Put(data)
	}
	if err != nil {
		return nil, nil, false, err
	}
	return im, data, owned, nil
}

// extra writes a reference to a new object. Its dictionary is the job's tail.
func (w *walker) extra(j *job) {
	w.refer(uint32(len(w.extras)), kExtra)
	at := uint32(len(w.refs)) // which has none of them
	w.extras = append(w.extras, rec{stream: true, job: j, ref0: at, ref1: at})
	w.made += len(j.raw)
	w.weigh(1 << 20)
}

// unpredict undoes the prediction that goes with filter f.
func (d *doc) unpredict(f filter, data []byte) []byte {
	if f.id == filterFlate || f.id == filterLZW || f.id == filterBrotli {
		return d.predictor(f.parms).Undo(data)
	}
	return data
}

// colorants returns how many components the color space v has, 0 if it cannot be
// told, and whether it is an indexed one.
func (d *doc) colorants(v val) (n int, indexed bool) {
	v = d.deref(v)
	family := v
	if v.isArray() {
		family = val{}
		for e := range v.elems() {
			family = d.deref(e)
			break
		}
	}
	switch string(family.name()) {
	case "DeviceGray", "CalGray", "G", "Separation":
		return 1, false
	case "DeviceRGB", "CalRGB", "RGB", "Lab":
		return 3, false
	case "DeviceCMYK", "CMYK":
		return 4, false
	case "Indexed", "I":
		return 1, true
	case "ICCBased":
		return max(0, d.intOr(d.deref(v.elem(1)), "N", 0)), false
	case "DeviceN":
		for range d.deref(v.elem(1)).elems() {
			n++
		}
	}
	return n, false
}

// iccColorants returns how many components an ICC profile is for, 0 if it is none.
func iccColorants(b []byte) int {
	if len(b) < 132 || string(b[36:40]) != "acsp" || int(binary.BigEndian.Uint32(b)) > len(b) {
		return 0
	}
	return map[string]int{"GRAY": 1, "RGB ": 3, "Lab ": 3, "CMYK": 4}[string(b[16:20])]
}

// standard reports whether a Decode array changes nothing.
func (d *doc) standard(decode val) bool {
	i := 0
	for e := range decode.elems() {
		if f, ok := d.deref(e).number(); !ok || f != float64(i&1) {
			return false
		}
		i++
	}
	return true
}

// indexes returns the palette index for each sample value of an indexed image with
// samples of the given depth, nil if that is the value itself.
func (d *doc) indexes(decode val, depth int) []uint16 {
	lo, ok1 := d.deref(decode.elem(0)).number()
	hi, ok2 := d.deref(decode.elem(1)).number()
	top := float64(int(1)<<min(depth, 8) - 1)
	if !ok1 || !ok2 || lo == 0 && hi == top {
		return nil
	}
	t := make([]uint16, 256)
	for i := range t {
		t[i] = uint16(max(0, min(255, lo+min(float64(i), top)*(hi-lo)/top+0.5)))
	}
	return t
}

func (p *picture) size() []byte {
	b := strconv.AppendInt([]byte("/Width "), int64(p.im.Width), 10)
	return strconv.AppendInt(append(b, "/Height "...), int64(p.im.Height), 10)
}

// palette returns the image's palette as the lookup table of an indexed color
// space, nil if its colors do not all come from one.
func (p *picture) palette() (table []byte) {
	first := p.colors[0]
	for _, s := range p.colors {
		if s.Column == nil || s.Component != first.Component || s.Column.Depth != 8 || s.Column.Signed || len(s.Column.Values) > 256 {
			return nil
		}
	}
	for i := range first.Column.Values {
		for _, s := range p.colors {
			table = append(table, uint8(s.Column.Values[i]))
		}
	}
	return table
}

// deliver converts the image and hands the part that j is for to it.
func (p *picture) deliver(j *job, s *scratch) {
	p.once.Do(func() {
		j.d.attempt(p.memory, func(int) bool {
			im := p.convert(s)
			j.d.toil(im.Extra())
			return true
		})
	})
	c := &p.main
	if j.soft {
		c = &p.soft
	}
	j.tail = append(j.tail, c.tail...)
	j.out, j.owned = c.data, true
	j.d.spend(j.out.Size())
	c.data = nil
}

func (p *picture) convert(s *scratch) *jpx.Image {
	if p.open != nil {
		im, data := p.open()
		defer pool.Put(data)
		p.im = im
	}
	if p.exact || !p.inOrder() || max(p.im.Width, p.im.Height) > jpeg.MaxSize || !p.toJPEG(s) {
		p.toFlate(s)
	}
	im := p.im
	p.im = nil
	return im
}

// slab returns how many rows to convert at a time, for many cores to have something to do.
// That is at least 16, since those that slabs have in common are transformed twice.
func (p *picture) slab() int { return max(16, min(128, p.im.Height/16)) }

// inOrder reports whether the colors are the first components as they are, in a
// number that JPEG has.
func (p *picture) inOrder() bool {
	for i, c := range p.colors {
		if c.Component != i || c.Column != nil {
			return false
		}
	}
	return len(p.colors) != 2 && len(p.colors) <= 4
}

// toJPEG returns false if that would be the first loss the image suffers, unless
// its samples are too many to keep them all.
func (p *picture) toJPEG(s *scratch) bool {
	w, h, n := p.im.Width, p.im.Height, len(p.colors)
	form := jpx.Centered
	if n == 3 && !p.ycc {
		form = jpx.Luma
	}
	steps, exact := p.im.Steps(form)
	if exact {
		if w*h*n <= p.limit {
			return false
		}
		steps = make([][64]float64, len(p.im.Components))
	}
	e := &s.jpeg
	e.Width, e.Height, e.Components = w, h, n
	for i := range 64 {
		// Half the steps of the source add little to the loss it already has. The
		// limit is what JPEG calls quality 75, for the edges of blocks not to show.
		quant := func(kind int, step float64) uint8 {
			return uint8(max(1, min(float64((jpeg.Standard[kind][i]+1)/2), step/2+0.5)))
		}
		if n == 3 {
			e.Quant[0][i], e.Quant[1][i] = quant(0, steps[0][i]), quant(1, min(steps[1][i], steps[2][i]))
			continue
		}
		step := steps[0][i]
		for _, s := range steps[:n] {
			step = min(step, s[i])
		}
		e.Quant[0][i] = quant(0, step)
	}
	e.Start()
	soft := p.newRaster(p.alpha, true)
	type slab struct {
		run  *jpeg.Run
		soft flate.Segment
	}
	dec := p.im.Open(form, 8, p.slab())
	each(s, dec.Slabs(), func(s *scratch) (func(int) slab, func()) {
		r, mask := dec.Reader(), soft.rows(dec.Rows())
		return func(i int) slab {
			run := jpeg.NewRun()
			r.Slab(i, func(t *jpx.Strip) {
				for _, f := range t.Floats[:n] {
					fillBlocks(f, w, t.Rows, t.Stride)
				}
				e.Strip(run, t.Floats[:n], t.Stride)
				if mask != nil {
					k := p.alpha[0].Component
					for i, v := range t.Floats[k][:t.Rows*t.Stride] {
						t.Planes[k][i] = int32(max(0, min(255, v+128.5)))
					}
					mask.add(t)
				}
			})
			e.Write(run)
			return slab{run, mask.segment(s)}
		}, func() { r.Help(); r.Close(); mask.close() }
	}, func(t slab) {
		e.Add(t.run)
		soft.join(t.soft)
	})
	p.main = coded{e.Finish(s.all), []byte("/BitsPerComponent 8/Filter/DCTDecode")}
	p.soft = soft.finish()
	return true
}

// fillBlocks repeats the last column and row of a strip to the end of its blocks.
func fillBlocks(f []float32, w, rows, stride int) {
	for y := range rows {
		row := f[y*stride:][:stride]
		for x := w; x < stride; x++ {
			row[x] = row[w-1]
		}
	}
	for y := rows; y < 8; y++ {
		copy(f[y*stride:][:stride], f[(rows-1)*stride:])
	}
}

func (p *picture) toFlate(s *scratch) {
	main, soft := p.newRaster(p.colors, false), p.newRaster(p.alpha, false)
	type slab struct{ main, soft flate.Segment }
	dec := p.im.Open(jpx.Samples, 16, max(p.slab(), segment/main.size))
	each(s, dec.Slabs(), func(s *scratch) (func(int) slab, func()) {
		r, colors, mask := dec.Reader(), main.rows(dec.Rows()), soft.rows(dec.Rows())
		return func(i int) slab {
			r.Slab(i, func(t *jpx.Strip) {
				if p.ycc {
					n := t.Rows * t.Stride
					jpx.ToRGB(t.Planes[0][:n], t.Planes[1][:n], t.Planes[2][:n], p.im.Components[0].Depth)
				}
				colors.add(t)
				mask.add(t)
			})
			return slab{colors.segment(s), mask.segment(s)}
		}, func() { r.Help(); r.Close(); colors.close(); mask.close() }
	}, func(t slab) {
		main.join(t.main)
		soft.join(t.soft)
	})
	p.main, p.soft = main.finish(), soft.finish()
}

// raster turns samples into the data of an image stream.
type raster struct {
	sources  []jpx.Source
	luts     [][]uint16 // by source: what its samples become, nil if they stay
	bits     int        // 1, 8, or 16 for each sample
	width    int
	size     int  // bytes in a row
	filtered bool // rows carry the predictors of PNG
	out      flate.Joiner
}

// newRaster returns a raster for the given sources, nil for none. With scaled,
// samples are on the scale of eight bits already.
func (p *picture) newRaster(sources []jpx.Source, scaled bool) *raster {
	if len(sources) == 0 {
		return nil
	}
	r := &raster{sources: sources, width: p.im.Width, bits: 8, filtered: !p.mask && !p.indexed}
	depth := func(s jpx.Source) int {
		switch {
		case scaled:
			return 8
		case s.Column != nil:
			return s.Column.Depth
		}
		return p.im.Components[s.Component].Depth
	}
	for _, s := range sources {
		if depth(s) > 8 && !p.indexed {
			r.bits = 16
		}
	}
	for _, s := range sources {
		r.luts = append(r.luts, scaling(s.Column, depth(s), r.bits))
	}
	if p.indexed {
		r.luts[0] = p.index
	}
	if p.mask {
		r.bits, r.luts[0] = 1, nil
	}
	r.size = (r.width*len(sources)*r.bits + 7) / 8
	r.out.Start()
	return r
}

// scaling returns the table that brings samples of the given depth to so many
// bits, through a palette column if there is one, or nil if they fit as they are.
func scaling(col *jpx.Column, depth, bits int) []uint16 {
	if col == nil && depth >= bits {
		return nil
	}
	n := 1 << depth
	if col != nil {
		n = len(col.Values)
	}
	top, from := float64(int(1)<<bits-1), float64(int(1)<<depth-1)
	t := make([]uint16, n)
	for i := range t {
		v := i
		if col != nil {
			v = int(col.Values[i]) & (1<<depth - 1)
			if col.Signed {
				v ^= 1 << (depth - 1)
			}
		}
		t[i] = uint16(float64(v)*top/from + 0.5)
	}
	return t
}

// rows gathers the rows of one slab after the other.
type rows struct {
	*raster
	cur, prev []byte
	raw       []byte
}

// rows returns what gathers slabs of n rows.
func (r *raster) rows(n int) *rows {
	if r == nil {
		return nil
	}
	return &rows{raster: r, cur: make([]byte, r.size), prev: make([]byte, r.size), raw: pool.Get(n * (r.size + 1))}
}

func (r *rows) close() {
	if r != nil {
		pool.Put(r.raw)
	}
}

// add appends the rows of a strip.
func (r *rows) add(t *jpx.Strip) {
	if r == nil {
		return
	}
	for y := range t.Rows {
		r.pack(t, y*t.Stride)
		switch {
		case !r.filtered:
			r.raw = append(r.raw, r.cur...)
			continue
		case len(r.raw) == 0: // the row above is in another slab
			r.raw = append(append(r.raw, 0), r.cur...)
		default:
			r.raw = codec.Up(r.raw, r.cur, r.prev)
		}
		r.cur, r.prev = r.prev, r.cur
	}
}

// segment compresses what was gathered.
func (r *rows) segment(s *scratch) flate.Segment {
	if r == nil {
		return flate.Segment{}
	}
	g := s.enc.Segment(pool.Get(len(r.raw)/2+1024), r.raw)
	g.Data = pool.Snug(g.Data)
	r.raw = r.raw[:0]
	return g
}

// join takes the rows of the next slab.
func (r *raster) join(g flate.Segment) {
	if r != nil {
		r.out.Add(g)
	}
}

// pack puts the samples of the row that starts at sample at into r.cur.
func (r *rows) pack(t *jpx.Strip, at int) {
	n := len(r.sources)
	if n == 3 && r.bits == 8 && r.luts[0] == nil && r.luts[1] == nil && r.luts[2] == nil {
		a := t.Planes[r.sources[0].Component][at:][:r.width]
		b := t.Planes[r.sources[1].Component][at:][:r.width]
		c := t.Planes[r.sources[2].Component][at:][:r.width]
		out := r.cur
		for i := range a {
			p := out[3*i:][:3]
			p[0], p[1], p[2] = uint8(a[i]), uint8(b[i]), uint8(c[i])
		}
		return
	}
	for k, s := range r.sources {
		src, lut := t.Planes[s.Component][at:][:r.width], r.luts[k]
		if lut != nil {
			for i, v := range src {
				src[i] = int32(lut[min(int(v), len(lut)-1)])
			}
		}
		switch r.bits {
		case 1:
			clear(r.cur)
			for i, v := range src {
				if v != 0 {
					r.cur[i>>3] |= 0x80 >> (i & 7)
				}
			}
		case 8:
			for i, v := range src {
				r.cur[i*n+k] = uint8(v)
			}
		case 16:
			for i, v := range src {
				binary.BigEndian.PutUint16(r.cur[2*(i*n+k):], uint16(v))
			}
		}
	}
}

// finish ends the stream and describes it.
func (r *raster) finish() (c coded) {
	if r == nil {
		return c
	}
	c.data = r.out.Finish()
	c.tail = strconv.AppendInt([]byte("/BitsPerComponent "), int64(r.bits), 10)
	c.tail = append(c.tail, "/Filter/FlateDecode"...)
	if r.filtered {
		c.tail = append(c.tail, "/DecodeParms<</Predictor 15/Colors "...)
		c.tail = strconv.AppendInt(c.tail, int64(len(r.sources)), 10)
		c.tail = append(c.tail, "/BitsPerComponent "...)
		c.tail = strconv.AppendInt(c.tail, int64(r.bits), 10)
		c.tail = append(c.tail, "/Columns "...)
		c.tail = strconv.AppendInt(c.tail, int64(r.width), 10)
		c.tail = append(c.tail, ">>"...)
	}
	return c
}
