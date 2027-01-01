package jpx

import (
	"encoding/binary"
	"errors"
	"slices"
	"sync/atomic"
	"unsafe"
)

var (
	// ErrFormat reports data that is no JPEG 2000 image.
	ErrFormat = errors.New("jpx: not a JPEG 2000 image")
	// ErrUnsupported reports an image that needs something the decoder does not have.
	ErrUnsupported = errors.New("jpx: unsupported feature")
	// ErrTooLarge reports an image that takes more memory or time than the limit allows.
	ErrTooLarge = errors.New("jpx: image exceeds the size limit")
	// ErrTruncated reports an image whose data is damaged or ends too early.
	ErrTruncated = errors.New("jpx: image data is damaged or incomplete")
)

const (
	maxLevels     = 32
	maxComponents = 64
	unusual       = 1 << 24 // bytes that parameters for single tiles may add without being counted
)

// Component describes the samples of one component.
type Component struct {
	Depth  int
	Signed bool
	dx, dy int // distance of samples on the reference grid
}

// coding is what a COD or COC marker says about a component.
type coding struct {
	levels     int
	cbw, cbh   uint8 // exponents of the code-block size
	style      uint8
	reversible bool
	precincts  [maxLevels + 1]uint8 // exponents by resolution, height in the high half
}

// quant is what a QCD or QCC marker says about a component.
type quant struct {
	kind  uint8 // 0 none, 1 derived from the lowest band, 2 given for each band
	guard int
	steps [3*maxLevels + 1]uint16 // exponent in the upper 5 bits, mantissa in the lower 11
}

type compParams struct {
	coding
	quant
	roi        int
	ownCoding  bool // set for this component in the current header, not by default
	ownQuant   bool
	coded, qtd bool
}

// volume is a progression with its bounds, from a POC marker.
type volume struct {
	res0, res1   int
	comp0, comp1 int
	layers       int
	order        uint8
}

// params are the coding parameters of a tile.
type params struct {
	order    uint8
	layers   int
	mct      bool
	sop, eph bool
	comps    []compParams
	volumes  []volume
}

// tileParts is the data of one tile, still in the pieces the codestream has it in.
type tileParts struct {
	headers [][]byte // marker segments of the tile-part headers
	bodies  [][]byte
	packed  [][]byte // packet headers from the main header
	read    *tile    // parsed ahead of decoding
}

// codestream is a parsed main header with an index of the tiles.
type codestream struct {
	x0, y0, x1, y1   int // image area on the reference grid
	tw, th, tx0, ty0 int
	across, down     int
	comps            []Component
	main             params
	tiles            []tileParts
	complete         bool // the data ends the way it should
	packedHeaders    []numbered
	limit            int          // of the work, in samples
	extra            atomic.Int64 // nanoseconds, see Image.Extra
}

type numbered struct {
	n int
	b []byte
}

func be16(b []byte) int { return int(binary.BigEndian.Uint16(b)) }
func be32(b []byte) int { return int(binary.BigEndian.Uint32(b)) }

func ceilDiv(a, b int) int        { return (a + b - 1) / b }
func ceilShift(a int, n uint) int { return (a + 1<<n - 1) >> n }

const (
	markSOC = 0xff4f
	markCAP = 0xff50
	markSIZ = 0xff51
	markCOD = 0xff52
	markCOC = 0xff53
	markTLM = 0xff55
	markPLM = 0xff57
	markPLT = 0xff58
	markQCD = 0xff5c
	markQCC = 0xff5d
	markRGN = 0xff5e
	markPOC = 0xff5f
	markPPM = 0xff60
	markPPT = 0xff61
	markSOT = 0xff90
	markSOP = 0xff91
	markEPH = 0xff92
	markSOD = 0xff93
	markEOC = 0xffd9
)

// segment splits a marker segment off b: its marker, its contents, and the rest.
func segment(b []byte) (mark int, body, rest []byte, ok bool) {
	if len(b) < 4 {
		return 0, nil, nil, false
	}
	mark = be16(b)
	if mark >= 0xff30 && mark <= 0xff3f {
		return mark, nil, b[2:], true // these have no parameters
	}
	n := be16(b[2:])
	if mark < 0xff00 || n < 2 || n+2 > len(b) {
		return mark, nil, nil, false
	}
	return mark, b[4 : n+2], b[n+2:], true
}

