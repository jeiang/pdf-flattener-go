// Package cbc undoes AES in CBC mode. Other than the standard library, it decrypts many
// blocks at the same time.
package cbc

import (
	"crypto/aes"
	"crypto/cipher"
)

// Decrypt decrypts data, which begins with the initialization vector, up to the last whole
// block. dst has to be 16 bytes shorter and must not overlap with data. The key has 16, 24,
// or 32 bytes.
func Decrypt(dst, data, key []byte) error {
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return aes.KeySizeError(len(key))
	}
	size := (len(data) - 16) &^ 15
	if size <= 0 || decryptWide(dst[:size], data[:16+size], key) {
		return nil
	}
	b, err := aes.NewCipher(key)
	if err == nil {
		cipher.NewCBCDecrypter(b, data[:16]).CryptBlocks(dst[:size], data[16:16+size])
	}
	return err
}
