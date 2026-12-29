package rc4

import (
	"bytes"
	"crypto/rc4"
	"math/rand/v2"
	"testing"
)

// TestXOR compares with the standard library.
func TestXOR(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 3000 {
		key, src := make([]byte, 1+r.IntN(1+n%256)), make([]byte, n)
		for _, b := range [][]byte{key, src} {
			for i := range b {
				b[i] = byte(r.Uint32())
			}
		}
		c, err := rc4.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		want, got := make([]byte, n), make([]byte, n)
		c.XORKeyStream(want, src)
		XOR(got, src, key)
		XOR(src, src, key)
		if !bytes.Equal(got, want) || !bytes.Equal(src, want) {
			t.Fatalf("%d bytes, key of %d: got\n%x\nand in place\n%x\nwant\n%x", n, len(key), got, src, want)
		}
	}
}
