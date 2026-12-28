package flatten

import (
	"errors"
	"fmt"
	"math/bits"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
)

const (
	firstPage   = 3        // objects 1 and 2 are the catalog and the page tree root
	inlineData  = 16 << 10 // stream data up to this size is copied next to its dictionary
	chunkBytes  = 1 << 20
	chunkRecs   = 512
	windowPer   = 4 // chunks in flight per worker
	maxClassic  = 9_999_999_999
	header      = "%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"
	streamOpen  = ">>\nstream\n"
	streamClose = "\nendstream"
	objectClose = "\nendobj\n"
)

// slot is one object in output order.
type slot struct {
	num    uint32
	idx    uint32 // in the walker's records, its extras, or the page records
	walker uint16
	from   slotSource
}

type slotSource uint8

const (
	fromRecs slotSource = iota
	fromExtras
	fromPages
)

type pageRec struct {
	rec
	walker uint16
}

// engine carries one document through copying, numbering, and writing.
type engine struct {
	d       *doc
	workers int
	pages   []page
	nodes   []node
	walkers []*walker
	mark    []uint32
	done    []pageRec
	seq     []slot
	offs    []int64 // file position of each output object
	failure atomic.Pointer[error]
}

// parallel runs f on n goroutines. A panic, which only an unforeseen input can
// cause, becomes the engine's error instead of ending the process. So does a fault, which
// is what reading a mapped file leads to once someone cuts it short.
func (e *engine) parallel(n int, f func(i int)) {
	guarded := func(i int) {
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
		defer func() {
			if r := recover(); r != nil {
				err := fmt.Errorf("flatten: internal error: %v", r)
				if _, ok := r.(interface{ Addr() uintptr }); ok {
					err = ErrChanged
				}
				e.failure.CompareAndSwap(nil, &err)
			}
		}()
		f(i)
	}
	if n <= 1 {
		guarded(0)
		return
	}
	var wg sync.WaitGroup
	for i := 1; i < n; i++ {
		wg.Go(func() { guarded(i) })
	}
	guarded(0)
	wg.Wait()
}

func (e *engine) err() error {
	if p := e.failure.Load(); p != nil {
		return *p
	}
	return nil
}

// copyPages runs the walkers over all pages.
func (e *engine) copyPages() {
	e.done = make([]pageRec, len(e.pages)+1) // the last one is the catalog
	var next atomic.Int64
	batch := max(1, min(16, len(e.pages)/(4*e.workers)))
	e.parallel(e.workers, func(i int) {
		w := e.walkers[i]
		if i == 0 {
			e.done[len(e.pages)] = pageRec{w.catalog(), 0}
			w.drain()
		}
		for {
			at := int(next.Add(int64(batch))) - batch
			if at >= len(e.pages) {
				return
			}
			for p := at; p < min(at+batch, len(e.pages)); p++ {
				e.done[p] = pageRec{w.page(&e.pages[p], e.nodes), uint16(i)}
				w.drain()
			}
		}
	})
}

// assign gives every copied object its number: pages first, then the rest in the
// order of the input, then objects made along the way. Afterwards mark holds the
// first new number of each input object above its kind bits.
func (e *engine) assign() error {
	next := uint32(firstPage + len(e.pages))
	for num, m := range e.mark {
		if m != 0 {
			e.mark[num] = m | next<<8
			next += uint32(bits.OnesCount32(m))
		}
	}
	first := uint32(firstPage + len(e.pages))
	made := 0
	for _, w := range e.walkers {
		made += len(w.extras)
	}
	if int(next)+made >= 1<<24 {
		return ErrTooLarge
	}
	objects := make([]slot, next-first, int(next-first)+made+len(e.done))
	for i, w := range e.walkers {
		for k := range w.recs {
			num := e.numberOf(ref{num: w.recs[k].num, kind: w.recs[k].kind})
			objects[num-first] = slot{num, uint32(k), uint16(i), fromRecs}
		}
	}
	e.seq = make([]slot, 0, len(e.done)+len(objects)+made)
	add := func(s slot) {
		e.seq = append(e.seq, s)
		r := e.rec(s)
		for x := r.extra0; x < r.extra1; x++ {
			e.seq = append(e.seq, slot{next, x, s.walker, fromExtras})
			next++
		}
	}
	add(slot{1, uint32(len(e.pages)), 0, fromPages})
	for i := range e.pages {
		add(slot{uint32(firstPage + i), uint32(i), e.done[i].walker, fromPages})
	}
	if made == 0 {
		e.seq = append(e.seq, objects...)
	} else {
		for _, s := range objects {
			add(s)
		}
	}
	e.offs = make([]int64, next)
	return nil
}