// parseMain reads the main header.
func parseMain(b []byte) (cs *codestream, rest []byte, err error) {
	if len(b) < 2 || be16(b) != markSOC {
		return nil, nil, ErrFormat
	}
	b = b[2:]
	cs = &codestream{}
	for {
		if len(b) >= 2 && (be16(b) == markSOT || be16(b) == markEOC) {
			break
		}
		mark, body, next, ok := segment(b)
		if !ok {
			return nil, nil, ErrFormat
		}
		b = next
		if (mark == markSIZ) == (cs.comps != nil) {
			return nil, nil, ErrFormat // the size comes first, and only once
		}
		switch mark {
		case markSIZ:
			err = cs.size(body)
		case markPPM:
			if len(body) > 0 {
				cs.packedHeaders = append(cs.packedHeaders, numbered{int(body[0]), body[1:]})
			}
		default:
			err = cs.main.marker(mark, body, len(cs.comps))
		}
		if err != nil {
			return nil, nil, err
		}
	}
	for i := range cs.main.comps {
		if c := &cs.main.comps[i]; !c.coded || !c.qtd {
			return nil, nil, ErrFormat
		}
	}
	if cs.comps == nil {
		return nil, nil, ErrFormat
	}
	cs.main.settle()
	return cs, b, nil
}

func (cs *codestream) size(b []byte) error {
	if len(b) < 36 {
		return ErrFormat
	}
	cs.x1, cs.y1, cs.x0, cs.y0 = be32(b[2:]), be32(b[6:]), be32(b[10:]), be32(b[14:])
	cs.tw, cs.th, cs.tx0, cs.ty0 = be32(b[18:]), be32(b[22:]), be32(b[26:]), be32(b[30:])
	n := be16(b[34:])
	b = b[36:]
	if n == 0 || len(b) < 3*n || cs.x0 >= cs.x1 || cs.y0 >= cs.y1 || cs.tw == 0 || cs.th == 0 ||
		cs.tx0 > cs.x0 || cs.ty0 > cs.y0 || cs.tx0+cs.tw <= cs.x0 || cs.ty0+cs.th <= cs.y0 {
		return ErrFormat
	}
	if n > maxComponents {
		return ErrUnsupported
	}
	for i := range n {
		c := Component{Depth: int(b[3*i]&0x7f) + 1, Signed: b[3*i]&0x80 != 0, dx: int(b[3*i+1]), dy: int(b[3*i+2])}
		if c.dx == 0 || c.dy == 0 {
			return ErrFormat
		}
		if c.Depth > 38 {
			return ErrFormat
		}
		cs.comps = append(cs.comps, c)
	}
	cs.across, cs.down = ceilDiv(cs.x1-cs.tx0, cs.tw), ceilDiv(cs.y1-cs.ty0, cs.th)
	if cs.across > 65535/cs.down {
		return ErrFormat
	}
	cs.main.comps = make([]compParams, n)
	return nil
}

// marker applies a marker segment found in a main or tile-part header.
func (p *params) marker(mark int, b []byte, comps int) error {
	// index reads a component number, whose size depends on how many there are.
	index := func() (int, bool) {
		n := 1
		if comps > 256 {
			n = 2
		}
		if len(b) < n {
			return 0, false
		}
		i := int(b[0])
		if n == 2 {
			i = be16(b)
		}
		b = b[n:]
		return i, i < comps
	}
	switch mark {
	case markCOD:
		if len(b) < 10 {
			return ErrFormat
		}
		c, ok, err := parseCoding(b[0], b[5:])
		if !ok || err != nil {
			return cmpErr(err)
		}
		p.sop, p.eph = b[0]&2 != 0, b[0]&4 != 0
		p.order, p.layers, p.mct = b[1], be16(b[2:]), b[4] != 0
		if p.layers == 0 || p.order > 4 {
			return ErrFormat
		}
		for i := range p.comps {
			if !p.comps[i].ownCoding {
				p.comps[i].coding, p.comps[i].coded = c, true
			}
		}
	case markCOC:
		i, ok := index()
		if !ok || len(b) < 6 {
			return nil // a component that does not exist
		}
		c, ok, err := parseCoding(b[0], b[1:])
		if !ok || err != nil {
			return cmpErr(err)
		}
		p.comps[i].coding, p.comps[i].ownCoding = c, true
	case markQCD:
		q, ok := parseQuant(b)
		if !ok {
			return ErrFormat
		}
		for i := range p.comps {
			if !p.comps[i].ownQuant {
				p.comps[i].quant, p.comps[i].qtd = q, true
			}
		}
	case markQCC:
		i, ok := index()
		if !ok {
			return nil
		}
		q, ok := parseQuant(b)
		if !ok {
			return ErrFormat
		}
		p.comps[i].quant, p.comps[i].ownQuant = q, true
	case markRGN:
		if i, ok := index(); ok && len(b) >= 2 && b[0] == 0 {
			p.comps[i].roi = int(b[1])
		}
	case markPOC:
		wide := 1
		if comps > 256 {
			wide = 2
		}
		for n := 5 + 2*wide; len(b) >= n; b = b[n:] {
			v := volume{res0: int(b[0]), comp0: int(b[1]), layers: be16(b[1+wide:]), res1: int(b[3+wide]), comp1: int(b[4+wide]), order: b[n-1]}
			if wide == 2 {
				v.comp0, v.comp1 = be16(b[1:]), be16(b[4+wide:])
			}
			if v.comp1 == 0 {
				v.comp1 = 256 // which does not fit the field
			}
			if v.order > 4 {
				return ErrFormat
			}
			p.volumes = append(p.volumes, v)
		}
	}
	return nil
}

