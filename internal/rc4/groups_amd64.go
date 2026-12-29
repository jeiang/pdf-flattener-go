//go:build !purego

package rc4

// groups does groups of eight steps from place 8 on. It returns for how many bytes, and
// where the last swap was.
//
//go:noescape
func groups(dst, src []byte, s *[256]uint8, j uint8) (n int, last uint8)
