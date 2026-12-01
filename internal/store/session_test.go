package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func openAuth(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	return openStore(t, WithClock(clock.now), WithSecret(testBox(t, strings.Repeat("k", 32)))), clock
}

// userID is a stable GitHub user id for login in tests.
func userID(login string) int64 {
	var h int64 = 7
	for _, c := range login {
		h = (h*31 + int64(c)) % 1_000_000_007
	}
	return h + 1
}

func signIn(t *testing.T, s *SQL, login, token string) string {
	t.Helper()
	cookie, err := s.SignIn(context.Background(), GitHubAccount{UserID: userID(login), Login: login, Name: "Name " + login, AvatarURL: "https://avatars.example/" + login, Token: token}, time.Hour)
	if err != nil || cookie == "" {
		t.Fatalf("SignIn %s = %q, %v", login, cookie, err)
	}
	return cookie
}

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
	wantCode(t, err, NotFound)
}

func TestSessionEndings(t *testing.T) {
	ctx := context.Background()
	t.Run("expired", func(t *testing.T) {
		s, clock := openAuth(t)
		cookie := signIn(t, s, "octo", "tok")
		clock.advance(time.Hour)
		_, err := s.Session(ctx, cookie)
		wantCode(t, err, NotFound)
		_, err = s.SessionToken(ctx, cookie)
		wantCode(t, err, NotFound)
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
		wantCode(t, err, NotFound)
		if _, err := s.Session(ctx, kept); err != nil {
			t.Fatalf("other session = %v", err)
		}
	})
	t.Run("forget token", func(t *testing.T) {
		s, _ := openAuth(t)
		cookie := signIn(t, s, "octo", "tok")
		other := signIn(t, s, "octo", "tok")
		r, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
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
			wantCode(t, err, NotFound)
		}
		if r, err = s.getRepo(ctx, s.db, r.Hash); err != nil || r.HasToken {
			t.Fatalf("repo after forget = %+v, %v", r, err)
		}
		if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "" {
			t.Fatalf("RepoToken after forget = %q, %v", tok, err)
		}
	})
}

