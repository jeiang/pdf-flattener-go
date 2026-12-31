package jpx

import (
	"cmp"
	"math/bits"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

const (
	maxBlocks    = 1 << 24 // code-blocks in one tile
	maxPrecincts = 1 << 18 // precincts beyond one for each byte of data, shared by the tiles
	maxIdle      = 1 << 24 // see headerBits, beyond what the samples and the data of a tile allow; shared by the tiles
	usualBlocks  = 1 << 14 // code-blocks that there is memory for from the start
	keptBytes    = 1 << 20 // that a tile may have for the next image to use it
)

// block is the state of a code-block between packets.
type block struct {
	first, last int32 // pieces of its data, -1 for none
	passes      uint8
	lblock      uint8
	missing     uint8 // bit planes above the first coded one
	included    bool
	_           [4]uint8 // up to a size that the pool takes
}

// piece is what one packet adds to one codeword segment.
type piece struct {
	pos, size uint32
	next      int32
	passes    uint8
}

// node is a node of a tag tree: a lower bound of its value, or the value itself.
type node struct {
	low   uint16
	known bool
}

// grid is the part of a precinct that lies in one sub-band.
type grid struct {
	cx, cy    int32 // position of the first code-block, in code-blocks
	nx, ny    int32
	blocks    int32 // index of the first
	inclusion int32 // index of the first node of each tag tree
	missing   int32
}

type precinct struct {
	layer int32 // the next one to come
	open  bool  // grids are set
	grids [3]grid
}

type band struct {
	x0, y0, x1, y1 int
	orient         uint8 // 0 LL, 1 HL, 2 LH, 3 HH
	planes         int
	nominal        float64 // quantization step before the gain of the sub-band
	step           float32
	rows           []atomic.Pointer[blockRow] // decoded and still needed, by position
	dropped        int                        // rows before this one are not
	busy           bool                       // some of these were not complete
}

type resolution struct {
	x0, y0, x1, y1 int
	ppx, ppy       uint
	px, py         int // position of the first precinct, in precincts
	nx, ny         int
	cbw, cbh       uint // exponents of the code-block size
	bands          []band
	precincts      []precinct
}

type tileComp struct {
	*compParams
	mixed          bool // the tile uses the component transform
	x0, y0, x1, y1 int
	res            []resolution
}

// tile is one tile while it is decoded.
type tile struct {
	x0, y0, x1, y1 int
	p              *params
	comps          []tileComp
	rows           []atomic.Pointer[blockRow] // of all sub-bands
	data           []byte
	joined         bool // data is a copy
	blocks         []block
	pieces         []piece
	nodes          []node
	truncated      bool // packets are missing or cut short

	// Decoding.mu protects these.
	helpers int  // readers that look for something to decode in it
	over    bool // it can be recycled once there are none
}

var tiles = sync.Pool{New: func() any { return new(tile) }}

// recycle takes the memory back, which nothing may use afterwards.
func (t *tile) recycle() {
	pool.Put(t.blocks)
	pool.Put(t.pieces)
	pool.Put(t.nodes)
	if t.joined {
		pool.Put(t.data)
	}
	*t = tile{comps: t.comps, rows: t.rows}
	kept := 8 * cap(t.rows)
	for i := range t.comps {
		c := &t.comps[i]
		c.compParams = nil
		for r := range c.res {
			kept += int(unsafe.Sizeof(resolution{})) + 3*int(unsafe.Sizeof(band{})) + cap(c.res[r].precincts)*int(unsafe.Sizeof(precinct{}))
		}
	}
	if kept <= keptBytes {
		tiles.Put(t)
	}
}

func grow[T any](s []T, n int) []T {
	if n > cap(s) {
		return make([]T, n)
	}
	return s[:n]
}

// Squared scaling of the low-pass filter of the 9-7 transform. It is folded into
// the quantization steps, which leaves the lifting steps as the whole transform.
const scale97 = 1.230174104914001

// layout computes where everything in tile number n lies (Annex B).
func (cs *codestream) layout(n int, p *params) (*tile, error) {
	col, row := n%cs.across, n/cs.across
	t := tiles.Get().(*tile)
	t.p = p
	t.x0, t.y0 = max(cs.tx0+col*cs.tw, cs.x0), max(cs.ty0+row*cs.th, cs.y0)
	t.x1, t.y1 = min(cs.tx0+(col+1)*cs.tw, cs.x1), min(cs.ty0+(row+1)*cs.th, cs.y1)
	t.comps = grow(t.comps, len(cs.comps))
	total := 0
	for i := range t.comps {
		c, sc := &t.comps[i], cs.comps[i]
		c.compParams, c.mixed = &p.comps[i], p.mct
		c.x0, c.y0 = ceilDiv(t.x0, sc.dx), ceilDiv(t.y0, sc.dy)
		c.x1, c.y1 = ceilDiv(t.x1, sc.dx), ceilDiv(t.y1, sc.dy)
		c.res = grow(c.res, c.levels+1)
		for r := range c.res {
			if err := c.layout(r, sc.Depth); err != nil {
				return nil, err
			}
			nx, ny := c.res[r].nx, c.res[r].ny
			if nx > maxBlocks || ny > maxBlocks || total+nx*ny > maxBlocks {
				return nil, ErrTooLarge
			}
			total += nx * ny
		}
	}
	count := func(c, r int, b *band) int {
		if b.y0 >= b.y1 {
			return 0
		}
		cbh := t.comps[c].res[r].cbh
		return (b.y1-1)>>cbh - b.y0>>cbh + 1
	}
	n, total = 0, 0
	t.eachBand(func(c, r int, b *band) {
		rows := count(c, r, b)
		n += rows
		if total < usualBlocks && b.x0 < b.x1 {
			cbw := t.comps[c].res[r].cbw
			total += rows * ((b.x1-1)>>cbw - b.x0>>cbw + 1)
		}
	})
	total = min(total, usualBlocks)
	t.blocks, t.pieces, t.nodes = pool.Of[block](total), pool.Of[piece](total), pool.Of[node](3*total)
	t.rows = grow(t.rows, n)
	clear(t.rows)
	rows := t.rows
	t.eachBand(func(c, r int, b *band) {
		n := count(c, r, b)
		b.rows, rows = rows[:n:n], rows[n:]
	})
	return t, nil
}

func (c *tileComp) layout(r, depth int) error {
	res := &c.res[r]
	*res = resolution{bands: res.bands, precincts: res.precincts}
	n := uint(c.levels - r)
	res.x0, res.y0, res.x1, res.y1 = ceilShift(c.x0, n), ceilShift(c.y0, n), ceilShift(c.x1, n), ceilShift(c.y1, n)
	res.ppx, res.ppy = uint(c.precincts[r]&15), uint(c.precincts[r]>>4)
	if res.x0 < res.x1 && res.y0 < res.y1 {
		res.px, res.py = res.x0>>res.ppx, res.y0>>res.ppy
		res.nx = ceilShift(res.x1, res.ppx) - res.px
		res.ny = ceilShift(res.y1, res.ppy) - res.py
	}
	nb, bands := n+1, 3
	shrink := uint(1) // precincts are given at twice the scale of the bands
	if r == 0 {
		nb, bands, shrink = n, 1, 0
	}
	res.cbw, res.cbh = min(uint(c.cbw), res.ppx-shrink), min(uint(c.cbh), res.ppy-shrink)
	res.bands = grow(res.bands, bands)
	for i := range res.bands {
		b, o := &res.bands[i], uint8(i+1)
		if r == 0 {
			o = 0
		}
		*b = band{orient: o}
		var dx, dy int
		if nb > 0 {
			dx, dy = int(o&1)<<(nb-1), int(o>>1)<<(nb-1)
		}
		b.x0, b.x1 = ceilShift(c.x0-dx, nb), ceilShift(c.x1-dx, nb)
		b.y0, b.y1 = ceilShift(c.y0-dy, nb), ceilShift(c.y1-dy, nb)
		at := 0
		if r > 0 {
			at = 3*(r-1) + 1 + i
		}
		s := c.steps[at]
		exp, mant := int(s>>11), float64(s&0x7ff)
		b.planes = c.guard + exp - 1
		if !c.reversible {
			b.nominal = (1 + mant/2048) * pow2(depth-exp)
			f := b.nominal * pow2(bits.OnesCount8(o))
			for range 2 * int(nb) {
				f *= scale97
			}
			for range 2 * bits.OnesCount8(o) {
				f /= scale97
			}
			b.step = float32(f)
		}
	}
	return nil
}

func pow2(n int) float64 {
	if n < 0 {
		return 1 / float64(uint64(1)<<-n)
	}
	return float64(uint64(1) << n)
}

// open sets up the grids of precinct k of a resolution.
func (t *tile) open(res *resolution, k int) (*precinct, error) {
	p := &res.precincts[k]
	if p.open {
		return p, nil
	}
	p.open = true
	i, j := res.px+k%res.nx, res.py+k/res.nx
	shrink := uint(1)
	if len(res.bands) == 1 {
		shrink = 0
	}
	ppx, ppy := res.ppx-shrink, res.ppy-shrink
	for n := range res.bands {
		b, g := &res.bands[n], &p.grids[n]
		x0, x1 := max(b.x0, i<<ppx), min(b.x1, (i+1)<<ppx)
		y0, y1 := max(b.y0, j<<ppy), min(b.y1, (j+1)<<ppy)
		if x0 >= x1 || y0 >= y1 {
			continue
		}
		cx, cy := x0>>res.cbw, y0>>res.cbh
		nx, ny := ceilShift(x1, res.cbw)-cx, ceilShift(y1, res.cbh)-cy
		if len(t.blocks)+nx*ny > maxBlocks {
			return nil, ErrTooLarge
		}
		*g = grid{cx: int32(cx), cy: int32(cy), nx: int32(nx), ny: int32(ny), blocks: int32(len(t.blocks))}
		t.blocks = pool.More(t.blocks, nx*ny)
		for range nx * ny {
			t.blocks = append(t.blocks, block{first: -1, last: -1, lblock: 3})
		}
		size := treeSize(nx, ny)
		g.inclusion = int32(len(t.nodes))
		g.missing = g.inclusion + int32(size)
		t.nodes = append(pool.More(t.nodes, 2*size), make([]node, 2*size)...)
	}
	return p, nil
}

func treeSize(nx, ny int) int {
	n := nx * ny
	for nx > 1 || ny > 1 {
		nx, ny = (nx+1)/2, (ny+1)/2
		n += nx * ny
	}
	return n
}

// headerBits reads packet headers (B.10.1).
type headerBits struct {
	b    []byte
	pos  int
	cur  byte
	n    uint
	over bool // read past the end
	idle int  // how much longer to go over packets and code-blocks that have nothing new, in steps of 2 ns
}

// pass takes n steps from what is left for h to be idle.
func (r *headerBits) pass(n int) error {
	if r.idle -= n; r.idle < 0 {
		return ErrTruncated
	}
	return nil
}

func (r *headerBits) bit() int {
	if r.n == 0 {
		r.n = 8
		if r.cur == 0xff {
			r.n = 7
		}
		if r.pos < len(r.b) {
			r.cur = r.b[r.pos]
			r.pos++
		} else {
			r.cur, r.over = 0, true
		}
	}
	r.n--
	return int(r.cur>>r.n) & 1
}

func (r *headerBits) bits(n int) int {
	v := 0
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

// align ends a packet header, which takes whole bytes and does not end in 0xFF.
func (r *headerBits) align() {
	if r.cur == 0xff && r.pos < len(r.b) {
		r.pos++
	}
	r.cur, r.n = 0, 0
}

// passes reads the number of coding passes (table B.4).
func (r *headerBits) passes() int {
	if r.bit() == 0 {
		return 1
	}
	if r.bit() == 0 {
		return 2
	}
	if n := r.bits(2); n < 3 {
		return 3 + n
	}
	if n := r.bits(5); n < 31 {
		return 6 + n
	}
	return 37 + r.bits(7)
}

// tag decodes the value of leaf (x, y) of a tag tree as far as needed to compare
// it with limit. ok means the value is known, and below limit.
func (r *headerBits) tag(tree []node, nx, ny, x, y, limit int) (value int, ok bool) {
	var path [32]int32
	depth, base, low := 0, 0, 0
	for {
		at := base + y*nx + x
		if n := &tree[at]; n.known || int(n.low) >= limit {
			// The nodes above were settled before this one.
			low = int(n.low)
			ok = low < limit
			break
		}
		path[depth%len(path)] = int32(at)
		depth++
		if nx <= 1 && ny <= 1 {
			break
		}
		base += nx * ny
		nx, ny, x, y = (nx+1)>>1, (ny+1)>>1, x>>1, y>>1
	}
	for depth--; depth >= 0; depth-- {
		n := &tree[path[depth%len(path)]]
		ok = false
		for low = max(low, int(n.low)); low < limit; low++ {
			if r.bit() != 0 {
				n.known, ok = true, true
				break
			}
		}
		n.low = uint16(min(low, 65535))
	}
	return low, ok
}

// packet reads the next packet of the precinct: its header from h, its body from
// t.data at pos. It returns the position after the body.
func (t *tile) packet(c *tileComp, res *resolution, k, layer int, h *headerBits, pos int) (int, error) {
	p, err := t.open(res, k)
	if err != nil {
		return pos, err
	}
	p.layer = int32(layer + 1)
	inline := &h.b[0] == &t.data[0]
	if t.p.sop && pos+6 <= len(t.data) && be16(t.data[pos:]) == markSOP {
		pos += 6
	}
	if inline {
		h.pos = pos
	}
	added := t.pieces[len(t.pieces):]
	if h.bit() != 0 {
		start := len(t.pieces)
		ok := true
		for n := 0; n < len(res.bands) && ok; n++ {
			ok = t.contributions(c, &p.grids[n], layer, h)
		}
		added = t.pieces[start:]
		if !ok {
			for i := range added { // nothing is known about where their data is
				added[i].size, added[i].passes = 0, 0
			}
			return pos, ErrTruncated
		}
	}
	h.align()
	if t.p.eph && h.pos+2 <= len(h.b) && be16(h.b[h.pos:]) == markEPH {
		h.pos += 2
	}
	if inline {
		pos = h.pos
	}
	for i := range added {
		q := &added[i]
		q.pos = uint32(pos)
		if int(q.size) > len(t.data)-pos {
			q.size = uint32(len(t.data) - pos)
			err = ErrTruncated
		}
		pos += int(q.size)
	}
	return pos, err
}

// contributions reads what a packet header says about the code-blocks of one
// band. It returns false if that cannot be right.
func (t *tile) contributions(c *tileComp, g *grid, layer int, h *headerBits) bool {
	nx, ny := int(g.nx), int(g.ny)
	if nx == 0 {
		return true
	}
	blocks := t.blocks[g.blocks:][:nx*ny]
	if h.pass(4*len(blocks)) != nil {
		return false
	}
	inclusion, missing := t.nodes[g.inclusion:g.missing], t.nodes[g.missing:]
	x, y := -1, 0
	for i := range blocks {
		if x++; x == nx {
			x, y = 0, y+1
		}
		b := &blocks[i]
		if b.included {
			if h.bit() == 0 {
				continue
			}
		} else {
			if _, ok := h.tag(inclusion, nx, ny, x, y, layer+1); !ok {
				continue
			}
			v, ok := h.tag(missing, nx, ny, x, y, 80)
			if !ok {
				return false
			}
			b.included, b.missing = true, uint8(v)
		}
		passes := h.passes()
		for h.bit() != 0 {
			if b.lblock++; b.lblock > 32 {
				return false
			}
		}
		if h.over || int(b.passes)+passes > 255 {
			return false
		}
		for passes > 0 {
			n := min(passes, segmentPasses(c.style, int(b.passes)))
			at := int32(len(t.pieces))
			t.pieces = append(pool.More(t.pieces, 1), piece{
				size: uint32(h.bits(int(b.lblock) + bits.Len(uint(n)) - 1)), next: -1, passes: uint8(n),
			})
			if b.last >= 0 {
				t.pieces[b.last].next = at
			} else {
				b.first = at
			}
			b.last = at
			b.passes += uint8(n)
			passes -= n
		}
	}
	return !h.over
}

// step is one precinct in the order of a progression.
type step struct {
	y, x    int
	comp, r int32
	k       int32
}

// packets reads all packets of the tile in the order its progression has them in
// (B.12). What cannot be read is left out.
func (t *tile) packets(cs *codestream, headers []byte) error {
	share := float64(t.x1-t.x0) / float64(cs.x1-cs.x0) * float64(t.y1-t.y0) / float64(cs.y1-cs.y0)
	most := len(t.data) + len(headers) + 1024 + int(share*maxPrecincts)
	left := most
	mostIdle := 64*(len(t.data)+len(headers)) + 1024 + int(share*maxIdle)
	for i := range t.comps {
		c := &t.comps[i]
		mostIdle += 4 * (c.x1 - c.x0) * (c.y1 - c.y0)
		for r := range c.res {
			res := &c.res[r]
			if left -= res.nx * res.ny; left < 0 {
				return ErrTooLarge
			}
			res.precincts = grow(res.precincts, res.nx*res.ny)
			clear(res.precincts)
		}
	}
	h := &headerBits{b: headers, idle: mostIdle}
	defer func() { cs.extra.Add(int64(150*(most-left) + 2*(mostIdle-h.idle))) }()
	if len(t.data) == 0 {
		t.truncated = true
		return nil
	}
	if len(headers) == 0 {
		h.b = t.data
	}
	pos := 0
	take := func(c *tileComp, res *resolution, k, layer int) error {
		if int(res.precincts[k].layer) != layer {
			return h.pass(1) // an earlier progression had it
		}
		if pos >= len(t.data) && len(headers) == 0 || h.pos >= len(h.b) {
			return ErrTruncated
		}
		var err error
		pos, err = t.packet(c, res, k, layer, h, pos)
		return err
	}
	volumes := t.p.volumes
	if len(volumes) == 0 {
		volumes = []volume{{res1: maxLevels + 1, comp1: len(t.comps), layers: t.p.layers, order: t.p.order}}
	}
	for _, v := range volumes {
		v.layers = min(v.layers, t.p.layers)
		v.comp1 = min(v.comp1, len(t.comps))
		levels := 0
		for i := v.comp0; i < v.comp1; i++ {
			levels = max(levels, t.comps[i].levels+1)
		}
		v.res1 = min(v.res1, levels)
		err := h.pass(16)
		if err == nil && v.res0 < v.res1 {
			err = t.progress(cs, v, h, take)
		}
		if err == ErrTruncated {
			t.truncated = true
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (t *tile) progress(cs *codestream, v volume, h *headerBits, take func(c *tileComp, res *resolution, k, layer int) error) error {
	// all takes a layer of every precinct of a resolution level.
	all := func(r, layer int) error {
		if err := h.pass(1 + max(0, v.comp1-v.comp0)); err != nil {
			return err
		}
		for i := v.comp0; i < v.comp1; i++ {
			c := &t.comps[i]
			if r >= len(c.res) {
				continue
			}
			for k := range c.res[r].precincts {
				if err := take(c, &c.res[r], k, layer); err != nil {
					return err
				}
			}
		}
		return nil
	}
	switch v.order {
	case 0:
		for layer := range v.layers {
			for r := v.res0; r < v.res1; r++ {
				if err := all(r, layer); err != nil {
					return err
				}
			}
		}
		return nil
	case 1:
		for r := v.res0; r < v.res1; r++ {
			for layer := range v.layers {
				if err := all(r, layer); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// The other orders go by position on the reference grid.
	var steps []step
	for i := v.comp0; i < v.comp1; i++ {
		c := &t.comps[i]
		for r := v.res0; r < min(v.res1, len(c.res)); r++ {
			res := &c.res[r]
			up := uint(c.levels - r)
			for k := range res.precincts {
				s := step{comp: int32(i), r: int32(r), k: int32(k)}
				s.x = (res.px + k%res.nx) << res.ppx << up * cs.comps[i].dx
				s.y = (res.py + k/res.nx) << res.ppy << up * cs.comps[i].dy
				s.x, s.y = max(s.x, t.x0), max(s.y, t.y0)
				steps = append(steps, s)
			}
		}
	}
	if err := h.pass(32 * len(steps)); err != nil {
		return err
	}
	slices.SortFunc(steps, func(a, b step) int {
		byRes, byComp := cmp.Compare(a.r, b.r), cmp.Compare(a.comp, b.comp)
		byPlace := cmp.Or(cmp.Compare(a.y, b.y), cmp.Compare(a.x, b.x))
		switch v.order {
		case 2:
			return cmp.Or(byRes, byPlace, byComp)
		case 3:
			return cmp.Or(byPlace, byComp, byRes)
		}
		return cmp.Or(byComp, byPlace, byRes)
	})
	for _, s := range steps {
		c := &t.comps[s.comp]
		for layer := range v.layers {
			if err := take(c, &c.res[s.r], int(s.k), layer); err != nil {
				return err
			}
		}
	}
	return nil
}