func cmpErr(err error) error {
	if err == nil {
		return ErrFormat
	}
	return err
}

// settle ends a header: what it set for single components becomes a default that
// the next header may override as a whole.
func (p *params) settle() {
	for i := range p.comps {
		p.comps[i].ownCoding, p.comps[i].ownQuant = false, false
	}
}

func parseCoding(flags byte, b []byte) (c coding, ok bool, err error) {
	c = coding{levels: int(b[0]), cbw: b[1]&15 + 2, cbh: b[2]&15 + 2, style: b[3], reversible: b[4] == 1}
	if c.style&styleHT != 0 {
		return c, false, ErrUnsupported
	}
	if c.levels > maxLevels || c.cbw > 10 || c.cbh > 10 || c.cbw+c.cbh > 12 || b[4] > 1 {
		return c, false, nil
	}
	if flags&1 == 0 {
		for i := range c.precincts {
			c.precincts[i] = 0xff
		}
		return c, true, nil
	}
	if len(b) < 6+c.levels {
		return c, false, nil
	}
	copy(c.precincts[:], b[5:6+c.levels])
	for _, p := range c.precincts[1 : c.levels+1] {
		if p&15 == 0 || p>>4 == 0 {
			return c, false, nil
		}
	}
	return c, true, nil
}

func parseQuant(b []byte) (q quant, ok bool) {
	if len(b) < 1 {
		return q, false
	}
	q.kind, q.guard = b[0]&31, int(b[0]>>5)
	b = b[1:]
	switch q.kind {
	case 0:
		for i := range q.steps[:min(len(q.steps), len(b))] {
			q.steps[i] = uint16(b[i]>>3) << 11
		}
	case 1:
		if len(b) < 2 {
			return q, false
		}
		first := be16(b)
		for i := range q.steps {
			// The exponent drops by one for each level above the lowest.
			e := max(0, first>>11-max(0, (i-1)/3))
			q.steps[i] = uint16(e<<11 | first&0x7ff)
		}
	case 2:
		for i := range q.steps[:min(len(q.steps), len(b)/2)] {
			q.steps[i] = uint16(be16(b[2*i:]))
		}
	default:
		return q, false
	}
	return q, true
}

// index finds the tile-parts in b, which starts after the main header.
func (cs *codestream) index(b []byte) {
	cs.tiles = make([]tileParts, cs.across*cs.down)
	packed := cs.splitPacked()
	for {
		if len(b) < 2 {
			return
		}
		if be16(b) == markEOC {
			cs.complete = true
			return
		}
		mark, body, _, ok := segment(b)
		if !ok || mark != markSOT || len(body) < 8 {
			return
		}
		tile, size := be16(body), be32(body[2:])
		part := b
		if size >= 14 && size <= len(b) {
			part, b = b[:size], b[size:]
		} else {
			b = nil
			if n := len(part); size == 0 && n >= 14 && be16(part[n-2:]) == markEOC {
				part = part[:n-2]
				cs.complete = true
			}
		}
		var packets []byte
		if len(packed) > 0 {
			packets, packed = packed[0], packed[1:]
		}
		if tile >= len(cs.tiles) {
			continue
		}
		t := &cs.tiles[tile]
		rest := part[12:]
		for {
			if len(rest) >= 2 && be16(rest) == markSOD {
				t.headers = append(t.headers, part[12:len(part)-len(rest)])
				t.bodies = append(t.bodies, rest[2:])
				if packets != nil {
					t.packed = append(t.packed, packets)
				}
				break
			}
			if _, _, rest, ok = segment(rest); !ok {
				break
			}
		}
	}
}

