package cbc

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"math/rand/v2"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// TestDecrypt compares every version with the standard library.
func TestDecrypt(t *testing.T) {
	defer func(a, b bool) { cpu.AES, cpu.VAES = a, b }(cpu.AES, cpu.VAES)
	levels := []struct{ aes, vaes bool }{{false, false}}
	if cpu.AES {
		levels = append(levels, struct{ aes, vaes bool }{true, false})
	}
	if cpu.VAES {
		levels = append(levels, struct{ aes, vaes bool }{true, true})
	}
	r := rand.New(rand.NewPCG(1, 2))
	in, out := guard.New(1<<12), guard.New(1<<12)
	for size := range 1500 {
		data, key := make([]byte, size), make([]byte, 16+8*r.IntN(3))
		for _, b := range [][]byte{data, key} {
			for i := range b {
				b[i] = byte(r.Uint32())
			}
		}
		want := make([]byte, max(0, size-16))
		if n := len(want) &^ 15; n > 0 {
			b, _ := aes.NewCipher(key)
			cipher.NewCBCDecrypter(b, data[:16]).CryptBlocks(want[:n], data[16:][:n])
		}
		for _, level := range levels {
			cpu.AES, cpu.VAES = level.aes, level.vaes
			got := guard.Put(out, make([]byte, len(want)))
			if err := Decrypt(got, guard.Put(in, data), key); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%d bytes, key of %d, %+v: %v\n%x\nwant\n%x", size, len(key), level, err, got, want)
			}
		}
	}
	if Decrypt(nil, make([]byte, 32), make([]byte, 5)) == nil {
		t.Error("a key of 5 bytes is accepted")
	}
}
