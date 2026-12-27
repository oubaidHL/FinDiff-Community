// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"

	"github.com/networkini/findiff/backend/internal/secretref"
)

type Box struct {
	gcm cipher.AEAD
}

func New(masterKeyB64 string) (*Box, error) {
	key, err := base64.StdEncoding.DecodeString(masterKeyB64)
	if err != nil {
		return nil, fmt.Errorf("master key is not valid base64: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("master key must decode to 32 bytes (AES-256), got %d", len(key))
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("creating AES cipher: %w", err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("creating GCM mode: %w", err)
	}

	return &Box{gcm: gcm}, nil
}

func (b *Box) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generating nonce: %w", err)
	}

	ciphertext := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (b *Box) Decrypt(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("ciphertext is not valid base64: %w", err)
	}

	nonceSize := b.gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}

	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := b.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypting (tampered ciphertext or wrong key): %w", err)
	}

	return string(plaintext), nil
}

// DecryptConnection decrypts a stored connection string and expands any
// ${env:...}/${file:...} secret references in it (see package secretref).
// Use it wherever a connection is about to be opened; plain Decrypt is for
// values that are never references (API keys, TOTP secrets).
func (b *Box) DecryptConnection(ciphertext string) (string, error) {
	plain, err := b.Decrypt(ciphertext)
	if err != nil {
		return "", err
	}
	return secretref.Resolve(plain)
}

// DecryptConnectionPlain expands secret references in a connection string that
// has not been encrypted yet (used to test a connection before storing it).
func (b *Box) DecryptConnectionPlain(connStr string) (string, error) {
	return secretref.Resolve(connStr)
}
