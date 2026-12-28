//go:build !amd64 || purego

package jpx

type arith struct{}

func initWide() {}

func useWide() bool { return false }

func (t *coder) beginWide() {}

func (t *coder) resetWide() {}

func (r *arith) start([]byte) {}

func significanceAVX2(*coder, uint32) {}

func refinementAVX2(*coder, uint32) {}

func cleanupAVX2(*coder, uint32) {}

func symbolAVX2(*coder, int) uint { return 0 }
