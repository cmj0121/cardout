package ops_test

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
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

// fakeDB is a Database whose pool state and table sizes the test sets.
type fakeDB struct {
	mu      sync.Mutex
	stats   sql.DBStats
	rows    map[string]int64
	err     error
	hold    chan struct{} // when set, TableRows waits for it to close or for its context to end
	panics  bool
	started int // TableRows calls begun
	ended   int // and returned
}

func (f *fakeDB) set(fn func(*fakeDB)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeDB) reads() (started, ended int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started, f.ended
}

func (f *fakeDB) Stats() sql.DBStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

func (f *fakeDB) TableRows(ctx context.Context) (map[string]int64, error) {
	f.mu.Lock()
	f.started++
	hold, panics := f.hold, f.panics
	f.mu.Unlock()
	defer f.set(func(f *fakeDB) { f.ended++ })
	if panics {
		panic("boom")
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.rows), f.err
}

// dbEnv serves the metrics of db alone, its collector on a clock the test moves.
type dbEnv struct {
	t  *testing.T
	db *fakeDB
	h  http.Handler

	mu  sync.Mutex
	now time.Time
}

func newDBEnv(t *testing.T, db *fakeDB) *dbEnv {
	t.Helper()
	e := &dbEnv{t: t, db: db, now: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)}
	m := ops.NewMetrics(notify.NewBroker(zerolog.Nop(), notify.DefaultCaps), nil, new(atomic.Int64))
	m.DatabaseAt(db, zerolog.Nop(), func() time.Time {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.now
	})
	r := gin.New()
	m.Register(r)
	e.h = r
	return e
}

func (e *dbEnv) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// read waits until n reads of the table sizes have ended, the cache holding what they left.
func (e *dbEnv) read(n int) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ended := e.db.reads(); ended >= n {
			break
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the table sizes were not read %d times", n)
		}
		time.Sleep(time.Millisecond)
	}
	// The collector stores a read's result just after the store returns it.
	time.Sleep(20 * time.Millisecond)
}

// quick scrapes, failing when the scrape took long enough to have waited for the database.
func (e *dbEnv) quick() string {
	e.t.Helper()
	start := time.Now()
	body := scrape(e.t, e.h)
	if took := time.Since(start); took > time.Second {
		e.t.Fatalf("a scrape took %s", took)
	}
	return body
}

func TestMetricsDatabasePool(t *testing.T) {
	db := &fakeDB{stats: sql.DBStats{MaxOpenConnections: 10, InUse: 3, Idle: 2, WaitCount: 7, WaitDuration: 1500 * time.Millisecond}}
	e := newDBEnv(t, db)
	body := e.quick()
	for _, line := range []string{
		`cardout_db_connections{state="in_use"} 3`, `cardout_db_connections{state="idle"} 2`,
		"cardout_db_max_open_connections 10", "cardout_db_wait_count_total 7", "cardout_db_wait_duration_seconds_total 1.5",
		"# TYPE cardout_db_connections gauge", "# TYPE cardout_db_max_open_connections gauge",
		"# TYPE cardout_db_wait_count_total counter", "# TYPE cardout_db_wait_duration_seconds_total counter",
	} {
		wantLine(t, body, line)
	}
	db.set(func(f *fakeDB) {
		f.stats = sql.DBStats{MaxOpenConnections: 10, InUse: 9, Idle: 0, WaitCount: 8, WaitDuration: 2 * time.Second}
	})
	body = e.quick()
	for _, line := range []string{
		`cardout_db_connections{state="in_use"} 9`, `cardout_db_connections{state="idle"} 0`,
		"cardout_db_wait_count_total 8", "cardout_db_wait_duration_seconds_total 2",
	} {
		wantLine(t, body, line)
	}
}

// TestMetricsTableRowsCached: the table sizes are read when the collector is registered and
// then once per ten minutes however often the metrics are scraped; only the two tables are
// served, whatever the store names, and a table the store leaves out has no series.
func TestMetricsTableRowsCached(t *testing.T) {
	db := &fakeDB{rows: map[string]int64{"audit_log": 12, "activity": 340, "users": 5}}
	e := newDBEnv(t, db)
	e.read(1)
	for range 3 {
		body := e.quick()
		wantLine(t, body, `cardout_table_rows{table="audit_log"} 12`)
		wantLine(t, body, `cardout_table_rows{table="activity"} 340`)
		wantLine(t, body, "# TYPE cardout_table_rows gauge")
		if strings.Contains(body, "users") {
			t.Fatalf("metrics name a table outside the set:\n%s", body)
		}
	}
	db.set(func(f *fakeDB) { f.rows = map[string]int64{"activity": 400} })
	e.advance(ops.TableRowsTTL - time.Second)
	wantLine(t, e.quick(), `cardout_table_rows{table="activity"} 340`)
	time.Sleep(20 * time.Millisecond)
	if started, _ := db.reads(); started != 1 {
		t.Fatalf("table sizes read %d times within ten minutes, want 1", started)
	}
	e.advance(time.Second)
	wantLine(t, e.quick(), `cardout_table_rows{table="activity"} 340`) // the scrape that finds them due serves the old ones
	e.read(2)
	body := e.quick()
	wantLine(t, body, `cardout_table_rows{table="activity"} 400`)
	if strings.Contains(body, `table="audit_log"`) {
		t.Fatalf("a table the store did not size is served:\n%s", body)
	}
	if started, _ := db.reads(); started != 2 {
		t.Fatalf("table sizes read %d times after ten minutes, want 2", started)
	}
}

