package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

const (
	testCode  = "oauth-code-abc123"
	canonical = "http://127.0.0.1:8080"
)

// fakeOAuth is GitHub's token endpoint: it accepts testCode with the verifier whose S256
// challenge was registered, answering apptest.AccessToken.
type fakeOAuth struct {
	*httptest.Server
	mu         sync.Mutex
	challenges map[string]bool
	fail       bool
	callback   string // the redirect_uri the token request must carry
	grant      string // extra JSON fields of the answer, such as an expiring token's refresh token
}

func newFakeOAuth(t *testing.T) *fakeOAuth {
	f := &fakeOAuth{challenges: map[string]bool{}, callback: canonical + "/auth/github/callback"}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		f.mu.Lock()
		okVerifier := f.challenges[base64.RawURLEncoding.EncodeToString(sum[:])]
		fail, callback, grant := f.fail, f.callback, f.grant
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if fail || r.URL.Path != "/token" || r.Form.Get("client_id") != apptest.ClientID || r.Form.Get("client_secret") != apptest.ClientSecret ||
			r.Form.Get("code") != testCode || !okVerifier || r.Form.Get("redirect_uri") != callback {
			fmt.Fprint(w, `{"error":"bad_verification_code","error_description":"The code passed is incorrect or expired."}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","scope":"repo,read:user,user:email"%s}`, apptest.AccessToken, grant)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeOAuth) allow(challenge string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.challenges[challenge] = true
}

type fakeGitHubAPI struct {
	user   gitsrc.GitHubUser
	emails []gitsrc.GitHubEmail
	err    error
	users  map[string]gitsrc.GitHubUser // the accounts UserByLogin finds, by lowercased login
}

func (f fakeGitHubAPI) UserByLogin(_ context.Context, _, login string) (gitsrc.GitHubUser, error) {
	if f.err != nil {
		return gitsrc.GitHubUser{}, f.err
	}
	u, ok := f.users[strings.ToLower(login)]
	if !ok {
		return gitsrc.GitHubUser{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return u, nil
}

func (f fakeGitHubAPI) UserEmails(_ context.Context, token string) ([]gitsrc.GitHubEmail, error) {
	if f.err != nil {
		return nil, f.err
	}
	if token != apptest.AccessToken {
		return nil, errors.New("wrong token")
	}
	return f.emails, nil
}

func (f fakeGitHubAPI) User(_ context.Context, token string) (gitsrc.GitHubUser, error) {
	if f.err != nil {
		return gitsrc.GitHubUser{}, f.err
	}
	if token != apptest.AccessToken {
		return gitsrc.GitHubUser{}, errors.New("wrong token")
	}
	return f.user, nil
}

type authEnv struct {
	h      http.Handler
	dbPath string // the SQLite file of st
	oauth  *fakeOAuth
	st     store.Store
	logs   *apptest.LogBuf
	// base is the canonical origin; host, remote and header are every request's defaults.
	base, host, remote string
	header             map[string]string
}

func newAuthEnv(t *testing.T, api gitsrc.GitHubAPI, opts ...Option) *authEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/cardout.db"
	st := apptest.OpenStoreAt(t, path, sqlstore.WithSecret(box))
	f := newFakeOAuth(t)
	logs := &apptest.LogBuf{}
	logger := zerolog.New(logs).Level(zerolog.DebugLevel)
	h := newTestServer(logger, st, append([]Option{WithGitHubAPI(api), WithAuth(AuthConfig{
		ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: canonical + "/auth/github/callback",
		Endpoint: oauth2.Endpoint{AuthURL: f.URL + "/authorize", TokenURL: f.URL + "/token", AuthStyle: oauth2.AuthStyleInParams},
	})}, opts...)...)
	return &authEnv{h: newGuard(t, h, "127.0.0.1:8080"), dbPath: path, oauth: f, st: st, logs: logs, base: canonical}
}

const svcProxy = "10.0.0.5:4000"

// newServiceAuthEnv serves sign-in in service mode for owner svcOwner on svcPublic behind a
// trusted proxy (10.0.0.0/8) that reports https; requests come from that proxy by default.
func newServiceAuthEnv(t *testing.T, api gitsrc.GitHubAPI) *authEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	f := newFakeOAuth(t)
	f.callback = svcPublic + "/auth/github/callback"
	logs := &apptest.LogBuf{}
	h := newTestServer(zerolog.New(logs).Level(zerolog.DebugLevel), st,
		WithGitHubAPI(api),
		WithAuth(AuthConfig{
			ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: svcPublic + "/auth/github/callback",
			Endpoint: oauth2.Endpoint{AuthURL: f.URL + "/authorize", TokenURL: f.URL + "/token", AuthStyle: oauth2.AuthStyleInParams},
		}),
		WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, Owner: svcOwner, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}),
	)
	g, err := hostGuard(serviceGate(h), "0.0.0.0:8080", svcPublic, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	return &authEnv{h: g, oauth: f, st: st, logs: logs, base: svcPublic, host: svcHost, remote: svcProxy,
		header: map[string]string{"X-Forwarded-Proto": "https"}}
}

