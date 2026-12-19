package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// countersBody is what /metrics serves of c.
func countersBody(t *testing.T, c *ops.Counters) string {
	t.Helper()
	m := ops.NewMetrics(notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), nil, new(atomic.Int64))
	m.Count(c)
	r := gin.New()
	m.Register(r)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, surface.Metrics, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", surface.Metrics, rec.Code)
	}
	return rec.Body.String()
}

// TestCountGitHub: a GitHub client built with countGitHub moves the counters /metrics serves,
// by the class of each failed call and once per back-off.
func TestCountGitHub(t *testing.T) {
	var limited atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	c := ops.NewCounters()
	api := gitsrc.NewGitHubAPI(srv.Client(), srv.URL, zerolog.Nop(), countGitHub(c))
	ctx := context.Background()
	for range 2 {
		if _, err := api.User(ctx, "token"); err == nil {
			t.Fatal("User answered no error on a 502")
		}
	}
	limited.Store(true)
	for range 2 { // the second is refused by the back-off and asks GitHub nothing
		if _, err := api.User(ctx, "token"); err == nil {
			t.Fatal("User answered no error on a 429")
		}
	}
	body := countersBody(t, c)
	for _, line := range []string{
		`cardout_github_api_errors_total{class="server"} 2`,
		`cardout_github_api_errors_total{class="rate_limited"} 1`,
		`cardout_github_api_errors_total{class="network"} 0`,
		"cardout_github_rate_limit_pauses_total 1",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("metrics lack %q", line)
		}
	}
}