// TestMetricsTableRowsError: a failed read fails no scrape; it keeps the last sizes, or serves
// none before the first, and the next read is a whole ten minutes later.
func TestMetricsTableRowsError(t *testing.T) {
	db := &fakeDB{err: errors.New("boom")}
	e := newDBEnv(t, db)
	e.read(1)
	body := e.quick()
	wantLine(t, body, "cardout_db_max_open_connections 0")
	if strings.Contains(body, "cardout_table_rows{") {
		t.Fatalf("table sizes served before any was read:\n%s", body)
	}
	db.set(func(f *fakeDB) { f.err, f.rows = nil, map[string]int64{"audit_log": 1, "activity": 2} })
	e.advance(ops.TableRowsTTL - time.Second)
	e.quick()
	time.Sleep(20 * time.Millisecond)
	if started, _ := db.reads(); started != 1 {
		t.Fatalf("a failed read was retried within ten minutes: %d reads", started)
	}
	e.advance(time.Second)
	e.quick()
	e.read(2)
	wantLine(t, e.quick(), `cardout_table_rows{table="activity"} 2`)
	db.set(func(f *fakeDB) { f.err = errors.New("boom") })
	e.advance(ops.TableRowsTTL)
	e.quick()
	e.read(3)
	body = e.quick()
	wantLine(t, body, `cardout_table_rows{table="audit_log"} 1`)
	wantLine(t, body, `cardout_table_rows{table="activity"} 2`)
}

// TestMetricsTableRowsSlowDatabase: while the database does not answer, every scrape answers at
// once with the pool's state and the last sizes, and however many scrapes come, at once or in
// turn, one read is in progress; its answer is served once it comes.
func TestMetricsTableRowsSlowDatabase(t *testing.T) {
	hold := make(chan struct{})
	db := &fakeDB{hold: hold, stats: sql.DBStats{MaxOpenConnections: 4}, rows: map[string]int64{"audit_log": 9}}
	e := newDBEnv(t, db)
	var wg sync.WaitGroup
	start := time.Now()
	for range 20 {
		wg.Go(func() {
			body := e.quick()
			wantLine(t, body, "cardout_db_max_open_connections 4")
			if strings.Contains(body, "cardout_table_rows{") {
				t.Errorf("table sizes served while the first read waits:\n%s", body)
			}
		})
	}
	wg.Wait()
	for range 3 {
		e.quick()
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("scrapes of a silent database took %s", took)
	}
	if started, ended := db.reads(); started != 1 || ended != 0 {
		t.Fatalf("reads of a silent database: %d started, %d ended, want 1 in progress", started, ended)
	}
	close(hold)
	e.read(1)
	wantLine(t, e.quick(), `cardout_table_rows{table="audit_log"} 9`)
}

// TestMetricsTableRowsTimeout: a read the database never answers is given up after the timeout,
// so no goroutine waits on it for ever, and the next is ten minutes later.
func TestMetricsTableRowsTimeout(t *testing.T) {
	defer ops.SetTableRowsTimeout(50 * time.Millisecond)()
	db := &fakeDB{hold: make(chan struct{})}
	e := newDBEnv(t, db)
	e.read(1)
	e.quick()
	time.Sleep(20 * time.Millisecond)
	if started, _ := db.reads(); started != 1 {
		t.Fatalf("a timed-out read was retried at once: %d reads", started)
	}
	e.advance(ops.TableRowsTTL)
	e.quick()
	e.read(2)
}

// TestMetricsTableRowsPanic: a read that panics ends neither the process nor the reads to come.
func TestMetricsTableRowsPanic(t *testing.T) {
	db := &fakeDB{panics: true, rows: map[string]int64{"activity": 3}}
	e := newDBEnv(t, db)
	e.read(1)
	db.set(func(f *fakeDB) { f.panics = false })
	e.advance(ops.TableRowsTTL)
	e.quick()
	e.read(2)
	wantLine(t, e.quick(), `cardout_table_rows{table="activity"} 3`)
}

