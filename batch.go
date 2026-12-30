package flatten

import (
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jeiang/pdf-flattener-go/internal/jbig2"
)

// batch is JBIG2 images that follow one another in the output. Workers that get to one of
// them convert the whole batch, each many images at the same time if that pays off.
type batch struct {
	mu     sync.Mutex
	change sync.Cond
	images []batched // those with the most data first, for the last ones to end together
	next   int       // image that nobody has begun with
	size   int       // of the bitmaps of those that are not done
	busy   int       // workers
	failed bool      // one of them has stopped
}

type batched struct {
	job  *job
	size int // of the bitmap in bytes
}

const (
	batchImages = 256       // whose results may have to wait
	batchBytes  = 8 << 20   // of their data
	leastBitmap = 1 << 15   // bytes
	mostBitmaps = 128 << 20 // bytes that workers with several at a time have for these
)

// bitmap returns the size of the JBIG2 image that the job converts, and 0 for others.
func (j *job) bitmap() int {
	if j.chain.n == 0 || j.chain.f[j.chain.n-1].id != filterJBIG2 {
		return 0
	}
	w, h := j.d.intOr(j.v, "Width", 0), j.d.intOr(j.v, "Height", 0)
	if w <= 0 || h <= 0 || w > j.d.limit/h {
		return 0
	}
	return w / 8 * h
}

// makeBatches puts the images in batches.
func makeBatches(images []batched) {
	if few := jbig2.Enough(); few == 0 || len(images) < few {
		return
	}
	size := 0
	for _, m := range images {
		size += len(m.job.raw)
	}
	n := max((len(images)+batchImages-1)/batchImages, min(size/batchBytes+1, len(images)))
	for i := range n {
		b := &batch{images: images[i*len(images)/n : (i+1)*len(images)/n]}
		b.change.L = &b.mu
		slices.SortStableFunc(b.images, func(x, y batched) int { return len(y.job.raw) - len(x.job.raw) })
		for _, m := range b.images {
			m.job.batch = b
		}
	}
}

// rendering is the number of documents whose objects are being written.
var rendering atomic.Int64

// share returns how many workers of the crew have a processor to themselves.
func (s *scratch) share() int {
	if s.crew == nil {
		return 1
	}
	docs := int(max(rendering.Load(), 1))
	return min(s.crew.size, (runtime.GOMAXPROCS(0)+docs-1)/docs)
}

// convert returns once the job is done. Until then the worker takes part in the batch,
// unless there are enough others.
func (b *batch) convert(j *job, s *scratch) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for !j.done && !b.failed {
		if b.next == len(b.images) || b.busy >= s.share() {
			b.change.Wait()
			continue
		}
		b.busy++
		func() {
			finished := false
			b.mu.Unlock()
			defer func() {
				b.mu.Lock()
				b.busy--
				b.failed = b.failed || !finished
				b.change.Broadcast()
			}()
			b.some(s)
			finished = true
		}()
	}
}

// some converts images as long as there are any.
func (b *batch) some(s *scratch) {
	for {
		m, left := b.take(false)
		if m == nil {
			return
		}
		if left < jbig2.Enough()*s.share() {
			m.job.convert(s, nil)
			b.finish(m)
			continue
		}
		jbig2.Together(func() func(*jbig2.Decoder) {
			if m == nil {
				m, _ = b.take(true)
			}
			if m == nil {
				return nil
			}
			own := m
			m = nil
			return func(d *jbig2.Decoder) {
				defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
				own.job.convert(s, d)
				b.finish(own)
			}
		})
	}
}

// take returns the next image and how many there were left with it. For a worker that has
// others already, there is none if the bitmaps of all would take too much memory.
func (b *batch) take(others bool) (m *batched, left int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if left = len(b.images) - b.next; left > 0 && !(others && b.size+b.images[b.next].size > mostBitmaps) {
		m = &b.images[b.next]
		b.next++
		b.size += m.size
	}
	return m, left
}

func (b *batch) finish(m *batched) {
	b.mu.Lock()
	m.job.done = true
	b.size -= m.size
	b.mu.Unlock()
	b.change.Broadcast()
}
