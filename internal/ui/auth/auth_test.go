package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestLoginRedirectsToCanonicalOrigin(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	rec := e.Do(t, uitest.Req{Path: "/auth/github/login?next=%23%2Fcards", Host: "localhost:8080"})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != uitest.Canonical+"/#/signin?next=%23%2Fcards" {
		t.Fatalf("login on localhost = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if uitest.CookieOf(rec, uitest.StateCookie) != nil {
		t.Fatal("state cookie set on the non-uitest.Canonical origin")
	}
}

func TestLoginCallbackSetsSession(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	ck, loc := e.Start(t, "#/repos/ABC?x=1")
	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/repos/ABC?x=1" {
		t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	s := uitest.SessionOf(rec)
	if s == nil || s.Value == "" || !s.HttpOnly || s.SameSite != http.SameSiteLaxMode || s.Path != "/" || s.MaxAge != 7*24*3600 || s.Secure {
		t.Fatalf("session cookie = %+v", s)
	}
	if st := uitest.CookieOf(rec, uitest.StateCookie); st == nil || st.MaxAge >= 0 {
		t.Fatalf("state cookie not cleared: %+v", st)
	}
	sess, err := e.St.Session(context.Background(), s.Value)
	if err != nil || sess.Login != "octocat" || sess.Name != "The Octocat" {
		t.Fatalf("Session = %+v, %v", sess, err)
	}
	if tok, err := e.St.SessionToken(context.Background(), s.Value); err != nil || tok != apptest.AccessToken {
		t.Fatalf("SessionToken = %q, %v", tok, err)
	}

	if body := e.Do(t, uitest.Req{Path: "/api/v1/session"}).Body.String(); body != `{"authEnabled":true,"user":null}` {
		t.Fatalf("session without cookie = %s", body)
	}
	body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{s}}).Body.String()
	if body != `{"authEnabled":true,"user":{"login":"octocat","name":"The Octocat","avatarUrl":"https://avatars.example/o","admin":false}}` {
		t.Fatalf("session = %s", body)
	}

	for _, secret := range []string{apptest.ClientSecret, apptest.AccessToken, uitest.TestCode, s.Value} {
		if strings.Contains(e.Logs.String(), secret) {
			t.Fatalf("logs leak %q: %s", secret, e.Logs.String())
		}
	}
}

func TestCallbackNameDefaultsToLogin(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: gitsrc.GitHubUser{ID: 10137, Login: "ghost"}})
	s := e.SignIn(t)
	if sess, err := e.St.Session(context.Background(), s.Value); err != nil || sess.Name != "ghost" {
		t.Fatalf("Session = %+v, %v", sess, err)
	}
}

func TestCallbackFailures(t *testing.T) {
	wantFail := func(t *testing.T, e *uitest.Auth, rec *httptest.ResponseRecorder, code string) {
		t.Helper()
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/signin?error="+code {
			t.Fatalf("callback = %d %q, want /#/signin?error=%s", rec.Code, rec.Header().Get("Location"), code)
		}
		if uitest.SessionOf(rec) != nil {
			t.Fatal("failed callback set a session cookie")
		}
		for _, secret := range []string{apptest.ClientSecret, apptest.AccessToken, uitest.TestCode} {
			if strings.Contains(e.Logs.String(), secret) {
				t.Fatalf("logs leak %q: %s", secret, e.Logs.String())
			}
		}
	}

	t.Run("missing state", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, _ := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode, ck), "state")
	})
	t.Run("no cookie", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		_, loc := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state")), "state")
	})
	t.Run("mismatched", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, _ := e.Start(t, "")
		_, loc2 := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode+"&state="+loc2.Query().Get("state"), ck), "state")
	})
	t.Run("unknown", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		forged := &http.Cookie{Name: uitest.StateCookie, Value: strings.Repeat("a", 64)}
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode+"&state="+forged.Value, forged), "state")
	})
	t.Run("reused", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, loc := e.Start(t, "")
		q := "code=" + uitest.TestCode + "&state=" + loc.Query().Get("state")
		if rec := e.Callback(t, q, ck); uitest.SessionOf(rec) == nil {
			t.Fatalf("first callback = %d %q", rec.Code, rec.Header().Get("Location"))
		}
		wantFail(t, e, e.Callback(t, q, ck), "state")
	})
	t.Run("expired", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, loc := e.Start(t, "")
		auth.SetNow(t, func() time.Time { return time.Now().Add(11 * time.Minute) })
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck), "state")
	})
	t.Run("denied", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, loc := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "error=access_denied&state="+loc.Query().Get("state"), ck), "denied")
	})
	t.Run("exchange", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
		ck, loc := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "code=wrong&state="+loc.Query().Get("state"), ck), "exchange")
		if !strings.Contains(e.Logs.String(), "bad_verification_code") {
			t.Fatalf("exchange failure not logged: %s", e.Logs.String())
		}
	})
	t.Run("profile", func(t *testing.T) {
		e := uitest.NewAuth(t, uitest.GitHub{Err: errors.New("github down")})
		ck, loc := e.Start(t, "")
		wantFail(t, e, e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck), "profile")
	})
}

