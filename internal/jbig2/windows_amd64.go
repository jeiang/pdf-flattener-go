//go:build !purego

package jbig2

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

//go:noescape
func windowsAVX2(u *[64]uint16, up1, up2 uint64, p *placement)

// surveyAVX2 takes a multiple of four words.
//
//go:noescape
func surveyAVX2(up1, up2, mixed, start *uint64, words int, u *uint16, p *placement)

func windowsWide(u *[64]uint16, up1, up2 uint64, p *placement) bool {
	if cpu.AVX2 {
		windowsAVX2(u, up1, up2, p)
	}
	return cpu.AVX2
}

func surveyWide(s *lines, words int, p *placement) bool {
	if cpu.AVX2 {
		surveyAVX2(&s.up1[0], &s.up2[0], &s.mixed[0], &s.start[0], words, &s.windows[0], p)
	}
	return cpu.AVX2
}

// uniformAVX2 takes a multiple of four words.
//
//go:noescape
func uniformAVX2(above *uint64, stride, words int) int

// uniformWide returns how many of the first words behind a row are as busy says not to count,
// and how many it looked at.
func uniformWide(pix []uint64, stride int) (n, words int) {
	if words = (len(pix) - stride) &^ 3; words <= 0 || !cpu.AVX2 {
		return 0, 0
	}
	return uniformAVX2(&pix[0], stride, words), words
}

// surroundAVX2 writes up to 15 entries more.
//
//go:noescape
func surroundAVX2(lines *uint64, above *uint16, w, rows int)

func (s *refining) surroundWide(w, rows int) bool {
	if cpu.AVX2 {
		surroundAVX2(&s.lines[0], &s.above[0], w, rows)
	}
	return cpu.AVX2
}
