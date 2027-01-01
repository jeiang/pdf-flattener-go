//go:build race || emulated

package flatten

func init() { patience *= 20 }
