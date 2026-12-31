package flatten

import (
	"strconv"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/jbig2"
	"github.com/jeiang/pdf-flattener-go/internal/jpeg"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// stream finishes the record of a stream object whose dictionary was just copied.
func (w *walker) stream(raw []byte, h *held, k kind, r *rec) {
	d := w.d
	w.made += len(raw)
	c := d.filterChain(h.val(h.filter), h.val(h.parms))
	if c.n > 0 && c.f[c.n-1].id == filterJPX {
		w.jpxImage(h.v, raw, c, k, r)
		return
	}
	encrypted := d.crypt != nil && w.key.num != 0
	if !encrypted && c.passthrough() {
		w.out = appendFilter(w.out, &c)
		if c.n == 1 {
			if p := c.f[0].parms; p.isDict() {
				w.out = append(w.out, "/DecodeParms"...)
				p.passed(w.value(p.buf(), p.i, kAny, 1))
			}
		}
		r.data = raw
		return
	}
	r.job = &job{d: d, v: h.v, raw: raw, chain: c}
	if f := &c.f[max(c.n, 1)-1]; f.id == filterJBIG2 {
		r.job.shared = d.sharedBy(f.parms, 1)
	}
}

// passthrough reports whether the data needs no work: it is plain, or behind a
// single filter that every reader supports.
func (c *chain) passthrough() bool {
	return c.n == 0 || c.n == 1 && (c.f[0].id == filterFlate || c.f[0].id == filterDCT)
}

func appendFilter(out []byte, c *chain) []byte {
	if c.n == 0 {
		return out
	}
	if c.f[0].id == filterDCT {
		return append(out, "/Filter/DCTDecode"...)
	}
	return append(out, "/Filter/FlateDecode"...)
}

// job turns a stream into one behind a standard filter.
type job struct {
	once  sync.Once
	d     *doc
	v     val // the stream's dictionary in the input
	raw   []byte
	chain chain
	pic   *picture // the image the data comes from instead
	soft  bool     // or rather its soft mask

	shared *sharedJBIG2 // what it needs of other streams, or nil
	batch  *batch       // that it is part of, or nil
	done   bool         // likewise, with batch.mu held

	out   pool.Pieces // resulting data
	tail  []byte      // dictionary entries that describe it
	owned bool        // out is from the pool
}

// nsPerByte is about how many nanoseconds it takes to convert a byte behind each filter.
var nsPerByte = [...]int{
	filterFlate: 2, filterDCT: 2, filterLZW: 12, filterA85: 5, filterHex: 10, filterRun: 20,
	filterCCITT: 10, filterJBIG2: 100, filterBrotli: 30, filterCrypt: 2, filterJPX: 75,
}

// cost estimates how many nanoseconds the job takes.
func (j *job) cost() int {
	if j.soft {
		return 0 // comes with the image
	}
	if p := j.pic; p != nil {
		return nsPerByte[filterJPX]*len(j.raw) + 3*p.im.Width*p.im.Height*len(p.im.Components)/2
	}
	n := 5 // for compressing what is plain
	for _, f := range j.chain.list() {
		n = max(n, nsPerByte[f.id])
	}
	return 1000 + n*len(j.raw)
}

// memory estimates how many bytes it takes to convert the stream and to keep the result.
func (j *job) memory() int {
	n := 2 * len(j.raw)
	if p := j.pic; p != nil && !j.soft {
		n += p.im.Memory
	}
	return n + min(j.bitmap(), 12*len(j.raw))
}

// divides reports whether others can help with the job.
func (j *job) divides() bool {
	if j.pic != nil {
		return !j.soft
	}
	id := j.chain.f[0].id
	return len(j.raw) > segment/4 && id != filterCCITT && id != filterJBIG2 && !j.chain.passthrough()
}

func (j *job) run(s *scratch) {
	if j.batch != nil {
		j.batch.convert(j, s)
		return
	}
	j.once.Do(func() {
		if j.pic != nil {
			j.pic.deliver(j, s)
		} else {
			j.convert(s)
		}
	})
}

// convert does so for a stream.
func (j *job) convert(s *scratch) {
	j.d.attempt(len(j.raw), func(limit int) bool { return j.try(s, nil, limit) })
}

// try converts the stream if nothing on the way takes more than limit bytes. If something does,
// but may, it returns false. bits decodes a JBIG2 image, unless it is nil.
func (j *job) try(s *scratch, bits *jbig2.Decoder, limit int) bool {
	c, tail := j.chain, j.tail
	data, owned := j.d.decrypt(j.raw, j.v, &c)
	replace := func(b []byte) {
		if owned {
			pool.Put(data)
		}
		data, owned = b, true
	}
	var kept filter // the last filter, whose prediction the data still carries
	columns := 0
	p := packer{s: s, d: j.d}
	packed := 0
	for !c.passthrough() {
		f := c.f[0]
		var out []byte
		var err error
		if f.id == filterCCITT && c.n == 1 {
			j.d.enter(f, data)
			out, packed, err = j.d.recodeCCITT(s, f.parms, data, j.v, limit)
		} else if f.id == filterJBIG2 && c.n == 1 {
			j.d.enter(f, data)
			out, packed, err = j.d.recodeJBIG2(s, bits, f.parms, data, j.v, limit)
		} else if c.n > 1 || f.id == filterRun && j.d.bilevel(j.v) {
			out, err = j.d.step(f, data, j.v, c.n == 1, limit, nil)
		} else {
			out, err = j.d.step(f, data, j.v, true, limit, p.drain)
		}
		if out == nil && tooLarge(err) && limit < j.d.limit {
			replace(nil)
			return false
		}
		if out == nil {
			break
		}
		if packed > 0 {
			replace(out)
			break
		}
		if c.n > 1 {
			out = j.d.unpredict(f, out)
		} else if f.id == filterFlate || f.id == filterLZW || f.id == filterBrotli {
			kept = f
		}
		replace(out)
		c.drop(1)
		columns = j.d.twoColors(f, j.v, len(out))
	}
	switch {
	case packed > 0:
		tail = appendRows(tail, packed)
	case c.n > 0 && c.passthrough():
		tail = appendFilter(tail, &c)
		tail = j.d.appendParms(tail, c.f[0])
	case c.n > 0:
		if c.f[0].id == filterJBIG2 {
			// No other stream comes along for this one, so what it shares with others goes in front.
			if b, _ := j.d.decoded(j.d.get(c.f[0].parms, "JBIG2Globals"), limit); b != nil {
				replace(append(b, data...))
			}
		}
		tail = j.d.appendOriginal(tail, &c)
		j.d.kept.Add(1)
	case columns > 0 && kept.id == filterUnknown && len(data) >= leastRows:
		out, filtered := s.enc.Rows(pool.Get(len(data)/8+1<<16), data, (columns+7)/8)
		replace(out)
		if !filtered {
			columns = 0
		}
		tail = appendRows(tail, columns)
	case p.begun || len(data) > 64:
		j.out = p.finish(data)
		tail = append(tail, "/Filter/FlateDecode"...)
		tail = j.d.appendParms(tail, kept)
	default:
		if p := j.d.predictor(kept.parms); p.Kind > 1 {
			data = p.Undo(data)
		}
	}
	switch {
	case j.out != nil:
		replace(nil)
	case owned:
		j.out = pool.Pieces{pool.Snug(data)} // it may have to wait
	default:
		j.out = pool.Pieces{data}
	}
	if j.shared != nil {
		j.shared.done(j.d)
	}
	j.d.spend(j.out.Size() + len(tail))
	j.tail, j.owned = tail, owned
	return true
}

// bilevel reports whether the samples of the image v take one bit each.
func (d *doc) bilevel(v val) bool {
	return d.intOr(v, "BitsPerComponent", 0) == 1 || d.get(v, "ImageMask").boolean()
}

// leastRows is the size from which an image with two colors is compressed row by row.
const leastRows = 4096

// recodeCCITT compresses the image that data holds row by row, without going through its
// pixels, and returns how many a row has. If that is not possible or not worthwhile, it
// returns the pixels and 0. The buffer is a pooled one, and nil if limit is not enough for them.
func (d *doc) recodeCCITT(s *scratch, parms val, data []byte, v val, limit int) (out []byte, columns int, err error) {
	p := d.faxParams(parms, v)
	size := (p.Columns + 7) / 8
	c := faxDecoders.Get().(*ccitt.Decoder)
	defer faxDecoders.Put(c)
	if !p.Fits(d.limit) || !c.Start(data, p) {
		out, err := d.decodeCCITT(parms, data, v, limit)
		if tooLarge(err) {
			pool.Put(out)
			return nil, 0, err
		}
		return out, 0, nil
	}
	defer func() { d.toil(c.Work) }()
	var part ccitt.Part
	parts := 0
	next := func() flate.Sparse {
		part = c.Next()
		parts++
		return flate.Sparse(part)
	}
	if size*p.Rows >= leastRows {
		out, ok := s.enc.Sparse(pool.Get(2*len(data)+4096), size+1, next)
		if ok {
			return out, p.Columns, nil
		}
		pool.Put(out)
	}
	if !p.Fits(limit) {
		return nil, 0, ccitt.ErrTooLarge
	}
	if parts > 1 {
		d.toil(c.Work)
		c.Start(data, p)
	}
	if parts != 1 {
		next()
	}
	out = part.Append(pool.Get(p.Rows*size+size+64), size)
	for !part.Last {
		next()
		out = part.Append(out, size)
	}
	return out, 0, nil
}

// recodeJBIG2 does so for a JBIG2 image. c may be nil.
func (d *doc) recodeJBIG2(s *scratch, c *jbig2.Decoder, parms val, data []byte, v val, limit int) (out []byte, columns int, err error) {
	if c == nil {
		c = jbig2.NewDecoder()
		defer c.Close()
	}
	b, w, h, err := d.bitmap(c, parms, data, v, limit)
	if b == nil || tooLarge(err) {
		return nil, 0, err
	}
	size := (w + 7) / 8
	if size*h >= leastRows && w == b.W && h == b.H {
		out, ok := b.Zlib(&s.enc, pool.Get(size*h/8+1<<16))
		if ok {
			return out, w, nil
		}
		pool.Put(out)
	}
	out, err = pixels(b, w, h, limit)
	return out, 0, err
}

// appendRows describes an image that the encoder compressed, with filters for its rows
// unless columns is 0.
func appendRows(out []byte, columns int) []byte {
	out = append(out, "/Filter/FlateDecode"...)
	if columns == 0 {
		return out
	}
	out = append(out, "/DecodeParms<</Predictor 15/BitsPerComponent 1/Columns "...)
	return append(strconv.AppendInt(out, int64(columns), 10), ">>"...)
}

// twoColors returns how many pixels a row has in the size bytes that filter f of the
// image v gave, if they take one bit each, and 0 if not.
func (d *doc) twoColors(f filter, v val, size int) int {
	if f.id == filterCCITT {
		return d.intOr(f.parms, "Columns", 1728)
	}
	w, h := d.intOr(v, "Width", 0), d.intOr(v, "Height", 0)
	if w <= 0 || h <= 0 || (w+7)/8 > size/h || (w+7)/8*h != size {
		return 0
	}
	if f.id != filterJBIG2 && !d.bilevel(v) {
		return 0
	}
	return w
}

// appendParms writes the parameters of f that matter to a Flate or DCT stream.
func (d *doc) appendParms(out []byte, f filter) []byte {
	if !f.parms.isDict() {
		return out
	}
	start := len(out)
	out = append(out, "/DecodeParms<<"...)
	empty := len(out)
	keys := []string{"Predictor", "Colors", "BitsPerComponent", "Columns"}
	if f.id == filterDCT {
		keys = []string{"ColorTransform"}
	}
	for _, key := range keys {
		if n, ok := d.get(f.parms, key).integer(); ok {
			out = append(append(out, '/'), key...)
			out = append(out, ' ')
			out = strconv.AppendInt(out, int64(n), 10)
		}
	}
	if len(out) == empty {
		return out[:start]
	}
	return append(out, ">>"...)
}

// appendOriginal writes the filters left in c under their own names, for data that stays as it
// is, with those of their parameters that are numbers, names, or booleans.
func (d *doc) appendOriginal(out []byte, c *chain) []byte {
	from, to := "[", "]"
	if c.n == 1 {
		from, to = "", "" // Ghostscript draws some JPEG 2000 images differently behind an array
	}
	out = append(append(out, "/Filter"...), from...)
	for _, f := range c.list() {
		out = append(append(out, '/'), f.name...)
	}
	out = append(append(append(out, to...), "/DecodeParms"...), from...)
	for _, f := range c.list() {
		out = append(out, "<<"...)
		for key, v := range f.parms.entries() {
			v = d.deref(v)
			n, number := v.number()
			if !number && v.first() != '/' && !v.boolean() && !hasAt(v.buf(), v.i, "false") {
				continue
			}
			out = append(append(append(out, '/'), key...), ' ')
			if number {
				out = strconv.AppendFloat(out, n, 'f', -1, 64)
			} else {
				end := regularEnd(v.buf(), v.i+1)
				v.passed(end)
				out = append(out, v.buf()[v.i:end]...)
			}
		}
		out = append(out, ">>"...)
	}
	return append(out, to...)
}

// scratch is what one worker uses again and again.
type scratch struct {
	enc  flate.Encoder
	jpeg jpeg.Encoder
	crew *crew // the other workers, nil if there are none
}

const (
	segment = 1 << 16 // size of the parts in which large data is compressed, each on its own
	piece   = 1 << 20 // size of what is in memory at a time of data that can be decoded in pieces
)

// packer makes a zlib stream of data that may come in pieces.
type packer struct {
	s     *scratch
	d     *doc
	out   flate.Joiner
	begun bool // there are segments
}

// drain compresses what it can of the first free bytes of b and moves the rest to the front.
func (p *packer) drain(b []byte, free int) []byte {
	n := free &^ (segment - 1)
	p.d.toil(4 * n)
	p.add(b[:n])
	return b[:copy(b, b[n:])]
}

// add compresses data, which consists of whole segments except at the end of the stream.
func (p *packer) add(data []byte) {
	if len(data) == 0 {
		return
	}
	if !p.begun {
		p.begun = true
		p.out.Start()
	}
	each(p.s, (len(data)+segment-1)/segment, func(s *scratch) (func(int) flate.Segment, func()) {
		return func(i int) flate.Segment {
			part := data[i*segment : min((i+1)*segment, len(data))]
			g := s.enc.Segment(pool.Get(len(part)/2+1024), part)
			g.Data = pool.Snug(g.Data)
			return g
		}, func() {}
	}, func(g flate.Segment) { p.out.Add(g) })
}

// finish returns the stream, which ends with data.
func (p *packer) finish(data []byte) pool.Pieces {
	if !p.begun && len(data) <= segment {
		return pool.Pieces{pool.Snug(p.s.enc.Zlib(pool.Get(len(data)/2+1024), data))}
	}
	p.add(data)
	return p.out.Finish()
}
