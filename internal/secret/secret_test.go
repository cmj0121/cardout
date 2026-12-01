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

func TestNewPrevious(t *testing.T) {
	if _, err := New("", master); err == nil {
		t.Fatal("a previous secret without a current one accepted")
	}
	if b, err := New("", ""); b != nil || err != nil {
		t.Fatalf("New(\"\", \"\") = %v, %v", b, err)
	}
	if _, err := New(master, "short"); err == nil || !strings.Contains(err.Error(), "CARDOUT_SECRET_PREVIOUS") {
		t.Fatalf("short previous: %v", err)
	}
	if b, err := New(master, ""); err != nil || len(b.masters) != 1 {
		t.Fatalf("empty previous: %v, %v", b, err)
	}
}

func TestRotation(t *testing.T) {
	oldMaster := strings.Repeat("cd", 32)
	old, _ := New(oldMaster)
	aad := []byte("github:octo")
	c, salt, nonce, _ := old.Seal([]byte("tok"), aad)
	k := NewDataKey()
	wrapped, _ := old.Wrap(k, []byte("workspace:1"))

	rotated, _ := New(master, oldMaster)
	plain, stale, err := rotated.Unseal(c, salt, nonce, aad)
	if err != nil || !stale || string(plain) != "tok" {
		t.Fatalf("Unseal = %q, %v, %v", plain, stale, err)
	}
	got, stale, err := rotated.Unwrap(wrapped, []byte("workspace:1"))
	if err != nil || !stale || !bytes.Equal(got.key, k.key) {
		t.Fatalf("Unwrap = %v, %v", stale, err)
	}
	rewrapped, _ := rotated.Wrap(got, []byte("workspace:1"))
	if _, stale, err := rotated.Unwrap(rewrapped, []byte("workspace:1")); err != nil || stale {
		t.Fatalf("rewrapped: %v, %v", stale, err)
	}
	current, _ := New(master)
	if _, _, err := current.Unwrap(wrapped, []byte("workspace:1")); err == nil {
		t.Fatal("the current secret alone opened a key the old one wrapped")
	}
	if _, _, err := current.Unwrap(rewrapped, []byte("workspace:1")); err != nil {
		t.Fatalf("rewrapped key: %v", err)
	}
}

func TestDataKey(t *testing.T) {
	b, _ := New(master)
	k := NewDataKey()
	wrapped, err := b.Wrap(k, []byte("workspace:2"))
	if err != nil || !bytes.HasPrefix(wrapped, []byte(KeyVersion)) || bytes.Contains(wrapped, k.key) {
		t.Fatalf("Wrap = %x, %v", wrapped, err)
	}
	if _, _, err := b.Unwrap(wrapped, []byte("workspace:3")); err == nil {
		t.Fatal("a key opened for another workspace")
	}
	other, _ := New(strings.Repeat("ef", 32))
	if _, _, err := other.Unwrap(wrapped, []byte("workspace:2")); err == nil {
		t.Fatal("a key opened with a wrong secret")
	}
	var none *Box
	if _, _, err := none.Unwrap(wrapped, []byte("workspace:2")); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("no secret: %v", err)
	}
	if _, err := none.Wrap(k, nil); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Wrap without secret: %v", err)
	}
	if _, _, err := b.Unwrap(append([]byte("v9:"), wrapped[3:]...), []byte("workspace:2")); err == nil {
		t.Fatal("unknown version accepted")
	}
	if _, _, err := b.Unwrap([]byte(KeyVersion+"short"), []byte("workspace:2")); err == nil {
		t.Fatal("short key accepted")
	}
	got, stale, err := b.Unwrap(wrapped, []byte("workspace:2"))
	if err != nil || stale {
		t.Fatalf("Unwrap = %v, %v", stale, err)
	}
	c, salt, nonce, err := got.Seal([]byte("ghp_x"), []byte("repo:2:3F9A1B2C"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := k.Open(c, salt, nonce, []byte("repo:2:3F9A1B2C")); err != nil || string(plain) != "ghp_x" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	if _, err := k.Open(c, salt, nonce, []byte("repo:3:3F9A1B2C")); err == nil {
		t.Fatal("token opened for another workspace")
	}
	if _, err := NewDataKey().Open(c, salt, nonce, []byte("repo:2:3F9A1B2C")); err == nil {
		t.Fatal("token opened with another data key")
	}
	if _, err := b.Open(c, salt, nonce, []byte("repo:2:3F9A1B2C")); err == nil {
		t.Fatal("the master secret opened a data key's token")
	}
}
