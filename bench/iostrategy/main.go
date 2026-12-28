//go:build linux && amd64

// Command iostrategy measures the ways to move N bytes from one file to another,
// to find the kernel's own ceiling for a passthrough PDF.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	sysCopyFileRange = 326
	ficloneRange     = 0x4020940d
	madvPopulateRead = 22
	madvPopulateWr   = 23
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func openIn(p string) (int, int) {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	must(err)
	var st syscall.Stat_t
	must(syscall.Fstat(fd, &st))
	return fd, int(st.Size)
}

func openOut(p string, flag int) int {
	fd, err := syscall.Open(p, syscall.O_CREAT|syscall.O_TRUNC|syscall.O_CLOEXEC|flag, 0o644)
	must(err)
	return fd
}

func readAll(fd int, b []byte) {
	for len(b) > 0 {
		n, err := syscall.Read(fd, b)
		must(err)
		b = b[n:]
	}
}

func writeAll(fd int, b []byte) {
	for len(b) > 0 {
		n, err := syscall.Write(fd, b)
		must(err)
		b = b[n:]
	}
}

func parallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { f(i) })
	}
	wg.Wait()
}

var reuse []byte

type strategy struct {
	name string
	run  func(in, out string)
}

func readWrite(in, out string) {
	fi, n := openIn(in)
	b := reuse[:n]
	readAll(fi, b)
	fo := openOut(out, syscall.O_WRONLY)
	writeAll(fo, b)
	syscall.Close(fo)
	syscall.Close(fi)
}

func mmapWrite(populate bool) func(in, out string) {
	return func(in, out string) {
		fi, n := openIn(in)
		fl := syscall.MAP_PRIVATE
		if populate {
			fl |= syscall.MAP_POPULATE
		}
		b, err := syscall.Mmap(fi, 0, n, syscall.PROT_READ, fl)
		must(err)
		fo := openOut(out, syscall.O_WRONLY)
		writeAll(fo, b)
		syscall.Close(fo)
		syscall.Munmap(b)
		syscall.Close(fi)
	}
}

func copyRange(in, out string) {
	fi, n := openIn(in)
	fo := openOut(out, syscall.O_WRONLY)
	for n > 0 {
		r, _, e := syscall.Syscall6(sysCopyFileRange, uintptr(fi), 0, uintptr(fo), 0, uintptr(n), 0)
		if e != 0 {
			panic(e)
		}
		n -= int(r)
	}
	syscall.Close(fo)
	syscall.Close(fi)
}

func clone(in, out string) {
	fi, _ := openIn(in)
	fo := openOut(out, syscall.O_WRONLY)
	arg := [4]uint64{uint64(fi), 0, 0, 0}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fo), ficloneRange, uintptr(unsafe.Pointer(&arg))); e != 0 {
		panic(e)
	}
	syscall.Close(fo)
	syscall.Close(fi)
}

func pwriteParallel(threads int, falloc bool) func(in, out string) {
	return func(in, out string) {
		fi, n := openIn(in)
		b, err := syscall.Mmap(fi, 0, n, syscall.PROT_READ, syscall.MAP_PRIVATE)
		must(err)
		fo := openOut(out, syscall.O_WRONLY)
		if falloc {
			must(syscall.Fallocate(fo, 0, 0, int64(n)))
		} else {
			must(syscall.Ftruncate(fo, int64(n)))
		}
		const chunk = 1 << 20
		var mu sync.Mutex
		next := 0
		parallel(threads, func(int) {
			for {
				mu.Lock()
				o := next
				next += chunk
				mu.Unlock()
				if o >= n {
					return
				}
				e := min(o+chunk, n)
				for o < e {
					w, err := syscall.Pwrite(fo, b[o:e], int64(o))
					must(err)
					o += w
				}
			}
		})
		syscall.Close(fo)
		syscall.Munmap(b)
		syscall.Close(fi)
	}
}

func mmapOut(threads int, populate bool) func(in, out string) {
	return func(in, out string) {
		fi, n := openIn(in)
		b, err := syscall.Mmap(fi, 0, n, syscall.PROT_READ, syscall.MAP_PRIVATE)
		must(err)
		fo := openOut(out, syscall.O_RDWR)
		must(syscall.Ftruncate(fo, int64(n)))
		w, err := syscall.Mmap(fo, 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
		must(err)
		const chunk = 2 << 20
		parallel(threads, func(t int) {
			for o := t * chunk; o < n; o += threads * chunk {
				e := min(o+chunk, n)
				if populate {
					syscall.Syscall(syscall.SYS_MADVISE, uintptr(unsafe.Pointer(&w[o])), uintptr(e-o), madvPopulateWr)
				}
				copy(w[o:e], b[o:e])
			}
		})
		syscall.Munmap(w)
		syscall.Close(fo)
		syscall.Munmap(b)
		syscall.Close(fi)
	}
}

func readOnly(in, _ string) {
	fi, n := openIn(in)
	readAll(fi, reuse[:n])
	syscall.Close(fi)
}

func mmapTouch(populate bool) func(in, out string) {
	return func(in, _ string) {
		fi, n := openIn(in)
		fl := syscall.MAP_PRIVATE
		if populate {
			fl |= syscall.MAP_POPULATE
		}
		b, err := syscall.Mmap(fi, 0, n, syscall.PROT_READ, fl)
		must(err)
		s := byte(0)
		for i := 0; i < n; i += 4096 {
			s += b[i]
		}
		sink = s
		syscall.Munmap(b)
		syscall.Close(fi)
	}
}

var sink byte

func main() {
	dir := os.Args[1]
	sizes := []int{64 << 10, 256 << 10, 1 << 20, 8 << 20, 64 << 20, 512 << 20}
	reuse = make([]byte, 512<<20)
	for i := range reuse {
		reuse[i] = byte(i * 2654435761 >> 13)
	}
	strategies := []strategy{
		{"in: read into warm buffer", readOnly},
		{"in: mmap, touch pages", mmapTouch(false)},
		{"in: mmap populate, touch", mmapTouch(true)},
		{"read+write", readWrite},
		{"mmap+write", mmapWrite(false)},
		{"mmap(populate)+write", mmapWrite(true)},
		{"copy_file_range", copyRange},
		{"mmap+pwrite x8", pwriteParallel(8, false)},
		{"mmap+falloc+pwrite x8", pwriteParallel(8, true)},
		{"mmap out x1", mmapOut(1, false)},
		{"mmap out x8", mmapOut(8, false)},
		{"mmap out x8 populate", mmapOut(8, true)},
	}
	if len(os.Args) > 2 && os.Args[2] == "clone" {
		strategies = append(strategies, strategy{"FICLONERANGE", clone})
	}
	for _, size := range sizes {
		in := filepath.Join(dir, "io-in-"+strconv.Itoa(size))
		out := filepath.Join(dir, "io-out")
		must(os.WriteFile(in, reuse[:size], 0o644))
		if f, err := os.Open(in); err == nil {
			f.Sync()
			f.Close()
		}
		for _, s := range strategies {
			var ts []time.Duration
			deadline := time.Now().Add(700 * time.Millisecond)
			for len(ts) < 7 || (time.Now().Before(deadline) && len(ts) < 2000) {
				os.Remove(out)
				t := time.Now()
				s.run(in, out)
				ts = append(ts, time.Since(t))
			}
			sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
			med := ts[len(ts)/2]
			fmt.Printf("%-10d %-28s median %10v  min %10v  %7.2f GB/s\n", size, s.name, med, ts[0], float64(size)/med.Seconds()/1e9)
		}
		os.Remove(in)
		os.Remove(out)
	}
}