func (e *engine) numberOf(x ref) uint32 {
	if int(x.num) >= len(e.mark) {
		return 0
	}
	m := e.mark[x.num]
	bit := uint32(1) << x.kind
	if m&bit == 0 {
		return 0
	}
	return m>>8 + uint32(bits.OnesCount32(m&(bit-1)))
}

func (e *engine) rec(s slot) *rec {
	switch s.from {
	case fromPages:
		return &e.done[s.idx].rec
	case fromExtras:
		return &e.walkers[s.walker].extras[s.idx]
	}
	return &e.walkers[s.walker].recs[s.idx]
}

// chunk is a run of rendered objects. Large stream data stays where it is and is
// spliced in when the chunk is written.
type chunk struct {
	buf     []byte
	base    int // length of what buf held before the chunk
	splices []splice
	spliced int
	pooled  [][]byte
}

type splice struct {
	at   int
	data []byte
}

func (c *chunk) size() int { return len(c.buf) - c.base + c.spliced }

// recycle gives back the buffers of a chunk whose contents have been used.
func (c *chunk) recycle() {
	putBuf(c.buf)
	for _, b := range c.pooled {
		putBuf(b)
	}
	*c = chunk{}
}

// render appends the objects of e.seq[from:to] to c, noting their positions
// relative to the start of the chunk.
func (e *engine) render(c *chunk, from, to int, inline bool, s *scratch) {
	for i := from; i < to; i++ {
		at := e.seq[i]
		r := e.rec(at)
		w := e.walkers[at.walker]
		e.offs[at.num] = int64(c.size())
		buf := strconv.AppendUint(c.buf, uint64(at.num), 10)
		buf = append(buf, " 0 obj\n"...)
		pos := r.pos
		for _, x := range w.refs[r.ref0:r.ref1] {
			buf = append(buf, w.out[pos:x.pos]...)
			pos = x.pos
			var num uint32
			if x.kind == kExtra {
				num = e.extraNumber(i, x.num)
			} else {
				num = e.numberOf(x)
			}
			if num == 0 {
				buf = append(buf, "null"...)
				continue
			}
			buf = strconv.AppendUint(buf, uint64(num), 10)
			buf = append(buf, " 0 R"...)
		}
		buf = append(buf, w.out[pos:r.end]...)
		if r.stream {
			data := r.data
			if r.job != nil {
				r.job.run(s)
				buf = append(buf, r.job.tail...)
				data = r.job.out
			}
			buf = append(buf, "/Length "...)
			buf = strconv.AppendUint(buf, uint64(len(data)), 10)
			buf = append(buf, streamOpen...)
			if inline || len(data) <= inlineData {
				buf = append(buf, data...)
				if r.job != nil && r.job.owned {
					putBuf(data)
				}
			} else {
				c.splices = append(c.splices, splice{len(buf), data})
				c.spliced += len(data)
				if r.job != nil && r.job.owned {
					c.pooled = append(c.pooled, data)
				}
			}
			if r.job != nil {
				r.job.out, r.job.raw = nil, nil
			}
			buf = append(buf, streamClose...)
		}
		c.buf = append(buf, objectClose...)
	}
}

// extraNumber is the number of the walker's extra object k, seen from e.seq[i].
// The extra objects of a record directly follow it.
func (e *engine) extraNumber(i int, k uint32) uint32 {
	if s := e.seq[i]; s.from == fromExtras {
		return s.num + k - s.idx
	}
	return e.seq[i+1].num + k - e.rec(e.seq[i]).extra0
}

