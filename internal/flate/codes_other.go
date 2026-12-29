//go:build !amd64 || purego

package flate

func lengths(freq []uint32, lens []uint8, limit int) { Lengths(freq, lens, limit) }

func (c *codebook) assignSome(from, to int, extra *[allNine]uint8) { c.assignCodes(from, to, extra) }

func (c *codebook) writeWide(w *bitWriter, tokens []token) []token { return tokens }
