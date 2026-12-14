package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

const (
	svcToken  = "service-token-0123456789abcdefghijklmnop"
	svcPublic = "https://cards.example.com"
	svcHost   = "cards.example.com"
	svcOwner  = "Owner@Example.com"
	svcRemote = "203.0.113.9:4321"
)

type svcEnv struct {
	h      http.Handler // New's handler, without the Run wrappers
	st     store.Store
	logs   *apptest.LogBuf
	repo   string
	owner  *http.Cookie
	other  *http.Cookie
	listen string
}

// newSvcEnv serves New in service mode with owner svcOwner (signed in as octocat) behind serviceGate and hostGuard on listen.
func newSvcEnv(t *testing.T) *svcEnv {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box))
	ctx := context.Background()
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/cmj/cardout"})
	if err != nil {
		t.Fatal(err)
	}
	session := func(login, ownerEmail string) *http.Cookie {
		v, err := st.SignIn(ctx, core.GitHubAccount{UserID: ghID(login), Login: login, Name: login, Token: "gho_" + login, OwnerEmail: ownerEmail}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: v}
	}
	logs := &apptest.LogBuf{}
	h := newTestServer(zerolog.New(logs).Level(zerolog.DebugLevel), st,
		WithGitHubAPI(fakeGitHubAPI{user: octocat}),
		WithAuth(AuthConfig{
			ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: svcPublic + "/auth/github/callback",
			Endpoint: oauth2.Endpoint{AuthURL: "http://127.0.0.1:1/authorize", TokenURL: "http://127.0.0.1:1/token"},
		}),
		WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, Owner: svcOwner}),
	)
	return &svcEnv{h: h, st: st, logs: logs, repo: repo.Hash, owner: session("octocat", "owner@example.com"), other: session("mallory", ""), listen: "0.0.0.0:8080"}
}

