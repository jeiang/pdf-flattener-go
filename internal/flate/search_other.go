//go:build !amd64 || purego

package flate

func (e *Encoder) searchWide(s *search) bool { return false }

func (e *Encoder) slide() { slideTable(&e.table) }
