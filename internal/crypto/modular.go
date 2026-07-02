// Package crypto implements Parquet Modular Encryption module framing for
// the AES_GCM_V1 algorithm (encrypted-footer mode), per Encryption.md in the
// parquet-format repository.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
)

const (
	nonceLen = 12
	tagLen   = 16
	// Overhead is the number of bytes an encrypted module adds on top of its
	// plaintext: 4-byte length prefix + nonce + GCM tag.
	Overhead = 4 + nonceLen + tagLen
)

// ModuleAAD builds the AAD for a page-level module:
// fileAAD || moduleType || rowGroup (u16 LE) || column (u16 LE) || page (u16 LE).
func ModuleAAD(fileAAD []byte, moduleType byte, rowGroup, column, page int16) []byte {
	aad := make([]byte, 0, len(fileAAD)+7)
	aad = append(aad, fileAAD...)
	aad = append(aad, moduleType)
	aad = append(aad, byte(rowGroup), byte(uint16(rowGroup)>>8))
	aad = append(aad, byte(column), byte(uint16(column)>>8))
	aad = append(aad, byte(page), byte(uint16(page)>>8))
	return aad
}

// FooterAAD builds the AAD for the footer module: fileAAD || moduleType.
func FooterAAD(fileAAD []byte, moduleType byte) []byte {
	aad := make([]byte, 0, len(fileAAD)+1)
	aad = append(aad, fileAAD...)
	return append(aad, moduleType)
}

// EncryptModule seals plaintext into an AES-GCM module:
// u32 LE length || 12-byte nonce || ciphertext || 16-byte tag,
// where length covers nonce + ciphertext + tag.
func EncryptModule(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	n := nonceLen + len(plaintext) + tagLen
	out := make([]byte, 0, 4+n)
	out = append(out, byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plaintext, aad), nil
}

// DecryptModule opens a module produced by EncryptModule and returns the
// plaintext along with the total number of module bytes consumed from b.
// Used by the test reader; the writer never decrypts.
func DecryptModule(key, b, aad []byte) (plaintext []byte, consumed int, err error) {
	if len(b) < 4 {
		return nil, 0, fmt.Errorf("crypto: module truncated")
	}
	n := int(uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24)
	if n < nonceLen+tagLen || len(b) < 4+n {
		return nil, 0, fmt.Errorf("crypto: module length %d out of range", n)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, 0, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, 0, err
	}
	nonce := b[4 : 4+nonceLen]
	ct := b[4+nonceLen : 4+n]
	pt, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return nil, 0, err
	}
	return pt, 4 + n, nil
}
