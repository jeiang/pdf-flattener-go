//go:build !amd64 || purego

package jpx

type manyBlocks struct{}

func useLanes() bool { return false }

func (m *manyBlocks) decode([]job) {}
