package secret

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

var master = strings.Repeat("ab", 32)

func TestNew(t *testing.T) {
	if b, err := New(""); b != nil || err != nil {
		t.Fatalf("New(\"\") = %v, %v; want nil, nil", b, err)
	}
	if _, err := New(strings.Repeat("x", MinMaster-1)); err == nil {
		t.Fatal("short master accepted")
	}
	if b, err := New(strings.Repeat("x", MinMaster)); b == nil || err != nil {
		t.Fatalf("New(32 bytes) = %v, %v", b, err)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	b, _ := New(master)
	plain := []byte("ghp_token")
	c, salt, nonce, err := b.Seal(plain, []byte("3F9A1B2C"))
	if err != nil {
		t.Fatal(err)
	}
	if len(salt) != 16 || bytes.Contains(c, plain) {
		t.Fatalf("salt %d bytes, cipher %x", len(salt), c)
	}
	got, err := b.Open(c, salt, nonce, []byte("3F9A1B2C"))
	if err != nil || string(got) != "ghp_token" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	c2, salt2, _, _ := b.Seal(plain, []byte("3F9A1B2C"))
	if bytes.Equal(c, c2) || bytes.Equal(salt, salt2) {
		t.Fatal("two seals share cipher or salt")
	}
}

func TestOpenRejects(t *testing.T) {
	b, _ := New(master)
	aad := []byte("3F9A1B2C")
	c, salt, nonce, _ := b.Seal([]byte("tok"), aad)
	other, _ := New(strings.Repeat("cd", 32))
	if _, err := other.Open(c, salt, nonce, aad); err == nil {
		t.Fatal("wrong secret opened the token")
	}
	if _, err := b.Open(c, salt, nonce, []byte("A7C04E91")); err == nil {
		t.Fatal("token opened under another repo's aad")
	}
	if _, err := b.Open(c, salt, nonce, nil); err == nil {
		t.Fatal("token opened without its aad")
	}
	c[0] ^= 1
	if _, err := b.Open(c, salt, nonce, aad); err == nil {
		t.Fatal("tampered cipher opened")
	}
	if _, err := b.Open(c, salt, nonce[:3], aad); err == nil {
		t.Fatal("short nonce accepted")
	}
}

func TestNilBox(t *testing.T) {
	var b *Box
	if _, _, _, err := b.Seal([]byte("x"), nil); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Seal = %v", err)
	}
	if _, err := b.Open(nil, nil, nil, nil); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Open = %v", err)
	}
}
