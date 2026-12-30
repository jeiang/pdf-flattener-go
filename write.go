package flatten

import (
	"fmt"
	"math/bits"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

const (
	firstPage   = 3        // objects 1 and 2 are the catalog and the page tree root
	inlineData  = 16 << 10 // stream data up to this size is copied next to its dictionary
	partBytes   = 1 << 20
	partRecords = 512
	partCost    = 250_000 // nanoseconds
	workerCost  = 100_000 // nanoseconds of work that are worth another goroutine
	windowPer   = 8       // parts in flight per worker
	roomPer     = 8 << 20 // bytes that they may take per worker
	maxClassic  = 9_999_999_999
	header      = "%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"
	streamOpen  = ">>\nstream\n"
	streamClose = "\nendstream"
	refBytes    = 16  // that a reference takes at most
	objectBytes = 128 // that an object takes at most around its own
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
	limit   int // of goroutines
	workers int // for copying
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
				if r == ErrTooLarge {
					err = ErrTooLarge
				} else if _, ok := r.(interface{ Addr() uintptr }); ok {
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
				w.weigh(0)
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
	pooled  pool.Pieces
	over    int // bytes that results take beyond the estimate
}

type splice struct {
	at   int
	data []byte
}

func (c *chunk) size() int { return len(c.buf) - c.base + c.spliced }

// memory returns how many bytes the chunk takes, apart from the input.
func (c *chunk) memory() int { return cap(c.buf) + c.pooled.Memory() }

// recycle gives back the buffers of a chunk whose contents have been used.
func (c *chunk) recycle() {
	pool.Put(c.buf)
	for _, b := range c.pooled {
		pool.Put(b)
	}
	*c = chunk{}
}

// render appends the objects of e.seq[from:to] to c, noting their positions
// relative to the start of the chunk. It calls more with the bytes that a result takes beyond
// the estimate, unless that is nil.
func (e *engine) render(c *chunk, from, to int, inline bool, s *scratch, more func(int)) {
	for i := from; i < to; i++ {
		at := e.seq[i]
		r := e.rec(at)
		w := e.walkers[at.walker]
		e.offs[at.num] = int64(c.size())
		if !inline {
			c.buf = pool.More(c.buf, int(r.end-r.pos)+refBytes*int(r.ref1-r.ref0)+objectBytes)
		}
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
			data, tail, owned := pool.Pieces{r.data}, []byte(nil), false
			if j := r.job; j != nil {
				expected := j.memory()
				j.run(s)
				data, tail, owned = j.out, j.tail, j.owned
				if n := data.Memory() + len(tail) - expected; n > 0 && more != nil {
					more(n)
				}
				j.out, j.tail, j.raw = nil, nil, nil
			}
			size := data.Size()
			near := inline || size <= inlineData
			if !inline {
				n := objectBytes + len(tail)
				if near {
					n += size
				}
				buf = pool.More(buf, n)
			}
			buf = append(append(buf, tail...), "/Length "...)
			buf = strconv.AppendUint(buf, uint64(size), 10)
			buf = append(buf, streamOpen...)
			for _, b := range data {
				if near {
					buf = append(buf, b...)
				} else {
					c.splices = append(c.splices, splice{len(buf), b})
					c.spliced += len(b)
				}
				if owned && near {
					pool.Put(b)
				} else if owned {
					c.pooled = append(c.pooled, b)
				}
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
		if s.at > pos {
			list = append(list, c.buf[pos:s.at])
		}
		list, pos = append(list, s.data), s.at
	}
	return append(list, c.buf[pos:])
}

// part is a run of e.seq that one worker renders at a time.
type part struct {
	from, to int
	size     int // bytes to expect, apart from what is spliced in
	memory   int // bytes that it takes to render it, about
	cost     int // estimated nanoseconds
}

// split cuts e.seq into parts and returns how many workers they are worth.
func (e *engine) split() (parts []part, workers int) {
	var p part
	all := 0
	spliced := 0
	divides := false
	var images []*job
	for i, s := range e.seq {
		r := e.rec(s)
		p.size += int(r.end-r.pos) + 64
		if n := len(r.data); n <= inlineData {
			p.size += n
		} else {
			spliced += n
		}
		p.cost += 100 + (int(r.end-r.pos)+len(r.data))/8
		if r.job != nil {
			p.size += min(len(r.job.raw), inlineData)
			p.memory += r.job.memory()
			p.cost += r.job.cost()
			divides = divides || r.job.divides()
			if r.job.bitmap() >= leastBitmap {
				images = append(images, r.job)
			}
		}
		p.to = i + 1
		if p.to < len(e.seq) && e.seq[p.to].from == fromExtras {
			continue // the mask of an image comes out of the same conversion
		}
		if p.size+spliced >= partBytes || p.cost >= partCost || p.to-p.from >= partRecords || p.to == len(e.seq) {
			all += p.cost
			p.memory += p.size
			parts = append(parts, p)
			p = part{from: p.to}
			spliced = 0
		}
	}
	workers = min(e.limit, 1+all/workerCost)
	if !divides {
		workers = min(workers, len(parts))
	}
	makeBatches(images, workers)
	return parts, workers
}

// order returns the numbers of parts in the order to render them in: within each run of n
// parts those that take longest come first, for none of them to be waited for at the end.
func order(parts []part, n int) []int {
	list := make([]int, len(parts))
	for i := range list {
		list[i] = i
	}
	for run := range slices.Chunk(list, max(n, 1)) {
		slices.SortStableFunc(run, func(a, b int) int { return parts[b].cost - parts[a].cost })
	}
	return list
}

// sink receives the output in order.
type sink interface {
	write(pieces [][]byte) error
}

// writer has the parts rendered and hands them to the sink.
type writer struct {
	e     *engine
	out   sink
	pos   int64
	parts []part
	list  [][]byte
	queue *queue[*chunk]

	// The lock of the queue protects the rest.
	order []int  // of the parts, see order
	begun int    // so many of them at the front are taken
	taken []bool // by part
	held  int    // bytes that the parts take that are taken and not yet written
	over  int    // bytes that their results take beyond the estimates
	room  int    // for either of these
}

// writeTo renders all objects and writes the complete file to out.
func (e *engine) writeTo(out sink) error {
	parts, workers := e.split()
	return e.writeParts(out, parts, workers)
}

func (e *engine) writeParts(out sink, parts []part, workers int) error {
	c := newCrew(workers)
	ahead := windowPer * workers
	o := &writer{e: e, out: out, parts: parts, pos: int64(len(header)), taken: make([]bool, len(parts)), room: roomPer * workers}
	o.queue = newQueue(&c.change, ahead, o.flush)
	if o.order = order(parts, ahead/2); workers == 1 {
		o.order = order(parts, 1) // for nothing to wait for its turn
	}
	e.work(c, func(s *scratch) {
		defer o.queue.leave()
		for i := o.take(s); i >= 0; i = o.take(s) {
			p := &parts[i]
			k := &chunk{buf: pool.Get(p.size)}
			e.render(k, p.from, p.to, false, s, func(n int) {
				k.over += n
				o.wait(i, n, s)
			})
			o.hold(k.memory() - k.over - p.memory)
			o.queue.put(i, k)
		}
	})
	if err := e.err(); err != nil {
		return err
	}
	return o.queue.failed
}

// take returns the number of a part to render, or -1 if there is none left. It is the one to
// be written next, or the first in o.order that fits in memory with those that are taken. Until
// there is one, the worker helps others.
func (o *writer) take(s *scratch) int {
	q := o.queue
	q.moved.L.Lock()
	for q.failed == nil && o.begun < len(o.order) {
		for _, i := range o.order[o.begun:min(o.begun+len(q.ready), len(o.order))] {
			if o.taken[i] || i >= q.next+len(q.ready) || i != q.next && o.held+o.parts[i].memory > o.room {
				continue
			}
			o.taken[i] = true
			o.held += o.parts[i].memory
			for o.begun < len(o.order) && o.taken[o.order[o.begun]] {
				o.begun++
			}
			q.moved.L.Unlock()
			return i
		}
		if s.crew == nil || !s.crew.join(s) {
			q.moved.Wait()
		}
	}
	q.moved.L.Unlock()
	return -1
}

// hold counts n more bytes as in memory.
func (o *writer) hold(n int) {
	o.queue.moved.L.Lock()
	o.held += n
	o.queue.moved.L.Unlock()
}

// wait counts n bytes that part i takes beyond the estimate. If they are too many for all parts
// together, it returns once enough is written, or if that takes the worker to go on.
func (o *writer) wait(i, n int, s *scratch) {
	q := o.queue
	q.moved.L.Lock()
	o.over += n
	for q.failed == nil && o.over > o.room && i != q.next && o.taken[q.next] {
		if s.crew == nil || !s.crew.join(s) {
			q.moved.Wait()
		}
	}
	q.moved.L.Unlock()
}

// memory is a sink that appends to a slice.
type memory struct{ b []byte }

func (m *memory) write(pieces [][]byte) error {
	for _, p := range pieces {
		m.b = append(m.b, p...)
	}
	return nil
}

// grown returns b with room for n more bytes, without touching new memory that is not used.
func grown(b []byte, n int) []byte {
	if n <= cap(b)-len(b) {
		return b
	}
	return append(make([]byte, 0, len(b)+n), b...)
}

// appendTo renders all objects and appends the complete file to dst.
func (e *engine) appendTo(dst []byte) ([]byte, error) {
	base := len(dst)
	parts, workers := e.split()
	most := 0
	for _, p := range parts {
		most += p.memory
	}
	if workers <= 1 || most > roomPer*workers {
		total := len(header) + trailerSize(len(e.offs), len(e.pages))
		for _, s := range e.seq {
			r := e.rec(s)
			total += int(r.end-r.pos) + len(r.data) + 64
			if r.job != nil {
				total += 2 * len(r.job.raw)
			}
		}
		dst = grown(dst, total)
		if workers > 1 {
			m := memory{dst}
			err := e.writeParts(&m, parts, workers)
			return m.b, err
		}
		c := chunk{buf: append(dst, header...), base: base}
		e.work(newCrew(1), func(s *scratch) { e.render(&c, 0, len(e.seq), true, s, nil) })
		if err := e.err(); err != nil {
			return dst, err
		}
		return e.trailer(c.buf, int64(len(c.buf)-base))
	}

	chunks := make([]chunk, len(parts))
	list := order(parts, len(parts))
	var next atomic.Int64
	e.work(newCrew(workers), func(s *scratch) {
		for {
			k := int(next.Add(1)) - 1
			if k >= len(list) || e.err() != nil {
				return
			}
			p := &parts[list[k]]
			c := &chunks[list[k]]
			c.buf = pool.Get(p.size)
			e.render(c, p.from, p.to, false, s, nil)
		}
	})
	if err := e.err(); err != nil {
		return dst, err
	}
	at := make([]int, len(chunks)+1)
	at[0] = len(header)
	for i := range chunks {
		for _, s := range e.seq[parts[i].from:parts[i].to] {
			e.offs[s.num] += int64(at[i])
		}
		at[i+1] = at[i] + chunks[i].size()
	}
	total := at[len(chunks)]
	dst = grown(dst, total+trailerSize(len(e.offs), len(e.pages)))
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

// flush writes chunk i, and what comes before the first and behind the last.
func (o *writer) flush(i int, c *chunk) (err error) {
	for _, s := range o.e.seq[o.parts[i].from:o.parts[i].to] {
		o.e.offs[s.num] += o.pos
	}
	o.pos += int64(c.size())
	o.list = o.list[:0]
	if i == 0 {
		o.list = append(o.list, []byte(header))
	}
	o.list = c.buffers(o.list)
	if i == len(o.parts)-1 {
		tail := pool.Get(trailerSize(len(o.e.offs), len(o.e.pages)))
		defer pool.Put(tail)
		if tail, err = o.e.trailer(tail, o.pos); err != nil {
			return err
		}
		o.list = append(o.list, tail)
	}
	err = o.out.write(o.list)
	q := o.queue
	q.moved.L.Lock()
	o.held -= c.memory() - c.over
	o.over -= c.over
	q.moved.L.Unlock()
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
