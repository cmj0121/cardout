package ops_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/ops"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"

	"github.com/rs/zerolog"
)

// requestIDs decodes each log line in buf to its message and request_id.
func requestIDs(t *testing.T, buf *bytes.Buffer) []struct{ Message, RequestID string } {
	t.Helper()
	var out []struct{ Message, RequestID string }
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var l struct {
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(raw, &l); err != nil {
			t.Fatalf("decode log %q: %v", raw, err)
		}
		out = append(out, struct{ Message, RequestID string }{l.Message, l.RequestID})
	}
	return out
}

func TestRequestIDTrust(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	trusted := func(r *http.Request) bool { return surface.PeerIn(r, proxies) }
	tests := []struct {
		name    string
		trusted func(*http.Request) bool
		remote  string
		sent    string
		keep    bool
	}{
		{"trusted proxy", trusted, uitest.SvcProxy, "abc-123.X:y_z", true},
		{"untrusted peer", trusted, uitest.SvcRemote, "abc-123", false},
		{"trusted proxy, malformed", trusted, uitest.SvcProxy, "bad id\n{}", false},
		{"trusted proxy, too long", trusted, uitest.SvcProxy, string(bytes.Repeat([]byte("a"), 129)), false},
		{"trusted proxy, none sent", trusted, uitest.SvcProxy, "", false},
		{"outside service mode", nil, uitest.SvcProxy, "abc-123", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen string
			h := ops.WithRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = reqctx.ID(r.Context())
			}), zerolog.Nop(), tt.trusted)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			if tt.sent != "" {
				req.Header.Set(ops.RequestIDHeader, tt.sent)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			got := rec.Header().Get(ops.RequestIDHeader)
			if got == "" || got != seen {
				t.Fatalf("header = %q, context = %q, want the same non-empty ID", got, seen)
			}
			if (got == tt.sent) != tt.keep {
				t.Errorf("ID = %q, sent %q, want kept %v", got, tt.sent, tt.keep)
			}
		})
	}
}

func TestRequestIDUnique(t *testing.T) {
	h := ops.WithRequestID(http.NotFoundHandler(), zerolog.Nop(), nil)
	seen := map[string]bool{}
	for range 50 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		id := rec.Header().Get(ops.RequestIDHeader)
		if !ops.ValidRequestID.MatchString(id) || seen[id] {
			t.Fatalf("ID %q malformed or repeated", id)
		}
		seen[id] = true
	}
}

func TestRequestIDOuterWins(t *testing.T) {
	var inner string
	h := ops.WithRequestID(ops.WithRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		inner = reqctx.ID(r.Context())
	}), zerolog.Nop(), nil), zerolog.Nop(), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get(ops.RequestIDHeader); got == "" || got != inner {
		t.Errorf("header = %q, inner context = %q, want the outer ID kept", got, inner)
	}
}

func TestReqLogFallback(t *testing.T) {
	fallback := zerolog.Nop()
	if got := reqctx.Log(context.Background(), &fallback); got != &fallback {
		t.Errorf("reqctx.Log outside a request = %p, want the fallback %p", got, &fallback)
	}
}

// TestRequestIDInEveryLog checks that the request log, the panic log, a handler's log and a
// guard's log all carry the response's request ID.
func TestRequestIDInEveryLog(t *testing.T) {
	t.Run("request and panic", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
		rec := serveWith(t, logger, uitest.Panicky(t, logger), "/api/panic", nil)
		assertLogIDs(t, &buf, rec.Header().Get(ops.RequestIDHeader), "panic recovered", "request")
	})
	t.Run("handler", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
		h := uitest.NewServer(logger, apptest.OpenStore(t), server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
		req.RemoteAddr, req.Host = uitest.SvcRemote, uitest.SvcHost
		req.TLS = &tls.ConnectionState{} // over https, as the public URL is: no plain-http warning
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		assertLogIDs(t, &buf, rec.Header().Get(ops.RequestIDHeader), "unauthenticated request refused", "request")
	})
	t.Run("guard", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf)
		rec := serveWith(t, logger, http.NotFoundHandler(), "/", map[string]string{"Host": "evil.com"})
		assertLogIDs(t, &buf, rec.Header().Get(ops.RequestIDHeader), "request rejected")
	})
}

func assertLogIDs(t *testing.T, buf *bytes.Buffer, id string, messages ...string) {
	t.Helper()
	if id == "" {
		t.Fatal("response has no X-Request-ID")
	}
	lines := requestIDs(t, buf)
	if len(lines) != len(messages) {
		t.Fatalf("logs = %+v, want %v", lines, messages)
	}
	for i, l := range lines {
		if l.Message != messages[i] || l.RequestID != id {
			t.Errorf("log %d = %+v, want %q with request_id %q", i, l, messages[i], id)
		}
	}
}
