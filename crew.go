package flatten

import (
	"errors"
	"sync"
	"sync/atomic"
)

// crew is the goroutines that render one document. Those that have nothing left to do
// help others with conversions that can be divided.
type crew struct {
	size   int
	mu     sync.Mutex
	change sync.Cond
	busy   int // goroutines that still do work of their own
	open   []*task
}

// task is a conversion that others may join.
type task struct {
	work    func(*scratch)
	helpers int
}

// newCrew returns one for n goroutines.
func newCrew(n int) *crew {
	c := &crew{size: n, busy: n}
	c.change.L = &c.mu
	return c
}

// work runs own on every goroutine of the crew.
func (e *engine) work(c *crew, own func(*scratch)) {
	rendering.Add(1)
	defer rendering.Add(-1)
	e.parallel(c.size, func(int) {
		s := scratches.Get().(*scratch)
		if c.size > 1 {
			c.run(s, own)
		} else {
			own(s)
		}
		scratches.Put(s)
	})
}

// run does the work of one of the goroutines, then helps until all are done with theirs.
func (c *crew) run(s *scratch, own func(*scratch)) {
	s.crew = c
	func() {
		defer func() {
			c.mu.Lock()
			c.busy--
			c.mu.Unlock()
			c.change.Broadcast()
		}()
		own(s)
	}()
	c.mu.Lock()
	for c.busy > 0 {
		if !c.join(s) {
			c.change.Wait()
		}
	}
	c.mu.Unlock()
	s.crew = nil
}

// join helps with a task until that has nothing left to do, or returns false if there is
// none. It is called and returns with c.mu held, but not if it panics.
func (c *crew) join(s *scratch) bool {
	if len(c.open) == 0 {
		return false
	}
	t := c.open[0]
	for _, u := range c.open {
		if u.helpers < t.helpers {
			t = u
		}
	}
	t.helpers++
	c.mu.Unlock()
	finished := false
	defer func() {
		c.mu.Lock()
		t.helpers--
		c.close(t)
		c.change.Broadcast()
		if !finished {
			c.mu.Unlock()
		}
	}()
	t.work(s)
	finished = true
	return true
}

func (c *crew) close(t *task) {
	for i, u := range c.open {
		if u == t {
			c.open = append(c.open[:i], c.open[i+1:]...)
			return
		}
	}
}

// share does work that others may join. Once it returns to any of them, nothing must be
// left of it to begin with.
func (c *crew) share(s *scratch, work func(*scratch)) {
	t := &task{work: work}
	c.mu.Lock()
	c.open = append(c.open, t)
	c.mu.Unlock()
	c.change.Broadcast()
	defer func() {
		c.mu.Lock()
		c.close(t)
		for t.helpers > 0 {
			c.change.Wait()
		}
		c.mu.Unlock()
	}()
	work(s)
}

// all calls do for every number below n.
func (s *scratch) all(n int, do func(int)) {
	var next atomic.Int64
	work := func(*scratch) {
		for i := int(next.Add(1)); i <= n; i = int(next.Add(1)) {
			do(i - 1)
		}
	}
	if s.crew == nil || n < 2 {
		work(s)
		return
	}
	s.crew.share(s, work)
}

// each has something made for every number below n and passes that to take, in order and
// one at a time. begin returns the function that makes it, for use by one goroutine, and
// one to call after that.
func each[T any](s *scratch, n int, begin func(*scratch) (one func(int) T, end func()), take func(T)) {
	if s.crew == nil || n == 1 {
		one, end := begin(s)
		for i := range n {
			take(one(i))
		}
		end()
		return
	}
	q := newQueue(sync.NewCond(new(sync.Mutex)), 2*s.crew.size, func(_ int, v T) error {
		take(v)
		return nil
	})
	var next atomic.Int64
	s.crew.share(s, func(s *scratch) {
		defer q.leave()
		one, end := begin(s)
		for {
			i := int(next.Add(1)) - 1
			if i >= n || !q.admit(i) {
				break
			}
			q.put(i, one(i))
		}
		end()
	})
}

// queue passes things on in the order of their numbers, whatever the one they come in.
type queue[T any] struct {
	moved  *sync.Cond   // has the lock for the rest
	ready  []entered[T] // ring of those that wait for their turn
	next   int
	busy   bool
	failed error
	take   func(int, T) error
}

type entered[T any] struct {
	v  T
	ok bool
}

// newQueue returns a queue with room for so many things.
func newQueue[T any](moved *sync.Cond, room int, take func(int, T) error) *queue[T] {
	return &queue[T]{moved: moved, ready: make([]entered[T], room), take: take}
}

// admit waits until there is room for number i. It returns false if that is not needed
// any more.
func (q *queue[T]) admit(i int) bool {
	q.moved.L.Lock()
	defer q.moved.L.Unlock()
	for i >= q.next+len(q.ready) && q.failed == nil {
		q.moved.Wait()
	}
	return q.failed == nil
}

var errStopped = errors.New("flatten: worker stopped")

// leave is to be deferred by everyone who uses the queue. After a panic, it makes the
// others stop, who would wait for something that does not come.
func (q *queue[T]) leave() {
	if r := recover(); r != nil {
		q.moved.L.Lock()
		q.failed = errStopped
		q.moved.Broadcast()
		q.moved.L.Unlock()
		panic(r)
	}
}

// put adds number i. The goroutine whose number is next in line also passes on those that
// were waiting behind it.
func (q *queue[T]) put(i int, v T) {
	q.moved.L.Lock()
	q.ready[i%len(q.ready)] = entered[T]{v, true}
	if q.busy {
		q.moved.L.Unlock()
		return
	}
	q.busy = true
	for q.failed == nil {
		e := &q.ready[q.next%len(q.ready)]
		if !e.ok {
			break
		}
		v := e.v
		*e = entered[T]{}
		q.moved.L.Unlock()
		err := q.take(q.next, v)
		q.moved.L.Lock()
		q.next++
		if err != nil {
			q.failed = err
		}
		q.moved.Broadcast()
	}
	q.busy = false
	q.moved.L.Unlock()
}
