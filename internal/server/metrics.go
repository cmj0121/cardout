package server

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/cmj0121/cardout/internal/version"
)

// metricsPath is where the Prometheus metrics are served; remoteGate keeps it loopback only, and service mode needs authentication.
const metricsPath = "/metrics"

// eventsRoute and allEventsRoute are the route templates of the SSE event streams.
const eventsRoute, allEventsRoute = "/api/v1/repos/:hash/events", "/api/v1/events"

// Merge-check results, the only values of cardout_merge_checks_total's result label.
const (
	checkOK         = "ok"
	checkUnreadable = "unreadable"
	checkError      = "error"
)

// metrics holds the server's collectors on a private registry.
type metrics struct {
	reg      *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	checks   *prometheus.CounterVec
}

// newMetrics registers the runtime, build, HTTP, stream, merge-check and drain collectors.
func newMetrics(b *Broker, d *Drain, waiters *atomic.Int64) *metrics {
	m := &metrics{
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
	for _, r := range []string{checkOK, checkUnreadable, checkError} {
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

// register serves the registry at metricsPath.
func (m *metrics) register(r *gin.Engine) {
	h := gin.WrapH(promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{}))
	r.GET(metricsPath, h)
	r.HEAD(metricsPath, h)
}

// middleware counts every request but /metrics and times all but the long-lived streams.
func (m *metrics) middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == metricsPath {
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

// mergeCheck counts one merge-check result; a nil metrics counts nothing.
func (m *metrics) mergeCheck(result string) {
	if m != nil {
		m.checks.WithLabelValues(result).Inc()
	}
}

// checkResult maps a refresh outcome to a merge-check result.
func checkResult(read bool, err error) string {
	switch {
	case err != nil:
		return checkError
	case read:
		return checkOK
	}
	return checkUnreadable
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