func (e *svcEnv) wrapped(t *testing.T, listen string) http.Handler {
	t.Helper()
	g, err := hostGuard(serviceGate(e.h), listen, svcPublic, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

type svcClient struct {
	name   string
	remote string
	host   string
	header map[string]string
	cookie *http.Cookie
	authed bool
	bad    bool
}

func (e *svcEnv) clients() []svcClient {
	return []svcClient{
		{name: "loopback", remote: "127.0.0.1:5555", host: "127.0.0.1:8080"},
		{name: "loopback+forwarded", remote: "127.0.0.1:5555", host: svcHost, header: map[string]string{"X-Forwarded-For": "198.51.100.7", "X-Forwarded-Proto": "https"}},
		{name: "remote", remote: svcRemote, host: svcHost},
		{name: "remote+bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + svcToken}, authed: true},
		{name: "remote+bad bearer", remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer wrong"}, bad: true},
		{name: "remote+owner cookie", remote: svcRemote, host: svcHost, header: map[string]string{"Origin": svcPublic}, cookie: e.owner, authed: true},
		{name: "remote+cookie without Origin", remote: svcRemote, host: svcHost, cookie: e.owner, authed: true},
	}
}

func (e *svcEnv) do(t *testing.T, h http.Handler, cl svcClient, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = cl.remote
	req.Host = cl.host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range cl.header {
		req.Header.Set(k, v)
	}
	if cl.cookie != nil {
		req.AddCookie(cl.cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestServiceGateRoutes(t *testing.T) {
	e := newSvcEnv(t)
	h := e.wrapped(t, e.listen)
	type route struct {
		method, path, body string
		kind               string // open, api, protected, other
		authed             int    // status once authenticated
	}
	routes := []route{
		{"GET", "/healthz", "", "open", 200},
		{"HEAD", "/readyz", "", "open", 200},
		{"GET", "/robots.txt", "", "open", 200},
		{"GET", "/sitemap.xml", "", "open", 200},
		{"GET", "/", "", "open", 200},
		{"GET", "/api/v1/session", "", "open", 200},
		{"GET", "/auth/github/login", "", "open", http.StatusFound},
		{"GET", "/api/version", "", "api", 200},
		{"GET", "/api/v1/repos", "", "api", 200},
		{"GET", "/api/v1/overview", "", "api", 200},
		{"POST", "/api/v1/repos/" + e.repo + "/cards", `{"type":"task","subject":"x"}`, "api", 201},
		{"POST", "/mcp", initBody, "protected", 200},
		{"GET", "/skill/", "", "protected", 200},
		{"GET", "/skill/claude/", "", "protected", 200},
		{"GET", "/skill/claude/SKILL.md", "", "protected", 200},
		{"GET", "/skill/cardout/SKILL.md", "", "protected", 200},
		{"GET", "/metrics", "", "protected", 200},
		{"GET", "/nope", "", "other", 404},
		{"POST", "/robots.txt", "", "other", 404},
	}
	for _, cl := range e.clients() {
		for _, rt := range routes {
			rec := e.do(t, h, cl, rt.method, rt.path, rt.body)
			want := map[string]int{"open": rt.authed, "api": 401, "protected": 401, "other": 404}[rt.kind]
			switch {
			case cl.bad && (rt.kind != "open" || isAPIPath(rt.path)):
				want = 401
			case cl.authed:
				want = rt.authed
			}
			if rec.Code != want {
				t.Errorf("%s %s %s = %d, want %d (%s)", cl.name, rt.method, rt.path, rec.Code, want, rec.Body.String())
				continue
			}
			if want != 401 {
				continue
			}
			wantChallenge := `Bearer resource_metadata="http://` + cl.host + `/.well-known/oauth-protected-resource"`
			if cl.bad {
				wantChallenge += `, error="invalid_token"`
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != wantChallenge {
				t.Errorf("%s %s %s WWW-Authenticate = %q, want %q", cl.name, rt.method, rt.path, got, wantChallenge)
			}
			if isAPIPath(rt.path) {
				var body struct{ Error struct{ Code string } }
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "unauthorized" {
					t.Errorf("%s %s %s body = %s, want unauthorized JSON", cl.name, rt.method, rt.path, rec.Body.String())
				}
			}
		}
	}
}

func TestServiceWritesRecordOwner(t *testing.T) {
	e := newSvcEnv(t)
	h := e.wrapped(t, e.listen)
	for _, cl := range e.clients() {
		if !cl.authed {
			continue
		}
		rec := e.do(t, h, cl, "POST", "/api/v1/repos/"+e.repo+"/cards", `{"type":"task","subject":"`+cl.name+`"}`)
		var card core.Card
		if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 {
			t.Fatalf("%s create = %d %s", cl.name, rec.Code, rec.Body.String())
		}
		if got := card.Activity[0].Actor; got != (core.Actor{Kind: "human", Name: "octocat"}) {
			t.Errorf("%s actor = %+v, want human octocat (the owner's login)", cl.name, got)
		}
	}
	logs := e.logs.String()
	for _, want := range []string{`"cred":"bearer"`, `"cred":"session"`, `"message":"authenticated request"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %s: %s", want, logs)
		}
	}
}

func TestServiceBearerWithoutOwner(t *testing.T) {
	st := apptest.OpenStore(t)
	repo, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/cardout"})
	if err != nil {
		t.Fatal(err)
	}
	h := newTestServer(zerolog.Nop(), st, WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}))
	req := httptest.NewRequest("POST", "/api/v1/repos/"+repo.Hash+"/cards", strings.NewReader(`{"type":"task","subject":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+svcToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var card core.Card
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 ||
		card.Activity[0].Actor != (core.Actor{Kind: "human", Name: "owner"}) {
		t.Fatalf("create = %d %s, want actor owner", rec.Code, rec.Body.String())
	}
}

func TestServiceRefusesOtherLogins(t *testing.T) {
	e := newSvcEnv(t)
	h := e.wrapped(t, e.listen)
	cl := svcClient{name: "remote+other cookie", remote: svcRemote, host: svcHost, cookie: e.other, header: map[string]string{"Origin": svcPublic}}
	if rec := e.do(t, h, cl, "GET", "/api/v1/repos", ""); rec.Code != 401 {
		t.Errorf("other login /api/v1/repos = %d, want 401", rec.Code)
	}
	rec := e.do(t, h, cl, "GET", "/api/v1/session", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"user":null`) {
		t.Errorf("other login session = %d %s, want signed out", rec.Code, rec.Body.String())
	}
	cl.cookie = e.owner
	rec = e.do(t, h, cl, "GET", "/api/v1/session", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"login":"octocat"`) {
		t.Errorf("owner session = %d %s", rec.Code, rec.Body.String())
	}
	cl.header = map[string]string{"Origin": "https://evil.example"}
	if rec := e.do(t, h, cl, "GET", "/api/v1/repos", ""); rec.Code != http.StatusForbidden {
		t.Errorf("owner cookie with foreign Origin = %d, want 403", rec.Code)
	}
}

// bearerTransport adds the service token to every request.
type bearerTransport struct{}

func (bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+svcToken)
	return http.DefaultTransport.RoundTrip(r)
}

func TestServiceStreamsOutliveGateDeadline(t *testing.T) {
	old := gateWriteTimeout
	gateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { gateWriteTimeout = old })
	e := newSvcEnv(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)
	c := &http.Client{Transport: bearerTransport{}}

	resp, err := c.Get(srv.URL + "/api/v1/repos/" + e.repo + "/events")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("events = %v %v", resp, err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		r := bufio.NewReader(resp.Body)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			lines <- line
		}
	}()
	_, mcpStream := openSSE(t, c, srv.URL)
	defer mcpStream.Body.Close()
	mcpDone := make(chan struct{})
	go func() {
		defer close(mcpDone)
		_, _ = bufio.NewReader(mcpStream.Body).ReadString(0)
	}()

	time.Sleep(4 * gateWriteTimeout)
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/repos/"+e.repo+"/cards", strings.NewReader(`{"type":"task","subject":"late"}`))
	req.Header.Set("Content-Type", "application/json")
	if r, err := c.Do(req); err != nil || r.StatusCode != 201 {
		t.Fatalf("create = %v %v", r, err)
	} else {
		r.Body.Close()
	}
	deadline := time.After(5 * time.Second)
	for got := false; !got; {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("event stream closed before the change arrived")
			}
			got = strings.HasPrefix(line, "event: ") && line != "event: ready\n"
		case <-deadline:
			t.Fatal("no change event past the gate deadline")
		}
	}
	select {
	case <-mcpDone:
		t.Fatal("MCP GET stream closed past the gate deadline")
	default:
	}
}

func TestServiceGateDeadlineOnSEO(t *testing.T) {
	old := gateWriteTimeout
	gateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { gateWriteTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Write([]byte("late"))
	})
	srv := httptest.NewServer(serviceGate(slow))
	t.Cleanup(srv.Close)
	get := func(path string) error {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		_, err = bufio.NewReader(res.Body).ReadString(0)
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := get("/robots.txt"); err == nil {
		t.Error("slow /robots.txt finished, want write deadline error")
	}
	if err := get("/api/v1/repos"); err != nil {
		t.Errorf("slow /api/v1/repos = %v, want no deadline", err)
	}
}

func TestServiceTrustedProxyScheme(t *testing.T) {
	s := &service{cfg: ServiceConfig{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("127.0.0.1/32")}}}
	for _, tt := range []struct {
		remote, proto, want string
	}{
		{"10.1.2.3:5000", "https", "https"},
		{"127.0.0.1:5000", "HTTPS", "https"},
		{"[::ffff:10.1.2.3]:5000", "https", "https"},
		{"10.1.2.3:5000", "", "http"},
		{"203.0.113.9:5000", "https", "http"},
		{"[::1]:5000", "https", "http"},
		{"garbage", "https", "http"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tt.remote
		if tt.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tt.proto)
		}
		if got := s.scheme(r); got != tt.want {
			t.Errorf("scheme(%s, %q) = %s, want %s", tt.remote, tt.proto, got, tt.want)
		}
	}
}

func TestRunServiceMode(t *testing.T) {
	h := newTestServer(zerolog.Nop(), apptest.OpenStore(t))
	if err := Run(context.Background(), "0.0.0.0:0", h, zerolog.Nop(), WithService(ServiceConfig{Token: svcToken})); err == nil {
		t.Error("Run in service mode without a public URL = nil, want error")
	}
	sink := logSink{make(chan string, 1), make(chan string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "0.0.0.0:0", h, zerolog.New(sink), WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}))
	}()
	select {
	case <-sink.addrs:
	case err := <-done:
		t.Fatalf("Run returned %v, want listening", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
}

// countingStore counts session lookups.
type countingStore struct {
	store.Store
	sessions *atomic.Int32
}

func (s countingStore) Session(ctx context.Context, cookie string) (core.Session, error) {
	s.sessions.Add(1)
	return s.Store.Session(ctx, cookie)
}

func TestServiceOpenPagesSkipSessionLookup(t *testing.T) {
	st := countingStore{apptest.OpenStore(t), &atomic.Int32{}}
	h := newTestServer(zerolog.Nop(), st,
		WithAuth(AuthConfig{ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: svcPublic + "/auth/github/callback"}),
		WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken, Owner: svcOwner}))
	cl := svcClient{remote: svcRemote, host: svcHost, cookie: &http.Cookie{Name: sessionCookie, Value: "stale"}}
	e := &svcEnv{}
	for _, p := range []string{"/", "/index.html", "/robots.txt", "/sitemap.xml", "/r/ABCDEF12", "/w/default/r/ABCDEF12", "/healthz", "/readyz", "/auth/github/login"} {
		e.do(t, h, cl, "GET", p, "")
	}
	if n := st.sessions.Load(); n != 0 {
		t.Fatalf("open pages made %d session lookups, want 0", n)
	}
	e.do(t, h, cl, "GET", "/api/v1/repos", "")
	if n := st.sessions.Load(); n == 0 {
		t.Fatal("an API request made no session lookup")
	}
}

func TestServiceBearerActsAsOwnerBeforeSignIn(t *testing.T) {
	st := apptest.OpenStore(t)
	repo, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/cardout"})
	if err != nil {
		t.Fatal(err)
	}
	h := newTestServer(zerolog.Nop(), st,
		WithAuth(AuthConfig{ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: svcPublic + "/auth/github/callback"}),
		WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken, Owner: svcOwner}))
	cl := svcClient{remote: svcRemote, host: svcHost, header: map[string]string{"Authorization": "Bearer " + svcToken}}
	rec := (&svcEnv{}).do(t, h, cl, "POST", "/api/v1/repos/"+repo.Hash+"/cards", `{"type":"task","subject":"x"}`)
	var card core.Card
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 ||
		card.Activity[0].Actor != (core.Actor{Kind: "human", Name: "owner"}) {
		t.Fatalf("create = %d %s, want actor owner (never the owner email)", rec.Code, rec.Body.String())
	}
}