func TestWriteGate(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	s := e.SignIn(t)
	create := func(origin string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos", Body: `{"url":"https://example.invalid/a/` + fmt.Sprint(time.Now().UnixNano()) + `"}`, Origin: origin, Cookies: cookies})
	}
	if rec := create(uitest.Canonical); rec.Code != http.StatusUnauthorized ||
		rec.Body.String() != `{"error":{"code":"unauthorized","message":"sign in with GitHub"}}` {
		t.Fatalf("write with Origin, no session = %d %s", rec.Code, rec.Body.String())
	}
	if rec := create(uitest.Canonical, &http.Cookie{Name: auth.SessionCookie, Value: "bogus"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("write with a bogus session = %d", rec.Code)
	}
	if rec := create("http://127.0.0.1:9999", s); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port write = %d", rec.Code)
	}
	rec := create(uitest.Canonical, s)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signed-in write = %d %s", rec.Code, rec.Body.String())
	}
	var repo core.Repo
	_ = json.Unmarshal(rec.Body.Bytes(), &repo)

	card := func(origin string, cookies ...*http.Cookie) core.Card {
		t.Helper()
		rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos/" + repo.Hash + "/cards", Body: `{"type":"task","subject":"x"}`, Origin: origin, Cookies: cookies})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create card = %d %s", rec.Code, rec.Body.String())
		}
		var c core.Card
		_ = json.Unmarshal(rec.Body.Bytes(), &c)
		return c
	}
	if c := card(uitest.Canonical, s); c.Activity[0].Actor != (core.Actor{Kind: "human", Name: "octocat"}) {
		t.Fatalf("signed-in actor = %+v", c.Activity[0].Actor)
	}
	if c := card("", s); c.Activity[0].Actor != reqctx.LocalActor {
		t.Fatalf("no-Origin actor = %+v", c.Activity[0].Actor)
	}
	if c := card(""); c.Activity[0].Actor != reqctx.LocalActor {
		t.Fatalf("curl actor = %+v", c.Activity[0].Actor)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/repos", Origin: uitest.Canonical}); rec.Code != http.StatusOK {
		t.Fatalf("read with Origin, no session = %d", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	s := e.SignIn(t)
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: "http://localhost:9999", Cookies: []*http.Cookie{s}}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port logout = %d", rec.Code)
	}
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Cookies: []*http.Cookie{s}}); rec.Code != http.StatusForbidden {
		t.Fatalf("logout without Origin = %d", rec.Code)
	}
	if _, err := e.St.Session(context.Background(), s.Value); err != nil {
		t.Fatalf("rejected logout ended the session: %v", err)
	}
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.Canonical, Body: `{"forget":true}`, Cookies: []*http.Cookie{s}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("logout with an unknown field = %d", rec.Code)
	}
	rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.Canonical, Cookies: []*http.Cookie{s}})
	if c := uitest.SessionOf(rec); rec.Code != http.StatusNoContent || c == nil || c.MaxAge >= 0 {
		t.Fatalf("logout = %d %+v", rec.Code, c)
	}
	if _, err := e.St.Session(context.Background(), s.Value); err == nil {
		t.Fatal("session survived logout")
	}
	if _, err := e.St.SessionToken(context.Background(), e.SignIn(t).Value); err != nil {
		t.Fatalf("account forgotten without forgetToken: %v", err)
	}

	s2, s3 := e.SignIn(t), e.SignIn(t)
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.Canonical, Body: `{"forgetToken":true}`, Cookies: []*http.Cookie{s2}}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout forgetToken = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.St.Session(context.Background(), s3.Value); err == nil {
		t.Fatal("forgetToken kept the account's other sessions")
	}
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.Canonical}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout without a session = %d", rec.Code)
	}
}