type req struct {
	method, path, body, host, origin, remote string
	cookies                                  []*http.Cookie
	header                                   map[string]string
	ctx                                      context.Context
}

func (e *authEnv) do(t *testing.T, r req) *httptest.ResponseRecorder {
	t.Helper()
	if r.method == "" {
		r.method = http.MethodGet
	}
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	hr.Host = "127.0.0.1:8080"
	if e.host != "" {
		hr.Host = e.host
	}
	if r.host != "" {
		hr.Host = r.host
	}
	if e.remote != "" {
		hr.RemoteAddr = e.remote
	}
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	hr.Header.Set("Content-Type", "application/json")
	for k, v := range e.header {
		hr.Header.Set(k, v)
	}
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	if r.ctx != nil {
		hr = hr.WithContext(r.ctx)
	}
	for _, c := range r.cookies {
		hr.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, hr)
	return rec
}

func cookieOf(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// start runs /auth/github/login and returns the state cookie and the authorize URL.
func (e *authEnv) start(t *testing.T, next string) (*http.Cookie, *url.URL) {
	t.Helper()
	rec := e.do(t, req{path: "/auth/github/login?next=" + url.QueryEscape(next)})
	if rec.Code != http.StatusFound {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), e.oauth.URL+"/authorize?") {
		t.Fatalf("login Location = %q", rec.Header().Get("Location"))
	}
	q := loc.Query()
	if q.Get("client_id") != apptest.ClientID || q.Get("redirect_uri") != e.base+"/auth/github/callback" ||
		q.Get("scope") != "repo read:user user:email" || q.Get("code_challenge_method") != "S256" || len(q.Get("state")) != 64 {
		t.Fatalf("authorize query = %v", q)
	}
	if strings.Contains(loc.String(), apptest.ClientSecret) {
		t.Fatal("authorize URL carries the client secret")
	}
	ck := cookieOf(rec, stateCookie)
	if ck == nil || ck.Value != q.Get("state") || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/auth/github" || ck.MaxAge != 600 {
		t.Fatalf("state cookie = %+v", ck)
	}
	e.oauth.allow(q.Get("code_challenge"))
	return ck, loc
}

func (e *authEnv) callback(t *testing.T, query string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(t, req{path: "/auth/github/callback?" + query, cookies: cookies})
}