func TestServiceHSTS(t *testing.T) {
	h := newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}))
	https := map[string]string{"X-Forwarded-Proto": "https"}
	for _, tt := range []struct {
		name string
		cl   svcClient
		tls  bool
		want bool
	}{
		{"trusted proxy over https", svcClient{remote: svcProxy, header: https}, false, true},
		{"TLS", svcClient{remote: svcRemote}, true, true},
		{"trusted proxy over http", svcClient{remote: svcProxy, header: map[string]string{"X-Forwarded-Proto": "http"}}, false, false},
		{"untrusted peer claiming https", svcClient{remote: svcRemote, header: https}, false, false},
	} {
		for _, p := range []string{"/healthz", "/api/v1/repos", "/nope"} {
			req := httptest.NewRequest("GET", p, nil)
			req.RemoteAddr, req.Host = tt.cl.remote, svcHost
			for k, v := range tt.cl.header {
				req.Header.Set(k, v)
			}
			if tt.tls {
				req.TLS = &tls.ConnectionState{}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got := rec.Header().Get("Strict-Transport-Security"); (got == "max-age=31536000") != tt.want || (!tt.want && got != "") {
				t.Errorf("%s %s: HSTS = %q, want set %v", tt.name, p, got, tt.want)
			}
		}
	}
}