func TestAuthDisabled(t *testing.T) {
	h := uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), "127.0.0.1:8080")
	e := &uitest.Auth{H: h}
	if body := e.Do(t, uitest.Req{Path: "/api/v1/session"}).Body.String(); body != `{"authEnabled":false,"user":null}` {
		t.Fatalf("session = %s", body)
	}
	if rec := e.Do(t, uitest.Req{Path: "/auth/github/login"}); rec.Code != http.StatusNotFound {
		t.Fatalf("login with auth disabled = %d", rec.Code)
	}
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos", Origin: uitest.Canonical, Body: `{"url":"https://example.invalid/a/b"}`}); rec.Code != http.StatusCreated {
		t.Fatalf("browser write with auth disabled = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos", Origin: "http://127.0.0.1:9999", Body: `{"url":"https://example.invalid/a/c"}`}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port write with auth disabled = %d", rec.Code)
	}
}

func TestAuthIsLocalOnly(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	h := e.H // behind the listener's handlers, the gate of other machines among them
	for _, path := range []string{"/auth/github/login", "/auth/github/callback?code=x&state=y", "/api/v1/session"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1:8080"
		r.RemoteAddr = "203.0.113.9:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("remote %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestLoginRefusesCrossSiteRequests(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	for _, site := range []string{"cross-site", "same-site"} {
		rec := e.Do(t, uitest.Req{Path: "/auth/github/login", Header: map[string]string{"Sec-Fetch-Site": site}})
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/signin?error=state" || uitest.CookieOf(rec, uitest.StateCookie) != nil {
			t.Fatalf("login with Sec-Fetch-Site %s = %d %q", site, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, site := range []string{"same-origin", "none"} {
		rec := e.Do(t, uitest.Req{Path: "/auth/github/login", Header: map[string]string{"Sec-Fetch-Site": site}})
		if rec.Code != http.StatusFound || uitest.CookieOf(rec, uitest.StateCookie) == nil {
			t.Fatalf("login with Sec-Fetch-Site %s = %d %q", site, rec.Code, rec.Header().Get("Location"))
		}
	}

	cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
	if rec := e.Do(t, uitest.Req{Path: "/auth/github/login", Host: "localhost:8080", Header: cross}); rec.Header().Get("Location") != "/#/signin?error=state" {
		t.Fatalf("cross-site login on localhost = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// hangingUser is a GitHub API whose profile read waits until its context ends.
type hangingUser struct{ uitest.GitHub }

func (hangingUser) User(ctx context.Context, _ string) (gitsrc.GitHubUser, error) {
	<-ctx.Done()
	return gitsrc.GitHubUser{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
}

func TestCallbackEndsWhenShutdownStarts(t *testing.T) {
	e := uitest.NewAuth(t, hangingUser{})
	ck, loc := e.Start(t, "")
	stop, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	rec := e.Do(t, uitest.Req{Path: "/auth/github/callback?code=" + uitest.TestCode + "&state=" + loc.Query().Get("state"),
		Cookies: []*http.Cookie{ck}, Ctx: reqctx.WithStop(context.Background(), stop)})
	if time.Since(start) > 5*time.Second || rec.Header().Get("Location") != "/#/signin?error=profile" {
		t.Fatalf("callback after shutdown = %d %q in %v", rec.Code, rec.Header().Get("Location"), time.Since(start))
	}
}

func TestServiceSignInOwner(t *testing.T) {
	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	ck, loc := e.Start(t, "#/board")
	if !ck.Secure {
		t.Fatalf("state cookie behind a trusted https proxy = %+v, want Secure", ck)
	}
	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	s := uitest.SessionOf(rec)
	if rec.Code != http.StatusFound || s == nil || !s.Secure || !s.HttpOnly {
		t.Fatalf("owner callback = %d %+v", rec.Code, s)
	}
	if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{s}}).Body.String(); !strings.Contains(body, `"login":"octocat"`) {
		t.Fatalf("owner session = %s", body)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/repos", Cookies: []*http.Cookie{s}}); rec.Code != http.StatusOK {
		t.Fatalf("owner /api/v1/repos = %d", rec.Code)
	}
	login := "octocat"
	if _, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login}); err != nil {
		t.Fatalf("owner account not stored: %v", err)
	}
}

func TestServiceSignInNeedsVerifiedOwnerEmail(t *testing.T) {
	for name, tc := range map[string]struct {
		user   gitsrc.GitHubUser
		emails []gitsrc.GitHubEmail
	}{
		"owner's old login, email gone": {uitest.Octocat, []gitsrc.GitHubEmail{{Email: "octo@users.noreply.github.com", Verified: true}}},
		"owner email unverified":        {gitsrc.GitHubUser{ID: 66, Login: "mallory"}, []gitsrc.GitHubEmail{{Email: "owner@example.com"}}},
		"no emails":                     {gitsrc.GitHubUser{ID: 66, Login: "mallory"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := uitest.NewServiceAuth(t, uitest.GitHub{Account: tc.user, Emails: tc.emails})
			ck, loc := e.Start(t, "#/board")
			rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
			if rec.Code != http.StatusForbidden || uitest.SessionOf(rec) != nil {
				t.Fatalf("callback = %d %v, want 403 without a session", rec.Code, rec.Header())
			}
			login := tc.user.Login
			if _, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login}); err == nil {
				t.Fatal("the refused login's account and token were stored")
			}
			if !strings.Contains(e.Logs.String(), `"reason":"member"`) || strings.Contains(e.Logs.String(), apptest.AccessToken) {
				t.Fatalf("logs = %s", e.Logs.String())
			}
		})
	}
}

func TestServiceSignInEmailReadFails(t *testing.T) {
	e := uitest.NewServiceAuth(t, emailsDown{uitest.GitHub{Account: uitest.Octocat}})
	ck, loc := e.Start(t, "#/board")
	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	if rec.Header().Get("Location") != "/#/signin?error=profile" || uitest.SessionOf(rec) != nil {
		t.Fatalf("callback = %d %q, want the profile error without a session", rec.Code, rec.Header().Get("Location"))
	}
}

// emailsDown is a GitHub API whose email read fails.
type emailsDown struct{ uitest.GitHub }

func (emailsDown) UserEmails(context.Context, string) ([]gitsrc.GitHubEmail, error) {
	return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
}

func TestServiceRefusesSessionsNotAdmittedByEmail(t *testing.T) {
	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	ctx := context.Background()
	for name, a := range map[string]core.GitHubAccount{
		"standalone session of the owner's login": {UserID: uitest.GhID("octocat"), Login: "octocat", Name: "Octo", Token: "gho_old"},
		"standalone session of another login":     {UserID: uitest.GhID("mallory"), Login: "mallory", Name: "Mallory", Token: "gho_old"},
		"session admitted under a former owner":   {UserID: uitest.GhID("octocat"), Login: "octocat", Name: "Octo", Token: "gho_old", OwnerEmail: "former@example.com"},
	} {
		v, err := e.St.SignIn(ctx, a, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		old := []*http.Cookie{{Name: auth.SecureSessionCookie, Value: v}}
		if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: old}).Body.String(); !strings.Contains(body, `"user":null`) {
			t.Errorf("%s: session = %s, want signed out", name, body)
		}
		for _, r := range []uitest.Req{
			{Path: "/api/v1/repos"},
			{Method: "POST", Path: "/api/v1/repos", Origin: uitest.SvcPublic, Body: `{"url":"https://example.invalid/a/b"}`},
			{Method: "POST", Path: "/mcp", Body: `{}`},
		} {
			r.Cookies = old
			if rec := e.Do(t, r); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: %s %s = %d, want 401", name, r.Method, r.Path, rec.Code)
			}
		}
	}
}

