//go:build !linux && !darwin

package guard

import "slices"

// Region stands for memory that ends at a page nothing can access, where there is none.
type Region []byte

// New returns a region of size bytes.
func New(size int) Region { return make(Region, size) }

// Put copies b.
func (r Region) Put(b []byte) []byte { return slices.Clone(b) }

// Put copies v.
func Put[T any](r Region, v []T) []T { return slices.Clone(v) }