// signIn completes a sign-in and returns the session cookie.
func (e *authEnv) signIn(t *testing.T) *http.Cookie {
	t.Helper()
	ck, loc := e.start(t, "#/board")
	rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
	s := cookieOf(rec, sessionCookie)
	if rec.Code != http.StatusFound || s == nil {
		t.Fatalf("callback = %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	return s
}

// ghID is the GitHub user id of login in tests: the fixed one of a known account, else one
// derived from the login.
func ghID(login string) int64 {
	switch login {
	case "octocat":
		return 583231
	case "ghost":
		return 10137
	case "mallory":
		return 66
	case "hubot":
		return 108
	}
	var h int64 = 7
	for _, c := range login {
		h = (h*31 + int64(c)) % 1_000_000_007
	}
	return h + 1000
}

var octocat = gitsrc.GitHubUser{ID: 583231, Login: "octocat", Name: "The Octocat", AvatarURL: "https://avatars.example/o"}

// ownerEmails lists svcOwner verified, among other addresses.
var ownerEmails = []gitsrc.GitHubEmail{{Email: "octo@users.noreply.github.com", Verified: true}, {Email: "owner@example.com", Verified: true}}

func TestLoginRedirectsToCanonicalOrigin(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	rec := e.do(t, req{path: "/auth/github/login?next=%23%2Fcards", host: "localhost:8080"})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != canonical+"/#/signin?next=%23%2Fcards" {
		t.Fatalf("login on localhost = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if cookieOf(rec, stateCookie) != nil {
		t.Fatal("state cookie set on the non-canonical origin")
	}
}

func TestLoginCallbackSetsSession(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	ck, loc := e.start(t, "#/repos/ABC?x=1")
	rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/repos/ABC?x=1" {
		t.Fatalf("callback = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	s := cookieOf(rec, sessionCookie)
	if s == nil || s.Value == "" || !s.HttpOnly || s.SameSite != http.SameSiteLaxMode || s.Path != "/" || s.MaxAge != 7*24*3600 || s.Secure {
		t.Fatalf("session cookie = %+v", s)
	}
	if st := cookieOf(rec, stateCookie); st == nil || st.MaxAge >= 0 {
		t.Fatalf("state cookie not cleared: %+v", st)
	}
	sess, err := e.st.Session(context.Background(), s.Value)
	if err != nil || sess.Login != "octocat" || sess.Name != "The Octocat" {
		t.Fatalf("Session = %+v, %v", sess, err)
	}
	if tok, err := e.st.SessionToken(context.Background(), s.Value); err != nil || tok != apptest.AccessToken {
		t.Fatalf("SessionToken = %q, %v", tok, err)
	}

	if body := e.do(t, req{path: "/api/v1/session"}).Body.String(); body != `{"authEnabled":true,"user":null}` {
		t.Fatalf("session without cookie = %s", body)
	}
	body := e.do(t, req{path: "/api/v1/session", cookies: []*http.Cookie{s}}).Body.String()
	if body != `{"authEnabled":true,"user":{"login":"octocat","name":"The Octocat","avatarUrl":"https://avatars.example/o"}}` {
		t.Fatalf("session = %s", body)
	}

	for _, secret := range []string{apptest.ClientSecret, apptest.AccessToken, testCode, s.Value} {
		if strings.Contains(e.logs.String(), secret) {
			t.Fatalf("logs leak %q: %s", secret, e.logs.String())
		}
	}
}

func TestCallbackNameDefaultsToLogin(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: gitsrc.GitHubUser{ID: 10137, Login: "ghost"}})
	s := e.signIn(t)
	if sess, err := e.st.Session(context.Background(), s.Value); err != nil || sess.Name != "ghost" {
		t.Fatalf("Session = %+v, %v", sess, err)
	}
}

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

func TestCallbackFailures(t *testing.T) {
	wantFail := func(t *testing.T, e *authEnv, rec *httptest.ResponseRecorder, code string) {
		t.Helper()
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/signin?error="+code {
			t.Fatalf("callback = %d %q, want /#/signin?error=%s", rec.Code, rec.Header().Get("Location"), code)
		}
		if cookieOf(rec, sessionCookie) != nil {
			t.Fatal("failed callback set a session cookie")
		}
		for _, secret := range []string{apptest.ClientSecret, apptest.AccessToken, testCode} {
			if strings.Contains(e.logs.String(), secret) {
				t.Fatalf("logs leak %q: %s", secret, e.logs.String())
			}
		}
	}

	t.Run("missing state", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, _ := e.start(t, "")
		wantFail(t, e, e.callback(t, "code="+testCode, ck), "state")
	})
	t.Run("no cookie", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		_, loc := e.start(t, "")
		wantFail(t, e, e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state")), "state")
	})
	t.Run("mismatched", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, _ := e.start(t, "")
		_, loc2 := e.start(t, "")
		wantFail(t, e, e.callback(t, "code="+testCode+"&state="+loc2.Query().Get("state"), ck), "state")
	})
	t.Run("unknown", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		forged := &http.Cookie{Name: stateCookie, Value: strings.Repeat("a", 64)}
		wantFail(t, e, e.callback(t, "code="+testCode+"&state="+forged.Value, forged), "state")
	})
	t.Run("reused", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, loc := e.start(t, "")
		q := "code=" + testCode + "&state=" + loc.Query().Get("state")
		if rec := e.callback(t, q, ck); cookieOf(rec, sessionCookie) == nil {
			t.Fatalf("first callback = %d %q", rec.Code, rec.Header().Get("Location"))
		}
		wantFail(t, e, e.callback(t, q, ck), "state")
	})
	t.Run("expired", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, loc := e.start(t, "")
		authNow = func() time.Time { return time.Now().Add(11 * time.Minute) }
		t.Cleanup(func() { authNow = time.Now })
		wantFail(t, e, e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck), "state")
	})
	t.Run("denied", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, loc := e.start(t, "")
		wantFail(t, e, e.callback(t, "error=access_denied&state="+loc.Query().Get("state"), ck), "denied")
	})
	t.Run("exchange", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
		ck, loc := e.start(t, "")
		wantFail(t, e, e.callback(t, "code=wrong&state="+loc.Query().Get("state"), ck), "exchange")
		if !strings.Contains(e.logs.String(), "bad_verification_code") {
			t.Fatalf("exchange failure not logged: %s", e.logs.String())
		}
	})
	t.Run("profile", func(t *testing.T) {
		e := newAuthEnv(t, fakeGitHubAPI{err: errors.New("github down")})
		ck, loc := e.start(t, "")
		wantFail(t, e, e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck), "profile")
	})
}

