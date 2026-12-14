package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/version"
)

func serve(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWith(t, zerolog.Nop(), newTestServer(zerolog.Nop(), apptest.OpenStore(t)), path, headers)
}

func serveWith(t *testing.T, logger zerolog.Logger, next http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	g, err := hostGuard(next, "127.0.0.1:8080", "", logger)
	if err != nil {
		t.Fatalf("hostGuard: %v", err)
	}
	h := withRequestID(securityHeaders(g), logger, nil)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "127.0.0.1:8080"
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newGuard(t *testing.T, next http.Handler, listenAddr string) http.Handler {
	t.Helper()
	h, err := hostGuard(next, listenAddr, "", zerolog.Nop())
	if err != nil {
		t.Fatalf("hostGuard(%q): %v", listenAddr, err)
	}
	return h
}

func TestVersionJSON(t *testing.T) {
	rec := serve(t, "/api/version", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := map[string]string{"name": "cardout", "version": version.Version, "commit": version.Commit}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestJSUnitTestsNotServed(t *testing.T) {
	if rec := serve(t, "/js/lib/api.js", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /js/lib/api.js = %d, want 200", rec.Code)
	}
	if rec := serve(t, "/js/lib/api.test.js", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /js/lib/api.test.js = %d, want 404", rec.Code)
	}
	if body := serve(t, "/js/lib/", nil).Body.String(); !strings.Contains(body, "api.js") || strings.Contains(body, ".test.js") {
		t.Errorf("GET /js/lib/ lists %q, want api.js and no *.test.js", body)
	}
}

func TestIndexServedWithNoCache(t *testing.T) {
	rec := serve(t, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "CardOut") {
		t.Errorf("body does not look like index.html: %q", rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}
}

func TestUnknownAPIReturnsJSON404(t *testing.T) {
	rec := serve(t, "/api/x", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	assertError(t, rec, "not_found")
}

func TestGuard(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"localhost host", map[string]string{"Host": "localhost:8080"}, http.StatusOK},
		{"ipv6 host", map[string]string{"Host": "[::1]:8080"}, http.StatusOK},
		{"same origin", map[string]string{"Origin": "http://127.0.0.1:8080"}, http.StatusOK},
		{"bad host", map[string]string{"Host": "evil.com"}, http.StatusForbidden},
		{"wrong port", map[string]string{"Host": "127.0.0.1:9090"}, http.StatusForbidden},
		{"foreign origin", map[string]string{"Origin": "http://evil.com"}, http.StatusForbidden},
		{"https origin", map[string]string{"Origin": "https://127.0.0.1:8080"}, http.StatusForbidden},
		{"null origin", map[string]string{"Origin": "null"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rec := serve(t, "/api/version", tt.headers); rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestGuardListenerAddress(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	tests := []struct {
		name, listen, host, origin string
		want                       int
	}{
		{"own loopback ip", "127.0.0.2:8080", "127.0.0.2:8080", "", http.StatusOK},
		{"own loopback ip origin", "127.0.0.2:8080", "127.0.0.2:8080", "http://127.0.0.2:8080", http.StatusOK},
		{"default hosts still allowed", "127.0.0.2:8080", "localhost:8080", "", http.StatusOK},
		{"other loopback ip", "127.0.0.2:8080", "127.0.0.3:8080", "", http.StatusForbidden},
		{"bare host on port 80", "127.0.0.1:80", "localhost", "", http.StatusOK},
		{"bare own ip on port 80", "127.0.0.2:80", "127.0.0.2", "http://127.0.0.2", http.StatusOK},
		{"bare ipv6 on port 80", "[::1]:80", "[::1]", "http://[::1]", http.StatusOK},
		{"bare host on other port", "127.0.0.1:8080", "localhost", "", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			newGuard(t, ok, tt.listen).ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestValidateListen(t *testing.T) {
	tests := []struct {
		listen string
		ok     bool
	}{
		{"127.0.0.1:0", true},
		{"[::1]:0", true},
		{"localhost:0", true},
		{":8080", false},
		{"0.0.0.0:8080", false},
		{"[::]:8080", false},
		{"example.com:8080", false},
	}
	for _, tt := range tests {
		t.Run(tt.listen, func(t *testing.T) {
			err := validateListen(tt.listen, false)
			if (err == nil) != tt.ok {
				t.Errorf("validateListen(%q) err = %v, want ok=%v", tt.listen, err, tt.ok)
			}
		})
	}
}

func TestValidateListenPublic(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:80", ":8080", "[::]:8080", "127.0.0.1:0"} {
		if err := validateListen(listen, true); err != nil {
			t.Errorf("validateListen(%q, public) = %v, want nil", listen, err)
		}
	}
	if err := validateListen("0.0.0.0", true); err == nil {
		t.Error("validateListen without port in public mode = nil, want error")
	}
}

func TestGuardPublicURL(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	tests := []struct {
		name, public, listen, host, origin string
		want                               int
	}{
		{"public host", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "", http.StatusOK},
		{"public origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"mixed case public url", "https://Cards.Example.com", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"default port bare host", "https://cards.example.com:443", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"default port with port", "https://cards.example.com:443", "0.0.0.0:8080", "cards.example.com:443", "https://cards.example.com:443", http.StatusOK},
		{"explicit port", "http://cards.example.com:8443", "0.0.0.0:8080", "cards.example.com:8443", "http://cards.example.com:8443", http.StatusOK},
		{"explicit port bare host", "http://cards.example.com:8443", "0.0.0.0:8080", "cards.example.com", "", http.StatusForbidden},
		{"loopback still allowed", "https://cards.example.com", "0.0.0.0:8080", "127.0.0.1:8080", "http://127.0.0.1:8080", http.StatusOK},
		{"unspecified listen ip", "https://cards.example.com", "0.0.0.0:8080", "0.0.0.0:8080", "", http.StatusForbidden},
		{"public origin wrong scheme", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "http://cards.example.com", http.StatusForbidden},
		{"foreign origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://evil.com", http.StatusForbidden},
		{"foreign host", "https://cards.example.com", "0.0.0.0:8080", "evil.com", "", http.StatusForbidden},
		{"https loopback origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://127.0.0.1:8080", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := hostGuard(ok, tt.listen, tt.public, zerolog.Nop())
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestRemoteGate(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, apptest.RepoB, "public")
	var buf bytes.Buffer
	h, err := remoteGate(e.h, "https://cards.example.com", false, zerolog.New(&buf))
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:8080"
	do := func(method, path, remote string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = host
		req.RemoteAddr = remote
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const remote = "203.0.113.9:4321"

	for path, typ := range map[string]string{"/robots.txt": textType, "/sitemap.xml": xmlType, "/sitemap.txt": textType, "/w/default/r/" + apptest.RepoB: htmlType} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := do(method, path, remote, nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != typ {
				t.Errorf("remote %s %s = %d %q, want 200 %q", method, path, rec.Code, rec.Header().Get("Content-Type"), typ)
			}
		}
	}
	for _, path := range []string{"/r/" + apptest.RepoB, "/r/" + strings.ToLower(apptest.RepoB), "/w/default/r/" + strings.ToLower(apptest.RepoB)} {
		if rec := do(http.MethodGet, path, remote, nil); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/w/default/r/"+apptest.RepoB {
			t.Errorf("remote GET %s = %d %q, want 301", path, rec.Code, rec.Header().Get("Location"))
		}
	}

	buf.Reset()
	blocked := []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/index.html"},
		{http.MethodGet, "/api/v1/repos"},
		{http.MethodGet, "/api/version"},
		{http.MethodPost, "/mcp"},
		{http.MethodGet, "/mcp"},
		{http.MethodGet, "/skill/"},
		{http.MethodPost, "/robots.txt"},
		{http.MethodPut, "/sitemap.xml"},
		{http.MethodGet, "/r/"},
		{http.MethodGet, "/r/" + apptest.RepoB + "/x"},
		{http.MethodGet, "/r/.."},
		{http.MethodGet, "/w/default"},
		{http.MethodGet, "/w/default/r/"},
		{http.MethodGet, "/w//r/" + apptest.RepoB},
		{http.MethodGet, "/w/../r/" + apptest.RepoB},
		{http.MethodGet, "/w/default/r/" + apptest.RepoB + "/x"},
		{http.MethodGet, "/w/a/b/r/" + apptest.RepoB},
		{http.MethodPost, "/w/default/r/" + apptest.RepoB},
		{http.MethodGet, "/robots.txt/"},
		{http.MethodGet, "/ROBOTS.TXT"},
	}
	for _, b := range blocked {
		rec := do(b.method, b.path, remote, nil)
		if rec.Code != http.StatusNotFound || rec.Body.String() != "not found\n" {
			t.Errorf("remote %s %s = %d %q, want gate 404", b.method, b.path, rec.Code, rec.Body.String())
		}
	}
	if lines := logLines(t, &buf); len(lines) != len(blocked) || lines[0].Level != "debug" || lines[0].Status != http.StatusNotFound || lines[0].Remote != remote {
		t.Errorf("logs = %+v, want one debug per blocked request", lines)
	}

	spoof := map[string]string{"X-Forwarded-For": "127.0.0.1", "X-Real-IP": "127.0.0.1", "Forwarded": "for=127.0.0.1"}
	if rec := do(http.MethodGet, "/api/v1/repos", remote, spoof); rec.Code != http.StatusNotFound {
		t.Errorf("remote with forwarding headers = %d, want 404", rec.Code)
	}
	for _, addr := range []string{"", "garbage", "127.0.0.1", "localhost:1234"} {
		if rec := do(http.MethodGet, "/api/v1/repos", addr, nil); rec.Code != http.StatusNotFound {
			t.Errorf("RemoteAddr %q = %d, want 404", addr, rec.Code)
		}
	}

	for _, addr := range []string{"127.0.0.1:5555", "[::1]:5555", "127.0.0.2:5555"} {
		for _, path := range []string{"/", "/api/v1/repos", "/skill/"} {
			if rec := do(http.MethodGet, path, addr, nil); rec.Code != http.StatusOK {
				t.Errorf("loopback %s GET %s = %d, want 200", addr, path, rec.Code)
			}
		}
	}
	if rec := do(http.MethodPost, "/api/v1/repos", "127.0.0.1:5555", nil); rec.Code == http.StatusNotFound && rec.Body.String() == "not found\n" {
		t.Errorf("loopback POST /api/v1/repos hit the gate")
	}

	// A same-host proxy makes every peer loopback: the public Host is gated too.
	for _, host = range []string{"cards.example.com", "CARDS.example.com", "cards.example.com:443"} {
		for _, path := range []string{"/robots.txt", "/sitemap.xml", "/sitemap.txt", "/w/default/r/" + apptest.RepoB} {
			if rec := do(http.MethodGet, path, "127.0.0.1:5555", nil); rec.Code != http.StatusOK {
				t.Errorf("loopback peer Host %s GET %s = %d, want 200", host, path, rec.Code)
			}
		}
		for _, b := range []struct{ method, path string }{
			{http.MethodGet, "/"}, {http.MethodGet, "/api/v1/repos"}, {http.MethodPost, "/api/v1/repos"},
			{http.MethodPost, "/mcp"}, {http.MethodGet, "/mcp"}, {http.MethodGet, "/skill/"},
		} {
			if rec := do(b.method, b.path, "127.0.0.1:5555", nil); rec.Code != http.StatusNotFound || rec.Body.String() != "not found\n" {
				t.Errorf("loopback peer Host %s %s %s = %d %q, want gate 404", host, b.method, b.path, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestRemoteGateForwarded(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, apptest.RepoB, "public")
	headers := []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-IP"}
	blocked := []struct{ method, path string }{
		{http.MethodGet, "/"}, {http.MethodGet, "/api/v1/repos"}, {http.MethodPost, "/api/v1/repos"},
		{http.MethodPost, "/mcp"}, {http.MethodGet, "/mcp"},
	}
	seo := []string{"/robots.txt", "/sitemap.xml", "/sitemap.txt", "/w/default/r/" + apptest.RepoB}
	for _, publicURL := range []string{"https://cards.example.com", ""} {
		h, err := remoteGate(e.h, publicURL, false, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		do := func(method, path, header string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1:8080"
			req.RemoteAddr = "127.0.0.1:5555"
			if header != "" {
				req.Header[http.CanonicalHeaderKey(header)] = []string{""}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		gated := func(rec *httptest.ResponseRecorder) bool {
			return rec.Code == http.StatusNotFound && rec.Body.String() == "not found\n"
		}
		for _, header := range headers {
			for _, b := range blocked {
				if rec := do(b.method, b.path, header); gated(rec) != (publicURL != "") {
					t.Errorf("public %q %s %s with %s = %d %q, gated want %v", publicURL, b.method, b.path, header, rec.Code, rec.Body.String(), publicURL != "")
				}
			}
			for _, path := range seo {
				if rec := do(http.MethodGet, path, header); rec.Code != http.StatusOK {
					t.Errorf("public %q GET %s with %s = %d, want 200", publicURL, path, header, rec.Code)
				}
			}
		}
		for _, b := range blocked {
			if rec := do(b.method, b.path, ""); gated(rec) {
				t.Errorf("public %q %s %s without forwarding header hit the gate", publicURL, b.method, b.path)
			}
		}
	}
}

func TestRemoteGateWriteDeadline(t *testing.T) {
	old := gateWriteTimeout
	gateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { gateWriteTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		io.WriteString(w, "late")
	})
	h, err := remoteGate(slow, "https://cards.example.com", false, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	get := func(host string) (string, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/robots.txt", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return string(b), err
	}
	if body, err := get("cards.example.com"); err == nil {
		t.Errorf("public Host slow response = %q, want write deadline error", body)
	}
	if body, err := get("127.0.0.1"); err != nil || body != "late" {
		t.Errorf("loopback Host slow response = %q, %v, want no deadline", body, err)
	}
}

func TestRunRejectsNonLoopback(t *testing.T) {
	if err := Run(context.Background(), "0.0.0.0:0", http.NotFoundHandler(), zerolog.Nop()); err == nil {
		t.Fatal("Run with 0.0.0.0 returned nil, want error")
	}
}

type logSink struct {
	addrs  chan string
	public chan string
}

func (w logSink) Write(p []byte) (int, error) {
	var l struct {
		Message   string `json:"message"`
		PublicURL string `json:"public_url"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w.addrs <- addr
		}
		if l.PublicURL != "" && strings.Contains(l.Message, "public mode") {
			w.public <- l.PublicURL
		}
	}
	return len(p), nil
}

func TestRunPublicMode(t *testing.T) {
	sink := logSink{make(chan string, 1), make(chan string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	h := newTestServer(zerolog.Nop(), apptest.OpenStore(t))
	go func() {
		done <- Run(ctx, "0.0.0.0:0", h, zerolog.New(sink), WithPublicURL("https://cards.example.com"))
	}()

	var addr string
	select {
	case addr = <-sink.addrs:
	case err := <-done:
		t.Fatalf("Run returned %v, want listening", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	if got := <-sink.public; got != "https://cards.example.com" {
		t.Errorf("public mode log url = %q", got)
	}
	_, port, _ := net.SplitHostPort(addr)

	tr := &http.Transport{}
	get := func(host, path string) int {
		req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get("cards.example.com", "/robots.txt"); code != http.StatusOK {
		t.Errorf("public host robots.txt = %d, want 200", code)
	}
	if code := get("cards.example.com", "/api/v1/repos"); code != http.StatusNotFound {
		t.Errorf("loopback client via public host = %d, want gate 404", code)
	}
	if code := get("127.0.0.1:"+port, "/api/v1/repos"); code != http.StatusOK {
		t.Errorf("loopback client via loopback host = %d, want 200", code)
	}
	if code := get("evil.com", "/robots.txt"); code != http.StatusForbidden {
		t.Errorf("foreign host = %d, want 403", code)
	}

	// A request can race a pooled conn and dial one it never uses; the server
	// counts that StateNew conn as active for 5s, stalling Shutdown.
	tr.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRunReturnsNilOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, "127.0.0.1:0", http.NotFoundHandler(), zerolog.Nop()) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestSecurityHeaders(t *testing.T) {
	want := map[string]string{
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'self'; img-src 'self' https://avatars.githubusercontent.com; frame-ancestors 'none'; base-uri 'none'; object-src 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	tests := []struct {
		name, path string
		headers    map[string]string
		code       int
	}{
		{"index", "/", nil, http.StatusOK},
		{"static", "/app.js", nil, http.StatusOK},
		{"api", "/api/version", nil, http.StatusOK},
		{"api 404", "/api/x", nil, http.StatusNotFound},
		{"static 404", "/nope.txt", nil, http.StatusNotFound},
		{"guard 403", "/", map[string]string{"Host": "evil.com"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, tt.path, tt.headers)
			if rec.Code != tt.code {
				t.Fatalf("status = %d, want %d", rec.Code, tt.code)
			}
			for k, v := range want {
				if got := rec.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestCheckLoopback(t *testing.T) {
	tests := []struct {
		addr net.Addr
		ok   bool
	}{
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}, true},
		{&net.TCPAddr{IP: net.ParseIP("::1"), Port: 8080}, true},
		{&net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 8080}, false},
		{&net.TCPAddr{IP: net.IPv4zero, Port: 8080}, false},
		{&net.UnixAddr{Name: "/tmp/x", Net: "unix"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.addr.String(), func(t *testing.T) {
			if err := checkLoopback(tt.addr); (err == nil) != tt.ok {
				t.Errorf("checkLoopback(%v) err = %v, want ok=%v", tt.addr, err, tt.ok)
			}
		})
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer(http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 10*time.Second || srv.ReadTimeout != 30*time.Second ||
		srv.IdleTimeout != 120*time.Second || srv.WriteTimeout != 0 {
		t.Errorf("timeouts = header %v read %v idle %v write %v, want 10s/30s/120s/0",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout, srv.WriteTimeout)
	}
}

// TestHTTPServerWriteDeadline: every request gets writeTimeout to answer in; a stream that
// lifts its deadline outlives it.
func TestHTTPServerWriteDeadline(t *testing.T) {
	old := writeTimeout
	writeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { writeTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			liftDeadlines(w)
		}
		time.Sleep(150 * time.Millisecond)
		io.WriteString(w, "late")
	})
	srv := httptest.NewServer(newHTTPServer(slow).Handler)
	t.Cleanup(srv.Close)
	get := func(path string) (string, error) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return string(b), err
	}
	if body, err := get("/api/v1/cards"); err == nil {
		t.Errorf("slow response = %q, want write deadline error", body)
	}
	if body, err := get("/stream"); err != nil || body != "late" {
		t.Errorf("stream response = %q, %v, want no deadline", body, err)
	}
}

type logLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	Status  int    `json:"status"`
	Host    string `json:"host"`
	Origin  string `json:"origin"`
	Remote  string `json:"remote"`
	Panic   string `json:"panic"`
}

func logLines(t *testing.T, buf *bytes.Buffer) []logLine {
	t.Helper()
	var lines []logLine
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var l logLine
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("decode log %q: %v", raw, err)
		}
		lines = append(lines, l)
	}
	return lines
}

func panicky(t *testing.T, logger zerolog.Logger) http.Handler {
	h := newTestServer(logger, apptest.OpenStore(t))
	h.(*gin.Engine).GET("/api/panic", func(*gin.Context) { panic("boom") })
	return h
}

func TestRequestLogLevels(t *testing.T) {
	tests := []struct {
		name, path, level string
		status            int
	}{
		{"ok", "/api/version", "debug", http.StatusOK},
		{"not found", "/api/x", "warn", http.StatusNotFound},
		{"panic", "/api/panic", "error", http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
			serveWith(t, logger, panicky(t, logger), tt.path, nil)
			lines := logLines(t, &buf)
			last := lines[len(lines)-1]
			if last.Message != "request" || last.Level != tt.level || last.Status != tt.status || last.Remote != "192.0.2.1:1234" {
				t.Errorf("last log = %+v, want request at %s with status %d from 192.0.2.1:1234", last, tt.level, tt.status)
			}
		})
	}
}

func TestPanicRecovery(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	rec := serveWith(t, logger, panicky(t, logger), "/api/panic", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if msg := assertError(t, rec, "internal"); msg != "internal error" {
		t.Errorf("message = %q, want internal error", msg)
	}
	lines := logLines(t, &buf)
	if len(lines) != 2 || lines[0].Message != "panic recovered" || lines[0].Level != "error" ||
		lines[0].Panic != "boom" || lines[1].Message != "request" {
		t.Errorf("logs = %+v, want panic recovered (error, boom) then request", lines)
	}
}

func TestGuardRejectionLog(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	serveWith(t, logger, http.NotFoundHandler(), "/", map[string]string{"Host": "evil.com", "Origin": "http://evil.com"})
	lines := logLines(t, &buf)
	if len(lines) != 1 || lines[0].Level != "warn" || lines[0].Host != "evil.com" ||
		lines[0].Origin != "http://evil.com" || lines[0].Status != http.StatusForbidden {
		t.Errorf("logs = %+v, want one warn with host and origin", lines)
	}
}

type addrWriter chan string

func (w addrWriter) Write(p []byte) (int, error) {
	var l struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w <- addr
		}
	}
	return len(p), nil
}

func TestRunClosesOnShutdownTimeout(t *testing.T) {
	old := shutdownTimeout
	shutdownTimeout = 100 * time.Millisecond
	t.Cleanup(func() { shutdownTimeout = old })

	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	})

	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, "127.0.0.1:0", h, zerolog.New(addrs)) }()

	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}

	clientErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
		}
		clientErr <- err
	}()
	<-entered
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after shutdown timeout")
	}
	select {
	case err := <-clientErr:
		if err == nil {
			t.Error("in-flight request succeeded, want connection closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight connection was not closed")
	}
}

func TestHealthz(t *testing.T) {
	h := newTestServer(zerolog.Nop(), struct{ store.Store }{})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /healthz = %d, want 200", method, rec.Code)
		}
		if method == http.MethodGet && rec.Body.String() != `{"status":"ok"}` {
			t.Errorf("GET /healthz body = %s", rec.Body.String())
		}
	}
}

func TestReadyz(t *testing.T) {
	const ready, notReady = `{"checks":{"db":"ok"},"status":"ready"}`, `{"checks":{"db":"fail"},"status":"not_ready"}`
	get := func(h http.Handler, method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/readyz", nil))
		return rec
	}
	check := func(t *testing.T, h http.Handler, code int, body string) {
		t.Helper()
		if rec := get(h, http.MethodGet); rec.Code != code || rec.Body.String() != body {
			t.Errorf("GET /readyz = %d %s, want %d %s", rec.Code, rec.Body.String(), code, body)
		}
		if rec := get(h, http.MethodHead); rec.Code != code {
			t.Errorf("HEAD /readyz = %d, want %d", rec.Code, code)
		}
	}

	t.Run("ready", func(t *testing.T) {
		check(t, newTestServer(zerolog.Nop(), apptest.OpenStore(t)), http.StatusOK, ready)
	})

	t.Run("closed", func(t *testing.T) {
		var buf bytes.Buffer
		st := apptest.OpenStore(t)
		h := newTestServer(zerolog.New(&buf), st)
		st.Close()
		check(t, h, http.StatusServiceUnavailable, notReady)
		var warned bool
		for _, l := range logLines(t, &buf) {
			warned = warned || (l.Level == "warn" && l.Message == "not ready")
		}
		if !warned || !strings.Contains(buf.String(), "closed") {
			t.Errorf("logs = %s, want a warn with the error", buf.String())
		}
	})

	t.Run("schema mismatch", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cardout.db")
		st := apptest.OpenStoreAt(t, path)
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, 1)"); err != nil {
			t.Fatal(err)
		}
		check(t, newTestServer(zerolog.Nop(), st), http.StatusServiceUnavailable, notReady)
	})
}

func TestProbesThroughRemoteGate(t *testing.T) {
	h, err := remoteGate(newTestServer(zerolog.Nop(), apptest.OpenStore(t)), "https://cards.example.com", false, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, remote, host string) int {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr, req.Host = remote, host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	peers := []struct{ remote, host string }{
		{"203.0.113.9:4321", "127.0.0.1:8080"},
		{"127.0.0.1:5555", "cards.example.com"},
	}
	for _, p := range peers {
		for _, path := range []string{"/healthz", "/readyz"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				if code := do(method, path, p.remote, p.host); code != http.StatusOK {
					t.Errorf("%s via %s: %s %s = %d, want 200", p.remote, p.host, method, path, code)
				}
			}
			if code := do(http.MethodPost, path, p.remote, p.host); code != http.StatusNotFound {
				t.Errorf("%s via %s: POST %s = %d, want gate 404", p.remote, p.host, path, code)
			}
		}
	}
}

// readyCounter counts Ready calls; each blocks until release is closed.
type readyCounter struct {
	apptest.FakeStore
	calls   atomic.Int32
	release chan struct{}
}

func (r *readyCounter) Ready(context.Context) error {
	r.calls.Add(1)
	<-r.release
	return r.Err
}

func TestReadyzCoalescesConcurrentChecks(t *testing.T) {
	defer func(d time.Duration) { readyTTL = d }(readyTTL)
	readyTTL = time.Hour
	st := &readyCounter{release: make(chan struct{})}
	h := newTestServer(zerolog.Nop(), st)
	const n = 50
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			codes <- rec.Code
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(st.release)
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != http.StatusOK {
			t.Errorf("GET /readyz = %d, want 200", code)
		}
	}
	if got := st.calls.Load(); got != 1 {
		t.Errorf("Ready called %d times for %d concurrent probes, want 1", got, n)
	}
}

func TestReadinessCachesWithinTTL(t *testing.T) {
	st := &readyCounter{FakeStore: apptest.FakeStore{Err: errors.New("down")}, release: make(chan struct{})}
	close(st.release)
	now := time.Unix(1000, 0)
	rd := &readiness{st: st, ttl: time.Second, now: func() time.Time { return now }}
	ctx := context.Background()
	check := func(wantCalls int32, wantErr bool) {
		t.Helper()
		if err := rd.check(ctx); (err != nil) != wantErr {
			t.Errorf("check = %v, want error %v", err, wantErr)
		}
		if got := st.calls.Load(); got != wantCalls {
			t.Errorf("Ready calls = %d, want %d", got, wantCalls)
		}
	}
	check(1, true)
	now = now.Add(999 * time.Millisecond)
	check(1, true) // a failure is cached too
	st.Err = nil
	now = now.Add(time.Millisecond)
	check(2, false)
	st.Err = errors.New("down again")
	now = now.Add(500 * time.Millisecond)
	check(2, false)
	now = now.Add(500 * time.Millisecond)
	check(3, true)
}

func TestBusyStoreAnswers503(t *testing.T) {
	st := apptest.FakeStore{Err: &core.Error{Code: core.Busy, Message: "the repository is busy, try again later"}}
	rec := httptest.NewRecorder()
	newTestServer(zerolog.Nop(), st).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"busy"`) {
		t.Errorf("GET /api/v1/repos = %d %s, want 503 busy", rec.Code, rec.Body.String())
	}
}

func TestDraining(t *testing.T) {
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	var d Drain
	var logs bytes.Buffer
	h := newTestServer(zerolog.New(&logs), st, WithDrain(&d))
	get := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}
	if rec := get(http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Fatalf("before the drain: GET /readyz = %d, want 200", rec.Code)
	}

	d.Start()
	for _, tt := range []struct {
		method, path string
		code         int
		body         string
	}{
		{http.MethodGet, "/readyz", http.StatusServiceUnavailable, `{"status":"draining"}`},
		{http.MethodHead, "/readyz", http.StatusServiceUnavailable, ""},
		{http.MethodGet, "/healthz", http.StatusOK, `{"status":"ok"}`},
		{http.MethodGet, "/api/v1/repos", http.StatusOK, ""},
		{http.MethodGet, "/api/v1/repos/" + apptest.RepoA + "/events", http.StatusServiceUnavailable, ""},
		{http.MethodGet, "/api/v1/events", http.StatusServiceUnavailable, ""},
		{http.MethodGet, "/mcp", http.StatusServiceUnavailable, ""},
	} {
		rec := get(tt.method, tt.path)
		if rec.Code != tt.code || (tt.body != "" && rec.Body.String() != tt.body) {
			t.Errorf("draining: %s %s = %d %s, want %d %s", tt.method, tt.path, rec.Code, rec.Body.String(), tt.code, tt.body)
		}
	}
	var refused int
	for _, l := range logLines(t, &logs) {
		if l.Level == "error" {
			t.Errorf("draining 503 logged at error: %+v", l)
		}
		if l.Level == "info" && l.Message == "request" {
			refused++
		}
	}
	if refused != 5 {
		t.Errorf("got %d info request logs, want 5 (the draining 503s)", refused)
	}
}

func TestDrainNilNeverDrains(t *testing.T) {
	var d *Drain
	if d.Draining() {
		t.Fatal("a nil Drain is draining")
	}
}
