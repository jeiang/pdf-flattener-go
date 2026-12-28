package flatten

import (
	"errors"

	"github.com/jeiang/pdf-flattener-go/internal/codec"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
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
		raw := name.b[name.i+1 : regularEnd(name.b, name.i+1)]
		id, short := filterByName(raw)
		if id == filterUnknown {
			id, _ = filterByName(name.name())
		}
		c.long = c.long || short
		c.f[c.n] = filter{id: id, parms: parm}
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
			c.f[0].id = filterUnknown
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
	if d.crypt != nil && v.num != 0 {
		method = d.crypt.streams
		if !d.crypt.metadata && string(v.raw("Type").name()) == "Metadata" {
			method = cryptIdentity
		}
	}
	for i := 0; i < c.n; i++ {
		if c.f[i].id != filterCrypt {
			continue
		}
		if d.crypt != nil && v.num != 0 {
			method = d.crypt.named[string(d.get(c.f[i].parms, "Name").name())]
		}
		copy(c.f[i:], c.f[i+1:c.n])
		c.n--
		i--
	}
	if method == cryptIdentity {
		return raw, false
	}
	return d.crypt.open(method, v.num, v.gen, raw), true
}

var errFilter = errors.New("filter does not produce plain data")

func (d *doc) predictor(parms val) codec.Predictor {
	p := codec.Predictor{Kind: 1, Colors: 1, Bits: 8, Columns: 1}
	if !parms.isDict() {
		return p
	}
	for key, dst := range map[string]*int{"Predictor": &p.Kind, "Colors": &p.Colors, "BitsPerComponent": &p.Bits, "Columns": &p.Columns} {
		if n, ok := d.get(parms, key).integer(); ok {
			*dst = n
		}
	}
	return p
}

// decodeOne applies one general-purpose filter, leaving any prediction in place.
// The result is a pooled buffer.
func (d *doc) decodeOne(f filter, data []byte) ([]byte, error) {
	switch f.id {
	case filterFlate:
		z := decoders.Get().(*flate.Decoder)
		defer decoders.Put(z)
		return z.Zlib(getBuf(4*len(data)+512), data, d.limit)
	case filterLZW:
		early, ok := d.get(f.parms, "EarlyChange").integer()
		return codec.LZW(getBuf(4*len(data)+64), data, !ok || early != 0, d.limit)
	case filterA85:
		return codec.ASCII85(getBuf(len(data)+8), data)
	case filterHex:
		return codec.Hex(getBuf(len(data)/2+8), data)
	case filterRun:
		return codec.RunLength(getBuf(2*len(data)+128), data, d.limit)
	}
	return nil, errFilter
}

// decodeAll applies every filter of c and undoes predictions. The result is a
// pooled buffer that does not share memory with data. On error it holds what
// could be decoded.
func (d *doc) decodeAll(data []byte, c *chain) ([]byte, error) {
	if c.n == 0 {
		return append(getBuf(len(data)), data...), nil
	}
	var firstErr error
	for i, f := range c.list() {
		out, err := d.decodeOne(f, data)
		if i > 0 {
			putBuf(data)
		}
		if out == nil {
			return nil, err
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if f.id == filterFlate || f.id == filterLZW || f.id == filterBrotli {
			out = d.predictor(f.parms).Undo(out)
		}
		data = out
	}
	return data, firstErr
}
