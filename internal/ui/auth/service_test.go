package auth_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// clients are the places a service-mode request comes from, with and without a credential.
func clients(e *uitest.Svc) []uitest.SvcClient {
	return []uitest.SvcClient{
		{Name: "loopback", Remote: "127.0.0.1:5555", Host: "127.0.0.1:8080"},
		{Name: "loopback+forwarded", Remote: "127.0.0.1:5555", Host: uitest.SvcHost, Header: map[string]string{"X-Forwarded-For": "198.51.100.7", "X-Forwarded-Proto": "https"}},
		{Name: "remote", Remote: uitest.SvcRemote, Host: uitest.SvcHost},
		{Name: "remote+bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + uitest.SvcToken}, Authed: true},
		{Name: "remote+bad bearer", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer wrong"}, Bad: true},
		{Name: "remote+owner cookie", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Origin": uitest.SvcPublic}, Cookie: e.Owner, Authed: true},
		{Name: "remote+cookie without Origin", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Owner, Authed: true},
	}
}

func TestServiceGateRoutes(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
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
		{"POST", "/api/v1/repos/" + e.Repo + "/cards", `{"type":"task","subject":"x"}`, "api", 201},
		{"POST", "/mcp", uitest.InitBody, "protected", 200},
		{"GET", "/skill/", "", "protected", 200},
		{"GET", "/skill/claude/", "", "protected", 200},
		{"GET", "/skill/claude/SKILL.md", "", "protected", 200},
		{"GET", "/skill/cardout/SKILL.md", "", "protected", 200},
		{"GET", "/metrics", "", "protected", 200},
		{"GET", "/nope", "", "other", 404},
		{"POST", "/robots.txt", "", "other", 404},
	}
	for _, cl := range clients(e) {
		for _, rt := range routes {
			rec := e.Do(t, h, cl, rt.method, rt.path, rt.body)
			want := map[string]int{"open": rt.authed, "api": 401, "protected": 401, "other": 404}[rt.kind]
			switch {
			case cl.Bad && (rt.kind != "open" || surface.IsAPI(rt.path)):
				want = 401
			case cl.Authed:
				want = rt.authed
			}
			if rec.Code != want {
				t.Errorf("%s %s %s = %d, want %d (%s)", cl.Name, rt.method, rt.path, rec.Code, want, rec.Body.String())
				continue
			}
			if want != 401 {
				continue
			}
			wantChallenge := `Bearer resource_metadata="http://` + cl.Host + `/.well-known/oauth-protected-resource"`
			if cl.Bad {
				wantChallenge += `, error="invalid_token"`
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != wantChallenge {
				t.Errorf("%s %s %s WWW-Authenticate = %q, want %q", cl.Name, rt.method, rt.path, got, wantChallenge)
			}
			if surface.IsAPI(rt.path) {
				var body struct{ Error struct{ Code string } }
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "unauthorized" {
					t.Errorf("%s %s %s body = %s, want unauthorized JSON", cl.Name, rt.method, rt.path, rec.Body.String())
				}
			}
		}
	}
}

func TestServiceWritesRecordOwner(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	for _, cl := range clients(e) {
		if !cl.Authed {
			continue
		}
		rec := e.Do(t, h, cl, "POST", "/api/v1/repos/"+e.Repo+"/cards", `{"type":"task","subject":"`+cl.Name+`"}`)
		var card core.Card
		if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 {
			t.Fatalf("%s create = %d %s", cl.Name, rec.Code, rec.Body.String())
		}
		if got := card.Activity[0].Actor; got != (core.Actor{Kind: "human", Name: "octocat"}) {
			t.Errorf("%s actor = %+v, want human uitest.Octocat (the owner's login)", cl.Name, got)
		}
	}
	logs := e.Logs.String()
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
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}))
	req := httptest.NewRequest("POST", "/api/v1/repos/"+repo.Hash+"/cards", strings.NewReader(`{"type":"task","subject":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+uitest.SvcToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var card core.Card
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 ||
		card.Activity[0].Actor != (core.Actor{Kind: "human", Name: "owner"}) {
		t.Fatalf("create = %d %s, want actor owner", rec.Code, rec.Body.String())
	}
}

func TestServiceRefusesOtherLogins(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	cl := uitest.SvcClient{Name: "remote+other cookie", Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: e.Other, Header: map[string]string{"Origin": uitest.SvcPublic}}
	if rec := e.Do(t, h, cl, "GET", "/api/v1/repos", ""); rec.Code != 401 {
		t.Errorf("other login /api/v1/repos = %d, want 401", rec.Code)
	}
	rec := e.Do(t, h, cl, "GET", "/api/v1/session", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"user":null`) {
		t.Errorf("other login session = %d %s, want signed out", rec.Code, rec.Body.String())
	}
	cl.Cookie = e.Owner
	rec = e.Do(t, h, cl, "GET", "/api/v1/session", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"login":"octocat"`) {
		t.Errorf("owner session = %d %s", rec.Code, rec.Body.String())
	}
	cl.Header = map[string]string{"Origin": "https://evil.example"}
	if rec := e.Do(t, h, cl, "GET", "/api/v1/repos", ""); rec.Code != http.StatusForbidden {
		t.Errorf("owner cookie with foreign Origin = %d, want 403", rec.Code)
	}
}

func TestServiceTrustedProxyScheme(t *testing.T) {
	s := auth.NewService(auth.ServiceConfig{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("127.0.0.1/32")}}, nil, nil, nil, zerolog.Nop())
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
		if got := s.Scheme(r); got != tt.want {
			t.Errorf("scheme(%s, %q) = %s, want %s", tt.remote, tt.proto, got, tt.want)
		}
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
	h := uitest.NewServer(zerolog.Nop(), st,
		server.WithAuth(auth.Config{ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: uitest.SvcPublic + "/auth/github/callback"}),
		server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, Owner: uitest.SvcOwner}))
	cl := uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Cookie: &http.Cookie{Name: auth.SessionCookie, Value: "stale"}}
	e := &uitest.Svc{}
	for _, p := range []string{"/", "/index.html", "/robots.txt", "/sitemap.xml", "/r/ABCDEF12", "/w/default/r/ABCDEF12", "/healthz", "/readyz", "/auth/github/login"} {
		e.Do(t, h, cl, "GET", p, "")
	}
	if n := st.sessions.Load(); n != 0 {
		t.Fatalf("open pages made %d session lookups, want 0", n)
	}
	e.Do(t, h, cl, "GET", "/api/v1/repos", "")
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
	h := uitest.NewServer(zerolog.Nop(), st,
		server.WithAuth(auth.Config{ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: uitest.SvcPublic + "/auth/github/callback"}),
		server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, Owner: uitest.SvcOwner}))
	cl := uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"Authorization": "Bearer " + uitest.SvcToken}}
	rec := (&uitest.Svc{}).Do(t, h, cl, "POST", "/api/v1/repos/"+repo.Hash+"/cards", `{"type":"task","subject":"x"}`)
	var card core.Card
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 201 || len(card.Activity) == 0 ||
		card.Activity[0].Actor != (core.Actor{Kind: "human", Name: "owner"}) {
		t.Fatalf("create = %d %s, want actor owner (never the owner email)", rec.Code, rec.Body.String())
	}
}

func TestServiceHSTS(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithPublicURL(uitest.SvcPublic),
		server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}))
	https := map[string]string{"X-Forwarded-Proto": "https"}
	for _, tt := range []struct {
		name string
		cl   uitest.SvcClient
		tls  bool
		want bool
	}{
		{"trusted proxy over https", uitest.SvcClient{Remote: uitest.SvcProxy, Header: https}, false, true},
		{"TLS", uitest.SvcClient{Remote: uitest.SvcRemote}, true, true},
		{"trusted proxy over http", uitest.SvcClient{Remote: uitest.SvcProxy, Header: map[string]string{"X-Forwarded-Proto": "http"}}, false, false},
		{"untrusted peer claiming https", uitest.SvcClient{Remote: uitest.SvcRemote, Header: https}, false, false},
	} {
		for _, p := range []string{"/healthz", "/api/v1/repos", "/nope"} {
			req := httptest.NewRequest("GET", p, nil)
			req.RemoteAddr, req.Host = tt.cl.Remote, uitest.SvcHost
			for k, v := range tt.cl.Header {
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
	h := uitest.NewServer(zerolog.New(logs), apptest.OpenStore(t), server.WithPublicURL(uitest.SvcPublic),
		server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}))
	e := &uitest.Svc{}
	const presented = "Bearer presented-secret-value"
	ff := "198.51.100.7"
	for _, tt := range []struct {
		name   string
		cl     uitest.SvcClient
		path   string
		reason string
		ff     bool
	}{
		{"missing from an untrusted peer", uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost, Header: map[string]string{"X-Forwarded-For": ff}}, "/api/v1/repos", "missing", false},
		{"bad bearer through a trusted proxy", uitest.SvcClient{Remote: uitest.SvcProxy, Host: uitest.SvcHost, Header: map[string]string{"X-Forwarded-For": ff, "Authorization": presented}}, "/mcp", "bad_bearer", true},
	} {
		*logs = apptest.LogBuf{}
		if rec := e.Do(t, h, tt.cl, "GET", tt.path, ""); rec.Code != http.StatusUnauthorized {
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
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}))
	cl := uitest.SvcClient{Remote: uitest.SvcRemote, Host: uitest.SvcHost}
	e := &uitest.Svc{}
	for p, want := range map[string]int{
		"/": 200, "/index.html": 301, "/app.js": 200, "/css/tokens.css": 200, "/logo.svg": 200, "/js/lib/api.js": 200,
		"/api/v1/repos": 401, "/metrics": 401, "/skill/": 401, "/skill/claude/": 401, "/skill/claude/VERSION": 401, "/nope.js": 404, "/js": 404, "/js/": 404, "/static/app.js": 404,
	} {
		if rec := e.Do(t, h, cl, "GET", p, ""); rec.Code != want {
			t.Errorf("signed-out GET %s = %d, want %d", p, rec.Code, want)
		}
	}
	for _, p := range []string{"/js/../api/v1/repos", "/%2e%2e/", "/%2e%2e/api/v1/repos", "//app.js", "/js/lib/./api.js", "/js/%2e%2e/api/v1/repos"} {
		if rec := e.Do(t, h, cl, "GET", p, ""); rec.Code != 401 && rec.Code != 404 {
			t.Errorf("signed-out GET %s = %d, want 401 or 404", p, rec.Code)
		}
	}
	if rec := e.Do(t, h, cl, "POST", "/app.js", ""); rec.Code != 404 {
		t.Errorf("signed-out POST /app.js = %d, want 404", rec.Code)
	}
}
