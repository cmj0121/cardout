package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// wantOAuthError checks that rec is the token endpoint's refusal with code and desc.
func wantOAuthError(t *testing.T, what string, rec *httptest.ResponseRecorder, code, desc string) {
	t.Helper()
	var body struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusBadRequest || body.Error != code || body.Description != desc {
		t.Errorf("%s = %d %s, want 400 %s (%s)", what, rec.Code, rec.Body.String(), code, desc)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s: Cache-Control = %q, want no-store", what, got)
	}
}

// TestOAuthTokenRefusals: a code is traded once, in time, by the client it was issued to, with
// the verifier of its challenge; any other trade is refused and spends the code.
func TestOAuthTokenRefusals(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	code := func() string {
		t.Helper()
		return approve(t, h, e.Owner, "approve").Query().Get("code")
	}
	trade := func(form url.Values) *httptest.ResponseRecorder {
		return serveOAuth(h, oauthReq("POST", surface.OAuthToken, form.Encode(), nil, map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
		}))
	}
	form := func(code string) url.Values {
		return url.Values{
			"grant_type": {"authorization_code"}, "code": {code}, "client_id": {oauthClientID},
			"redirect_uri": {oauthRedirect}, "code_verifier": {oauthVerifier},
		}
	}
	const (
		spent   = "unknown, used or expired code"
		another = "the code was issued to another client or redirect"
		pkce    = "the code verifier does not match"
	)

	c := code()
	f := form(c)
	f.Set("client_id", "another-client")
	wantOAuthError(t, "another client", trade(f), "invalid_grant", another)
	wantOAuthError(t, "the code again, by its client", exchange(h, c, oauthVerifier), "invalid_grant", spent)

	f = form(code())
	f.Set("redirect_uri", "http://localhost:1/other")
	wantOAuthError(t, "another redirect", trade(f), "invalid_grant", another)

	wantOAuthError(t, "another verifier", exchange(h, code(), strings.Repeat("x", 43)), "invalid_grant", pkce)
	wantOAuthError(t, "a verifier too short to be one", exchange(h, code(), "short"), "invalid_grant", pkce)
	wantOAuthError(t, "a verifier of other characters", exchange(h, code(), strings.Repeat("x", 42)+"!"), "invalid_grant", pkce)
	wantOAuthError(t, "no code", exchange(h, "", oauthVerifier), "invalid_grant", spent)

	c = code()
	auth.SetNow(t, func() time.Time { return time.Now().Add(6 * time.Minute) })
	wantOAuthError(t, "an expired code", exchange(h, c, oauthVerifier), "invalid_grant", spent)

	big := form("x")
	big.Set("pad", strings.Repeat("x", 32<<10))
	wantOAuthError(t, "a form over the cap", trade(big), "invalid_request", "unreadable form")
}

// TestOAuthAuthorizeRefusals: a faulty authorization request goes back to a loopback client as
// an error, and stays on this server when it names none; the consent form is held to the same.
func TestOAuthAuthorizeRefusals(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	back := func(what string, rec *httptest.ResponseRecorder, code string) {
		t.Helper()
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc.String(), oauthRedirect+"?") || loc.Query().Get("error") != code || loc.Query().Get("code") != "" {
			t.Errorf("%s = %d %q, want %s back to the client", what, rec.Code, rec.Header().Get("Location"), code)
		}
	}
	get := func(set func(url.Values)) *httptest.ResponseRecorder {
		v := authorizeQuery(oauthRedirect)
		set(v)
		return serveOAuth(h, oauthReq("GET", surface.OAuthAuthorize+"?"+v.Encode(), "", e.Owner, nil))
	}
	post := func(set func(url.Values)) *httptest.ResponseRecorder {
		v := authorizeQuery(oauthRedirect)
		v.Set("decision", "approve")
		set(v)
		return serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, v.Encode(), e.Owner, map[string]string{
			"Origin": uitest.SvcPublic, "Content-Type": "application/x-www-form-urlencoded",
		}))
	}

	back("a response type other than code", get(func(v url.Values) { v.Set("response_type", "token") }), "unsupported_response_type")
	back("a challenge too short", get(func(v url.Values) { v.Set("code_challenge", "short") }), "invalid_request")
	back("a challenge of other characters", get(func(v url.Values) { v.Set("code_challenge", strings.Repeat("x", 42)+"!") }), "invalid_request")
	back("a state over the cap", get(func(v url.Values) { v.Set("state", strings.Repeat("s", 513)) }), "invalid_request")
	for what, set := range map[string]func(url.Values){
		"no client":            func(v url.Values) { v.Del("client_id") },
		"a client id too long": func(v url.Values) { v.Set("client_id", strings.Repeat("c", 129)) },
	} {
		if rec := get(set); rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
			t.Errorf("authorize with %s = %d %q, want 400 without a redirect", what, rec.Code, rec.Header().Get("Location"))
		}
	}

	back("consent with a challenge too short", post(func(v url.Values) { v.Set("code_challenge", "short") }), "invalid_request")
	if rec := post(func(v url.Values) { v.Set("redirect_uri", "https://evil.example/cb") }); rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
		t.Errorf("consent to a remote redirect = %d %q, want 400 without a redirect", rec.Code, rec.Header().Get("Location"))
	}
	if rec := post(func(v url.Values) { v.Set("workspace", "nope") }); rec.Code != http.StatusForbidden || rec.Header().Get("Location") != "" {
		t.Errorf("consent for a workspace the owner is not in = %d %q, want 403", rec.Code, rec.Header().Get("Location"))
	}
	if rec := post(func(v url.Values) { v.Set("pad", strings.Repeat("x", 32<<10)) }); rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
		t.Errorf("consent form over the cap = %d %q, want 400", rec.Code, rec.Header().Get("Location"))
	}
}

// TestOAuthCodeOfDeactivatedUser: a code consented before its user was deactivated buys no token.
func TestOAuthCodeOfDeactivatedUser(t *testing.T) {
	e := uitest.NewTok(t)
	code := approve(t, e.H, e.Hubot, "approve").Query().Get("code")
	if code == "" {
		t.Fatal("approve returned no code")
	}
	if _, err := e.St.DeactivateUser(t.Context(), uitest.GhID("hubot")); err != nil {
		t.Fatal(err)
	}
	if rec := exchange(e.H, code, oauthVerifier); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_grant") {
		t.Fatalf("exchange = %d %s, want invalid_grant", rec.Code, rec.Body)
	}
}
