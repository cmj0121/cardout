package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/rs/zerolog"
)

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "#/board",
		"#/cards":               "#/cards",
		"#/signin":              "#/board",
		"#/signin?error=state":  "#/board",
		"/evil":                 "#/board",
		"//evil.example/#/x":    "#/board",
		"https://evil.example/": "#/board",
		"#/a b":                 "#/board",
		"#/a\r\nSet-Cookie: x":  "#/board",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeNextOAuth(t *testing.T) {
	for in, want := range map[string]string{
		"/oauth/authorize?client_id=x":     "/oauth/authorize?client_id=x",
		"/oauth/authorize":                 "#/board",
		"//evil.example/oauth/authorize?x": "#/board",
		"/oauth/authorize?a b":             "#/board",
		"/elsewhere?x":                     "#/board",
		"#/board?repo=1":                   "#/board?repo=1",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
	if nextURL("/oauth/authorize?x") != "/oauth/authorize?x" || nextURL("#/board") != "/#/board" {
		t.Error("nextURL")
	}
}

// An agent signed in through OAuth holds no token of its own, so it updates its skill through the MCP
// session alone: skill_install returns the install command without any request to /skill/.
func TestPendingCap(t *testing.T) {
	au := NewSignIn(Config{CallbackURL: "http://127.0.0.1:8080/auth/github/callback"}, nil, nil, zerolog.Nop())
	base := time.Now()
	for i := range pendingCap {
		if !au.addPending(fmt.Sprint(i), pendingLogin{addr: fmt.Sprint("10.0.", i/200, ".", i%200), at: base.Add(time.Duration(i) * time.Millisecond)}) {
			t.Fatalf("pending login %d refused below the cap", i)
		}
	}
	// full: a new address is refused, and nobody else's pending login is dropped for it
	if au.addPending("new", pendingLogin{addr: "192.0.2.1", at: base.Add(time.Second)}) {
		t.Fatal("pending login added past the cap")
	}
	if len(au.pending) != pendingCap {
		t.Fatalf("pending = %d, want %d", len(au.pending), pendingCap)
	}
	if _, ok := au.pending["0"]; !ok {
		t.Fatal("another address's pending login dropped")
	}
	if !au.addPending("late", pendingLogin{addr: "192.0.2.1", at: base.Add(pendingTTL + time.Hour)}) || len(au.pending) != 1 {
		t.Fatalf("expired pending logins kept: %d", len(au.pending))
	}
}

// TestPendingPerAddress: one address holds at most pendingPerAddress logins in flight; past it
// its own oldest goes, never another address's.
func TestPendingPerAddress(t *testing.T) {
	au := NewSignIn(Config{CallbackURL: "http://127.0.0.1:8080/auth/github/callback"}, nil, nil, zerolog.Nop())
	base := time.Now()
	au.addPending("victim", pendingLogin{addr: "198.51.100.7", at: base})
	for i := range pendingCap * 2 {
		if !au.addPending(fmt.Sprint(i), pendingLogin{addr: "203.0.113.9", at: base.Add(time.Duration(i+1) * time.Millisecond)}) {
			t.Fatalf("an address's own login %d refused", i)
		}
	}
	if len(au.pending) != pendingPerAddress+1 {
		t.Fatalf("pending = %d, want %d", len(au.pending), pendingPerAddress+1)
	}
	if _, ok := au.pending["victim"]; !ok {
		t.Fatal("another address's pending login was evicted")
	}
	if _, ok := au.pending[fmt.Sprint(pendingCap*2-1)]; !ok {
		t.Fatal("newest pending login dropped")
	}
	if _, ok := au.pending["0"]; ok {
		t.Fatal("the flooding address's oldest login kept")
	}
}

func TestAdmitsSelfServe(t *testing.T) {
	au := &SignIn{selfServe: true, st: apptest.FakeStore{Err: errors.New("unread")}}
	if ok, err := au.admits(context.Background(), 1, "anyone"); !ok || err != nil {
		t.Fatalf("admits with self-serve workspaces = %v, %v", ok, err)
	}
	au.selfServe = false
	if ok, err := au.admits(context.Background(), 1, "anyone"); ok || err == nil {
		t.Fatalf("admits reading members = %v, %v", ok, err)
	}
}

// The oauthTokenName assertions were inside httpapi's TestAgentTokensAPI (tokens_test.go); they
// test auth's internal, so they are cut out as their own test.
func TestOAuthTokenName(t *testing.T) {
	if got := oauthTokenName("cardout-0a1b"); got != "OAuth cardout-0a1b" {
		t.Fatalf("oauthTokenName = %q", got)
	}
	if got := oauthTokenName("bad id\x00"); got != "OAuth client" {
		t.Fatalf("oauthTokenName(unprintable) = %q", got)
	}
}

// TestOAuthCodeCap: the codes kept are capped across members, and an expired one goes when the
// next is added.
func TestOAuthCodeCap(t *testing.T) {
	o := &oauthServer{codes: map[string]oauthGrant{}}
	base := time.Now()
	for i := range oauthCodeCap + 5 {
		o.addCode(fmt.Sprint(i), oauthGrant{user: int64(i + 1), at: base.Add(time.Duration(i) * time.Millisecond)})
	}
	if len(o.codes) != oauthCodeCap {
		t.Fatalf("codes = %d, want %d", len(o.codes), oauthCodeCap)
	}
	if _, ok := o.codes[codeID("0")]; ok {
		t.Fatal("oldest code kept")
	}
	if _, ok := o.codes[codeID(fmt.Sprint(oauthCodeCap+4))]; !ok {
		t.Fatal("newest code dropped")
	}
	o.addCode("late", oauthGrant{user: 1, at: base.Add(oauthCodeTTL + time.Hour)})
	if len(o.codes) != 1 {
		t.Fatalf("expired codes kept: %d", len(o.codes))
	}
}

// TestOAuthCodePerUser: a member holds at most oauthCodesPerUser codes; past it their own oldest
// goes, and another member's code outlives 1000 of theirs.
func TestOAuthCodePerUser(t *testing.T) {
	o := &oauthServer{codes: map[string]oauthGrant{}}
	base := time.Now()
	SetNow(t, func() time.Time { return base.Add(time.Minute) })
	o.addCode("victim", oauthGrant{user: 7, at: base})
	for i := range 1000 {
		o.addCode(fmt.Sprint(i), oauthGrant{user: 9, at: base.Add(time.Duration(i+1) * time.Millisecond)})
	}
	if len(o.codes) != oauthCodesPerUser+1 {
		t.Fatalf("codes = %d, want %d", len(o.codes), oauthCodesPerUser+1)
	}
	for i := range 1000 {
		if _, ok := o.codes[codeID(fmt.Sprint(i))]; ok != (i >= 1000-oauthCodesPerUser) {
			t.Fatalf("the flooding member's code %d kept = %v", i, ok)
		}
	}
	if g, ok := o.takeCode("victim"); !ok || g.user != 7 {
		t.Fatal("another member's code was evicted")
	}
}

// TestOAuthCodeCapDropsFromTheLargestHolder: at the cap, the member holding the most codes loses
// their oldest, not a member holding one.
func TestOAuthCodeCapDropsFromTheLargestHolder(t *testing.T) {
	o := &oauthServer{codes: map[string]oauthGrant{}}
	base := time.Now()
	for i := range oauthCodeCap - oauthCodesPerUser {
		o.addCode(fmt.Sprint("single", i), oauthGrant{user: int64(100 + i), at: base})
	}
	for i := range oauthCodesPerUser {
		o.addCode(fmt.Sprint("many", i), oauthGrant{user: 9, at: base.Add(time.Duration(i+1) * time.Second)})
	}
	o.addCode("new", oauthGrant{user: 8, at: base.Add(time.Minute)})
	if len(o.codes) != oauthCodeCap {
		t.Fatalf("codes = %d, want %d", len(o.codes), oauthCodeCap)
	}
	if _, ok := o.codes[codeID("many0")]; ok {
		t.Fatal("the largest holder's oldest code kept")
	}
	for i := range oauthCodeCap - oauthCodesPerUser {
		if _, ok := o.codes[codeID(fmt.Sprint("single", i))]; !ok {
			t.Fatalf("the only code of member %d dropped", 100+i)
		}
	}
	for _, kept := range []string{"many1", "new"} {
		if _, ok := o.codes[codeID(kept)]; !ok {
			t.Fatalf("code %s dropped", kept)
		}
	}
}

func TestLogSafe(t *testing.T) {
	for in, want := range map[string]string{
		"access_denied":               "access_denied",
		"Claude Code v1.2":            "ClaudeCodev1.2",
		"evil\n{\"level\":\"error\"}": "evillevelerror",
		"\x1b[31mred":                 "31mred",
		strings.Repeat("a", 70):       strings.Repeat("a", 64) + "...",
		"":                            "",
	} {
		if got := logSafe(in); got != want {
			t.Errorf("logSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

// The authorize URL asks GitHub for the repository scope the configuration names, repo when it
// names none, beside the two that read the profile.
func TestAuthorizeScope(t *testing.T) {
	for repoScope, want := range map[string]string{
		"":            "repo read:user user:email",
		"repo":        "repo read:user user:email",
		"public_repo": "public_repo read:user user:email",
	} {
		au := NewSignIn(Config{CallbackURL: "http://127.0.0.1:8080/auth/github/callback", RepoScope: repoScope}, nil, nil, zerolog.Nop())
		u, err := url.Parse(au.cfg.AuthCodeURL("state"))
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query().Get("scope"); got != want {
			t.Errorf("RepoScope %q: authorize scope = %q, want %q", repoScope, got, want)
		}
	}
}
