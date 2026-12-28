//go:build !amd64 || purego

package jbig2

func windowsWide(*[64]uint16, *[3]uint64, *[3]uint64, *placement) bool { return false }

func surveyWide(*lines, int, *placement) bool { return false }
