package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestSignInKeepsOneAccountWithNewestToken(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	first := signIn(t, s, "octo", "tok_one")
	second := signIn(t, s, "octo", "tok_two")
	if first == second {
		t.Fatal("two sign-ins gave one cookie")
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM github_accounts").Scan(&n); err != nil || n != 1 {
		t.Fatalf("accounts = %d, %v", n, err)
	}
	for _, c := range []string{first, second} {
		if tok, err := s.SessionToken(ctx, c); err != nil || tok != "tok_two" {
			t.Fatalf("SessionToken = %q, %v", tok, err)
		}
	}
}

func TestSessionReadsBackWithoutToken(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	cookie := signIn(t, s, "octo", "tok_secret")
	got, err := s.Session(ctx, cookie)
	if err != nil || got.Login != "octo" || got.Name != "Name octo" || got.AvatarURL != "https://avatars.example/octo" {
		t.Fatalf("Session = %+v, %v", got, err)
	}
	if want := time.Date(2026, 12, 1, 1, 0, 1, 0, time.UTC); !got.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %v, want %v", got.ExpiresAt, want)
	}
	js, _ := json.Marshal(got)
	if bytes.Contains(js, []byte("tok_secret")) {
		t.Fatalf("session JSON = %s", js)
	}
	if tok, err := s.SessionToken(ctx, cookie); err != nil || tok != "tok_secret" {
		t.Fatalf("SessionToken = %q, %v", tok, err)
	}
	_, err = s.Session(ctx, "unknown")
	wantCode(t, err, core.NotFound)
}

