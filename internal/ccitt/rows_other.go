//go:build !amd64 || purego

package ccitt

func (d *Decoder) rowsWide() bool { return false }

func (d *Decoder) spansWide() {}
