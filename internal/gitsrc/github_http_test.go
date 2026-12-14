package gitsrc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestGitHubErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		reason string
	}{
		{"unauthorized", http.StatusUnauthorized, nil, ReasonAuth},
		{"forbidden", http.StatusForbidden, nil, ReasonAuth},
		{"not found", http.StatusNotFound, nil, ReasonNotFound},
		{"rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, ReasonRateLimited},
		{"secondary rate limit", http.StatusForbidden, map[string]string{"Retry-After": "30"}, ReasonRateLimited},
		{"too many", http.StatusTooManyRequests, nil, ReasonRateLimited},
		{"server error", http.StatusBadGateway, nil, ReasonNetwork},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"message":"`+testToken+`"}`)
			})
			_, err := g.Probe(context.Background(), ghSrc)
			wantReason(t, err, tc.reason)
		})
	}
}

func TestGitHubBacksOffAfterRateLimit(t *testing.T) {
	var hits atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }

	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	want := now.Add(60 * time.Second)
	if e, _ := errors.AsType[*ReadError](err); !e.Until.Equal(want) {
		t.Fatalf("Until = %v, want %v", e.Until, want)
	}
	_, err = g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	if e, _ := errors.AsType[*ReadError](err); !e.Until.Equal(want) {
		t.Fatalf("Until during backoff = %v, want %v", e.Until, want)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits during backoff = %d, want 1", hits.Load())
	}
	now = now.Add(61 * time.Second)
	_, _ = g.Probe(context.Background(), ghSrc)
	if hits.Load() != 2 {
		t.Fatalf("hits after backoff = %d, want 2", hits.Load())
	}
}

func TestGitHubNetworkError(t *testing.T) {
	g, srv := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonNetwork)
}

func TestGitHubDoesNotFollowLinkToAnotherHost(t *testing.T) {
	// %s is the API base: a page link must stay on its host, look-alikes included
	for _, link := range []string{"https://evil.example/steal?page=2", "%s.evil.example/steal?page=2", "%s@evil.example/steal", "%s:1/steal"} {
		t.Run(link, func(t *testing.T) {
			var hits atomic.Int32
			var g *github
			g, _ = newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				next := link
				if strings.Contains(link, "%s") {
					next = fmt.Sprintf(link, g.api)
				}
				w.Header().Set("Link", "<"+next+`>; rel="next"`)
				fmt.Fprint(w, `[{"sha":"c1","commit":{"message":"x","committer":{"date":"2026-11-01T00:00:00Z"}}}]`)
			})
			cs, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, Cursor{})
			if err != nil || len(cs) != 1 || hits.Load() != 1 {
				t.Fatalf("commits = %+v, %v after %d requests", cs, err, hits.Load())
			}
		})
	}
}

func TestGitHubRefusesRedirectToAnotherHost(t *testing.T) {
	var other atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	t.Cleanup(evil.Close)
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/x", http.StatusFound)
	})
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonNetwork)
	if other.Load() != 0 {
		t.Fatalf("redirect to another host followed")
	}
}

func TestGitHubFollowsRedirectOnAPIHost(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/cmj0121/cardout" {
			http.Redirect(w, r, "/repositories/1", http.StatusMovedPermanently)
			return
		}
		fmt.Fprint(w, `{"default_branch":"trunk"}`)
	})
	if b, err := g.Probe(context.Background(), ghSrc); err != nil || b != "trunk" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
}

func TestGitHubBodyTooLarge(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, maxBody+1))
	})
	_, err := g.ReadFile(context.Background(), ghSrc, "trunk", ".cardout.yaml")
	wantReason(t, err, ReasonTooLarge)
}

func TestGitHubLogsBackoffWithoutToken(t *testing.T) {
	var logs bytes.Buffer
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	g.logger = zerolog.New(&logs)
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	if s := logs.String(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, `"until"`) || strings.Contains(s, testToken) {
		t.Fatalf("log = %s", s)
	}
}

func TestGitHubBackoffIsHashedAndPruned(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	_, _ = g.Probe(context.Background(), ghSrc)
	for k := range g.backoff {
		if strings.Contains(k, testToken) {
			t.Fatalf("backoff key carries the token: %q", k)
		}
	}
	now = now.Add(61 * time.Second)
	other := ghSrc
	other.Token = "ghp_otherTOKEN456"
	_, _ = g.Probe(context.Background(), other)
	if _, ok := g.backoff[tokenKey(testToken)]; ok || len(g.backoff) != 1 {
		t.Fatalf("backoff = %v; want only the live entry", g.backoff)
	}
}
