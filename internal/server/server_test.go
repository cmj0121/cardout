package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/version"
	"github.com/cmj0121/cardout/web"
)

func serve(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWith(t, zerolog.Nop(), New(zerolog.Nop(), web.Assets()), path, headers)
}

func serveWith(t *testing.T, logger zerolog.Logger, next http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	g, err := hostGuard(next, "127.0.0.1:8080", logger)
	if err != nil {
		t.Fatalf("hostGuard: %v", err)
	}
	h := securityHeaders(g)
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
	h, err := hostGuard(next, listenAddr, zerolog.Nop())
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
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got["error"] != "not found" {
		t.Errorf("body = %q, want {\"error\":\"not found\"}", rec.Body.String())
	}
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
			err := validateListen(tt.listen)
			if (err == nil) != tt.ok {
				t.Errorf("validateListen(%q) err = %v, want ok=%v", tt.listen, err, tt.ok)
			}
		})
	}
}

func TestRunRejectsNonLoopback(t *testing.T) {
	if err := Run(context.Background(), "0.0.0.0:0", http.NotFoundHandler(), zerolog.Nop()); err == nil {
		t.Fatal("Run with 0.0.0.0 returned nil, want error")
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
		"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'",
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

type logLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	Status  int    `json:"status"`
	Host    string `json:"host"`
	Origin  string `json:"origin"`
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

func panicky(logger zerolog.Logger) http.Handler {
	h := New(logger, web.Assets())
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
			serveWith(t, logger, panicky(logger), tt.path, nil)
			lines := logLines(t, &buf)
			last := lines[len(lines)-1]
			if last.Message != "request" || last.Level != tt.level || last.Status != tt.status {
				t.Errorf("last log = %+v, want request at %s with status %d", last, tt.level, tt.status)
			}
		})
	}
}

func TestPanicRecovery(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
	rec := serveWith(t, logger, panicky(logger), "/api/panic", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got["error"] != "internal error" {
		t.Errorf("body = %q, want {\"error\":\"internal error\"}", rec.Body.String())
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
