//go:build !amd64 || purego

package jbig2

func useLanes() bool { return false }

func together(int, func() func(*Decoder)) {}
