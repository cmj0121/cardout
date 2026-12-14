package sqlstore

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
)

func signInExpiring(t *testing.T, s *SQL, login, token, refresh string, expiry, refreshExpiry time.Time) {
	t.Helper()
	if _, err := s.SignIn(context.Background(), core.GitHubAccount{UserID: userID(login), Login: login, Token: token,
		RefreshToken: refresh, TokenExpiry: expiry, RefreshExpiry: refreshExpiry}, time.Hour); err != nil {
		t.Fatal(err)
	}
}

// A sign-in keeps an expiring token's refresh token, sealed, with both expiries; a later sign-in
// with a token that does not expire clears them.
func TestAccountGrantSealed(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	exp := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	rexp := time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)
	signInExpiring(t, s, "octo", "ghu_a", "ghr_secret", exp, rexp)
	g, err := s.AccountGrant(ctx, "octo")
	if err != nil || g != (core.AccountGrant{Token: "ghu_a", RefreshToken: "ghr_secret", TokenExpiry: exp, RefreshExpiry: rexp}) {
		t.Fatalf("AccountGrant = %+v, %v", g, err)
	}
	var ct []byte
	if err := s.db.QueryRow(s.q("SELECT refresh_ct FROM github_accounts WHERE login = ?"), "octo").Scan(&ct); err != nil {
		t.Fatal(err)
	}
	if len(ct) == 0 || bytes.Contains(ct, []byte("ghr_secret")) {
		t.Fatalf("refresh token not sealed: %q", ct)
	}
	if _, err := s.AccountGrant(ctx, "nobody"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("AccountGrant of no account = %v", err)
	}

	signIn(t, s, "octo", "gho_plain")
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g != (core.AccountGrant{Token: "gho_plain"}) {
		t.Fatalf("AccountGrant after a plain sign-in = %+v, %v", g, err)
	}
}

// SetAccountGrant replaces the grant only while its refresh token is the one the renewal used.
func TestSetAccountGrantComparesRefreshToken(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	next := core.AccountGrant{Token: "ghu_b", RefreshToken: "ghr_b", TokenExpiry: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)}
	if ok, err := s.SetAccountGrant(ctx, "octo", "ghr_a", next); err != nil || !ok {
		t.Fatalf("SetAccountGrant = %v, %v", ok, err)
	}
	if ok, err := s.SetAccountGrant(ctx, "octo", "ghr_a", core.AccountGrant{Token: "ghu_c"}); err != nil || ok {
		t.Fatalf("SetAccountGrant with a spent refresh token = %v, %v; want no change", ok, err)
	}
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g != next {
		t.Fatalf("AccountGrant = %+v, %v; want %+v", g, err, next)
	}
	if _, err := s.SetAccountGrant(ctx, "nobody", "", next); core.CodeOf(err) != core.NotFound {
		t.Fatalf("SetAccountGrant of no account = %v", err)
	}
}

// Rotating the secret seals the refresh token again too.
func TestUpgradeKeysResealsRefreshToken(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	s.Close()
	rotating, err := secret.New(masterNew, masterOld)
	if err != nil {
		t.Fatal(err)
	}
	s = openConfig(t, cfg, WithSecret(rotating))
	if up, err := s.UpgradeKeys(ctx); err != nil || up.Rewrapped != 2 {
		t.Fatalf("UpgradeKeys = %+v, %v; want the token and the refresh token", up, err)
	}
	s.Close()
	s = openConfig(t, cfg, WithSecret(testBox(t, masterNew)))
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g.Token != "ghu_a" || g.RefreshToken != "ghr_a" {
		t.Fatalf("AccountGrant with the new secret = %+v, %v", g, err)
	}
}
