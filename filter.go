package flatten

import (
	"cmp"
	"errors"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/brotli"
	"github.com/jeiang/pdf-flattener-go/internal/ccitt"
	"github.com/jeiang/pdf-flattener-go/internal/codec"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/jbig2"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

type filterID uint8

const (
	filterUnknown filterID = iota
	filterFlate
	filterDCT
	filterLZW
	filterA85
	filterHex
	filterRun
	filterCCITT
	filterJBIG2
	filterJPX
	filterBrotli
	filterCrypt
)

type filter struct {
	id    filterID
	name  []byte // as it is written
	parms val
}

const maxFilters = 8

// chain is a stream's filters in decoding order.
type chain struct {
	n    int
	f    [maxFilters]filter
	long bool // written as an array or with abbreviated or escaped names
}

func (c *chain) list() []filter { return c.f[:c.n] }

func (c *chain) drop(n int) {
	copy(c.f[:], c.f[n:c.n])
	c.n -= n
}

func filterByName(n []byte) (id filterID, short bool) {
	switch string(n) {
	case "FlateDecode":
		return filterFlate, false
	case "DCTDecode":
		return filterDCT, false
	case "LZWDecode":
		return filterLZW, false
	case "ASCII85Decode":
		return filterA85, false
	case "ASCIIHexDecode":
		return filterHex, false
	case "RunLengthDecode":
		return filterRun, false
	case "CCITTFaxDecode":
		return filterCCITT, false
	case "JBIG2Decode":
		return filterJBIG2, false
	case "JPXDecode":
		return filterJPX, false
	case "BrotliDecode":
		return filterBrotli, false
	case "Crypt":
		return filterCrypt, false
	case "Fl":
		return filterFlate, true
	case "DCT":
		return filterDCT, true
	case "LZW":
		return filterLZW, true
	case "A85":
		return filterA85, true
	case "AHx":
		return filterHex, true
	case "RL":
		return filterRun, true
	case "CCF":
		return filterCCITT, true
	}
	return filterUnknown, true
}

// filterChain reads the filters named by the Filter and DecodeParms values of a stream.
func (d *doc) filterChain(names, parms val) (c chain) {
	names, parms = d.deref(names), d.deref(parms)
	add := func(name, parm val) {
		raw := name.buf()[name.i+1 : regularEnd(name.buf(), name.i+1)]
		id, short := filterByName(raw)
		if id == filterUnknown {
			id, _ = filterByName(name.name())
		}
		c.long = c.long || short
		c.f[c.n] = filter{id: id, name: raw, parms: parm}
		c.n++
	}
	if names.first() == '/' {
		if parms.isArray() {
			for p := range parms.elems() {
				parms = d.deref(p)
				break
			}
		}
		add(names, parms)
		return c
	}
	if !names.isArray() {
		return c
	}
	c.long = true
	for name := range names.elems() {
		name = d.deref(name)
		if name.first() != '/' {
			continue
		}
		if c.n == maxFilters {
			c.f[0] = filter{name: []byte("Unknown")} // for nobody to decode only the ones that fit
			return c
		}
		parm := val{}
		if parms.isDict() && c.n == 0 {
			parm = parms
		}
		i := 0
		for p := range parms.elems() {
			if i == c.n {
				parm = d.deref(p)
				break
			}
			i++
		}
		add(name, parm)
	}
	return c
}

func (d *doc) filters(v val) chain {
	parms := v.raw("DecodeParms")
	if parms.isNull() {
		parms = v.raw("DP")
	}
	return d.filterChain(v.raw("Filter"), parms)
}

// decrypt undoes document encryption of the stream v and removes Crypt filters
// from c. With owned, the result is a pooled buffer rather than part of the input.
func (d *doc) decrypt(raw []byte, v val, c *chain) (out []byte, owned bool) {
	method := cryptIdentity
	if d.crypt != nil && v.key.num != 0 {
		method = d.crypt.streams
		if !d.crypt.metadata && string(v.raw("Type").name()) == "Metadata" {
			method = cryptIdentity
		}
	}
	for i := 0; i < c.n; i++ {
		if c.f[i].id != filterCrypt {
			continue
		}
		if d.crypt != nil && v.key.num != 0 {
			method = d.crypt.named[string(d.get(c.f[i].parms, "Name").name())]
		}
		copy(c.f[i:], c.f[i+1:c.n])
		c.n--
		i--
	}
	if method == cryptIdentity {
		return raw, false
	}
	return d.crypt.open(method, v.key, raw), true
}

var errFilter = errors.New("filter does not produce plain data")

func (d *doc) predictor(parms val) codec.Predictor {
	return codec.Predictor{
		Kind:    d.intOr(parms, "Predictor", 1),
		Colors:  d.intOr(parms, "Colors", 1),
		Bits:    d.intOr(parms, "BitsPerComponent", 8),
		Columns: d.intOr(parms, "Columns", 1),
	}
}

// nsPerInput is how many nanoseconds it takes at most to go through a byte behind each filter, from
// which nothing may come: a Flate block can consist of its codes, for example.
var nsPerInput = [...]int{
	filterFlate: 45, filterLZW: 5, filterA85: 1, filterHex: 1, filterRun: 2, filterCCITT: 140,
	filterJBIG2: 40, filterBrotli: 1700, filterCrypt: 0,
}

// enter counts the time that filter f may take for data, whatever comes out of it.
func (d *doc) enter(f filter, data []byte) { d.toil(nsPerInput[f.id] * len(data)) }

// decodeOne applies one filter of the stream v, leaving any prediction in place. The result is
// a pooled buffer of no more than limit bytes. last says that no other filter follows. drain can
// be nil, or take what LZW and RunLength data decodes to before all of it is there.
func (d *doc) decodeOne(f filter, data []byte, v val, last bool, limit int, drain codec.Drain) (out []byte, err error) {
	d.enter(f, data)
	defer func() { d.toil(4 * len(out)) }() // another filter or the limit can leave nothing of it
	size := 4*len(data) + 512
	if !last {
		size = 5*len(data)/4 + 512 // of what is compressed itself
	}
	if drain != nil && (f.id == filterLZW || f.id == filterRun) {
		size, limit = min(size, piece), d.limit // for all pieces together
	}
	size = min(size, limit)
	switch f.id {
	case filterCCITT:
		return d.decodeCCITT(f.parms, data, v, limit)
	case filterJBIG2:
		return d.decodeJBIG2(f.parms, data, v, limit)
	case filterFlate:
		z := decoders.Get().(*flate.Decoder)
		defer decoders.Put(z)
		return z.Zlib(pool.Get(size), data, limit)
	case filterBrotli:
		b := brotliDecoders.Get().(*brotli.Decoder)
		defer brotliDecoders.Put(b)
		return b.Decode(pool.Get(size), data, limit)
	case filterLZW:
		early, ok := d.get(f.parms, "EarlyChange").integer()
		return codec.LZW(pool.Get(size), data, !ok || early != 0, limit, drain)
	case filterA85:
		if size = len(data); size > limit/2 {
			size = limit // so that there is no third large buffer if a letter stands for four bytes
		}
		return codec.ASCII85(pool.Get(size+8), data, limit)
	case filterHex:
		return codec.Hex(pool.Get(len(data)/2+8), data)
	case filterRun:
		return codec.RunLength(pool.Get(size), data, limit, drain)
	}
	return nil, errFilter
}

// step does so, but returns nothing of a result that exceeds the limit.
func (d *doc) step(f filter, data []byte, v val, last bool, limit int, drain codec.Drain) ([]byte, error) {
	out, err := d.decodeOne(f, data, v, last, limit, drain)
	if tooLarge(err) {
		pool.Put(out)
		return nil, err
	}
	return out, err
}

func tooLarge(err error) bool {
	return err == flate.ErrTooLarge || err == codec.ErrTooLarge || err == brotli.ErrTooLarge || err == jbig2.ErrTooLarge || err == ccitt.ErrTooLarge
}

func (d *doc) intOr(v val, key string, otherwise int) int {
	if n, ok := d.get(v, key).integer(); ok {
		return n
	}
	return otherwise
}

func (d *doc) faxParams(parms, v val) ccitt.Params {
	p := ccitt.Params{
		K:         d.intOr(parms, "K", 0),
		Columns:   d.intOr(parms, "Columns", 1728),
		Rows:      d.intOr(parms, "Rows", 0),
		ByteAlign: d.get(parms, "EncodedByteAlign").boolean(),
		BlackIs1:  d.get(parms, "BlackIs1").boolean(),
	}
	if w, h := d.intOr(v, "Width", 0), d.intOr(v, "Height", 0); w > 0 && h > 0 && p.Columns > 0 {
		// The image takes as many bytes as it needs, however they divide into rows.
		stride := (p.Columns + 7) / 8
		if p.Rows = -1; (w+7)/8 <= d.limit/h {
			p.Rows = ((w+7)/8*h + stride - 1) / stride
		}
	}
	return p
}

func (d *doc) decodeCCITT(parms val, data []byte, v val, limit int) ([]byte, error) {
	p := d.faxParams(parms, v)
	if !p.Fits(limit) {
		return nil, ccitt.ErrTooLarge
	}
	c := faxDecoders.Get().(*ccitt.Decoder)
	defer faxDecoders.Put(c)
	defer func() { d.toil(c.Work) }()
	out, _, err := c.Decode(pool.Get(p.Rows*((p.Columns+7)/8)+p.Columns/8+64), data, p, limit)
	return out, err
}

var (
	faxDecoders    = sync.Pool{New: func() any { return new(ccitt.Decoder) }}
	brotliDecoders = sync.Pool{New: func() any { return new(brotli.Decoder) }}
)

// sharedJBIG2 is a JBIG2Globals stream, decoded once for all images that use it.
type sharedJBIG2 struct {
	mu   sync.Mutex
	g    *jbig2.Globals // nil before the first image and after the last one
	left int            // images to come
}

// sharedBy returns what the JBIG2 images with the given parameters share, or nil if that is
// nothing. more is how many of them there are to come.
func (d *doc) sharedBy(parms val, more int) *sharedJBIG2 {
	ref := parms.raw("JBIG2Globals")
	if ref.isNull() {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	num := uint32(ref.ref())
	s := d.shared[num]
	if s == nil {
		if d.shared == nil {
			d.shared = make(map[uint32]*sharedJBIG2)
		}
		s = new(sharedJBIG2)
		d.shared[num] = s
	}
	s.left += more
	return s
}

// globals returns the decoded stream that parms names, or an error if limit is not enough for it.
func (s *sharedJBIG2) globals(d *doc, parms val, limit int) (*jbig2.Globals, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.g != nil {
		return s.g, nil
	}
	b, err := d.decoded(d.deref(parms.raw("JBIG2Globals")), limit)
	defer func() { pool.Put(b) }()
	if tooLarge(err) && limit == d.limit {
		panic(ErrTooLarge) // images without it would be of no use to anybody
	}
	if tooLarge(err) {
		return nil, err
	}
	g := jbig2.ParseGlobals(b, limit)
	d.toil(g.Work)
	if tooLarge(g.Err) && limit < d.limit {
		g.Close()
		return nil, g.Err
	}
	d.hold(g.Memory)
	s.g = g
	return g, nil
}

// done is to be called after each of the images that sharedBy was told of. Nobody else may use
// the globals.
func (s *sharedJBIG2) done(d *doc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.left--; s.left == 0 && s.g != nil {
		d.held.Add(int64(-s.g.Memory))
		s.g.Close()
		s.g = nil
	}
}

func (d *doc) decodeJBIG2(parms val, data []byte, v val, limit int) ([]byte, error) {
	if s := d.sharedBy(parms, 1); s != nil {
		defer s.done(d)
	}
	c := jbig2.NewDecoder()
	defer c.Close()
	b, w, h, err := d.bitmap(c, parms, data, v, limit)
	if b == nil {
		return nil, err
	}
	out, tooMany := pixels(b, w, h, limit)
	return out, cmp.Or(tooMany, err)
}

// pixels returns w x h pixels of b in a pooled buffer, unless they take more than limit bytes.
func pixels(b *jbig2.Bitmap, w, h, limit int) ([]byte, error) {
	size := (w + 7) / 8
	if h > 0 && size > limit/h {
		return nil, jbig2.ErrTooLarge
	}
	return b.Append(pool.Get(size*h+8), w, h), nil
}

// bitmap decodes the JBIG2 image v and returns the size it should have. The bitmap can
// be used until c is.
func (d *doc) bitmap(c *jbig2.Decoder, parms val, data []byte, v val, limit int) (b *jbig2.Bitmap, w, h int, err error) {
	var globals *jbig2.Globals
	if s := d.sharedBy(parms, 0); s != nil {
		if globals, err = s.globals(d, parms, limit); err != nil {
			return nil, 0, 0, err
		}
	}
	w, h = d.intOr(v, "Width", 0), d.intOr(v, "Height", 0)
	b, err = c.Decode(data, globals, w, h, limit)
	d.toil(c.Work)
	if b != nil && (w <= 0 || h <= 0) {
		w, h = b.W, b.H
	}
	return b, w, h, err
}

// decodeAll applies every filter of c and undoes predictions. The result is a
// pooled buffer that does not share memory with data. On error it holds what
// could be decoded.
func (d *doc) decodeAll(data []byte, c *chain, v val, limit int) ([]byte, error) {
	if c.n == 0 {
		return append(pool.Get(len(data)), data...), nil
	}
	var firstErr error
	for i, f := range c.list() {
		out, err := d.decodeOne(f, data, v, i == c.n-1, limit, nil)
		if i > 0 {
			pool.Put(data)
		}
		if out == nil {
			return nil, err
		}
		if err != nil && (firstErr == nil || tooLarge(err)) {
			firstErr = err
		}
		data = d.unpredict(f, out)
	}
	return data, firstErr
}
