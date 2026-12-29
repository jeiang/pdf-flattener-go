// Command memory measures how fast one core and all of them read, copy, and clear memory.
package main

import (
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

const size = 256 << 20 // for each core, more than any cache holds

func main() {
	n := runtime.GOMAXPROCS(0)
	src, dst := make([][]byte, n), make([][]byte, n)
	for i := range n {
		src[i], dst[i] = make([]byte, size), make([]byte, size)
		for k := range src[i] {
			src[i][k], dst[i][k] = byte(k), 1
		}
	}
	sums := make([]uint64, n*8)
	for _, test := range []struct {
		name string
		f    func(i int)
	}{
		{"read", func(i int) {
			p := unsafe.Slice((*uint64)(unsafe.Pointer(&src[i][0])), size/8)
			var a, b, c, d uint64
			for k := 0; k < len(p); k += 32 {
				a += p[k]
				b += p[k+8]
				c += p[k+16]
				d += p[k+24]
			}
			sums[i*8] = a + b + c + d
		}},
		{"copy", func(i int) { copy(dst[i], src[i]) }},
		{"clear", func(i int) { clear(dst[i]) }},
	} {
		for _, workers := range []int{1, n} {
			best := time.Hour
			for range 8 {
				start := time.Now()
				var wg sync.WaitGroup
				for i := range workers {
					wg.Go(func() { test.f(i) })
				}
				wg.Wait()
				best = min(best, time.Since(start))
			}
			fmt.Printf("%s, %d cores: %.1f GB/s\n", test.name, workers, float64(size)*float64(workers)/1e9/best.Seconds())
		}
	}
}
