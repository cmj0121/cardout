package server

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/cmj0121/cardout/internal/app/apptest"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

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
	trusted := trustedProxies(options{service: &ServiceConfig{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
	}})
	tests := []struct {
		name    string
		trusted func(*http.Request) bool
		remote  string
		sent    string
		keep    bool
	}{
		{"trusted proxy", trusted, svcProxy, "abc-123.X:y_z", true},
		{"untrusted peer", trusted, svcRemote, "abc-123", false},
		{"trusted proxy, malformed", trusted, svcProxy, "bad id\n{}", false},
		{"trusted proxy, too long", trusted, svcProxy, string(bytes.Repeat([]byte("a"), 129)), false},
		{"trusted proxy, none sent", trusted, svcProxy, "", false},
		{"outside service mode", trustedProxies(options{}), svcProxy, "abc-123", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen string
			h := withRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = requestIDOf(r.Context())
			}), zerolog.Nop(), tt.trusted)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			if tt.sent != "" {
				req.Header.Set(requestIDHeader, tt.sent)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			got := rec.Header().Get(requestIDHeader)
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
	h := withRequestID(http.NotFoundHandler(), zerolog.Nop(), nil)
	seen := map[string]bool{}
	for range 50 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		id := rec.Header().Get(requestIDHeader)
		if !validRequestID.MatchString(id) || seen[id] {
			t.Fatalf("ID %q malformed or repeated", id)
		}
		seen[id] = true
	}
}

func TestRequestIDOuterWins(t *testing.T) {
	var inner string
	h := withRequestID(withRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		inner = requestIDOf(r.Context())
	}), zerolog.Nop(), nil), zerolog.Nop(), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get(requestIDHeader); got == "" || got != inner {
		t.Errorf("header = %q, inner context = %q, want the outer ID kept", got, inner)
	}
}

func TestReqLogFallback(t *testing.T) {
	fallback := zerolog.Nop()
	if got := reqLog(context.Background(), &fallback); got != &fallback {
		t.Errorf("reqLog outside a request = %p, want the fallback %p", got, &fallback)
	}
}

// TestRequestIDInEveryLog checks that the request log, the panic log, a handler's log and a
// guard's log all carry the response's request ID.
func TestRequestIDInEveryLog(t *testing.T) {
	t.Run("request and panic", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
		rec := serveWith(t, logger, panicky(t, logger), "/api/panic", nil)
		assertLogIDs(t, &buf, rec.Header().Get(requestIDHeader), "panic recovered", "request")
	})
	t.Run("handler", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf).Level(zerolog.DebugLevel)
		h := newTestServer(logger, apptest.OpenStore(t), WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
		req.RemoteAddr, req.Host = svcRemote, svcHost
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		assertLogIDs(t, &buf, rec.Header().Get(requestIDHeader), "unauthenticated request refused", "request")
	})
	t.Run("guard", func(t *testing.T) {
		var buf bytes.Buffer
		logger := zerolog.New(&buf)
		rec := serveWith(t, logger, http.NotFoundHandler(), "/", map[string]string{"Host": "evil.com"})
		assertLogIDs(t, &buf, rec.Header().Get(requestIDHeader), "request rejected")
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
