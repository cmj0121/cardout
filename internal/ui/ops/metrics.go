// Package ops holds what operating the server needs of it: the probes, the metrics, the request ids
// and log, the rate limits, the SEO pages and the skill files.
package ops

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/issuesync"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/cmj0121/cardout/internal/version"
)

// eventsRoute and allEventsRoute are the route templates of the SSE event streams.
const eventsRoute, allEventsRoute = "/api/v1/repos/:hash/events", "/api/v1/events"

// Metrics holds the server's collectors on a private registry.
type Metrics struct {
	reg      *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	checks   *prometheus.CounterVec
}

// NewMetrics registers the runtime, build, HTTP, stream, merge-check and drain collectors.
func NewMetrics(b *notify.Broker, d *reqctx.Drain, waiters *atomic.Int64) *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cardout_http_requests_total",
			Help: "HTTP requests served, by method, route template and status code.",
		}, []string{"method", "route", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "cardout_http_request_duration_seconds",
			Help:    "HTTP request latency, by method and route template; long-lived streams are excluded.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		checks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cardout_merge_checks_total",
			Help: "Repository reads and merge checks, by result (ok, unreadable, error).",
		}, []string{"result"}),
	}
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "cardout_build_info",
		Help: "Build version and commit; always 1.",
	}, []string{"version", "commit"})
	build.WithLabelValues(version.Version, version.Commit).Set(1)
	for _, r := range []string{mergecheck.ResultOK, mergecheck.ResultUnreadable, mergecheck.ResultError} {
		m.checks.WithLabelValues(r)
	}
	m.reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		build, m.requests, m.duration, m.checks,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "cardout_sse_streams",
			Help: "Open event streams.",
		}, func() float64 { return float64(b.Streams()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "cardout_mcp_waiters",
			Help: "MCP card_wait calls in progress.",
		}, func() float64 { return float64(waiters.Load()) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "cardout_draining",
			Help: "1 once the server has begun draining, else 0.",
		}, func() float64 {
			if d.Draining() {
				return 1
			}
			return 0
		}),
	)
	return m
}

// Register serves the registry at surface.Metrics.
func (m *Metrics) Register(r *gin.Engine) {
	h := gin.WrapH(promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{}))
	r.GET(surface.Metrics, h)
	r.HEAD(surface.Metrics, h)
}

// Middleware counts every request but /metrics and times all but the long-lived streams.
func (m *Metrics) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == surface.Metrics {
			return
		}
		if route == "" {
			route = "unmatched"
		}
		method := normalizeMethod(c.Request.Method)
		m.requests.WithLabelValues(method, route, strconv.Itoa(c.Writer.Status())).Inc()
		if !isStream(c.Request.Method, route) {
			m.duration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
		}
	}
}

// MergeCheck counts one merge-check result: mergecheck.ResultOK, ResultUnreadable or ResultError,
// the only values of cardout_merge_checks_total's result label.
func (m *Metrics) MergeCheck(result string) {
	m.checks.WithLabelValues(result).Inc()
}

// Database is what the database collectors read: the store.
type Database interface {
	Stats() sql.DBStats
	TableRows(ctx context.Context) (map[string]int64, error)
}

// Database registers the connection pool and table size collectors of db, and starts the
// first read of the table sizes; logger hears of a read that panics.
func (m *Metrics) Database(db Database, logger zerolog.Logger) {
	m.database(db, logger, time.Now)
}

func (m *Metrics) database(db Database, logger zerolog.Logger, now func() time.Time) {
	c := &dbCollector{db: db, logger: logger, now: now}
	m.reg.MustRegister(c)
	c.tableRows()
}

// Count registers c's counters.
func (m *Metrics) Count(c *Counters) {
	m.reg.MustRegister(c.githubErrors, c.githubPauses, c.alertFailures, c.issueCreates, c.issuesWaiting)
}

// The labels the counters take, each a closed set.
var (
	githubClasses = []string{
		gitsrc.ClassRateLimited, gitsrc.ClassUnauthorized, gitsrc.ClassNotFound,
		gitsrc.ClassServer, gitsrc.ClassNetwork, gitsrc.ClassOther,
	}
	alertChannels = []string{adminalert.ChannelSlack, adminalert.ChannelTelegram}
	issueResults  = []string{issuesync.ResultCreated, issuesync.ResultFound, issuesync.ResultFailed, issuesync.ResultHeld}
	sizedTables   = []string{"audit_log", "activity"}
)

// Counters count the failures of what the server calls out to, the GitHub API and the admin alert
// channels, and the GitHub issues it creates. They are built before the clients they count for, which are handed their
// methods as plain callbacks, and before the Metrics that serve them; see Metrics.Count.
type Counters struct {
	githubErrors  *prometheus.CounterVec
	githubPauses  prometheus.Counter
	alertFailures *prometheus.CounterVec
	issueCreates  *prometheus.CounterVec
	issuesWaiting prometheus.Gauge
}

// NewCounters returns the counters, every series of them at 0.
func NewCounters() *Counters {
	c := &Counters{
		githubErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cardout_github_api_errors_total",
			Help: "GitHub API requests that failed their caller, by class (rate_limited, unauthorized, not_found, server, network, other).",
		}, []string{"class"}),
		githubPauses: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cardout_github_rate_limit_pauses_total",
			Help: "Back-offs begun on a GitHub rate limit, during which no request is made with the limited token.",
		}),
		alertFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cardout_admin_alert_failures_total",
			Help: "Admin alerts given up on a channel (slack, telegram), refused or still failing after the last retry.",
		}, []string{"channel"}),
		issueCreates: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "cardout_issue_creates_total",
			Help: "GitHub issue creates of cards, by result: created, found (an earlier one had worked), failed (tried again later), held (a repository put off by a rate limit or the create budget).",
		}, []string{"result"}),
		issuesWaiting: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "cardout_issues_waiting",
			Help: "Cards waiting for their GitHub issue, in repositories whose github.issue_sync is all; read at least once a minute.",
		}),
	}
	for _, result := range issueResults {
		c.issueCreates.WithLabelValues(result)
	}
	for _, class := range githubClasses {
		c.githubErrors.WithLabelValues(class)
	}
	for _, ch := range alertChannels {
		c.alertFailures.WithLabelValues(ch)
	}
	return c
}