func TestPendingCap(t *testing.T) {
	au := newAuth(AuthConfig{CallbackURL: canonical + "/auth/github/callback"}, nil, nil, zerolog.Nop())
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

func TestWriteGate(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	s := e.signIn(t)
	create := func(origin string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return e.do(t, req{method: "POST", path: "/api/v1/repos", body: `{"url":"https://example.invalid/a/` + fmt.Sprint(time.Now().UnixNano()) + `"}`, origin: origin, cookies: cookies})
	}
	if rec := create(canonical); rec.Code != http.StatusUnauthorized ||
		rec.Body.String() != `{"error":{"code":"unauthorized","message":"sign in with GitHub"}}` {
		t.Fatalf("write with Origin, no session = %d %s", rec.Code, rec.Body.String())
	}
	if rec := create(canonical, &http.Cookie{Name: sessionCookie, Value: "bogus"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("write with a bogus session = %d", rec.Code)
	}
	if rec := create("http://127.0.0.1:9999", s); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port write = %d", rec.Code)
	}
	rec := create(canonical, s)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signed-in write = %d %s", rec.Code, rec.Body.String())
	}
	var repo core.Repo
	_ = json.Unmarshal(rec.Body.Bytes(), &repo)

	card := func(origin string, cookies ...*http.Cookie) core.Card {
		t.Helper()
		rec := e.do(t, req{method: "POST", path: "/api/v1/repos/" + repo.Hash + "/cards", body: `{"type":"task","subject":"x"}`, origin: origin, cookies: cookies})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create card = %d %s", rec.Code, rec.Body.String())
		}
		var c core.Card
		_ = json.Unmarshal(rec.Body.Bytes(), &c)
		return c
	}
	if c := card(canonical, s); c.Activity[0].Actor != (core.Actor{Kind: "human", Name: "octocat"}) {
		t.Fatalf("signed-in actor = %+v", c.Activity[0].Actor)
	}
	if c := card("", s); c.Activity[0].Actor != localActor {
		t.Fatalf("no-Origin actor = %+v", c.Activity[0].Actor)
	}
	if c := card(""); c.Activity[0].Actor != localActor {
		t.Fatalf("curl actor = %+v", c.Activity[0].Actor)
	}
	if rec := e.do(t, req{path: "/api/v1/repos", origin: canonical}); rec.Code != http.StatusOK {
		t.Fatalf("read with Origin, no session = %d", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	s := e.signIn(t)
	if rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: "http://localhost:9999", cookies: []*http.Cookie{s}}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port logout = %d", rec.Code)
	}
	if rec := e.do(t, req{method: "POST", path: "/auth/logout", cookies: []*http.Cookie{s}}); rec.Code != http.StatusForbidden {
		t.Fatalf("logout without Origin = %d", rec.Code)
	}
	if _, err := e.st.Session(context.Background(), s.Value); err != nil {
		t.Fatalf("rejected logout ended the session: %v", err)
	}
	if rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: canonical, body: `{"forget":true}`, cookies: []*http.Cookie{s}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("logout with an unknown field = %d", rec.Code)
	}
	rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: canonical, cookies: []*http.Cookie{s}})
	if c := cookieOf(rec, sessionCookie); rec.Code != http.StatusNoContent || c == nil || c.MaxAge >= 0 {
		t.Fatalf("logout = %d %+v", rec.Code, c)
	}
	if _, err := e.st.Session(context.Background(), s.Value); err == nil {
		t.Fatal("session survived logout")
	}
	if _, err := e.st.SessionToken(context.Background(), e.signIn(t).Value); err != nil {
		t.Fatalf("account forgotten without forgetToken: %v", err)
	}

	s2, s3 := e.signIn(t), e.signIn(t)
	if rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: canonical, body: `{"forgetToken":true}`, cookies: []*http.Cookie{s2}}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout forgetToken = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.st.Session(context.Background(), s3.Value); err == nil {
		t.Fatal("forgetToken kept the account's other sessions")
	}
	if rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: canonical}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout without a session = %d", rec.Code)
	}
}

