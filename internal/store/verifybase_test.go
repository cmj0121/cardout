package store

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestVerifyBase(t *testing.T) {
	url := "https://github.com/acme/app"
	ctx := WithVerifyBase(context.Background(), core.Repo{Hash: "3F9A1B2C", URL: &url}, "abc")

	if sha, at, ok := VerifyBase(ctx, "3F9A1B2C"); !ok || sha != "abc" || at == nil || *at != url {
		t.Errorf("VerifyBase = %q, %v, %v; want the head and the URL it was read at", sha, at, ok)
	}
	if _, _, ok := VerifyBase(ctx, "00000000"); ok {
		t.Error("another repository takes the head")
	}
	if _, _, ok := VerifyBase(context.Background(), "3F9A1B2C"); ok {
		t.Error("a context without a head carries one")
	}
	if _, ok := ReadURL(ctx, "3F9A1B2C"); ok {
		t.Error("a verify base binds writes as ReadOf does")
	}
}
