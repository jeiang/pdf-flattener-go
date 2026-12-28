//go:build !amd64 || purego

package flate

func (r *rowEncoder) scanWide(rows []byte, start, stride, count, n, at int) (listed, done int) {
	return n, 0
}

func (r *rowEncoder) writeWide(out []byte, n int) (int, bool) { return 0, false }