// GitHubError counts one failed GitHub API request of class, a gitsrc.Class value; any other
// word counts as gitsrc.ClassOther.
func (c *Counters) GitHubError(class string) {
	if !slices.Contains(githubClasses, class) {
		class = gitsrc.ClassOther
	}
	c.githubErrors.WithLabelValues(class).Inc()
}

// GitHubRateLimitPause counts one back-off begun on a GitHub rate limit.
func (c *Counters) GitHubRateLimitPause() { c.githubPauses.Inc() }

// AlertFailure counts one admin alert given up on channel, adminalert.ChannelSlack or
// ChannelTelegram; any other word is not a channel and counts nothing.
func (c *Counters) AlertFailure(channel string) {
	if slices.Contains(alertChannels, channel) {
		c.alertFailures.WithLabelValues(channel).Inc()
	}
}

// IssueCreate counts one issue create that ended in result, an issuesync.Result value; any other word
// counts nothing.
func (c *Counters) IssueCreate(result string) {
	if slices.Contains(issueResults, result) {
		c.issueCreates.WithLabelValues(result).Inc()
	}
}

// IssuesWaiting sets how many cards wait for their GitHub issue.
func (c *Counters) IssuesWaiting(cards int) { c.issuesWaiting.Set(float64(cards)) }

// How the table sizes are read: in the background, again tableRowsTTL after the last read ended,
// whether it succeeded or not, and never for longer than tableRowsTimeout.
const tableRowsTTL = 10 * time.Minute

var tableRowsTimeout = 2 * time.Second

var (
	dbConnsDesc = prometheus.NewDesc("cardout_db_connections",
		"Database connections of the store's pool, by state (in_use, idle).", []string{"state"}, nil)
	dbMaxOpenDesc = prometheus.NewDesc("cardout_db_max_open_connections",
		"Most connections the store's pool opens; 0 is unlimited.", nil, nil)
	dbWaitCountDesc = prometheus.NewDesc("cardout_db_wait_count_total",
		"Times a query waited for a database connection.", nil, nil)
	dbWaitDurationDesc = prometheus.NewDesc("cardout_db_wait_duration_seconds_total",
		"Seconds queries waited for a database connection.", nil, nil)
	tableRowsDesc = prometheus.NewDesc("cardout_table_rows",
		"Estimated rows of the tables that only grow (audit_log, activity), read at most every 10 minutes; absent until first read.",
		[]string{"table"}, nil)
)

// dbCollector reads the pool's state on every scrape and the table sizes from a cache, which a
// goroutine of its own fills: a scrape never waits for the database.
type dbCollector struct {
	db     Database
	logger zerolog.Logger
	now    func() time.Time

	mu      sync.Mutex
	rows    map[string]int64 // the last sizes read; nil until a read succeeds
	next    time.Time        // when they are read again
	reading bool             // a read is in progress; no other starts
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{dbConnsDesc, dbMaxOpenDesc, dbWaitCountDesc, dbWaitDurationDesc, tableRowsDesc} {
		ch <- d
	}
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	st := c.db.Stats()
	ch <- prometheus.MustNewConstMetric(dbConnsDesc, prometheus.GaugeValue, float64(st.InUse), "in_use")
	ch <- prometheus.MustNewConstMetric(dbConnsDesc, prometheus.GaugeValue, float64(st.Idle), "idle")
	ch <- prometheus.MustNewConstMetric(dbMaxOpenDesc, prometheus.GaugeValue, float64(st.MaxOpenConnections))
	ch <- prometheus.MustNewConstMetric(dbWaitCountDesc, prometheus.CounterValue, float64(st.WaitCount))
	ch <- prometheus.MustNewConstMetric(dbWaitDurationDesc, prometheus.CounterValue, st.WaitDuration.Seconds())
	rows := c.tableRows()
	for _, table := range sizedTables {
		if n, ok := rows[table]; ok {
			ch <- prometheus.MustNewConstMetric(tableRowsDesc, prometheus.GaugeValue, float64(n), table)
		}
	}
}

// tableRows answers the cached table sizes at once, a table the store could not size left out,
// and starts reading them again when they are due and no read is in progress.
func (c *dbCollector) tableRows() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.reading && !c.now().Before(c.next) {
		c.reading = true
		safego.Go(c.logger, "table sizes", c.refresh)
	}
	return c.rows
}

// refresh reads the table sizes once. A read that fails, times out or panics keeps the last
// sizes, and the next is a whole tableRowsTTL away all the same.
func (c *dbCollector) refresh() {
	var rows map[string]int64
	read := false
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if read {
			c.rows = rows
		}
		c.reading, c.next = false, c.now().Add(tableRowsTTL)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), tableRowsTimeout)
	defer cancel()
	rows, err := c.db.TableRows(ctx)
	read = err == nil
}

// isStream reports whether a request to route is a long-lived SSE stream.
func isStream(method, route string) bool {
	return route == eventsRoute || route == allEventsRoute || route == "/mcp" && method == http.MethodGet
}

// normalizeMethod bounds the method label to the standard methods and "other".
func normalizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	}
	return "other"
}
