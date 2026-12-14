package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/version"
)

func serve(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWith(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), path, headers)
}

func serveWith(t *testing.T, logger zerolog.Logger, next http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	g, err := server.HostGuard(next, "127.0.0.1:8080", "", logger)
	if err != nil {
		t.Fatalf("hostGuard: %v", err)
	}
	h := ops.WithRequestID(server.SecurityHeaders(g), logger, nil)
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

// The content types of the pages a remote peer may read.
const (
	textType = "text/plain; charset=utf-8"
	xmlType  = "application/xml; charset=utf-8"
	htmlType = "text/html; charset=utf-8"
)

// publicBoard is a local-mode server of three repositories, the second of them public.
func publicBoard(t *testing.T) http.Handler {
	t.Helper()
	st := apptest.OpenStore(t)
	ctx := context.Background()
	for _, r := range []core.NewRepo{
		{URL: "https://example.invalid/cmj/cardout"},
		{URL: "https://example.invalid/cmj/wisdom", Name: "cmj/wisdom<b>"},
		{URL: "https://example.invalid/cmj/secret"},
	} {
		if _, err := st.CreateRepo(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateCard(ctx, core.NewCard{Repo: apptest.RepoB, Type: "task", Subject: "one"}, reqctx.LocalActor); err != nil {
		t.Fatal(err)
	}
	text := "version: 1\nrepo:\n  hash: " + apptest.RepoB + "\nseo:\n  visibility: public\n"
	// only the default branch's .cardout.yaml makes a repository public
	if _, _, err := st.SyncRules(ctx, apptest.RepoB, []byte(text), core.SourceRemote, core.Actor{Kind: "agent", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	return uitest.NewServer(zerolog.Nop(), st)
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
	h := uitest.NewServer(logger, apptest.OpenStore(t))
	h.(*gin.Engine).GET("/api/panic", func(*gin.Context) { panic("boom") })
	return h
}

func newGuard(t *testing.T, next http.Handler, listenAddr string) http.Handler {
	t.Helper()
	h, err := server.HostGuard(next, listenAddr, "", zerolog.Nop())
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
	uitest.AssertError(t, rec, "not_found")
}

func TestPanicRecovery(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	rec := serveWith(t, logger, panicky(t, logger), "/api/panic", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if msg := uitest.AssertError(t, rec, "internal"); msg != "internal error" {
		t.Errorf("message = %q, want internal error", msg)
	}
	lines := logLines(t, &buf)
	if len(lines) != 2 || lines[0].Message != "panic recovered" || lines[0].Level != "error" ||
		lines[0].Panic != "boom" || lines[1].Message != "request" {
		t.Errorf("logs = %+v, want panic recovered (error, boom) then request", lines)
	}
}

func TestBusyStoreAnswers503(t *testing.T) {
	st := apptest.FakeStore{Err: &core.Error{Code: core.Busy, Message: "the repository is busy, try again later"}}
	rec := httptest.NewRecorder()
	uitest.NewServer(zerolog.Nop(), st).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"busy"`) {
		t.Errorf("GET /api/v1/repos = %d %s, want 503 busy", rec.Code, rec.Body.String())
	}
}

func TestDraining(t *testing.T) {
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	var d reqctx.Drain
	var logs bytes.Buffer
	h := uitest.NewServer(zerolog.New(&logs), st, server.WithDrain(&d))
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

func TestParsePublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://cards.example.com":     "https://cards.example.com",
		"https://cards.example.com/":    "https://cards.example.com",
		"http://cards.example.com:8443": "http://cards.example.com:8443",
		"http://127.0.0.1:8080/":        "http://127.0.0.1:8080",
		"https://[2001:db8::1]:443":     "https://[2001:db8::1]:443",
	} {
		if got, err := server.ParsePublicURL(in); err != nil || got != want {
			t.Errorf("server.ParsePublicURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "cards.example.com", "/r", "ftp://cards.example.com", "https://", "https://:443",
		"https://cards.example.com/app", "https://cards.example.com//", "https://cards.example.com?x=1",
		"https://cards.example.com/?", "https://cards.example.com#top", "https://cards.example.com/#",
		"https://user:pw@cards.example.com", "https://user@cards.example.com", "https://cards.example.com/%2F",
	} {
		if got, err := server.ParsePublicURL(in); err == nil {
			t.Errorf("server.ParsePublicURL(%q) = %q, want error", in, got)
		}
	}
}
