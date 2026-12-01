// Package secret seals tokens: account tokens with a key derived from the master secret, and
// each workspace's tokens with a data key of its own, which the master secret wraps.
package secret

import (
	"bytes"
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
	saltSize  = 16
	nonceSize = 12
	keySize   = 32
	tokenInfo = "cardout repo token v1"
	wrapInfo  = "cardout data key v1"
	dataInfo  = "cardout workspace token v1"
)

// KeyVersion prefixes a wrapped data key; it names the format and how the master secret wraps it.
const KeyVersion = "v1:"

// Box seals and opens with the master secret; a nil *Box has no secret. Besides the current
// secret it may hold previous ones, which only open: they let a rotated secret's keys and
// tokens be read until they are sealed again with the current one.
type Box struct{ masters [][]byte }

// New returns a Box for master and any previous secrets; an empty master gives (nil, nil), and
// an empty previous is skipped.
func New(master string, previous ...string) (*Box, error) {
	if master == "" {
		for _, p := range previous {
			if p != "" {
				return nil, errors.New("CARDOUT_SECRET_PREVIOUS needs CARDOUT_SECRET")
			}
		}
		return nil, nil
	}
	b := &Box{}
	for i, m := range append([]string{master}, previous...) {
		if i > 0 && m == "" {
			continue
		}
		if len(m) < MinMaster {
			name := "CARDOUT_SECRET"
			if i > 0 {
				name = "CARDOUT_SECRET_PREVIOUS"
			}
			return nil, fmt.Errorf("%s is %d bytes, it needs at least %d", name, len(m), MinMaster)
		}
		b.masters = append(b.masters, []byte(m))
	}
	return b, nil
}

// Seal encrypts plain with the current secret and a fresh salt and nonce; aad (e.g. the account
// login) must be given again to Open.
func (b *Box) Seal(plain, aad []byte) (ciphertext, salt, nonce []byte, err error) {
	if b == nil {
		return nil, nil, nil, ErrNoSecret
	}
	return seal(b.masters[0], tokenInfo, plain, aad)
}

// Open decrypts what Seal returned; a secret the box does not hold or another aad fails.
func (b *Box) Open(ciphertext, salt, nonce, aad []byte) ([]byte, error) {
	plain, _, err := b.Unseal(ciphertext, salt, nonce, aad)
	return plain, err
}

// Unseal is Open that also reports whether a previous secret opened it, so the caller can
// seal it again with the current one.
func (b *Box) Unseal(ciphertext, salt, nonce, aad []byte) (plain []byte, stale bool, err error) {
	if b == nil {
		return nil, false, ErrNoSecret
	}
	for i, m := range b.masters {
		if plain, err = open(m, tokenInfo, ciphertext, salt, nonce, aad); err == nil {
			return plain, i > 0, nil
		}
	}
	return nil, false, err
}

// DataKey is a workspace's own key, which seals its tokens.
type DataKey struct{ key []byte }

// NewDataKey returns a fresh random data key.
func NewDataKey() *DataKey {
	k := make([]byte, keySize)
	_, _ = rand.Read(k) // never fails since Go 1.24
	return &DataKey{key: k}
}

// Wrap seals k with the current secret, bound to aad (its owner), as KeyVersion followed by
// the salt, the nonce and the ciphertext.
func (b *Box) Wrap(k *DataKey, aad []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoSecret
	}
	c, salt, nonce, err := seal(b.masters[0], wrapInfo, k.key, aad)
	if err != nil {
		return nil, err
	}
	return bytes.Join([][]byte{[]byte(KeyVersion), salt, nonce, c}, nil), nil
}

// Unwrap opens what Wrap returned for the same aad, and reports whether a previous secret
// opened it, so the caller can wrap it again with the current one.
func (b *Box) Unwrap(wrapped, aad []byte) (k *DataKey, stale bool, err error) {
	if b == nil {
		return nil, false, ErrNoSecret
	}
	rest, ok := bytes.CutPrefix(wrapped, []byte(KeyVersion))
	if !ok {
		return nil, false, errors.New("unknown data key version")
	}
	if len(rest) < saltSize+nonceSize {
		return nil, false, errors.New("bad data key")
	}
	salt, nonce, c := rest[:saltSize], rest[saltSize:saltSize+nonceSize], rest[saltSize+nonceSize:]
	for i, m := range b.masters {
		if key, err := open(m, wrapInfo, c, salt, nonce, aad); err == nil && len(key) == keySize {
			return &DataKey{key: key}, i > 0, nil
		}
	}
	return nil, false, errors.New("cannot open the data key: CARDOUT_SECRET may have changed or the key belongs elsewhere")
}

// Seal encrypts plain with k and a fresh salt and nonce; aad must be given again to Open.
func (k *DataKey) Seal(plain, aad []byte) (ciphertext, salt, nonce []byte, err error) {
	return seal(k.key, dataInfo, plain, aad)
}

// Open decrypts what Seal returned; another data key or aad fails.
func (k *DataKey) Open(ciphertext, salt, nonce, aad []byte) ([]byte, error) {
	return open(k.key, dataInfo, ciphertext, salt, nonce, aad)
}

func seal(ikm []byte, info string, plain, aad []byte) (ciphertext, salt, nonce []byte, err error) {
	salt = make([]byte, saltSize)
	_, _ = rand.Read(salt)
	aead, err := newAEAD(ikm, salt, info)
	if err != nil {
		return nil, nil, nil, err
	}
	nonce = make([]byte, nonceSize)
	_, _ = rand.Read(nonce)
	return aead.Seal(nil, nonce, plain, aad), salt, nonce, nil
}

func open(ikm []byte, info string, ciphertext, salt, nonce, aad []byte) ([]byte, error) {
	aead, err := newAEAD(ikm, salt, info)
	if err != nil {
		return nil, err
	}
	if len(nonce) != nonceSize {
		return nil, errors.New("bad token nonce")
	}
	plain, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, errors.New("cannot decrypt the token: CARDOUT_SECRET may have changed or the token belongs elsewhere")
	}
	return plain, nil
}

func newAEAD(ikm, salt []byte, info string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, ikm, salt, info, keySize)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
