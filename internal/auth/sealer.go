// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

// ErrSealedData means data could not be decrypted with the current key.
var ErrSealedData = errors.New("cannot decrypt: wrong key or damaged data")

// Sealer encrypts small secrets with AES-256-GCM. The associated data
// binds a ciphertext to its owner, so it cannot be copied to another row.
type Sealer struct {
	aead cipher.AEAD
}

// ParseKey reads a 32-byte key given as base64 (standard or URL, with or
// without padding) or as 64 hex characters.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, errors.New("must be 32 bytes as base64 or 64 hex characters (e.g. openssl rand -base64 32)")
}

// NewKey returns a random 32-byte key as base64.
func NewKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// NewSealer creates a sealer for a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal encrypts plaintext; the result is nonce || ciphertext as base64.
func (s *Sealer) Seal(plaintext []byte, associated string) string {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	out := s.aead.Seal(nonce, nonce, plaintext, []byte(associated))
	return base64.RawStdEncoding.EncodeToString(out)
}

// Open decrypts the result of Seal.
func (s *Sealer) Open(sealed, associated string) ([]byte, error) {
	b, err := base64.RawStdEncoding.DecodeString(sealed)
	n := s.aead.NonceSize()
	if err != nil || len(b) < n+s.aead.Overhead() {
		return nil, ErrSealedData
	}
	out, err := s.aead.Open(nil, b[:n], b[n:], []byte(associated))
	if err != nil {
		return nil, ErrSealedData
	}
	return out, nil
}