// TestServiceCookiesSecureOnHTTPSPublicURL: with an https public URL the cookies are Secure and
// __Host- prefixed whatever scheme a request seems to arrive on: the browser is on the public URL,
// and a proxy that is not trusted, or reports http, must not drop the flag. A request the server
// sees as plain http logs one warning naming the trusted-proxy settings.
func TestServiceCookiesSecureOnHTTPSPublicURL(t *testing.T) {
	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	for _, tt := range []struct {
		name, remote string
		header       map[string]string
	}{
		{"trusted proxy over https", uitest.SvcProxy, map[string]string{"X-Forwarded-Proto": "https"}},
		{"trusted proxy over http", uitest.SvcProxy, map[string]string{"X-Forwarded-Proto": "http"}},
		{"untrusted peer claiming https", uitest.SvcRemote, map[string]string{"X-Forwarded-Proto": "https"}},
	} {
		rec := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.SvcPublic, Remote: tt.remote, Header: tt.header})
		if c := uitest.CookieOf(rec, auth.SecureSessionCookie); rec.Code != http.StatusNoContent || c == nil || !c.Secure {
			t.Errorf("%s: logout = %d %+v, want a Secure __Host- cookie", tt.name, rec.Code, rec.Result().Cookies())
		}
	}
	if n := strings.Count(e.Logs.String(), "CARDOUT_PROXY_TRUSTED"); n != 1 {
		t.Fatalf("plain-http warnings = %d, want 1: %s", n, e.Logs.String())
	}

	e.Header = nil
	rec := e.Do(t, uitest.Req{Path: "/auth/github/login?next=%23%2Fboard", Remote: uitest.SvcRemote, Header: map[string]string{"X-Forwarded-Proto": "https"}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != uitest.SvcPublic+"/#/signin?next=%23%2Fboard" || uitest.CookieOf(rec, uitest.StateCookie) != nil {
		t.Fatalf("login from an untrusted peer = %d %q, want the public origin's sign-in page", rec.Code, rec.Header().Get("Location"))
	}
}

// A sign-in renews the account's stored token and re-reads, at once, every repository that
// borrows it; repositories with their own token or another account's are left alone.
func TestSignInRereadsBorrowingRepos(t *testing.T) {
	rd := apptest.NewReader()
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat}, server.WithReader(rd))
	ctx := context.Background()
	const oldToken = "gho_revokedtoken000"
	for _, login := range []string{"octocat", "hubot"} {
		if _, err := e.St.SignIn(ctx, core.GitHubAccount{UserID: uitest.GhID(login), Login: login, Token: oldToken}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	create := func(url string, in core.NewRepo) core.Repo {
		in.URL = url
		r, err := e.St.CreateRepo(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.St.SetRepoRead(ctx, r.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "repository unreadable: auth"}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	octo, hubot, own := "octocat", "hubot", "ghp_ownrepotoken111"
	borrowed := create("https://github.com/cmj/a", core.NewRepo{TokenLogin: &octo})
	gone := create("https://github.com/cmj/b", core.NewRepo{TokenLogin: &octo})
	other := create("https://github.com/cmj/c", core.NewRepo{TokenLogin: &hubot})
	mine := create("https://github.com/cmj/d", core.NewRepo{Token: &own})
	rd.SetErr("https://github.com/cmj/b", &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound})

	var listed []map[string]any
	body := e.Do(t, uitest.Req{Path: "/api/v1/repos"}).Body.String()
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("repos = %s", body)
	}
	if strings.Contains(body, oldToken) || strings.Contains(body, own) || strings.Contains(body, "octocat") || strings.Contains(body, "hubot") {
		t.Fatalf("repos leak a token or login: %s", body)
	}
	want := map[string]string{borrowed.Hash: core.TokenFromLogin, mine.Hash: core.TokenFromRepo, other.Hash: core.TokenFromLogin}
	for _, r := range listed {
		if w, ok := want[r["hash"].(string)]; ok && r["tokenSource"] != w {
			t.Fatalf("repo %v tokenSource = %v, want %s", r["hash"], r["tokenSource"], w)
		}
	}

	e.SignIn(t)
	if tok, err := e.St.RepoToken(ctx, borrowed.Hash); err != nil || tok != apptest.AccessToken {
		t.Fatalf("borrowed token = %q, %v; want the new sign-in's", tok, err)
	}
	read := func(hash string) core.Repo {
		repos, err := e.St.ListRepos(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range repos {
			if r.Hash == hash {
				return r
			}
		}
		t.Fatalf("repo %s missing", hash)
		return core.Repo{}
	}
	uitest.WaitUntil(t, "the borrowing repo readable again", func() bool { return read(borrowed.Hash).ReadStatus == core.ReadOK })
	if r := read(borrowed.Hash); r.LastCheckAt == nil || r.NextCheckAt == nil {
		t.Fatalf("merge check not rescheduled: %+v", r)
	}
	uitest.WaitUntil(t, "the new read error", func() bool {
		r := read(gone.Hash)
		return r.LastReadError != nil && *r.LastReadError == "repository unreadable: not_found"
	})
	for _, src := range rd.Probed() {
		if src.URL == "https://github.com/cmj/c" || src.URL == "https://github.com/cmj/d" {
			t.Fatalf("re-read a repo that does not borrow uitest.Octocat's token: %s", src.URL)
		}
		if src.Token != apptest.AccessToken {
			t.Fatalf("re-read with token %q, want the new one", src.Token)
		}
	}
	if r := read(other.Hash); r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("another account's repo = %s", r.ReadStatus)
	}
	for _, s := range []string{apptest.AccessToken, oldToken, own} {
		if strings.Contains(e.Logs.String(), s) {
			t.Fatalf("logs leak a token: %s", e.Logs.String())
		}
	}
	if !strings.Contains(e.Logs.String(), "re-reading the repositories that borrow the sign-in") {
		t.Fatalf("no re-read log: %s", e.Logs.String())
	}
}

// A sign-in whose answer carries an expiring token stores its refresh token and both expiries,
// sealed; none of it reaches a response or the log.
func TestSignInStoresRefreshToken(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	e.OAuth.Grant(`,"expires_in":28800,"refresh_token":"ghr_signin123","refresh_token_expires_in":15897600`)
	s := e.SignIn(t)
	g, err := e.St.AccountGrant(context.Background(), "octocat")
	if err != nil || g.Token != apptest.AccessToken || g.RefreshToken != "ghr_signin123" {
		t.Fatalf("grant = %q/%q, %v", g.Token, g.RefreshToken, err)
	}
	if d := time.Until(g.TokenExpiry); d < 7*time.Hour || d > 9*time.Hour {
		t.Fatalf("token expiry in %v", d)
	}
	if d := time.Until(g.RefreshExpiry); d < 180*24*time.Hour || d > 185*24*time.Hour {
		t.Fatalf("refresh expiry in %v", d)
	}
	body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{s}}).Body.String()
	for _, secret := range []string{apptest.AccessToken, "ghr_signin123"} {
		if strings.Contains(body, secret) || strings.Contains(e.Logs.String(), secret) {
			t.Fatalf("%s leaks: %s / %s", secret, body, e.Logs.String())
		}
	}
}