func TestLinkedRepoToken(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok_one")
	r, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
	if err != nil || !r.HasToken || r.TokenSource != TokenFromLogin || r.TokenLogin != "octo" {
		t.Fatalf("CreateRepo linked = %+v, %v", r, err)
	}
	signIn(t, s, "octo", "tok_two")
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "tok_two" {
		t.Fatalf("RepoToken = %q, %v", tok, err)
	}

	if r, err = s.UpdateRepo(ctx, r.Hash, RepoPatch{SetToken: true, Token: new("own")}); err != nil || !r.HasToken ||
		r.TokenSource != TokenFromRepo || r.TokenLogin != "" {
		t.Fatalf("UpdateRepo set = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "own" {
		t.Fatalf("RepoToken own = %q, %v", tok, err)
	}
	var login *string
	if err := s.db.QueryRow(s.q("SELECT token_login FROM repos WHERE hash = ?"), r.Hash).Scan(&login); err != nil || login != nil {
		t.Fatalf("token_login after set = %v, %v", login, err)
	}

	linked, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/cleared", TokenLogin: new("octo")})
	if err != nil {
		t.Fatal(err)
	}
	if r, err = s.UpdateRepo(ctx, linked.Hash, RepoPatch{SetToken: true}); err != nil || r.HasToken || r.TokenSource != TokenNone {
		t.Fatalf("UpdateRepo clear = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, linked.Hash); err != nil || tok != "" {
		t.Fatalf("RepoToken cleared = %q, %v", tok, err)
	}

	for name, in := range map[string]NewRepo{
		"both":       {URL: "https://github.com/octo/both", Token: new("t"), TokenLogin: new("octo")},
		"no account": {URL: "https://github.com/octo/ghost", TokenLogin: new("ghost")},
		"not github": {URL: "https://gitlab.com/octo/x", TokenLogin: new("octo")},
	} {
		_, err := s.CreateRepo(ctx, in)
		if CodeOf(err) != Invalid {
			t.Fatalf("%s: code = %q (err %v), want invalid", name, CodeOf(err), err)
		}
	}
}

func TestLinkRepoLogin(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok")
	signIn(t, s, "other", "tok_other")
	link := func(hash, login string) (Repo, error) {
		return s.UpdateRepo(ctx, hash, RepoPatch{SetTokenLogin: true, TokenLogin: login})
	}

	bare, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/imported"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, bare.Hash, RepoRead{Status: ReadUnreadable, Error: "unreadable: not_found"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := link(bare.Hash, "octo")
		if err != nil || r.TokenSource != TokenFromLogin || r.TokenLogin != "octo" || r.ReadStatus != ReadUnknown || r.LastReadError != nil {
			t.Fatalf("link = %+v, %v", r, err)
		}
	}
	if tok, err := s.RepoToken(ctx, bare.Hash); err != nil || tok != "tok" {
		t.Fatalf("RepoToken linked = %q, %v", tok, err)
	}
	_, err = link(bare.Hash, "other")
	wantCode(t, err, Conflict)

	own, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/own", Token: new("own")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = link(own.Hash, "octo")
	wantCode(t, err, Conflict)
	if tok, err := s.RepoToken(ctx, own.Hash); err != nil || tok != "own" {
		t.Fatalf("RepoToken own after a refused link = %q, %v", tok, err)
	}

	lab, err := s.CreateRepo(ctx, NewRepo{URL: "https://gitlab.com/octo/x"})
	if err != nil {
		t.Fatal(err)
	}
	ghost, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/octo/ghost"})
	if err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]func() error{
		"not github": func() error { _, err := link(lab.Hash, "octo"); return err },
		"no account": func() error { _, err := link(ghost.Hash, "ghost"); return err },
		"with token": func() error {
			_, err := s.UpdateRepo(ctx, ghost.Hash, RepoPatch{SetToken: true, Token: new("t"), SetTokenLogin: true, TokenLogin: "octo"})
			return err
		},
	} {
		if err := try(); CodeOf(err) != Invalid {
			t.Fatalf("%s: code = %q (err %v), want invalid", name, CodeOf(err), err)
		}
	}
	_, err = link("NOPE0000", "octo")
	wantCode(t, err, NotFound)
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
	_, err := s.SignIn(context.Background(), GitHubAccount{UserID: 7, Login: "octo", Token: "tok"}, time.Hour)
	wantCode(t, err, Invalid)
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
		c, err := s.SignIn(ctx, GitHubAccount{UserID: userID(login), Login: login, Name: login, Token: "tok", OwnerEmail: "Owner@Example.com"}, time.Hour)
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

func TestIssueSession(t *testing.T) {
	ctx := context.Background()
	s, clock := openAuth(t)
	_, err := s.IssueSession(ctx, "ghost", "", time.Hour)
	wantCode(t, err, Invalid)
	_, err = s.IssueSession(ctx, "octo", "", 0)
	wantCode(t, err, Invalid)
	browser := signIn(t, s, "octo", "tok_one")
	tok, err := s.IssueSession(ctx, "octo", "owner@example.com", 2*time.Hour)
	if err != nil || tok == "" || tok == browser {
		t.Fatalf("IssueSession = %q, %v", tok, err)
	}
	got, err := s.Session(ctx, tok)
	if err != nil || got.Login != "octo" || got.OwnerEmail != "owner@example.com" {
		t.Fatalf("Session(issued) = %+v, %v", got, err)
	}
	if gh, err := s.SessionToken(ctx, tok); err != nil || gh != "tok_one" {
		t.Fatalf("SessionToken(issued) = %q, %v", gh, err)
	}
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM sessions WHERE id_hash = ?"), tok).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the raw token is stored: %d, %v", n, err)
	}
	clock.advance(3 * time.Hour)
	_, err = s.Session(ctx, tok)
	wantCode(t, err, NotFound)
}
