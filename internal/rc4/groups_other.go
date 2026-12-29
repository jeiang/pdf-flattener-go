//go:build !amd64 || purego

package rc4

func groups(dst, src []byte, s *[256]uint8, j uint8) (n int, last uint8) { return 0, j }