func TestServiceLogsRefusedCredentials(t *testing.T) {
	logs := &apptest.LogBuf{}
	h := newTestServer(zerolog.New(logs), apptest.OpenStore(t), WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}))
	e := &svcEnv{}
	const presented = "Bearer presented-secret-value"
	ff := "198.51.100.7"
	for _, tt := range []struct {
		name   string
		cl     svcClient
		path   string
		reason string
		ff     bool
	}{
		{"missing from an untrusted peer", svcClient{remote: svcRemote, host: svcHost, header: map[string]string{"X-Forwarded-For": ff}}, "/api/v1/repos", "missing", false},
		{"bad bearer through a trusted proxy", svcClient{remote: svcProxy, host: svcHost, header: map[string]string{"X-Forwarded-For": ff, "Authorization": presented}}, "/mcp", "bad_bearer", true},
	} {
		*logs = apptest.LogBuf{}
		if rec := e.do(t, h, tt.cl, "GET", tt.path, ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d, want 401", tt.name, rec.Code)
		}
		var line map[string]any
		for l := range strings.SplitSeq(logs.String(), "\n") {
			if strings.Contains(l, "unauthenticated request refused") {
				if err := json.Unmarshal([]byte(l), &line); err != nil {
					t.Fatal(err)
				}
			}
		}
		if line["level"] != "warn" || line["reason"] != tt.reason || line["path"] != tt.path {
			t.Errorf("%s: log = %v", tt.name, line)
		}
		if _, has := line["forwarded_for"]; has != tt.ff || (tt.ff && line["forwarded_for"] != ff) {
			t.Errorf("%s: forwarded_for in %v, want present %v", tt.name, line, tt.ff)
		}
		if strings.Contains(logs.String(), "presented-secret-value") {
			t.Errorf("%s: the presented token was logged: %s", tt.name, logs.String())
		}
	}
}

