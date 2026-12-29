//go:build !purego

package flate

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

// searchWide does groups while there is enough input behind them, and tells whether it did any.
func (e *Encoder) searchWide(s *search) bool { return cpu.AVX2 && searchAVX2(e, s) }

func (e *Encoder) slide() {
	if cpu.AVX2 {
		slideAVX2(&e.table)
		return
	}
	slideTable(&e.table)
}

//go:noescape
func searchAVX2(e *Encoder, s *search) (any bool)

//go:noescape
func slideAVX2(table *[1 << tableBits]uint32)
