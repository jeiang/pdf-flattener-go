package flatten

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCrew divides work among goroutines. Results have to come in order, and a panic
// anywhere has to end as an error instead of leaving others waiting.
func TestCrew(t *testing.T) {
	const steps = 60
	want := make([]int, steps)
	for i := range want {
		want[i] = i
	}
	for n := range 400 {
		workers, bad := 1+n%7, n/7%4
		e := &engine{}
		var owners atomic.Int32
		var got []int
		done := make(chan bool)
		go func() {
			e.work(newCrew(workers), func(s *scratch) {
				owner := owners.Add(1)
				if bad == 3 && owner == 2 {
					panic("own work")
				}
				if owner != 1 {
					return
				}
				each(s, steps, func(*scratch) (func(int) int, func()) {
					return func(i int) int {
						if bad == 1 && i == steps/2 {
							panic("step")
						}
						return i
					}, func() {}
				}, func(i int) {
					if bad == 2 && i == steps/2 {
						panic("result")
					}
					got = append(got, i)
				})
			})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("%d workers, case %d: hangs", workers, bad)
		}
		if failed := e.err() != nil; failed != (bad == 1 || bad == 2 || bad == 3 && workers > 1) {
			t.Fatalf("%d workers, case %d: error %v", workers, bad, e.err())
		}
		if !slices.Equal(got, want[:len(got)]) || bad == 0 && len(got) < steps {
			t.Fatalf("%d workers, case %d: got %v", workers, bad, got)
		}
	}
}

// TestAttempt checks that all streams that take more than the usual share one limit, and that
// each gets what it needs in the end.
func TestAttempt(t *testing.T) {
	d := &doc{limit: 10 * usual}
	var large atomic.Int64
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			need, got := i%12*usual, 0
			d.attempt(0, func(limit int) bool {
				if got = limit; limit > usual {
					if n := large.Add(int64(limit)); n > int64(d.limit) {
						t.Errorf("%d bytes at the same time", n)
					}
					time.Sleep(100 * time.Microsecond)
					large.Add(-int64(limit))
				}
				return got >= need
			})
			if got < min(need, d.limit) {
				t.Errorf("%d of %d bytes", got, need)
			}
		})
	}
	wg.Wait()

	// Whoever reads a large stream has its part of the limit until that is done.
	src := document(streamOf("/Filter/FlateDecode", pack(strings.Repeat(" ", usual+1))))
	d = newDoc(src, d.limit)
	d.whileDecoded(valueAt(src, bytes.Index(src, []byte("<<"))), func(data []byte, err error) {
		if len(data) != usual+1 || d.large < len(data) {
			t.Errorf("%d bytes and %v, with %d for all", len(data), err, d.large)
		}
	})
}
