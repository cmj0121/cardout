package ops_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"

	"github.com/rs/zerolog"
)

// TestRateLimitBadBearer: a request whose credential fails counts against its address, and a
// valid credential from that address is not limited by it.
func TestRateLimitBadBearer(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}),
		server.WithRateLimits(ops.RateLimits{IP: 2}))
	get := func(bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/repos", nil)
		req.RemoteAddr = uitest.SvcRemote
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for range 2 {
		if rec := get("wrong"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad bearer = %d", rec.Code)
		}
	}
	uitest.WantError(t, get("wrong"), http.StatusTooManyRequests, "rate_limited")
	for range 3 {
		if rec := get(uitest.SvcToken); rec.Code != http.StatusOK {
			t.Fatalf("valid bearer = %d %s", rec.Code, rec.Body)
		}
	}
	// MCP answers its 401 outside the API, and its 429 too
	req := httptest.NewRequest("POST", "/mcp", nil)
	req.RemoteAddr = uitest.SvcRemote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("mcp = %d", rec.Code)
	}
}

// TestRateLimitIPv6Prefix: the addresses of one IPv6 /64 share a bucket.
func TestRateLimitIPv6Prefix(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}),
		server.WithRateLimits(ops.RateLimits{IP: 1}))
	get := func(remote string) int {
		req := httptest.NewRequest("GET", "/robots.txt", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if a, b := get("[2001:db8:1:2::1]:4000"), get("[2001:db8:1:2:ffff::9]:4001"); a != http.StatusOK || b != http.StatusTooManyRequests {
		t.Fatalf("one /64 = %d %d", a, b)
	}
	if code := get("[2001:db8:1:3::1]:4000"); code != http.StatusOK {
		t.Fatalf("another /64 = %d", code)
	}
	// IPv4 keeps one bucket per address
	if a, b := get("198.51.100.1:1"), get("198.51.100.2:1"); a != http.StatusOK || b != http.StatusOK {
		t.Fatalf("ipv4 = %d %d", a, b)
	}
}

// TestRateLimitLocalByGate: outside service mode a loopback peer is exempt only when remoteGate
// treats it as local, not when it came through a same-host proxy of the public URL.
func TestRateLimitLocalByGate(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(uitest.SvcPublic), server.WithRateLimits(ops.RateLimits{IP: 1}))
	get := func(host string, fwd bool) int {
		req := httptest.NewRequest("GET", "/robots.txt", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = host
		if fwd {
			req.Header.Set("X-Forwarded-For", "198.51.100.7")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 3 {
		if code := get("127.0.0.1:8080", false); code != http.StatusOK {
			t.Fatalf("local = %d", code)
		}
	}
	if a, b := get("127.0.0.1:8080", true), get(uitest.SvcHost, false); a != http.StatusOK || b != http.StatusTooManyRequests {
		t.Fatalf("proxied = %d %d", a, b)
	}
}

// TestRateLimitNoLocalOwner: with the loopback owner off, a loopback peer is limited by its
// address like any peer, also without a public URL.
func TestRateLimitNoLocalOwner(t *testing.T) {
	for _, public := range []string{uitest.SvcPublic, ""} {
		for _, trust := range []bool{true, false} {
			st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
			h := uitest.NewServer(zerolog.Nop(), st, server.WithPublicURL(public), server.WithRateLimits(ops.RateLimits{IP: 1}), server.WithLocalOwner(trust))
			get := func() int {
				req := httptest.NewRequest("GET", "/robots.txt", nil)
				req.RemoteAddr = "127.0.0.1:5000"
				req.Host = "127.0.0.1:8080"
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				return rec.Code
			}
			want := http.StatusOK
			if !trust {
				want = http.StatusTooManyRequests
			}
			if a, b := get(), get(); a != http.StatusOK || b != want {
				t.Errorf("public %q trust %v = %d %d, want 200 %d", public, trust, a, b, want)
			}
		}
	}
}