// The owner's sign-in records them as an owner of the default workspace; another account signs
// in once it is a member of a workspace, and only then.
func TestServiceSignInMembers(t *testing.T) {
	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	ck, loc := e.Start(t, "#/board")
	if rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck); rec.Code != http.StatusFound {
		t.Fatalf("owner callback = %d", rec.Code)
	}
	list, err := e.St.ListMembers(context.Background(), core.DefaultWorkspace)
	if err != nil || !slices.Equal(list, []core.Member{{UserID: uitest.Octocat.ID, Login: "octocat", Role: core.RoleOwner}}) {
		t.Fatalf("default's members = %+v, %v", list, err)
	}

	mallory := gitsrc.GitHubUser{ID: uitest.GhID("mallory"), Login: "mallory"}
	e = uitest.NewServiceAuth(t, uitest.GitHub{Account: mallory})
	ck, loc = e.Start(t, "#/board")
	if rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck); rec.Code != http.StatusForbidden {
		t.Fatalf("callback of an account in no workspace = %d, want 403", rec.Code)
	}
	if _, err := e.St.AddMember(context.Background(), core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: mallory.ID, Login: "mallory", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	ck, loc = e.Start(t, "#/board")
	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	s := uitest.SessionOf(rec)
	if rec.Code != http.StatusFound || s == nil {
		t.Fatalf("member callback = %d", rec.Code)
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/repos", Cookies: []*http.Cookie{s}}); rec.Code != http.StatusOK {
		t.Fatalf("member /api/v1/repos = %d", rec.Code)
	}
	if list, err := e.St.ListMembers(context.Background(), core.DefaultWorkspace); err != nil || len(list) != 1 || list[0].Role != core.RoleMember {
		t.Fatalf("a member's sign-in changed the members: %+v, %v", list, err)
	}
	// a member may connect an application too, within their own workspaces
	rec = e.Do(t, uitest.Req{Path: "/oauth/authorize?" + authorizeQuery(oauthRedirect).Encode(), Cookies: []*http.Cookie{s}})
	if rec.Code != http.StatusOK {
		t.Fatalf("member's OAuth authorize = %d, want 200", rec.Code)
	}
}

