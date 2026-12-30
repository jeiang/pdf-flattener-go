//go:build !amd64 || purego

package jpx

type arith struct{}

func initWide() {}

func useWide() bool { return false }

func (t *coder) beginWide() {}

func (t *coder) resetWide() {}

func (t *coder) putIntsWide([]int32, int, bool) int { return 0 }

func (t *coder) putFloatsWide([]int32, int, bool, float32) int { return 0 }

func (t *coder) putWordsWide([]int16, int, int) bool { return false }

func (r *arith) start([]byte) {}

func significanceAVX2(*coder, uint32) {}

func refinementAVX2(*coder, uint32) {}

func cleanupAVX2(*coder, uint32) {}

func symbolAVX2(*coder, int) uint { return 0 }
