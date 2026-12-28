package jpeg

import "math"

// Scaling of the transform below, by row and by column (Arai, Agui, and Nakajima).
var aan = [8]float64{1, 1.387039845, 1.306562965, 1.175875602, 1, 0.785694958, 0.541196100, 0.275899379}

// transform applies the forward DCT to the 8x8 samples at src, whose rows are
// stride apart, multiplies by scale, and rounds to dst. Both are column by column.
// Bit i of the result says whether dst[i] is nonzero.
func transform(dst *[64]int16, src []float32, stride int, scale *[64]float32) uint64 {
	src = src[:7*stride+8]
	if mask, ok := transformWide(dst, src, stride, scale); ok {
		return mask
	}
	var b [64]float32
	for x := range 8 {
		c := src[x:]
		d := (*[8]float32)(b[8*x:])
		d[0], d[1], d[2], d[3], d[4], d[5], d[6], d[7] = butterfly(c[0], c[stride], c[2*stride], c[3*stride], c[4*stride], c[5*stride], c[6*stride], c[7*stride])
	}
	for y := range 8 {
		r := (*[57]float32)(b[y:])
		r[0], r[8], r[16], r[24], r[32], r[40], r[48], r[56] = butterfly(r[0], r[8], r[16], r[24], r[32], r[40], r[48], r[56])
	}
	mask := uint64(0)
	for i, v := range b {
		// Adding this constant leaves the rounded value in the low bits.
		n := int32(math.Float32bits(float32(min(max(v*scale[i], -1023), 1023))+12582912)) - 0x4b400000
		dst[i] = int16(n)
		mask |= uint64(uint32(n|-n)>>31) << i
	}
	return mask
}

// butterfly is the one-dimensional transform. The conversions keep products from
// being fused with sums, so that results are the same on every CPU.
func butterfly(s0, s1, s2, s3, s4, s5, s6, s7 float32) (d0, d1, d2, d3, d4, d5, d6, d7 float32) {
	t0, t7 := s0+s7, s0-s7
	t1, t6 := s1+s6, s1-s6
	t2, t5 := s2+s5, s2-s5
	t3, t4 := s3+s4, s3-s4

	a0, a3 := t0+t3, t0-t3
	a1, a2 := t1+t2, t1-t2
	z1 := float32((a2 + a3) * 0.707106781)
	d0, d4 = a0+a1, a0-a1
	d2, d6 = a3+z1, a3-z1

	b0, b1, b2 := t4+t5, t5+t6, t6+t7
	z5 := float32((b0 - b2) * 0.382683433)
	z2 := float32(0.541196100*b0) + z5
	z4 := float32(1.306562965*b2) + z5
	z3 := float32(b1 * 0.707106781)
	z11, z13 := t7+z3, t7-z3
	return d0, z11 + z4, d2, z13 - z2, d4, z13 + z2, d6, z11 - z4
}
