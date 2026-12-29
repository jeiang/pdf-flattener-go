//go:build linux || darwin

// Package guard places test data where reading past its end faults.
package guard

import (
	"os"
	"syscall"
	"unsafe"
)

// Region is memory that ends at a page nothing can access.
type Region []byte

// New returns a region for up to size bytes.
func New(size int) Region {
	page := os.Getpagesize()
	size = (size + page - 1) &^ (page - 1)
	m, err := syscall.Mmap(-1, 0, size+page, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		panic(err)
	}
	if err := syscall.Mprotect(m[size:], syscall.PROT_NONE); err != nil {
		panic(err)
	}
	return Region(m[:size:size])
}

// Put copies b to the end of the region, over what was there.
func (r Region) Put(b []byte) []byte { return Put(r, b) }

// Put is like the method for other types than bytes.
func Put[T any](r Region, v []T) []T {
	if len(v) == 0 {
		return v
	}
	size := len(v) * int(unsafe.Sizeof(v[0]))
	out := unsafe.Slice((*T)(unsafe.Pointer(&r[len(r)-size])), len(v))
	copy(out, v)
	return out
}
