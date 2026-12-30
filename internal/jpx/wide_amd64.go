//go:build !purego

package jpx

import "github.com/jeiang/pdf-flattener-go/internal/cpu"

//go:noescape
func lift53EvenAVX2(dst, a, b *int32, n int)

//go:noescape
func lift53OddAVX2(dst, a, b *int32, n int)

//go:noescape
func lift53AVX2(a, b, c, d *int32, n int)

//go:noescape
func lift97StepAVX2(dst, a, b *float32, n int, f float32)

//go:noescape
func lift97AVX2(r0, r1, r2, r3, r4, r5 *float32, n int, f *[4]float32)

//go:noescape
func lift97TwiceAVX2(r0, r1, r2, r3, r4, r5, r6, r7 *float32, n int, f *[4]float32)

//go:noescape
func lift97TwiceAVX512(r0, r1, r2, r3, r4, r5, r6, r7 *float32, n int, f *[4]float32)

//go:noescape
func across53AVX2(dst, lo, hi *int32, blocks, odd int)

//go:noescape
func across97AVX2(dst, lo, hi *float32, blocks, odd int, f *[4]float32)

//go:noescape
func across97AVX512(dst, lo, hi *float32, blocks, odd int, f *[4]float32)

//go:noescape
func lift97AVX512(r0, r1, r2, r3, r4, r5 *float32, n int, f *[4]float32)

//go:noescape
func gatherIntsAVX2(dst *int32, words *int16, cells *cell, n, y int)

//go:noescape
func gatherFloatsAVX2(dst *int32, words *int16, cells *cell, n, y int)

//go:noescape
func gatherIntsAVX512(dst *int32, words *int16, cells *cell, n, y int)

//go:noescape
func gatherFloatsAVX512(dst *int32, words *int16, cells *cell, n, y int)

//go:noescape
func scaleIntsAVX2(p *int32, n int, scale float32)

//go:noescape
func scaleFloatsAVX2(p *float32, n int, scale float32)

//go:noescape
func mixFloatsAVX2(red, green, blue *float32, n int, f *[5]float32)

//go:noescape
func unmixIntsAVX2(y, u, v *int32, n int)

//go:noescape
func unmixFloatsAVX2(y, cb, cr *float32, n int, f *[4]float32)

//go:noescape
func clipIntsAVX2(p *int32, n int, half, top int32)

//go:noescape
func clipFloatsAVX2(p *float32, n int, half, top float32)

// wide returns how many of n elements a loop does in whole vectors. The functions
// below do so many of the loops they are named after, with the same results.
func wide(n int) int {
	if cpu.AVX2 {
		return n &^ 7
	}
	return 0
}

func lift53EvenWide(dst, a, b []int32) int {
	n := wide(len(dst))
	if n > 0 {
		lift53EvenAVX2(&dst[0], &a[0], &b[0], n)
	}
	return n
}

func lift53OddWide(dst, a, b []int32) int {
	n := wide(len(dst))
	if n > 0 {
		lift53OddAVX2(&dst[0], &a[0], &b[0], n)
	}
	return n
}

func lift53Wide(a, b, c, d []int32) int {
	n := wide(len(a))
	if n > 0 {
		lift53AVX2(&a[0], &b[0], &c[0], &d[0], n)
	}
	return n
}

func lift97StepWide(dst, a, b []float32, f float32) int {
	n := wide(len(dst))
	if n > 0 {
		lift97StepAVX2(&dst[0], &a[0], &b[0], n, f)
	}
	return n
}

// lift97Wide also changes what is behind the rows.
func lift97Wide(r0, r1, r2, r3, r4, r5 []float32) int {
	n := len(r0)
	if !cpu.AVX2 || n == 0 {
		return 0
	}
	all := (n + 15) &^ 15
	_, _, _, _, _, _ = r0[:all], r1[:all], r2[:all], r3[:all], r4[:all], r5[:all]
	if cpu.AVX512 {
		lift97AVX512(&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0], n, &lifting97)
	} else {
		lift97AVX2(&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0], n, &lifting97)
	}
	return n
}

