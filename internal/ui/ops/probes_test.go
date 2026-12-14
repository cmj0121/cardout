package ops_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/ops"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

// serve GETs path from a local-mode server behind its listener's gates.
func serve(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWith(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), path, headers)
}

// serveWith GETs path from next, a handler built with logger, as a loopback peer behind the
// listener's gates; a "Host" header names the request's host.
func serveWith(t *testing.T, logger zerolog.Logger, next http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := uitest.Req{Path: path, Host: uitest.Listen, Remote: uitest.Loopback, Header: map[string]string{}}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header[k] = v
	}
	return uitest.Do(uitest.Guard(t, logger, next, uitest.Listen), req)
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
			ops.WithRequestID(panicky(t, logger), logger, nil).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.path, nil))
			lines := logLines(t, &buf)
			last := lines[len(lines)-1]
			if last.Message != "request" || last.Level != tt.level || last.Status != tt.status || last.Remote != "192.0.2.1:1234" {
				t.Errorf("last log = %+v, want request at %s with status %d from 192.0.2.1:1234", last, tt.level, tt.status)
			}
		})
	}
}

func TestHealthz(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), struct{ store.Store }{})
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
		check(t, uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), http.StatusOK, ready)
	})

	t.Run("closed", func(t *testing.T) {
		var buf bytes.Buffer
		st := apptest.OpenStore(t)
		h := uitest.NewServer(zerolog.New(&buf), st)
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
		check(t, uitest.NewServer(zerolog.Nop(), st), http.StatusServiceUnavailable, notReady)
	})
}

func TestProbesThroughRemoteGate(t *testing.T) {
	h := uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)),
		uitest.Listen, server.WithPublicURL("https://cards.example.com"))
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
	defer ops.SetReadyTTL(time.Hour)()
	st := &readyCounter{release: make(chan struct{})}
	h := uitest.NewServer(zerolog.Nop(), st)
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