// buffers returns the chunk's bytes as a list of pieces.
func (c *chunk) buffers(list [][]byte) [][]byte {
	pos := c.base
	for _, s := range c.splices {
		list = append(list, c.buf[pos:s.at], s.data)
		pos = s.at
	}
	return append(list, c.buf[pos:])
}

// split cuts e.seq into chunks of comparable work and returns their bounds, and how many
// bytes the objects are likely to take.
func (e *engine) split() (bounds []int, total int) {
	bounds = []int{0}
	size, count := 0, 0
	for i, s := range e.seq {
		r := e.rec(s)
		n := int(r.end-r.pos) + len(r.data)
		total += n + 64
		size += n
		if r.job != nil {
			total += len(r.job.raw)
			size += 8*len(r.job.raw) + 4096
		}
		count++
		if size >= chunkBytes || count >= chunkRecs {
			bounds = append(bounds, i+1)
			size, count = 0, 0
		}
	}
	if count > 0 {
		bounds = append(bounds, len(e.seq))
	}
	return bounds, total
}

// sink receives the output in order.
type sink interface {
	write(pieces [][]byte) error
}

// writer puts finished chunks in order and hands them to the sink.
type writer struct {
	e      *engine
	out    sink
	pos    int64
	bounds []int
	mu     sync.Mutex
	moved  sync.Cond
	ready  []*chunk // ring of finished chunks waiting for their turn
	next   int
	busy   bool
	failed error
	list   [][]byte
}

// writeTo renders all objects and writes the complete file to out.
func (e *engine) writeTo(out sink) error {
	bounds, _ := e.split()
	o := &writer{e: e, out: out, bounds: bounds, pos: int64(len(header))}
	o.moved.L = &o.mu
	chunks := len(o.bounds) - 1
	workers := min(e.workers, chunks)
	o.ready = make([]*chunk, windowPer*workers)
	var taken atomic.Int64
	e.parallel(workers, func(int) {
		s := scratches.Get().(*scratch)
		finished := false
		defer func() {
			if !finished {
				o.fail(errStopped)
			}
		}()
		for {
			i := int(taken.Add(1)) - 1
			if i >= chunks || !o.admit(i) {
				break
			}
			c := &chunk{buf: getBuf(chunkBytes / 4)}
			e.render(c, o.bounds[i], o.bounds[i+1], false, s)
			o.commit(i, c)
		}
		finished = true
		scratches.Put(s)
	})
	if err := e.err(); err != nil {
		return err
	}
	return o.failed
}

var errStopped = errors.New("flatten: worker stopped")

// appendTo renders all objects and appends the complete file to dst.
func (e *engine) appendTo(dst []byte) ([]byte, error) {
	base := len(dst)
	bounds, total := e.split()
	workers := min(e.workers, len(bounds)-1)
	if workers <= 1 {
		s := scratches.Get().(*scratch)
		dst = slices.Grow(dst, len(header)+total+trailerSize(len(e.offs), len(e.pages)))
		c := chunk{buf: append(dst, header...), base: base}
		e.parallel(1, func(int) { e.render(&c, 0, len(e.seq), true, s) })
		if err := e.err(); err != nil {
			return dst, err
		}
		scratches.Put(s)
		return e.trailer(c.buf, int64(len(c.buf)-base))
	}

	chunks := make([]chunk, len(bounds)-1)
	var next atomic.Int64
	e.parallel(workers, func(int) {
		s := scratches.Get().(*scratch)
		for {
			i := int(next.Add(1)) - 1
			if i >= len(chunks) || e.err() != nil {
				break
			}
			chunks[i].buf = getBuf(chunkBytes / 4)
			e.render(&chunks[i], bounds[i], bounds[i+1], false, s)
		}
		scratches.Put(s)
	})
	if err := e.err(); err != nil {
		return dst, err
	}
	at := make([]int, len(chunks)+1)
	at[0] = len(header)
	for i := range chunks {
		for _, s := range e.seq[bounds[i]:bounds[i+1]] {
			e.offs[s.num] += int64(at[i])
		}
		at[i+1] = at[i] + chunks[i].size()
	}
	total = at[len(chunks)]
	dst = slices.Grow(dst, total+trailerSize(len(e.offs), len(e.pages)))
	out := dst[base : base+total]
	copy(out, header)
	next.Store(0)
	e.parallel(workers, func(int) {
		var list [][]byte
		for {
			i := int(next.Add(1)) - 1
			if i >= len(chunks) {
				return
			}
			pos := at[i]
			list = chunks[i].buffers(list[:0])
			for _, p := range list {
				pos += copy(out[pos:], p)
			}
			chunks[i].recycle()
		}
	})
	if err := e.err(); err != nil {
		return dst, err
	}
	return e.trailer(dst[:base+total], int64(total))
}

