package ops

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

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

func TestKeyedCapsBuckets(t *testing.T) {
	defer func(n int) { maxBuckets = n }(maxBuckets)
	maxBuckets = 2
	k := NewKeyed(60)
	for _, key := range []string{"a", "b", "c", "d"} {
		if _, ok := k.Allow(key); !ok {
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
	k := NewKeyed(60)
	for range 60 {
		k.Allow("spent")
	}
	k.Allow("idle")
	now = now.Add(time.Second) // idle refills to full, spent holds one
	k.Allow("new")
	if k.buckets["spent"] == nil || k.buckets["idle"] != nil {
		t.Fatalf("buckets %v: want the full one dropped", len(k.buckets))
	}
}

func TestNormalizeMethod(t *testing.T) {
	for in, want := range map[string]string{
		"GET": "GET", "HEAD": "HEAD", "POST": "POST", "PUT": "PUT", "PATCH": "PATCH",
		"DELETE": "DELETE", "OPTIONS": "OPTIONS", "get": "other", "TRACE": "other", "CONNECT": "other", "BREW": "other",
	} {
		if got := normalizeMethod(in); got != want {
			t.Errorf("normalizeMethod(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMetricsStreamsExcludedFromHistogram(t *testing.T) {
	for _, c := range []struct {
		method, route string
		want          bool
	}{
		{http.MethodGet, eventsRoute, true},
		{http.MethodGet, allEventsRoute, true},
		{http.MethodGet, "/mcp", true},
		{http.MethodPost, "/mcp", false},
		{http.MethodGet, "/api/v1/repos/:hash/cards", false},
	} {
		if got := isStream(c.method, c.route); got != c.want {
			t.Errorf("isStream(%s, %s) = %v, want %v", c.method, c.route, got, c.want)
		}
	}
}

func TestReadinessCachesWithinTTL(t *testing.T) {
	st := &readyCounter{err: errors.New("down")}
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
	st.err = nil
	now = now.Add(time.Millisecond)
	check(2, false)
	st.err = errors.New("down again")
	now = now.Add(500 * time.Millisecond)
	check(2, false)
	now = now.Add(500 * time.Millisecond)
	check(3, true)
}

// readyCounter counts Ready calls and answers each with err.
type readyCounter struct {
	calls atomic.Int32
	err   error
}

func (r *readyCounter) Ready(context.Context) error {
	r.calls.Add(1)
	return r.err
}

func TestKeyedRefillsAndSweeps(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	defer func(f func() time.Time) { rateNow = f }(rateNow)
	rateNow = func() time.Time { return now }
	k := NewKeyed(60) // one a second
	for range 60 {
		if _, ok := k.Allow("a"); !ok {
			t.Fatal("refused within the burst")
		}
	}
	if wait, ok := k.Allow("a"); ok || wait != time.Second {
		t.Fatalf("allow = %v, %v; want a one second wait", wait, ok)
	}
	now = now.Add(time.Second)
	if _, ok := k.Allow("a"); !ok {
		t.Fatal("refused after the refill")
	}
	now = now.Add(2 * time.Minute)
	k.Allow("b")
	if len(k.buckets) != 1 {
		t.Fatalf("buckets = %d, want the idle one swept", len(k.buckets))
	}
	if NewKeyed(0) != nil {
		t.Fatal("a zero limit is not off")
	}
	var off *Keyed
	if _, ok := off.Allow("x"); !ok {
		t.Fatal("an off limit refused")
	}
}