func TestAuthDisabled(t *testing.T) {
	h := newGuard(t, newTestServer(zerolog.Nop(), apptest.OpenStore(t)), "127.0.0.1:8080")
	e := &authEnv{h: h}
	if body := e.do(t, req{path: "/api/v1/session"}).Body.String(); body != `{"authEnabled":false,"user":null}` {
		t.Fatalf("session = %s", body)
	}
	if rec := e.do(t, req{path: "/auth/github/login"}); rec.Code != http.StatusNotFound {
		t.Fatalf("login with auth disabled = %d", rec.Code)
	}
	if rec := e.do(t, req{method: "POST", path: "/api/v1/repos", origin: canonical, body: `{"url":"https://example.invalid/a/b"}`}); rec.Code != http.StatusCreated {
		t.Fatalf("browser write with auth disabled = %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(t, req{method: "POST", path: "/api/v1/repos", origin: "http://127.0.0.1:9999", body: `{"url":"https://example.invalid/a/c"}`}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port write with auth disabled = %d", rec.Code)
	}
}

func TestAuthIsLocalOnly(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	h, err := remoteGate(e.h, "", false, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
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
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	for _, site := range []string{"cross-site", "same-site"} {
		rec := e.do(t, req{path: "/auth/github/login", header: map[string]string{"Sec-Fetch-Site": site}})
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/#/signin?error=state" || cookieOf(rec, stateCookie) != nil {
			t.Fatalf("login with Sec-Fetch-Site %s = %d %q", site, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, site := range []string{"same-origin", "none"} {
		rec := e.do(t, req{path: "/auth/github/login", header: map[string]string{"Sec-Fetch-Site": site}})
		if rec.Code != http.StatusFound || cookieOf(rec, stateCookie) == nil {
			t.Fatalf("login with Sec-Fetch-Site %s = %d %q", site, rec.Code, rec.Header().Get("Location"))
		}
	}

	cross := map[string]string{"Sec-Fetch-Site": "cross-site"}
	if rec := e.do(t, req{path: "/auth/github/login", host: "localhost:8080", header: cross}); rec.Header().Get("Location") != "/#/signin?error=state" {
		t.Fatalf("cross-site login on localhost = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// hangingUser is a GitHub API whose profile read waits until its context ends.
type hangingUser struct{ fakeGitHubAPI }

func (hangingUser) User(ctx context.Context, _ string) (gitsrc.GitHubUser, error) {
	<-ctx.Done()
	return gitsrc.GitHubUser{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
}

func TestCallbackEndsWhenShutdownStarts(t *testing.T) {
	e := newAuthEnv(t, hangingUser{})
	ck, loc := e.start(t, "")
	stop, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	rec := e.do(t, req{path: "/auth/github/callback?code=" + testCode + "&state=" + loc.Query().Get("state"),
		cookies: []*http.Cookie{ck}, ctx: context.WithValue(context.Background(), stopKey{}, stop)})
	if time.Since(start) > 5*time.Second || rec.Header().Get("Location") != "/#/signin?error=profile" {
		t.Fatalf("callback after shutdown = %d %q in %v", rec.Code, rec.Header().Get("Location"), time.Since(start))
	}
}

func TestServiceSignInOwner(t *testing.T) {
	e := newServiceAuthEnv(t, fakeGitHubAPI{user: octocat, emails: ownerEmails})
	ck, loc := e.start(t, "#/board")
	if !ck.Secure {
		t.Fatalf("state cookie behind a trusted https proxy = %+v, want Secure", ck)
	}
	rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
	s := cookieOf(rec, sessionCookie)
	if rec.Code != http.StatusFound || s == nil || !s.Secure || !s.HttpOnly {
		t.Fatalf("owner callback = %d %+v", rec.Code, s)
	}
	if body := e.do(t, req{path: "/api/v1/session", cookies: []*http.Cookie{s}}).Body.String(); !strings.Contains(body, `"login":"octocat"`) {
		t.Fatalf("owner session = %s", body)
	}
	if rec := e.do(t, req{path: "/api/v1/repos", cookies: []*http.Cookie{s}}); rec.Code != http.StatusOK {
		t.Fatalf("owner /api/v1/repos = %d", rec.Code)
	}
	login := "octocat"
	if _, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login}); err != nil {
		t.Fatalf("owner account not stored: %v", err)
	}
}

func TestServiceSignInNeedsVerifiedOwnerEmail(t *testing.T) {
	for name, tc := range map[string]struct {
		user   gitsrc.GitHubUser
		emails []gitsrc.GitHubEmail
	}{
		"owner's old login, email gone": {octocat, []gitsrc.GitHubEmail{{Email: "octo@users.noreply.github.com", Verified: true}}},
		"owner email unverified":        {gitsrc.GitHubUser{ID: 66, Login: "mallory"}, []gitsrc.GitHubEmail{{Email: "owner@example.com"}}},
		"no emails":                     {gitsrc.GitHubUser{ID: 66, Login: "mallory"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newServiceAuthEnv(t, fakeGitHubAPI{user: tc.user, emails: tc.emails})
			ck, loc := e.start(t, "#/board")
			rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
			if rec.Code != http.StatusForbidden || cookieOf(rec, sessionCookie) != nil {
				t.Fatalf("callback = %d %v, want 403 without a session", rec.Code, rec.Header())
			}
			login := tc.user.Login
			if _, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/a", TokenLogin: &login}); err == nil {
				t.Fatal("the refused login's account and token were stored")
			}
			if !strings.Contains(e.logs.String(), `"reason":"member"`) || strings.Contains(e.logs.String(), apptest.AccessToken) {
				t.Fatalf("logs = %s", e.logs.String())
			}
		})
	}
}

func TestServiceSignInEmailReadFails(t *testing.T) {
	e := newServiceAuthEnv(t, emailsDown{fakeGitHubAPI{user: octocat}})
	ck, loc := e.start(t, "#/board")
	rec := e.callback(t, "code="+testCode+"&state="+loc.Query().Get("state"), ck)
	if rec.Header().Get("Location") != "/#/signin?error=profile" || cookieOf(rec, sessionCookie) != nil {
		t.Fatalf("callback = %d %q, want the profile error without a session", rec.Code, rec.Header().Get("Location"))
	}
}

// emailsDown is a GitHub API whose email read fails.
type emailsDown struct{ fakeGitHubAPI }

func (emailsDown) UserEmails(context.Context, string) ([]gitsrc.GitHubEmail, error) {
	return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
}

func TestServiceRefusesSessionsNotAdmittedByEmail(t *testing.T) {
	e := newServiceAuthEnv(t, fakeGitHubAPI{user: octocat, emails: ownerEmails})
	ctx := context.Background()
	for name, a := range map[string]core.GitHubAccount{
		"standalone session of the owner's login": {UserID: ghID("octocat"), Login: "octocat", Name: "Octo", Token: "gho_old"},
		"standalone session of another login":     {UserID: ghID("mallory"), Login: "mallory", Name: "Mallory", Token: "gho_old"},
		"session admitted under a former owner":   {UserID: ghID("octocat"), Login: "octocat", Name: "Octo", Token: "gho_old", OwnerEmail: "former@example.com"},
	} {
		v, err := e.st.SignIn(ctx, a, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		old := []*http.Cookie{{Name: sessionCookie, Value: v}}
		if body := e.do(t, req{path: "/api/v1/session", cookies: old}).Body.String(); !strings.Contains(body, `"user":null`) {
			t.Errorf("%s: session = %s, want signed out", name, body)
		}
		for _, r := range []req{
			{path: "/api/v1/repos"},
			{method: "POST", path: "/api/v1/repos", origin: svcPublic, body: `{"url":"https://example.invalid/a/b"}`},
			{method: "POST", path: "/mcp", body: `{}`},
		} {
			r.cookies = old
			if rec := e.do(t, r); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s: %s %s = %d, want 401", name, r.method, r.path, rec.Code)
			}
		}
	}
}

func TestServiceSecureOnlyBehindTrustedProxy(t *testing.T) {
	e := newServiceAuthEnv(t, fakeGitHubAPI{user: octocat, emails: ownerEmails})
	for _, tt := range []struct {
		name, remote string
		header       map[string]string
		secure       bool
	}{
		{"trusted proxy over https", svcProxy, map[string]string{"X-Forwarded-Proto": "https"}, true},
		{"trusted proxy over http", svcProxy, map[string]string{"X-Forwarded-Proto": "http"}, false},
		{"untrusted peer claiming https", svcRemote, map[string]string{"X-Forwarded-Proto": "https"}, false},
	} {
		rec := e.do(t, req{method: "POST", path: "/auth/logout", origin: svcPublic, remote: tt.remote, header: tt.header})
		if c := cookieOf(rec, sessionCookie); rec.Code != http.StatusNoContent || c == nil || c.Secure != tt.secure {
			t.Errorf("%s: logout = %d %+v, want Secure %v", tt.name, rec.Code, c, tt.secure)
		}
	}

	e.header = nil
	rec := e.do(t, req{path: "/auth/github/login?next=%23%2Fboard", remote: svcRemote, header: map[string]string{"X-Forwarded-Proto": "https"}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != svcPublic+"/#/signin?next=%23%2Fboard" || cookieOf(rec, stateCookie) != nil {
		t.Fatalf("login from an untrusted peer = %d %q, want the public origin's sign-in page", rec.Code, rec.Header().Get("Location"))
	}
}

// A sign-in renews the account's stored token and re-reads, at once, every repository that
// borrows it; repositories with their own token or another account's are left alone.
func TestSignInRereadsBorrowingRepos(t *testing.T) {
	rd := apptest.NewReader()
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat}, WithReader(rd))
	ctx := context.Background()
	const oldToken = "gho_revokedtoken000"
	for _, login := range []string{"octocat", "hubot"} {
		if _, err := e.st.SignIn(ctx, core.GitHubAccount{UserID: ghID(login), Login: login, Token: oldToken}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	create := func(url string, in core.NewRepo) core.Repo {
		in.URL = url
		r, err := e.st.CreateRepo(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.SetRepoRead(ctx, r.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "repository unreadable: auth"}); err != nil {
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
	body := e.do(t, req{path: "/api/v1/repos"}).Body.String()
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

	e.signIn(t)
	if tok, err := e.st.RepoToken(ctx, borrowed.Hash); err != nil || tok != apptest.AccessToken {
		t.Fatalf("borrowed token = %q, %v; want the new sign-in's", tok, err)
	}
	read := func(hash string) core.Repo {
		repos, err := e.st.ListRepos(ctx)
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
	waitUntil(t, "the borrowing repo readable again", func() bool { return read(borrowed.Hash).ReadStatus == core.ReadOK })
	if r := read(borrowed.Hash); r.LastCheckAt == nil || r.NextCheckAt == nil {
		t.Fatalf("merge check not rescheduled: %+v", r)
	}
	waitUntil(t, "the new read error", func() bool {
		r := read(gone.Hash)
		return r.LastReadError != nil && *r.LastReadError == "repository unreadable: not_found"
	})
	for _, src := range rd.Probed() {
		if src.URL == "https://github.com/cmj/c" || src.URL == "https://github.com/cmj/d" {
			t.Fatalf("re-read a repo that does not borrow octocat's token: %s", src.URL)
		}
		if src.Token != apptest.AccessToken {
			t.Fatalf("re-read with token %q, want the new one", src.Token)
		}
	}
	if r := read(other.Hash); r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("another account's repo = %s", r.ReadStatus)
	}
	for _, s := range []string{apptest.AccessToken, oldToken, own} {
		if strings.Contains(e.logs.String(), s) {
			t.Fatalf("logs leak a token: %s", e.logs.String())
		}
	}
	if !strings.Contains(e.logs.String(), "re-reading repositories with the new sign-in token") {
		t.Fatalf("no re-read log: %s", e.logs.String())
	}
}

// A sign-in whose answer carries an expiring token stores its refresh token and both expiries,
// sealed; none of it reaches a response or the log.
func TestSignInStoresRefreshToken(t *testing.T) {
	e := newAuthEnv(t, fakeGitHubAPI{user: octocat})
	e.oauth.grant = `,"expires_in":28800,"refresh_token":"ghr_signin123","refresh_token_expires_in":15897600`
	s := e.signIn(t)
	g, err := e.st.AccountGrant(context.Background(), "octocat")
	if err != nil || g.Token != apptest.AccessToken || g.RefreshToken != "ghr_signin123" {
		t.Fatalf("grant = %q/%q, %v", g.Token, g.RefreshToken, err)
	}
	if d := time.Until(g.TokenExpiry); d < 7*time.Hour || d > 9*time.Hour {
		t.Fatalf("token expiry in %v", d)
	}
	if d := time.Until(g.RefreshExpiry); d < 180*24*time.Hour || d > 185*24*time.Hour {
		t.Fatalf("refresh expiry in %v", d)
	}
	body := e.do(t, req{path: "/api/v1/session", cookies: []*http.Cookie{s}}).Body.String()
	for _, secret := range []string{apptest.AccessToken, "ghr_signin123"} {
		if strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
			t.Fatalf("%s leaks: %s / %s", secret, body, e.logs.String())
		}
	}
}