// TestLoginFloodKeepsOthersInFlight: behind a trusted proxy each client address has its own share
// of the logins in flight and its own, tighter, login rate limit, so another address starting
// sign-ins over and over neither drops a person's login in flight nor shares their limit.
func TestLoginFloodKeepsOthersInFlight(t *testing.T) {
	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	e.Header = map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "198.51.100.7"}
	ck, loc := e.Start(t, "#/board")

	flood := 0
	for range 100 {
		rec := e.Do(t, uitest.Req{Path: "/auth/github/login", Header: map[string]string{"X-Forwarded-For": "203.0.113.50"}})
		if rec.Code == http.StatusTooManyRequests {
			break
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("flood login = %d %s", rec.Code, rec.Body)
		}
		flood++
	}
	if flood < 5 || flood >= 100 {
		t.Fatalf("logins from one address before 429 = %d, want a tight limit above the per-address share", flood)
	}

	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	if uitest.SessionOf(rec) == nil {
		t.Fatalf("callback after another address's flood = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// TestHostPrefixedCookies: over https the session and state cookies carry the __Host- prefix
// (Secure, path /, no Domain), and a cookie of the plain name is not read there; over plain http
// they keep their plain names.
func TestHostPrefixedCookies(t *testing.T) {
	local := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	if s := local.SignIn(t); s.Name != auth.SessionCookie || s.Secure {
		t.Fatalf("plain-http session cookie = %+v", s)
	}

	e := uitest.NewServiceAuth(t, uitest.GitHub{Account: uitest.Octocat, Emails: uitest.OwnerEmails})
	ck, loc := e.Start(t, "#/board")
	if ck.Name != uitest.SecureStateCookie || !ck.Secure || ck.Path != "/" || ck.Domain != "" {
		t.Fatalf("https state cookie = %+v", ck)
	}
	rec := e.Callback(t, "code="+uitest.TestCode+"&state="+loc.Query().Get("state"), ck)
	s := uitest.CookieOf(rec, auth.SecureSessionCookie)
	if s == nil || !s.Secure || s.Path != "/" || s.Domain != "" || uitest.CookieOf(rec, auth.SessionCookie) != nil {
		t.Fatalf("https session cookie = %+v", rec.Result().Cookies())
	}
	if gone := uitest.CookieOf(rec, uitest.SecureStateCookie); gone == nil || gone.MaxAge >= 0 || gone.Path != "/" {
		t.Fatalf("https state cookie not cleared: %+v", gone)
	}
	if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{s}}).Body.String(); !strings.Contains(body, `"login":"octocat"`) {
		t.Fatalf("__Host- session = %s", body)
	}
	plain := &http.Cookie{Name: auth.SessionCookie, Value: s.Value}
	if body := e.Do(t, uitest.Req{Path: "/api/v1/session", Cookies: []*http.Cookie{plain}}).Body.String(); !strings.Contains(body, `"user":null`) {
		t.Fatalf("plain-named session over https = %s, want signed out", body)
	}
	out := e.Do(t, uitest.Req{Method: "POST", Path: "/auth/logout", Origin: uitest.SvcPublic, Cookies: []*http.Cookie{s}})
	if c := uitest.CookieOf(out, auth.SecureSessionCookie); out.Code != http.StatusNoContent || c == nil || c.MaxAge >= 0 || !c.Secure {
		t.Fatalf("logout = %d %+v", out.Code, c)
	}
}