func TestServiceBoardFilesOpen(t *testing.T) {
	h := newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}))
	cl := svcClient{remote: svcRemote, host: svcHost}
	e := &svcEnv{}
	for p, want := range map[string]int{
		"/": 200, "/index.html": 301, "/app.js": 200, "/css/tokens.css": 200, "/logo.svg": 200, "/js/lib/api.js": 200,
		"/api/v1/repos": 401, "/metrics": 401, "/skill/": 401, "/skill/claude/": 401, "/skill/claude/VERSION": 401, "/nope.js": 404, "/js": 404, "/js/": 404, "/static/app.js": 404,
	} {
		if rec := e.do(t, h, cl, "GET", p, ""); rec.Code != want {
			t.Errorf("signed-out GET %s = %d, want %d", p, rec.Code, want)
		}
	}
	for _, p := range []string{"/js/../api/v1/repos", "/%2e%2e/", "/%2e%2e/api/v1/repos", "//app.js", "/js/lib/./api.js", "/js/%2e%2e/api/v1/repos"} {
		if rec := e.do(t, h, cl, "GET", p, ""); rec.Code != 401 && rec.Code != 404 {
			t.Errorf("signed-out GET %s = %d, want 401 or 404", p, rec.Code)
		}
	}
	if rec := e.do(t, h, cl, "POST", "/app.js", ""); rec.Code != 404 {
		t.Errorf("signed-out POST /app.js = %d, want 404", rec.Code)
	}
}
