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
	images []*job // those with the most data first, for the last ones to end together
	next   int    // image that nobody has begun with
	busy   int    // workers
	failed bool   // one of them has stopped
}

const (
	leastBitmap = 1 << 15  // bytes
	mostBitmaps = 16 << 20 // bytes that a worker with several images has for their bitmaps
	resultsPer  = 4 << 20  // bytes that the results of a batch may take per worker, about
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

// makeBatches puts the images in batches for so many workers. The results of a batch have to wait
// for one another, so what they take limits its size.
func makeBatches(images []*job, workers int) {
	if few := jbig2.Enough(); few == 0 || len(images) < few {
		return
	}
	size := 0
	for _, j := range images {
		size += 2*len(j.raw) + j.bitmap()/32
	}
	n := min(size/(resultsPer*workers)+1, len(images))
	for i := range n {
		b := &batch{images: images[i*len(images)/n : (i+1)*len(images)/n]}
		b.change.L = &b.mu
		slices.SortStableFunc(b.images, func(x, y *job) int { return len(y.raw) - len(x.raw) })
		for _, j := range b.images {
			j.batch = b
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
		j, left := b.take()
		if j == nil {
			return
		}
		if left < jbig2.Enough()*s.share() {
			j.convert(s)
			b.finish(j)
			continue
		}
		var large []*job // for later, since nobody may wait in here
		jbig2.Together(mostBitmaps, func() func(*jbig2.Decoder) {
			own := j
			if j = nil; own == nil {
				own, _ = b.take()
			}
			if own == nil {
				return nil
			}
			return func(d *jbig2.Decoder) {
				defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
				if own.try(s, d, min(usual, own.d.limit)) {
					b.finish(own)
				} else {
					large = append(large, own)
				}
			}
		})
		for _, j := range large {
			j.d.attempt(usual+1, func(limit int) bool { return j.try(s, nil, limit) })
			b.finish(j)
		}
	}
}

// take returns the next image and how many there were left with it.
func (b *batch) take() (j *job, left int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if left = len(b.images) - b.next; left > 0 {
		j = b.images[b.next]
		b.next++
	}
	return j, left
}

func (b *batch) finish(j *job) {
	b.mu.Lock()
	j.done = true
	b.mu.Unlock()
	b.change.Broadcast()
}