// TestRequireSession: by default a local request without a session reads and, without Origin,
// writes as local; with WithRequireSession every /api/v1 request needs a session (the session
// read and the sign-in routes stay open).
func TestRequireSession(t *testing.T) {
	open := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	if rec := open.Do(t, uitest.Req{Path: "/api/v1/repos"}); rec.Code != http.StatusOK {
		t.Fatalf("default local read = %d", rec.Code)
	}

	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat}, server.WithRequireSession())
	for _, r := range []uitest.Req{
		{Path: "/api/v1/repos"},
		{Path: "/api/v1/workspaces"},
		{Method: "POST", Path: "/api/v1/repos", Body: `{"url":"https://example.invalid/a/b"}`},
		{Method: "POST", Path: "/api/v1/repos", Body: `{"url":"https://example.invalid/a/b"}`, Origin: uitest.Canonical},
		{Path: "/api/v1/repos", Cookies: []*http.Cookie{{Name: auth.SessionCookie, Value: "bogus"}}},
	} {
		uitest.WantError(t, e.Do(t, r), http.StatusUnauthorized, "unauthorized")
	}
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/session"}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"user":null`) {
		t.Fatalf("session read = %d %s", rec.Code, rec.Body)
	}
	s := e.SignIn(t)
	if rec := e.Do(t, uitest.Req{Path: "/api/v1/repos", Cookies: []*http.Cookie{s}}); rec.Code != http.StatusOK {
		t.Fatalf("signed-in read = %d %s", rec.Code, rec.Body)
	}
	rec := e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos", Body: `{"url":"https://example.invalid/a/b"}`, Cookies: []*http.Cookie{s}})
	repo := uitest.Created[core.Repo](t, rec)
	c := uitest.Created[core.Card](t, e.Do(t, uitest.Req{Method: "POST", Path: "/api/v1/repos/" + repo.Hash + "/cards", Body: `{"type":"task","subject":"x"}`, Cookies: []*http.Cookie{s}}))
	if got := c.Activity[0].Actor; got != (core.Actor{Kind: "human", Name: "octocat"}) {
		t.Fatalf("signed-in write actor = %+v, want octocat", got)
	}
}

// TestCallbackErrorLoggedSafely: the error GitHub's redirect names, which anyone can forge, is
// logged with only [A-Za-z0-9_.-], at most 64 of them.
func TestCallbackErrorLoggedSafely(t *testing.T) {
	e := uitest.NewAuth(t, uitest.GitHub{Account: uitest.Octocat})
	ck, loc := e.Start(t, "")
	forged := "x\n" + `{"level":"error","message":"owned"}` + strings.Repeat("z", 80)
	e.Callback(t, "error="+url.QueryEscape(forged)+"&state="+loc.Query().Get("state"), ck)
	logs := e.Logs.String()
	if strings.Contains(logs, "owned\"") || strings.Contains(logs, `\n`) || strings.Contains(logs, strings.Repeat("z", 80)) {
		t.Fatalf("callback error logged raw: %s", logs)
	}
	if !strings.Contains(logs, `"error":"xlevelerrormessageowned`) || !strings.Contains(logs, `..."`) {
		t.Fatalf("callback error not logged sanitized: %s", logs)
	}
}
