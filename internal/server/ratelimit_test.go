package server

import (
	"github.com/cmj0121/cardout/internal/app/apptest"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// TestRateLimitBadBearer: a request whose credential fails counts against its address, and a
// valid credential from that address is not limited by it.
func TestRateLimitBadBearer(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := newTestServer(zerolog.Nop(), st, WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}),
		WithRateLimits(RateLimits{IP: 2}))
	get := func(bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/repos", nil)
		req.RemoteAddr = svcRemote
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
	wantError(t, get("wrong"), http.StatusTooManyRequests, "rate_limited")
	for range 3 {
		if rec := get(svcToken); rec.Code != http.StatusOK {
			t.Fatalf("valid bearer = %d %s", rec.Code, rec.Body)
		}
	}
	// MCP answers its 401 outside the API, and its 429 too
	req := httptest.NewRequest("POST", "/mcp", nil)
	req.RemoteAddr = svcRemote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("mcp = %d", rec.Code)
	}
}

// TestRateLimitIPv6Prefix: the addresses of one IPv6 /64 share a bucket.
func TestRateLimitIPv6Prefix(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := newTestServer(zerolog.Nop(), st, WithPublicURL(svcPublic), WithService(ServiceConfig{Token: svcToken}),
		WithRateLimits(RateLimits{IP: 1}))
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

func TestAddressKey(t *testing.T) {
	for in, want := range map[string]string{
		"2001:db8:1:2::1":     "2001:db8:1:2::/64",
		"::ffff:198.51.100.1": "198.51.100.1",
		"198.51.100.1":        "198.51.100.1",
		"not-an-ip":           "not-an-ip",
	} {
		if got := addressKey(in); got != want {
			t.Errorf("addressKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRateLimitLocalByGate: outside service mode a loopback peer is exempt only when remoteGate
// treats it as local, not when it came through a same-host proxy of the public URL.
func TestRateLimitLocalByGate(t *testing.T) {
	st := apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db")
	h := newTestServer(zerolog.Nop(), st, WithPublicURL(svcPublic), WithRateLimits(RateLimits{IP: 1}))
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
	if a, b := get("127.0.0.1:8080", true), get(svcHost, false); a != http.StatusOK || b != http.StatusTooManyRequests {
		t.Fatalf("proxied = %d %d", a, b)
	}
}

func TestKeyedCapsBuckets(t *testing.T) {
	defer func(n int) { maxBuckets = n }(maxBuckets)
	maxBuckets = 2
	k := newKeyed(60)
	for _, key := range []string{"a", "b", "c", "d"} {
		if _, ok := k.allow(key); !ok {
			t.Fatalf("%s refused", key)
		}
	}
	if len(k.buckets) != 2 || k.buckets["d"] == nil {
		t.Fatalf("buckets = %d, want two holding the newest", len(k.buckets))
	}
}

// TestKeyedEvictsFullBucket: at the cap a new key drops a full bucket, not a throttled one.
func TestKeyedEvictsFullBucket(t *testing.T) {
	defer func(n int) { maxBuckets = n }(maxBuckets)
	defer func(f func() time.Time) { rateNow = f }(rateNow)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rateNow = func() time.Time { return now }
	maxBuckets = 2
	k := newKeyed(60)
	for range 60 {
		k.allow("spent")
	}
	k.allow("idle")
	now = now.Add(time.Second) // idle refills to full, spent holds one
	k.allow("new")
	if k.buckets["spent"] == nil || k.buckets["idle"] != nil {
		t.Fatalf("buckets %v: want the full one dropped", len(k.buckets))
	}
}