// metricValue is the value of the series line names in body.
func metricValue(t *testing.T, body, series string) float64 {
	t.Helper()
	for l := range strings.SplitSeq(body, "\n") {
		if v, ok := strings.CutPrefix(l, series+" "); ok {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				t.Fatalf("%s = %q", series, v)
			}
			return n
		}
	}
	t.Fatalf("metrics lack %s", series)
	return 0
}

// TestMetricsOfTheStore: the server serves its own store's pool and table sizes.
func TestMetricsOfTheStore(t *testing.T) {
	e := uitest.NewAPI(t)
	body := scrape(t, e.H)
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(body, `cardout_table_rows{table="activity"}`); body = scrape(t, e.H) {
		if time.Now().After(deadline) {
			t.Fatalf("the table sizes were never served:\n%s", body)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := metricValue(t, body, "cardout_db_max_open_connections"); n < 1 {
		t.Errorf("cardout_db_max_open_connections = %v, want the pool's bound", n)
	}
	metricValue(t, body, `cardout_table_rows{table="audit_log"}`)
	metricValue(t, body, `cardout_db_connections{state="in_use"}`)
	metricValue(t, body, `cardout_db_connections{state="idle"}`)
	metricValue(t, body, "cardout_db_wait_count_total")
	metricValue(t, body, "cardout_db_wait_duration_seconds_total")
}

// TestMetricsFailureCounters: every series of the failure counters is served at 0 with or
// without counters of the caller's, and the caller's move them; a word outside a label's set
// never becomes a label.
func TestMetricsFailureCounters(t *testing.T) {
	classes := []string{"rate_limited", "unauthorized", "not_found", "server", "network", "other"}
	zero := func(body string) {
		t.Helper()
		for _, class := range classes {
			wantLine(t, body, `cardout_github_api_errors_total{class="`+class+`"} 0`)
		}
		wantLine(t, body, "cardout_github_rate_limit_pauses_total 0")
		wantLine(t, body, `cardout_admin_alert_failures_total{channel="slack"} 0`)
		wantLine(t, body, `cardout_admin_alert_failures_total{channel="telegram"} 0`)
		for _, result := range []string{"created", "found", "failed", "held"} {
			wantLine(t, body, `cardout_issue_creates_total{result="`+result+`"} 0`)
		}
		wantLine(t, body, "cardout_issues_waiting 0")
	}
	zero(scrape(t, uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))))

	c := ops.NewCounters()
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithCounters(c))
	zero(scrape(t, h))
	for i, class := range []string{
		gitsrc.ClassRateLimited, gitsrc.ClassUnauthorized, gitsrc.ClassNotFound,
		gitsrc.ClassServer, gitsrc.ClassNetwork, gitsrc.ClassOther,
	} {
		if class != classes[i] {
			t.Fatalf("class %d = %q, want %q", i, class, classes[i])
		}
		for range i + 1 {
			c.GitHubError(class)
		}
	}
	c.GitHubError("https://example.invalid/secret")
	c.GitHubRateLimitPause()
	c.GitHubRateLimitPause()
	c.AlertFailure(adminalert.ChannelSlack)
	c.AlertFailure(adminalert.ChannelTelegram)
	c.AlertFailure(adminalert.ChannelTelegram)
	c.AlertFailure("https://hooks.example.invalid/secret")
	c.IssueCreate("created")
	c.IssueCreate("created")
	c.IssueCreate("held")
	c.IssueCreate("https://example.invalid/issue")
	c.IssuesWaiting(9)
	c.IssuesWaiting(7)
	body := scrape(t, h)
	for i, class := range classes[:5] {
		wantLine(t, body, `cardout_github_api_errors_total{class="`+class+`"} `+strconv.Itoa(i+1))
	}
	wantLine(t, body, `cardout_github_api_errors_total{class="other"} 7`)
	wantLine(t, body, "cardout_github_rate_limit_pauses_total 2")
	wantLine(t, body, `cardout_admin_alert_failures_total{channel="slack"} 1`)
	wantLine(t, body, `cardout_admin_alert_failures_total{channel="telegram"} 2`)
	wantLine(t, body, `cardout_issue_creates_total{result="created"} 2`)
	wantLine(t, body, `cardout_issue_creates_total{result="held"} 1`)
	wantLine(t, body, "cardout_issues_waiting 7")
	if strings.Contains(body, "example.invalid") {
		t.Fatalf("metrics carry a word outside a label's set:\n%s", body)
	}
}