// splitPacked returns the packet headers of the main header for each tile-part.
func (cs *codestream) splitPacked() [][]byte {
	if cs.packedHeaders == nil {
		return nil
	}
	slices.SortStableFunc(cs.packedHeaders, func(a, b numbered) int { return a.n - b.n })
	var all []byte
	for _, p := range cs.packedHeaders {
		all = append(all, p.b...)
	}
	parts := [][]byte{}
	for len(all) >= 4 {
		n := min(be32(all), len(all)-4)
		parts = append(parts, all[4:4+n:4+n])
		all = all[4+n:]
	}
	return parts
}

// levels returns how many samples take as long as the resolutions of all tiles, if these have
// as many as p says.
func (cs *codestream) levels(p *params) int {
	n := 0
	for i := range p.comps {
		n += p.comps[i].levels + 1
	}
	return n * len(cs.tiles) * levelCost
}

// memory returns about how many bytes it takes to know where everything is in the tiles that
// are in memory at the same time, if these are as p says.
func (cs *codestream) memory(p *params) int {
	const (
		perPrecinct = int(unsafe.Sizeof(precinct{}))
		perBlock    = int(unsafe.Sizeof(block{}) + unsafe.Sizeof(piece{}) + 3*unsafe.Sizeof(node{}))
		perBand     = int(unsafe.Sizeof(band{}))
		perLevel    = int(unsafe.Sizeof(resolution{}))
		perComp     = int(unsafe.Sizeof(tileComp{}))
	)
	n := 3 << 10 // the pool has nothing smaller for the blocks, their pieces, and the nodes
	for i := range p.comps {
		c, sc := &p.comps[i], cs.comps[i]
		w, h := min(cs.tw, cs.x1-cs.x0)/sc.dx, min(cs.th, cs.y1-cs.y0)/sc.dy
		n += perComp
		for r := range c.levels + 1 {
			// Sub-bands are half as large as their resolution, except for the lowest one.
			bands, half := 3, uint(1)
			if r == 0 {
				bands, half = 1, 0
			}
			down, ppx, ppy := uint(c.levels-r), uint(c.precincts[r]&15), uint(c.precincts[r]>>4)
			cbw, cbh := min(uint(c.cbw), ppx-half)+down+half, min(uint(c.cbh), ppy-half)+down+half
			n += perLevel + perBand*bands
			n += perPrecinct * (w>>(down+ppx) + 1) * (h>>(down+ppy) + 1)
			n += perBlock * bands * (w>>cbw + 1) * (h>>cbh + 1)
		}
	}
	return n * min(len(cs.tiles), 2*cs.across)
}

// tileParams returns the parameters of tile t and its packed packet headers, if any.
func (cs *codestream) tileParams(t *tileParts) (*params, []byte, error) {
	p := &cs.main
	own := false
	var packed []numbered
	for part, b := range t.headers {
		for len(b) > 0 {
			mark, body, rest, ok := segment(b)
			if !ok {
				return nil, nil, ErrTruncated
			}
			b = rest
			switch mark {
			case markPPT:
				if len(body) > 0 {
					packed = append(packed, numbered{part<<8 | int(body[0]), body[1:]})
				}
			case markCOD, markCOC, markQCD, markQCC, markRGN, markPOC:
				if !own {
					q := *p
					q.comps, q.volumes = slices.Clone(p.comps), nil
					p, own = &q, true
				}
				if err := p.marker(mark, body, len(cs.comps)); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	if own && (cs.levels(p) > cs.limit || cs.memory(p) > max(unusual, 2*cs.memory(&cs.main))) {
		return nil, nil, ErrTooLarge
	}
	if own && p.volumes == nil {
		p.volumes = cs.main.volumes
	}
	var headers []byte
	for _, b := range t.packed {
		headers = append(headers, b...)
	}
	slices.SortStableFunc(packed, func(a, b numbered) int { return a.n - b.n })
	for _, q := range packed {
		headers = append(headers, q.b...)
	}
	return p, headers, nil
}
