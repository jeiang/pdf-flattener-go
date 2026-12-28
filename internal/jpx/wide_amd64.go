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
func lift97AVX2(rows *[6]*float32, n int, f *[4]float32)

//go:noescape
func interleaveAVX2(dst, a, b *int32, n int)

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

func lift97Wide(r0, r1, r2, r3, r4, r5 []float32) int {
	n := wide(len(r0))
	if n > 0 {
		lift97AVX2(&[6]*float32{&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0]}, n, &lifting97)
	}
	return n
}

func interleaveWide(dst, a, b []int32) int {
	n := wide(len(a))
	if n > 0 {
		interleaveAVX2(&dst[0], &a[0], &b[0], n)
	}
	return n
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
