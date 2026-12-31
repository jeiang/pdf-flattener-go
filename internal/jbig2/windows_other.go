//go:build !amd64 || purego

package jbig2

func windowsWide(*[64]uint16, uint64, uint64, *placement) bool { return false }

func surveyWide(*lines, int, *placement) bool { return false }

func uniformWide([]uint64, int) (n, words int) { return 0, 0 }

func (*refining) surroundWide(int, int) bool { return false }
