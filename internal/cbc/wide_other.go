//go:build !amd64 || purego

package cbc

func decryptWide(dst, data, key []byte) bool { return false }
