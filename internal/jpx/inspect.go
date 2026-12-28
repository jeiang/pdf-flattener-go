package jpx

// Codestream returns the codestream inside data, which may be a JP2 file.
func Codestream(data []byte) []byte { return new(Color).boxes(data) }

// Size returns the number of samples of component i in each direction.
func (im *Image) Size(i int) (w, h int) {
	c, cs := im.Components[i], im.cs
	return ceilDiv(cs.x1, c.dx) - ceilDiv(cs.x0, c.dx), ceilDiv(cs.y1, c.dy) - ceilDiv(cs.y0, c.dy)
}

// Pixel returns a pixel that shows sample (x, y) of component i.
func (im *Image) Pixel(i, x, y int) (px, py int) {
	c, cs := im.Components[i], im.cs
	x, y = x+ceilDiv(cs.x0, c.dx), y+ceilDiv(cs.y0, c.dy)
	return ceilDiv(x*c.dx, im.stepX) - ceilDiv(cs.x0, im.stepX), ceilDiv(y*c.dy, im.stepY) - ceilDiv(cs.y0, im.stepY)
}