func TestSessionEndings(t *testing.T) {
	ctx := context.Background()
	t.Run("expired", func(t *testing.T) {
		s, clock := openAuth(t)
		cookie := signIn(t, s, "octo", "tok")
		clock.advance(time.Hour)
		_, err := s.Session(ctx, cookie)
		wantCode(t, err, core.NotFound)
		_, err = s.SessionToken(ctx, cookie)
		wantCode(t, err, core.NotFound)
		signIn(t, s, "other", "tok")
		var n int
		if err := s.db.QueryRow(s.q("SELECT count(*) FROM sessions WHERE id_hash = ?"), sessionID(cookie)).Scan(&n); err != nil || n != 0 {
			t.Fatalf("expired session rows after sign-in = %d, %v", n, err)
		}
	})
	t.Run("signed out", func(t *testing.T) {
		s, _ := openAuth(t)
		cookie := signIn(t, s, "octo", "tok")
		kept := signIn(t, s, "octo", "tok")
		for range 2 {
			if err := s.SignOut(ctx, cookie, false); err != nil {
				t.Fatalf("SignOut = %v", err)
			}
		}
		_, err := s.Session(ctx, cookie)
		wantCode(t, err, core.NotFound)
		if _, err := s.Session(ctx, kept); err != nil {
			t.Fatalf("other session = %v", err)
		}
	})
	t.Run("forget token", func(t *testing.T) {
		s, _ := openAuth(t)
		cookie := signIn(t, s, "octo", "tok")
		other := signIn(t, s, "octo", "tok")
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
		if err != nil || !r.HasToken {
			t.Fatalf("CreateRepo linked = %+v, %v", r, err)
		}
		for range 2 {
			if err := s.SignOut(ctx, cookie, true); err != nil {
				t.Fatalf("SignOut forget = %v", err)
			}
		}
		for _, c := range []string{cookie, other} {
			_, err := s.Session(ctx, c)
			wantCode(t, err, core.NotFound)
		}
		if r, err = s.getRepo(ctx, s.db, r.Hash); err != nil || r.HasToken {
			t.Fatalf("repo after forget = %+v, %v", r, err)
		}
		if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "" {
			t.Fatalf("RepoToken after forget = %q, %v", tok, err)
		}
	})
	t.Run("forget token with an expired cookie", func(t *testing.T) {
		s, clock := openAuth(t)
		stale, err := s.SignIn(ctx, core.GitHubAccount{UserID: userID("octo"), Login: "octo", Token: "tok"}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		kept := signIn(t, s, "octo", "tok")
		clock.advance(2 * time.Minute)
		if err := s.SignOut(ctx, stale, true); err != nil {
			t.Fatalf("SignOut forget expired = %v", err)
		}
		if tok, err := s.SessionToken(ctx, kept); err != nil || tok != "tok" {
			t.Fatalf("live session after an expired cookie's forget = %q, %v", tok, err)
		}
		var n int
		if err := s.db.QueryRow(s.q("SELECT count(*) FROM sessions WHERE id_hash = ?"), sessionID(stale)).Scan(&n); err != nil || n != 0 {
			t.Fatalf("expired session rows after sign-out = %d, %v", n, err)
		}
	})
}

func TestLinkedRepoToken(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok_one")
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
	if err != nil || !r.HasToken || r.TokenSource != core.TokenFromLogin || r.TokenLogin != "octo" {
		t.Fatalf("CreateRepo linked = %+v, %v", r, err)
	}
	signIn(t, s, "octo", "tok_two")
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "tok_two" {
		t.Fatalf("RepoToken = %q, %v", tok, err)
	}

	if r, err = s.UpdateRepo(ctx, r.Hash, core.RepoPatch{SetToken: true, Token: new("own")}); err != nil || !r.HasToken ||
		r.TokenSource != core.TokenFromRepo || r.TokenLogin != "" {
		t.Fatalf("UpdateRepo set = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "own" {
		t.Fatalf("RepoToken own = %q, %v", tok, err)
	}
	var login *string
	if err := s.db.QueryRow(s.q("SELECT token_login FROM repos WHERE hash = ?"), r.Hash).Scan(&login); err != nil || login != nil {
		t.Fatalf("token_login after set = %v, %v", login, err)
	}

	linked, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/cleared", TokenLogin: new("octo")})
	if err != nil {
		t.Fatal(err)
	}
	if r, err = s.UpdateRepo(ctx, linked.Hash, core.RepoPatch{SetToken: true}); err != nil || r.HasToken || r.TokenSource != core.TokenNone {
		t.Fatalf("UpdateRepo clear = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, linked.Hash); err != nil || tok != "" {
		t.Fatalf("RepoToken cleared = %q, %v", tok, err)
	}

	for name, in := range map[string]core.NewRepo{
		"both":       {URL: "https://github.com/octo/both", Token: new("t"), TokenLogin: new("octo")},
		"no account": {URL: "https://github.com/octo/ghost", TokenLogin: new("ghost")},
		"not github": {URL: "https://gitlab.com/octo/x", TokenLogin: new("octo")},
	} {
		_, err := s.CreateRepo(ctx, in)
		if core.CodeOf(err) != core.Invalid {
			t.Fatalf("%s: code = %q (err %v), want invalid", name, core.CodeOf(err), err)
		}
	}
}

func TestLinkRepoLogin(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok")
	signIn(t, s, "other", "tok_other")
	link := func(hash, login string) (core.Repo, error) {
		return s.UpdateRepo(ctx, hash, core.RepoPatch{SetTokenLogin: true, TokenLogin: login})
	}

	bare, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/imported"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, bare.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "unreadable: not_found"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := link(bare.Hash, "octo")
		if err != nil || r.TokenSource != core.TokenFromLogin || r.TokenLogin != "octo" || r.ReadStatus != core.ReadUnknown || r.LastReadError != nil {
			t.Fatalf("link = %+v, %v", r, err)
		}
	}
	if tok, err := s.RepoToken(ctx, bare.Hash); err != nil || tok != "tok" {
		t.Fatalf("RepoToken linked = %q, %v", tok, err)
	}
	_, err = link(bare.Hash, "other")
	wantCode(t, err, core.Conflict)

	own, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/own", Token: new("own")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = link(own.Hash, "octo")
	wantCode(t, err, core.Conflict)
	if tok, err := s.RepoToken(ctx, own.Hash); err != nil || tok != "own" {
		t.Fatalf("RepoToken own after a refused link = %q, %v", tok, err)
	}

	lab, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://gitlab.com/octo/x"})
	if err != nil {
		t.Fatal(err)
	}
	ghost, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/ghost"})
	if err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]func() error{
		"not github": func() error { _, err := link(lab.Hash, "octo"); return err },
		"no account": func() error { _, err := link(ghost.Hash, "ghost"); return err },
		"with token": func() error {
			_, err := s.UpdateRepo(ctx, ghost.Hash, core.RepoPatch{SetToken: true, Token: new("t"), SetTokenLogin: true, TokenLogin: "octo"})
			return err
		},
	} {
		if err := try(); core.CodeOf(err) != core.Invalid {
			t.Fatalf("%s: code = %q (err %v), want invalid", name, core.CodeOf(err), err)
		}
	}
	_, err = link("NOPE0000", "octo")
	wantCode(t, err, core.NotFound)
}

func TestAuthStoresNoSecrets(t *testing.T) {
	s, _ := openAuth(t)
	cookie := signIn(t, s, "octo", "ghp_plaintext_token")
	for _, table := range []string{"github_accounts", "sessions"} {
		rows, err := s.db.Query("SELECT * FROM " + table)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			for i, v := range vals {
				text := fmt.Sprintf("%s", v)
				if strings.Contains(text, cookie) || strings.Contains(text, "ghp_plaintext_token") {
					t.Fatalf("%s.%s holds a secret: %q", table, cols[i], text)
				}
			}
		}
		rows.Close()
	}
}

