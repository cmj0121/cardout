package auth

import (
	"context"
	"errors"
	"fmt"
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
	for i := range pendingCap + 5 {
		au.addPending(fmt.Sprint(i), pendingLogin{at: base.Add(time.Duration(i) * time.Millisecond)})
	}
	if len(au.pending) != pendingCap {
		t.Fatalf("pending = %d, want %d", len(au.pending), pendingCap)
	}
	if _, ok := au.pending["0"]; ok {
		t.Fatal("oldest pending login kept")
	}
	if _, ok := au.pending[fmt.Sprint(pendingCap+4)]; !ok {
		t.Fatal("newest pending login dropped")
	}
	au.addPending("late", pendingLogin{at: base.Add(pendingTTL + time.Hour)})
	if len(au.pending) != 1 {
		t.Fatalf("expired pending logins kept: %d", len(au.pending))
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

// TestOAuthCodeCap: the codes kept are capped, the oldest going first, and an expired one goes
// when the next is added.
func TestOAuthCodeCap(t *testing.T) {
	o := &oauthServer{codes: map[string]oauthGrant{}}
	base := time.Now()
	for i := range oauthCodeCap + 5 {
		o.addCode(fmt.Sprint(i), oauthGrant{at: base.Add(time.Duration(i) * time.Millisecond)})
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
	o.addCode("late", oauthGrant{at: base.Add(oauthCodeTTL + time.Hour)})
	if len(o.codes) != 1 {
		t.Fatalf("expired codes kept: %d", len(o.codes))
	}
}
