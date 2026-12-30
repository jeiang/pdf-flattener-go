//go:build !poolcheck

package pool

import "unsafe"

// checked is for finding mistakes, see check.go.
const checked = false

func given(unsafe.Pointer, int) {}
func taken(unsafe.Pointer, int) {}