// trailerSize bounds what trailer appends.
func trailerSize(objects, pages int) int { return 256 + 20*objects + 12*pages }

// admit waits until chunk i may be rendered without holding too much in memory.
func (o *writer) admit(i int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i >= o.next+len(o.ready) && o.failed == nil {
		o.moved.Wait()
	}
	return o.failed == nil
}

// fail makes all workers stop with err.
func (o *writer) fail(err error) {
	o.mu.Lock()
	if o.failed == nil {
		o.failed = err
	}
	o.moved.Broadcast()
	o.mu.Unlock()
}

// commit adds a finished chunk. The worker whose chunk is next in line also
// writes those that were waiting behind it.
func (o *writer) commit(i int, c *chunk) {
	o.mu.Lock()
	o.ready[i%len(o.ready)] = c
	if o.busy {
		o.mu.Unlock()
		return
	}
	o.busy = true
	for {
		at := o.next % len(o.ready)
		c := o.ready[at]
		if c == nil || o.failed != nil {
			break
		}
		o.ready[at] = nil
		o.mu.Unlock()
		err := o.flush(o.next, c)
		o.mu.Lock()
		o.next++
		if err != nil {
			o.failed = err
		}
		o.moved.Broadcast()
	}
	o.busy = false
	o.mu.Unlock()
}

// flush writes chunk i, and what comes before the first and behind the last.
func (o *writer) flush(i int, c *chunk) (err error) {
	for _, s := range o.e.seq[o.bounds[i]:o.bounds[i+1]] {
		o.e.offs[s.num] += o.pos
	}
	o.pos += int64(c.size())
	o.list = o.list[:0]
	if i == 0 {
		o.list = append(o.list, []byte(header))
	}
	o.list = c.buffers(o.list)
	if i == len(o.bounds)-2 {
		tail := getBuf(trailerSize(len(o.e.offs), len(o.e.pages)))
		defer putBuf(tail)
		if tail, err = o.e.trailer(tail, o.pos); err != nil {
			return err
		}
		o.list = append(o.list, tail)
	}
	err = o.out.write(o.list)
	c.recycle()
	return err
}

// trailer appends the page tree root and the cross-reference table for a file that
// is pos bytes long so far.
func (e *engine) trailer(b []byte, pos int64) ([]byte, error) {
	start := len(b)
	e.offs[2] = pos
	b = append(b, "2 0 obj\n<</Type/Pages/Count "...)
	b = strconv.AppendInt(b, int64(len(e.pages)), 10)
	b = append(b, "/Kids["...)
	for i := range e.pages {
		if i > 0 {
			b = append(b, ' ')
		}
		b = strconv.AppendInt(b, int64(firstPage+i), 10)
		b = append(b, " 0 R"...)
	}
	b = append(b, "]>>\nendobj\n"...)
	table := pos + int64(len(b)-start)
	if table > maxClassic {
		return nil, ErrTooLarge
	}
	b = append(b, "xref\n0 "...)
	b = strconv.AppendInt(b, int64(len(e.offs)), 10)
	b = append(b, "\n0000000000 65535 f \n"...)
	for _, off := range e.offs[1:] {
		var line [20]byte
		copy(line[10:], " 00000 n \n")
		for k := 9; k >= 0; k-- {
			line[k] = byte('0' + off%10)
			off /= 10
		}
		b = append(b, line[:]...)
	}
	b = append(b, "trailer\n<</Size "...)
	b = strconv.AppendInt(b, int64(len(e.offs)), 10)
	b = append(b, "/Root 1 0 R>>\nstartxref\n"...)
	b = strconv.AppendInt(b, table, 10)
	return append(b, "\n%%EOF\n"...), nil
}
