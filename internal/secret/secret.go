// Package secret seals repository tokens with a key derived from the master secret.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

var ErrNoSecret = errors.New("CARDOUT_SECRET is not set")

// MinMaster is the shortest master secret accepted, in bytes.
const MinMaster = 32

const (
	saltSize = 16
	keySize  = 32
	info     = "cardout repo token v1"
)

// Box seals and opens tokens; a nil *Box has no secret.
type Box struct{ master []byte }

// New returns a Box for master; an empty master gives (nil, nil).
func New(master string) (*Box, error) {
	if master == "" {
		return nil, nil
	}
	if len(master) < MinMaster {
		return nil, fmt.Errorf("CARDOUT_SECRET is %d bytes, it needs at least %d", len(master), MinMaster)
	}
	return &Box{master: []byte(master)}, nil
}

// Seal encrypts plain with a fresh salt and nonce; aad (e.g. the repo hash) must be given again to Open.
func (b *Box) Seal(plain, aad []byte) (ciphertext, salt, nonce []byte, err error) {
	if b == nil {
		return nil, nil, nil, ErrNoSecret
	}
	salt = make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, nil, err
	}
	aead, err := b.aead(salt)
	if err != nil {
		return nil, nil, nil, err
	}
	nonce = make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, nil, err
	}
	return aead.Seal(nil, nonce, plain, aad), salt, nonce, nil
}

// Open decrypts what Seal returned; a different master secret or aad fails.
func (b *Box) Open(ciphertext, salt, nonce, aad []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoSecret
	}
	aead, err := b.aead(salt)
	if err != nil {
		return nil, err
	}
	if len(nonce) != aead.NonceSize() {
		return nil, errors.New("bad token nonce")
	}
	plain, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, errors.New("cannot decrypt the token: CARDOUT_SECRET may have changed or the token belongs elsewhere")
	}
	return plain, nil
}

func (b *Box) aead(salt []byte) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, b.master, salt, info, keySize)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
