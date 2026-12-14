// The report of a run: thresholds, measurements, verdicts and the JSON and Markdown files.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// defaultThresholds are the absolute upper bounds each scenario metric must stay at or under,
// keyed <scenario>.<metric>; about three times the values measured on a laptop, and --set
// overrides them.
var defaultThresholds = map[string]float64{
	// A card change wakes card_wait, which reads the store at most once per 500 ms: a card queued
	// right after it was filed reaches a waiter when that interval ends, within about 500 ms.
	cardWaitName + ".latency_p95_ms": 1500,
	cardWaitName + ".latency_p99_ms": 1500,
	cardWaitName + ".error_rate":     0,
	// A call past the cap is refused without waiting: a few ms measured, floored at 500 ms for
	// noisy CI runners, far under the 1 s an accepted overflow call would wait.
	cardWaitName + ".busy_p95_ms":       500,
	cardWaitName + ".overflow_accepted": 0,

	// The same as card_wait, with each cap of agent tokens: a call past the token's or the
	// workspace's cap is refused at once, and no other token or workspace is refused.
	capsName + ".latency_p95_ms":              1500,
	capsName + ".latency_p99_ms":              1500,
	capsName + ".error_rate":                  0,
	capsName + ".token_busy_p95_ms":           500,
	capsName + ".token_overflow_accepted":     0,
	capsName + ".workspace_busy_p95_ms":       500,
	capsName + ".workspace_overflow_accepted": 0,
	capsName + ".other_token_refused":         0,
	capsName + ".other_workspace_refused":     0,

	// A stream opens, and one past the workspace's or the server's cap is refused, within a few
	// ms; no stream under the caps is refused, and none past them accepted.
	sseCapsName + ".latency_p95_ms":              1000,
	sseCapsName + ".latency_p99_ms":              2000,
	sseCapsName + ".error_rate":                  0,
	sseCapsName + ".workspace_refused_p95_ms":    500,
	sseCapsName + ".workspace_overflow_accepted": 0,
	sseCapsName + ".other_workspace_refused":     0,
	sseCapsName + ".server_refused_p95_ms":       500,
	sseCapsName + ".server_overflow_accepted":    0,
	sseCapsName + ".reopen_refused":              0,

	// A change reaches every reading stream within a few ms of the write that made it.
	sseName + ".latency_p95_ms":    1000,
	sseName + ".latency_p99_ms":    2000,
	sseName + ".error_rate":        0,
	sseName + ".missed_events":     0,
	sseName + ".leaked_events":     0,
	sseName + ".over_cap_accepted": 0,
	sseName + ".refused_p95_ms":    500,

	// Every MCP call of the race, picks that lose included.
	writesName + ".latency_p95_ms":     2000,
	writesName + ".latency_p99_ms":     5000,
	writesName + ".error_rate":         0,
	writesName + ".inconsistent_cards": 0,

	// A pull_request delivery reads the pull request and its files and sets one status; a push
	// to a repository with no open card reads nothing.
	webhookName + ".latency_p95_ms":            1000,
	webhookName + ".latency_p99_ms":            2000,
	webhookName + ".error_rate":                0,
	webhookName + ".duplicates_processed":      0,
	webhookName + ".bad_signature_accepted":    0,
	webhookName + ".github_calls_per_delivery": 4,
}

// thresholds returns the default thresholds with each SCENARIO.METRIC=MAX of sets applied.
func thresholds(sets []string) (map[string]float64, error) {
	out := make(map[string]float64, len(defaultThresholds))
	for k, v := range defaultThresholds {
		out[k] = v
	}
	for _, s := range sets {
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return nil, fmt.Errorf("--set %q: want SCENARIO.METRIC=MAX", s)
		}
		if _, known := out[k]; !known {
			return nil, fmt.Errorf("--set %q: unknown threshold %s", s, k)
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("--set %q: %q is not a number", s, v)
		}
		out[k] = f
	}
	return out, nil
}

// Report is the whole run, written as report.json.
type Report struct {
	Started         time.Time   `json:"started"`
	DurationSeconds float64     `json:"durationSeconds"`
	DB              string      `json:"db"`
	Pass            bool        `json:"pass"`
	Scenarios       []*Scenario `json:"scenarios"`
}

