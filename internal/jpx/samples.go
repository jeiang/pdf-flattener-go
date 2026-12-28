package jpx

import "math"

// finish turns n pixels of the strip into the form wanted. Tiles may differ in how
// they are coded, so each goes through this on its own.
func (im *Image) finish(form Form, s *Strip, rows []row, at, n int) {
	mix := mixed(rows)
	if mix && !(form == Luma && !rows[0].c.reversible) {
		if rows[0].c.reversible {
			unmixInts(s.Planes[0][at:at+n], s.Planes[1][at:at+n], s.Planes[2][at:at+n])
		} else {
			unmixFloats(s.Floats[0][at:at+n], s.Floats[1][at:at+n], s.Floats[2][at:at+n])
		}
		mix = false
	}
	for i, p := range s.Planes {
		p, depth := p[at:at+n], im.Components[i].Depth
		switch {
		case rows[i].src == nil:
		case form != Samples:
			center(p, depth, rows[i].c.reversible)
		case rows[i].c.reversible:
			clipInts(p, depth)
		default:
			clipFloats(p, depth)
		}
	}
	if form == Luma && !mix && len(rows) >= 3 {
		mixFloats(s.Floats[0][at:at+n], s.Floats[1][at:at+n], s.Floats[2][at:at+n])
	}
}

// center makes float32 values on the scale of eight-bit samples.
func center(p []int32, depth int, ints bool) {
	f, scale := floats(p), float32(pow2(8-depth))
	switch {
	case ints:
		for i := scaleIntsWide(p, scale); i < len(p); i++ {
			f[i] = float32(p[i]) * scale
		}
	case depth != 8:
		for i := scaleFloatsWide(f, scale); i < len(f); i++ {
			f[i] *= scale
		}
	}
}

// mixing has the weights of red, green, and blue in luma, and what brings blue and
// red minus luma into the range of samples.
var mixing = [5]float32{0.299, 0.587, 0.114, 1 / 1.772, 1 / 1.402}

func mixFloats(r, g, b []float32) {
	g, b = g[:len(r)], b[:len(r)]
	for i := mixFloatsWide(r, g, b); i < len(r); i++ {
		x := r[i]
		y := float32(mixing[0]*x) + float32(mixing[1]*g[i]) + float32(mixing[2]*b[i])
		r[i], g[i], b[i] = y, float32((b[i]-y)*mixing[3]), float32((x-y)*mixing[4])
	}
}

// ToRGB converts luma and chroma samples to red, green, and blue in place.
func ToRGB(y, cb, cr []int32, depth int) {
	depth = min(depth, 16)
	half, top := float32(int(1)<<(depth-1)), float32(int(1)<<depth-1)
	clip := func(v float32) int32 { return int32(max(0, min(top, v)) + 0.5) }
	for i := range y {
		l, b, r := float32(y[i]), float32(cb[i])-half, float32(cr[i])-half
		y[i] = clip(l + float32(1.402*r))
		cb[i] = clip(l - float32(0.344136*b) - float32(0.714136*r))
		cr[i] = clip(l + float32(1.772*b))
	}
}

// mixed reports whether the first three components went through the component transform.
func mixed(rows []row) bool {
	if len(rows) < 3 || rows[0].src == nil || rows[1].src == nil || rows[2].src == nil {
		return false
	}
	a, b, c := rows[0].c, rows[1].c, rows[2].c
	return a.mixed && a.reversible == b.reversible && b.reversible == c.reversible
}

func unmixInts(y, u, v []int32) {
	u, v = u[:len(y)], v[:len(y)]
	for i := unmixIntsWide(y, u, v); i < len(y); i++ {
		g := y[i] - (u[i]+v[i])>>2
		y[i], u[i], v[i] = v[i]+g, g, u[i]+g
	}
}

// unmixing has the weights of the red difference in red, of the blue and the red
// one in green, and of the blue one in blue.
var unmixing = [4]float32{1.402, 0.344136, 0.714136, 1.772}

func unmixFloats(y, cb, cr []float32) {
	cb, cr = cb[:len(y)], cr[:len(y)]
	for i := unmixFloatsWide(y, cb, cr); i < len(y); i++ {
		l, b, r := y[i], cb[i], cr[i]
		y[i] = l + float32(unmixing[0]*r)
		cb[i] = l - float32(unmixing[1]*b) - float32(unmixing[2]*r)
		cr[i] = l + float32(unmixing[3]*b)
	}
}

func clipInts(p []int32, depth int) {
	depth = min(depth, 31)
	half := int32(1) << (depth - 1)
	top := int32(1<<depth - 1)
	for i := clipIntsWide(p, half, top); i < len(p); i++ {
		p[i] = min(max(p[i]+half, 0), top)
	}
}

func clipFloats(p []int32, depth int) {
	depth = min(depth, 24)
	half := float32(int(1) << (depth - 1))
	top := float32(int(1)<<depth - 1)
	f := floats(p)
	for i := clipFloatsWide(f, half, top); i < len(p); i++ {
		p[i] = int32(math.RoundToEven(float64(min(max(f[i]+half, 0), top))))
	}
}