// lift97TwiceWide does what lift97Wide does for these rows without the last two, and then
// without the first two. It returns false if it does nothing.
func lift97TwiceWide(r0, r1, r2, r3, r4, r5, r6, r7 []float32) bool {
	n := len(r0)
	if !cpu.AVX2 || n == 0 {
		return false
	}
	all := (n + 15) &^ 15
	_, _, _, _ = r0[:all], r1[:all], r2[:all], r3[:all]
	_, _, _, _ = r4[:all], r5[:all], r6[:all], r7[:all]
	if cpu.AVX512 {
		lift97TwiceAVX512(&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0], &r6[0], &r7[0], n, &lifting97)
	} else {
		lift97TwiceAVX2(&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0], &r6[0], &r7[0], n, &lifting97)
	}
	return true
}

// across53Wide and across97Wide do a whole row, or nothing if it is too short for the
// first vector to hold all that is mirrored at its start. They read behind the halves of
// the row, and write in front of dst and behind it.
func across53Wide(dst, lo, hi []int32, odd int) bool {
	if !cpu.AVX2 || len(dst) < 16 {
		return false
	}
	blocks := ((len(dst)-1+odd)>>1 + 9) >> 3
	_, _, _ = dst[:16*blocks-2-odd], lo[8*blocks-1-odd], hi[8*blocks-1]
	across53AVX2(&dst[0], &lo[0], &hi[0], blocks, odd)
	return true
}

func across97Wide(dst, lo, hi []float32, odd int) bool {
	if !cpu.AVX2 || len(dst) < 16 {
		return false
	}
	last := (len(dst) - 1 + odd) >> 1
	if cpu.AVX512 {
		blocks := (last + 18) >> 4
		_, _, _ = dst[:32*blocks-4-odd], lo[16*blocks-1-odd], hi[16*blocks-1]
		across97AVX512(&dst[0], &lo[0], &hi[0], blocks, odd, &lifting97)
		return true
	}
	blocks := (last + 10) >> 3
	_, _, _ = dst[:16*blocks], lo[8*blocks-1-odd], hi[8*blocks-1]
	across97AVX2(&dst[0], &lo[0], &hi[0], blocks, odd, &lifting97)
	return true
}

// gatherWide also changes what is behind the row.
func gatherWide(dst []int32, words []int16, cells []cell, y int, reversible bool) bool {
	switch {
	case !cpu.AVX2:
		return false
	case cpu.AVX512 && reversible:
		gatherIntsAVX512(&dst[0], &words[0], &cells[0], len(cells), y)
	case cpu.AVX512:
		gatherFloatsAVX512(&dst[0], &words[0], &cells[0], len(cells), y)
	case reversible:
		gatherIntsAVX2(&dst[0], &words[0], &cells[0], len(cells), y)
	default:
		gatherFloatsAVX2(&dst[0], &words[0], &cells[0], len(cells), y)
	}
	return true
}

func scaleIntsWide(p []int32, scale float32) int {
	n := wide(len(p))
	if n > 0 {
		scaleIntsAVX2(&p[0], n, scale)
	}
	return n
}

func scaleFloatsWide(p []float32, scale float32) int {
	n := wide(len(p))
	if n > 0 {
		scaleFloatsAVX2(&p[0], n, scale)
	}
	return n
}

func mixFloatsWide(r, g, b []float32) int {
	n := wide(len(r))
	if n > 0 {
		mixFloatsAVX2(&r[0], &g[0], &b[0], n, &mixing)
	}
	return n
}

func unmixIntsWide(y, u, v []int32) int {
	n := wide(len(y))
	if n > 0 {
		unmixIntsAVX2(&y[0], &u[0], &v[0], n)
	}
	return n
}

func unmixFloatsWide(y, cb, cr []float32) int {
	n := wide(len(y))
	if n > 0 {
		unmixFloatsAVX2(&y[0], &cb[0], &cr[0], n, &unmixing)
	}
	return n
}

func clipIntsWide(p []int32, half, top int32) int {
	n := wide(len(p))
	if n > 0 {
		clipIntsAVX2(&p[0], n, half, top)
	}
	return n
}

func clipFloatsWide(p []float32, half, top float32) int {
	n := wide(len(p))
	if n > 0 {
		clipFloatsAVX2(&p[0], n, half, top)
	}
	return n
}
