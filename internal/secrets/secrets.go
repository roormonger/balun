// Package secrets encrypts the credentials this app stores (passwords and API keys) before
// they go into the database, with AES-256-GCM.
//
// Where the key lives decides how much this protects. With the SECRET_KEY environment
// variable the key stays outside the data folder, so a copy of the database (a backup, a
// file shared for support) is useless without it. Without it, a random key file
// (secret.key) is created next to the database: that still keeps the credentials out of
// sight in a database file on its own, but not from someone who gets the whole data folder.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const prefix = "enc:v1:"

// Source says where the key came from.
type Source string

const (
	FromEnv  Source = "SECRET_KEY environment variable"
	FromFile Source = "key file in the data folder"
)

// Box seals and opens strings.
type Box struct {
	aead cipher.AEAD
	key  []byte
	// Source is where the key came from, for the Settings page.
	Source Source
	// KeyFile is the key file's path when the key lives in one.
	KeyFile string
	// Created is true when this start generated a new key file (nothing was configured).
	Created bool
}

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("the secret key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, key: append([]byte(nil), key...)}, nil
}

// KeyHex returns the key as 64 hex characters. That is exactly what SECRET_KEY accepts, so
// putting this value in SECRET_KEY keeps every saved credential readable.
func (b *Box) KeyHex() string { return hex.EncodeToString(b.key) }

// keyFromText turns the SECRET_KEY text into 32 bytes: 64 hex characters are used as they
// are, anything else (a passphrase) is hashed.
func keyFromText(s string) []byte {
	s = strings.TrimSpace(s)
	if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
		return b
	}
	sum := sha256.Sum256([]byte("holy-transcode secret key v1\x00" + s))
	return sum[:]
}

// Open returns the Box for this install: the key from SECRET_KEY if it is set, else from
// secret.key in dataDir (created with a random key the first time).
func Open(dataDir string) (*Box, error) {
	if v := strings.TrimSpace(os.Getenv("SECRET_KEY")); v != "" {
		b, err := New(keyFromText(v))
		if err != nil {
			return nil, err
		}
		b.Source = FromEnv
		return b, nil
	}
	path := filepath.Join(dataDir, "secret.key")
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, derr := hex.DecodeString(strings.TrimSpace(string(raw)))
		if derr != nil || len(key) != 32 {
			return nil, fmt.Errorf("%s is not a valid key file (delete it only if no credentials are saved yet)", path)
		}
		b, err := New(key)
		if err != nil {
			return nil, err
		}
		b.Source, b.KeyFile = FromFile, path
		return b, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("cannot create the key file %s: %w", path, err)
	}
	b, err := New(key)
	if err != nil {
		return nil, err
	}
	b.Source, b.KeyFile, b.Created = FromFile, path, true
	return b, nil
}

// IsSealed reports whether s is an encrypted value.
func IsSealed(s string) bool { return strings.HasPrefix(s, prefix) }

// Seal encrypts plain. An empty string stays empty (there is nothing to protect).
func (b *Box) Seal(plain string) string {
	if plain == "" {
		return ""
	}
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce)
	ct := b.aead.Seal(nil, nonce, []byte(plain), nil)
	return prefix + base64.StdEncoding.EncodeToString(append(nonce, ct...))
}

// ErrCannotOpen means a value is encrypted with a different key than this Box has.
var ErrCannotOpen = errors.New("cannot decrypt a saved credential: the key is different from the one it was saved with")

// Open decrypts s. A value that is not encrypted (saved before encryption existed) is
// returned as it is.
func (b *Box) Open(s string) (string, error) {
	if !IsSealed(s) {
		return s, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, prefix))
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", ErrCannotOpen
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", ErrCannotOpen
	}
	return string(plain), nil
}