func TestSignInWithoutSecret(t *testing.T) {
	s := open(t)
	_, err := s.SignIn(context.Background(), core.GitHubAccount{UserID: 7, Login: "octo", Token: "tok"}, time.Hour)
	wantCode(t, err, core.Invalid)
}

func TestSessionOwnerEmail(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	if login, _, err := s.OwnerLogin(ctx, "owner@example.com"); err != nil || login != "" {
		t.Fatalf("OwnerLogin before any owner sign-in = %q, %v", login, err)
	}
	plain := signIn(t, s, "octo", "tok")
	if got, err := s.Session(ctx, plain); err != nil || got.OwnerEmail != "" {
		t.Fatalf("plain session = %+v, %v", got, err)
	}
	for _, login := range []string{"octo", "renamed"} {
		c, err := s.SignIn(ctx, core.GitHubAccount{UserID: userID(login), Login: login, Name: login, Token: "tok", OwnerEmail: "Owner@Example.com"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.Session(ctx, c); err != nil || got.OwnerEmail != "Owner@Example.com" {
			t.Fatalf("owner session = %+v, %v", got, err)
		}
	}
	if login, id, err := s.OwnerLogin(ctx, "owner@example.COM"); err != nil || login != "renamed" || id != userID("renamed") {
		t.Fatalf("OwnerLogin = %q, %v; want the newest owner sign-in", login, err)
	}
	if login, _, err := s.OwnerLogin(ctx, ""); err != nil || login != "" {
		t.Fatalf("OwnerLogin(\"\") = %q, %v", login, err)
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

func TestSignInRejectsBadInput(t *testing.T) {
	s, _ := openAuth(t)
	ctx := context.Background()
	ok := core.GitHubAccount{UserID: 7, Login: "octo", Token: "tok"}
	for say, tc := range map[string]struct {
		mutate func(a *core.GitHubAccount)
		ttl    time.Duration
		want   string
	}{
		"no login":   {func(a *core.GitHubAccount) { a.Login = " " }, time.Hour, "login"},
		"no user id": {func(a *core.GitHubAccount) { a.UserID = 0 }, time.Hour, "a sign-in needs the GitHub user id"},
		"no token":   {func(a *core.GitHubAccount) { a.Token = "" }, time.Hour, "token"},
		"no ttl":     {func(*core.GitHubAccount) {}, 0, "a session needs a positive lifetime"},
	} {
		a := ok
		tc.mutate(&a)
		cookie, err := s.SignIn(ctx, a, tc.ttl)
		wantCode(t, err, core.Invalid)
		if cookie != "" || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: SignIn = %q, %v; want no session and an error naming %q", say, cookie, err, tc.want)
		}
	}
	if _, err := s.AccountGrant(ctx, "octo"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("a refused sign-in stored an account: %v", err)
	}
}

// Without CARDOUT_SECRET an account's grant can be neither read nor replaced.
func TestAccountGrantWithoutSecret(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	s.Close()

	s = openConfig(t, cfg)
	_, err := s.AccountGrant(ctx, "octo")
	wantCode(t, err, core.Invalid)
	renewed, err := s.SetAccountGrant(ctx, "octo", "ghr_a", core.AccountGrant{Token: "ghu_b", RefreshToken: "ghr_b"})
	wantCode(t, err, core.Invalid)
	if renewed {
		t.Fatal("SetAccountGrant renewed a grant it cannot seal")
	}
	s.Close()

	s = openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g.Token != "ghu_a" || g.RefreshToken != "ghr_a" {
		t.Fatalf("the grant after the refused change = %+v, %v", g, err)
	}
}
