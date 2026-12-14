package ops_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/cmj0121/cardout/internal/version"
)

// scrape GETs /metrics from h as a loopback peer through the listener's gates and returns the body.
func scrape(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := gated(t, h, http.MethodGet, "127.0.0.1:5555")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

func gated(t *testing.T, h http.Handler, method, remote string) *httptest.ResponseRecorder {
	t.Helper()
	return uitest.Do(uitest.Guard(t, zerolog.Nop(), h, uitest.Listen), uitest.Req{Method: method, Path: surface.Metrics, Host: uitest.Listen, Remote: remote})
}

func wantLine(t *testing.T, body, line string) {
	t.Helper()
	for l := range strings.SplitSeq(body, "\n") {
		if l == line {
			return
		}
	}
	t.Errorf("metrics lack line %q", line)
}

func TestMetricsScrape(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	e.Do(t, http.MethodGet, "/api/v1/repos/"+apptest.RepoA+"/cards", "")
	body := scrape(t, e.H)
	for _, name := range []string{
		"go_goroutines", "process_start_time_seconds",
		"cardout_build_info", "cardout_http_requests_total", "cardout_http_request_duration_seconds",
		"cardout_sse_streams", "cardout_merge_checks_total", "cardout_draining",
	} {
		if !strings.Contains(body, "\n"+name) && !strings.HasPrefix(body, name) {
			t.Errorf("metrics lack %s", name)
		}
	}
	wantLine(t, body, `cardout_build_info{commit="`+version.Commit+`",version="`+version.Version+`"} 1`)
	wantLine(t, body, `cardout_http_requests_total{code="200",method="GET",route="/api/v1/repos/:hash/cards"} 1`)
	if strings.Contains(body, apptest.RepoA) {
		t.Errorf("metrics carry a raw repo hash:\n%s", body)
	}
	if strings.Contains(body, `route="/metrics"`) {
		t.Error("metrics count /metrics itself")
	}
	if rec := gated(t, e.H, http.MethodHead, "127.0.0.1:5555"); rec.Code != http.StatusOK {
		t.Errorf("HEAD /metrics = %d, want 200", rec.Code)
	}
}

func TestMetricsRouteAndMethodLabels(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Do(t, "PROPFIND", "/api/v1/repos", "")
	e.Do(t, http.MethodGet, "/no/such/page", "")
	body := scrape(t, e.H)
	wantLine(t, body, `cardout_http_requests_total{code="404",method="other",route="unmatched"} 1`)
	wantLine(t, body, `cardout_http_requests_total{code="404",method="GET",route="unmatched"} 1`)
	if strings.Contains(body, "PROPFIND") || strings.Contains(body, "/no/such/page") {
		t.Errorf("metrics carry a raw method or path:\n%s", body)
	}
}

func TestMetricsDrainingGauge(t *testing.T) {
	d := &reqctx.Drain{}
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithDrain(d))
	wantLine(t, scrape(t, h), "cardout_draining 0")
	d.Start()
	wantLine(t, scrape(t, h), "cardout_draining 1")
}

func TestMetricsRemoteRefused(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := gated(t, h, method, "203.0.113.9:4321")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "cardout_") {
			t.Errorf("remote %s /metrics = %d, want 404 without metrics", method, rec.Code)
		}
	}
}

func TestMetricsMergeChecks(t *testing.T) {
	e := uitest.NewAPI(t)
	body := scrape(t, e.H)
	for _, r := range []string{mergecheck.ResultOK, mergecheck.ResultUnreadable, mergecheck.ResultError} {
		wantLine(t, body, `cardout_merge_checks_total{result="`+r+`"} 0`)
	}
	e.Seed(t)
	e.Rd.SetErr("https://example.invalid/cmj/cardout", &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	e.Do(t, http.MethodPost, "/api/v1/repos/"+apptest.RepoA+"/refresh", "")
	e.Do(t, http.MethodPost, "/api/v1/repos/NOSUCH00/refresh", "")
	body = scrape(t, e.H)
	wantLine(t, body, `cardout_merge_checks_total{result="ok"} 2`)
	wantLine(t, body, `cardout_merge_checks_total{result="unreadable"} 1`)
	wantLine(t, body, `cardout_merge_checks_total{result="error"} 1`)
}

func TestMetricsSSEStreamsGauge(t *testing.T) {
	b := notify.NewBroker(zerolog.Nop(), notify.DefaultCaps)
	m := ops.NewMetrics(b, nil, new(atomic.Int64))
	r := gin.New()
	m.Register(r)
	_, cancel, ok := b.Subscribe(notify.Subscriber{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA})
	if !ok {
		t.Fatal("subscribe refused")
	}
	wantLine(t, scrape(t, r), "cardout_sse_streams 1")
	cancel()
	wantLine(t, scrape(t, r), "cardout_sse_streams 0")
}

func TestMetricsMCPWaitersGauge(t *testing.T) {
	waiters := new(atomic.Int64)
	m := ops.NewMetrics(notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), nil, waiters)
	r := gin.New()
	m.Register(r)
	wantLine(t, scrape(t, r), "cardout_mcp_waiters 0")
	waiters.Add(2)
	wantLine(t, scrape(t, r), "cardout_mcp_waiters 2")
}
