//go:build !purego

package cbc

import (
	"encoding/binary"

	"github.com/jeiang/pdf-flattener-go/internal/cpu"
)

// schedule has the round keys for decryption, in the order they are used.
type schedule [15][16]byte

// substitute returns the S-box applied to the bytes of x, as it is and rotated by one byte.
func substitute(x uint32) (plain, rotated uint32)

// invert turns the first rounds+1 keys for encryption into those for decryption.
//
//go:noescape
func invert(keys *schedule, rounds int)

// decrypt decrypts blocks from src on, in front of which there is the block before.
//
//go:noescape
func decryptAESNI(dst, src *byte, blocks int, keys *schedule, rounds int)

//go:noescape
func decryptVAES(dst, src *byte, blocks int, keys *schedule, rounds int)

func decryptWide(dst, data, key []byte) bool {
	if !cpu.AES {
		return false
	}
	var keys schedule
	rounds := keys.expand(key)
	if cpu.VAES {
		decryptVAES(&dst[0], &data[16], len(dst)/16, &keys, rounds)
	} else {
		decryptAESNI(&dst[0], &data[16], len(dst)/16, &keys, rounds)
	}
	return true
}

// expand is the key expansion of FIPS 197, section 5.2.
func (keys *schedule) expand(key []byte) (rounds int) {
	n := len(key) / 4
	rounds = n + 6
	var w [60]uint32
	for i := range n {
		w[i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	round := uint32(1)
	for i := n; i < 4*(rounds+1); i++ {
		t := w[i-1]
		if i%n == 0 {
			_, t = substitute(t)
			t ^= round
			round = round<<1 ^ round>>7*0x11b
		} else if n > 6 && i%n == 4 {
			t, _ = substitute(t)
		}
		w[i] = w[i-n] ^ t
	}
	for i, v := range w {
		binary.LittleEndian.PutUint32(keys[i/4][i%4*4:], v)
	}
	invert(keys, rounds)
	return rounds
}