// Scenario is one scenario's parameters, measurements and verdict.
type Scenario struct {
	Name            string             `json:"name"`
	Params          map[string]any     `json:"params"`
	Latency         Percentiles        `json:"latencyMs"`
	Requests        int                `json:"requests"`
	Errors          int                `json:"errors"`
	ErrorRate       float64            `json:"errorRate"`
	Throughput      float64            `json:"throughputPerSecond"`
	DurationSeconds float64            `json:"durationSeconds"`
	Metrics         map[string]float64 `json:"metrics"`
	Checks          []Check            `json:"checks"`
	Failures        []string           `json:"failures,omitempty"`
	Pass            bool               `json:"pass"`
}

// Check is one metric against its threshold.
type Check struct {
	Metric string  `json:"metric"`
	Value  float64 `json:"value"`
	Max    float64 `json:"max"`
	Pass   bool    `json:"pass"`
}

// Percentiles are latencies in milliseconds.
type Percentiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

// percentiles returns the nearest-rank percentiles of ds, zero when ds is empty.
func percentiles(ds []time.Duration) Percentiles {
	if len(ds) == 0 {
		return Percentiles{}
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	at := func(p float64) float64 {
		i := max(int(math.Ceil(p/100*float64(len(s))))-1, 0)
		return ms(s[i])
	}
	return Percentiles{P50: at(50), P95: at(95), P99: at(99), Max: ms(s[len(s)-1])}
}

func ms(d time.Duration) float64 {
	return math.Round(float64(d)/float64(time.Millisecond)*10) / 10
}

// judge checks every metric that has a threshold and sets Pass; a scenario with Failures (a
// correctness problem found while running) fails too.
func (s *Scenario) judge(limits map[string]float64) {
	s.Pass = len(s.Failures) == 0
	s.Checks = nil
	names := make([]string, 0, len(s.Metrics))
	for m := range s.Metrics {
		names = append(names, m)
	}
	slices.Sort(names)
	for _, m := range names {
		limit, ok := limits[s.Name+"."+m]
		if !ok {
			continue
		}
		c := Check{Metric: m, Value: s.Metrics[m], Max: limit, Pass: s.Metrics[m] <= limit}
		s.Pass = s.Pass && c.Pass
		s.Checks = append(s.Checks, c)
	}
}

// write saves report.json and summary.md in dir and prints the summary to w.
func (r *Report) write(dir string, w io.Writer) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	md := r.markdown()
	if err := os.WriteFile(filepath.Join(dir, "summary.md"), []byte(md), 0o644); err != nil {
		return err
	}
	_, err = io.WriteString(w, md)
	return err
}

func verdict(pass bool) string {
	if pass {
		return "PASS"
	}
	return "FAIL"
}

// markdown renders the report as the summary: one table of scenarios, then each one's checks.
func (r *Report) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# CardOut stress: %s\n\n", verdict(r.Pass))
	fmt.Fprintf(&b, "Database `%s`, %s, took %.1f s.\n\n", r.DB, r.Started.Format(time.RFC3339), r.DurationSeconds)
	b.WriteString("| Scenario | Result | Requests | Error rate | Throughput/s | p50 ms | p95 ms | p99 ms |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range r.Scenarios {
		fmt.Fprintf(&b, "| `%s` | %s | %d | %.4f | %.2f | %.1f | %.1f | %.1f |\n", s.Name, verdict(s.Pass),
			s.Requests, s.ErrorRate, s.Throughput, s.Latency.P50, s.Latency.P95, s.Latency.P99)
	}
	for _, s := range r.Scenarios {
		fmt.Fprintf(&b, "\n## `%s`: %s\n\n", s.Name, verdict(s.Pass))
		params := make([]string, 0, len(s.Params))
		for k, v := range s.Params {
			params = append(params, fmt.Sprintf("`%s`=%v", k, v))
		}
		slices.Sort(params)
		fmt.Fprintf(&b, "Parameters: %s.\n\n", strings.Join(params, ", "))
		b.WriteString("| Metric | Value | Max | Result |\n| --- | ---: | ---: | --- |\n")
		for _, c := range s.Checks {
			fmt.Fprintf(&b, "| `%s` | %g | %g | %s |\n", c.Metric, c.Value, c.Max, verdict(c.Pass))
		}
		for _, f := range s.Failures {
			fmt.Fprintf(&b, "\n- FAIL: %s", f)
		}
		if len(s.Failures) > 0 {
			b.WriteString("\n")
		}
	}
	return b.String()
}
