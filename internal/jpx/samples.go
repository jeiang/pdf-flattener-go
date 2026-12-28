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
		for i, v := range p {
			f[i] = float32(v) * scale
		}
	case depth != 8:
		for i, v := range f {
			f[i] = v * scale
		}
	}
}

func mixFloats(r, g, b []float32) {
	g, b = g[:len(r)], b[:len(r)]
	for i, x := range r {
		y := float32(0.299*x) + float32(0.587*g[i]) + float32(0.114*b[i])
		r[i], g[i], b[i] = y, float32((b[i]-y)*(1/1.772)), float32((x-y)*(1/1.402))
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
	for i := range y {
		g := y[i] - (u[i]+v[i])>>2
		y[i], u[i], v[i] = v[i]+g, g, u[i]+g
	}
}

func unmixFloats(y, cb, cr []float32) {
	cb, cr = cb[:len(y)], cr[:len(y)]
	for i, l := range y {
		b, r := cb[i], cr[i]
		y[i] = l + float32(1.402*r)
		cb[i] = l - float32(0.344136*b) - float32(0.714136*r)
		cr[i] = l + float32(1.772*b)
	}
}

func clipInts(p []int32, depth int) {
	depth = min(depth, 31)
	half := int32(1) << (depth - 1)
	top := int32(1<<depth - 1)
	for i, v := range p {
		p[i] = min(max(v+half, 0), top)
	}
}

func clipFloats(p []int32, depth int) {
	depth = min(depth, 24)
	half := float32(int(1) << (depth - 1))
	top := float32(int(1)<<depth - 1)
	f := floats(p)
	for i := range p {
		p[i] = int32(math.RoundToEven(float64(min(max(f[i]+half, 0), top))))
	}
}
