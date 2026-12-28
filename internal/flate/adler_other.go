//go:build !amd64 || purego

package flate

import "hash/adler32"

func checksum(p []byte) uint32 { return adler32.Checksum(p) }
