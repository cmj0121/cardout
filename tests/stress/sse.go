// The event-stream scenario: fills the stream caps, then measures how fast open streams see filed cards.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const sseName = "sse_fanout"

const streamsMetric = "cardout_sse_streams"

// allRepos is the repo of the stream of every repo's changes, /events.
const allRepos = ""

// sse_fanout load: cardout holds at most repoStreams event streams per repo and memberStreams
// per member. Without a sign-in every stream is the same member; sse_caps, signed in as several
// members, checks the per-workspace and server-wide caps above them.
var (
	repoStreams   = 16
	memberStreams = 32
	slowStreams   = 4   // of the repo's streams, ones that never read past ready
	sseCards      = 100 // cards filed each round
	sseWriters    = 4
)

// stream is one open event stream and the card keys its change events named, with when.
type stream struct {
	body   io.ReadCloser
	r      *bufio.Reader
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	seen    map[string]time.Time
	resyncs int
}

// openStream opens repo's event stream (allRepos for every repo's) in c's workspace and reads up
// to its ready event. A refusal returns a nil stream with the status; took is how long the
// answer took.
func (c *client) openStream(ctx context.Context, repo string) (st *stream, status int, took time.Duration, err error) {
	path := "/events"
	if repo != allRepos {
		path = "/repos/" + repo + path
	}
	if c.ws != "" {
		path = "/w/" + c.ws + path
	}
	sctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.base+"/api/v1"+path, nil)
	if err != nil {
		cancel()
		return nil, 0, 0, err
	}
	hc := *c.hc
	hc.Timeout = 0 // a stream outlives any request timeout; cancel ends it
	t := time.Now()
	resp, err := hc.Do(req)
	if err != nil {
		cancel()
		return nil, 0, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		cancel()
		return nil, resp.StatusCode, time.Since(t), nil
	}
	st = &stream{body: resp.Body, r: bufio.NewReader(resp.Body), cancel: cancel, done: make(chan struct{}), seen: map[string]time.Time{}}
	for {
		line, err := st.r.ReadString('\n')
		if err != nil {
			st.close()
			return nil, resp.StatusCode, time.Since(t), fmt.Errorf("stream ended before ready: %w", err)
		}
		if strings.TrimSpace(line) == "event: ready" {
			return st, resp.StatusCode, time.Since(t), nil
		}
	}
}

// read records the card keys of the change events until the stream ends.
func (st *stream) read() {
	defer close(st.done)
	event := ""
	for {
		line, err := st.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			event = ""
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case event == "change" && strings.HasPrefix(line, "data: "):
			st.change(strings.TrimPrefix(line, "data: "), time.Now())
		}
	}
}

func (st *stream) change(data string, at time.Time) {
	var ch struct {
		Kind string   `json:"kind"`
		Keys []string `json:"keys"`
	}
	if json.Unmarshal([]byte(data), &ch) != nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if ch.Kind == "resync" {
		st.resyncs++
	}
	for _, k := range ch.Keys {
		if _, ok := st.seen[k]; !ok {
			st.seen[k] = at
		}
	}
}

// got returns when the stream saw key.
func (st *stream) got(key string) (time.Time, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	at, ok := st.seen[key]
	return at, ok
}

func (st *stream) close() {
	st.cancel()
	st.body.Close()
}

// runSSE fills a repo's event-stream cap, with some streams that never read, checks one more is
// refused, fills the member cap from a second repo and checks a third repo's stream is refused
// too; then it files cards in the first repo and measures how long each reading stream takes to
// see them and how many it misses, and that the second repo's streams see none of them.
func runSSE(ctx context.Context, t *target, rounds int) (*Scenario, error) {
	var hashes [3]string
	for i, name := range []string{"sse-a", "sse-b", "sse-c"} {
		h, err := t.c.registerRepo(ctx, "cardout-stress", name)
		if err != nil {
			return nil, err
		}
		hashes[i] = h
	}
	a, b, other := hashes[0], hashes[1], hashes[2]
	s := &Scenario{Name: sseName, Params: map[string]any{
		"rounds": rounds, "repoStreams": repoStreams, "memberStreams": memberStreams, "slowStreams": slowStreams,
		"cards": sseCards, "writers": sseWriters,
	}}
	var latencies, refused []time.Duration
	missed, leaked, resyncs, overAccepted := 0, 0, 0, 0
	fail := func(format string, args ...any) {
		s.Errors++
		s.Failures = append(s.Failures, fmt.Sprintf(format, args...))
	}
	began := time.Now()
	for round := range rounds {
		var all, reading, others []*stream
		open := func(repo string, n int, read bool) error {
			for range n {
				st, code, _, err := t.c.openStream(ctx, repo)
				if err != nil {
					return err
				}
				if st == nil {
					fail("round %d: a stream under the cap was refused %d", round+1, code)
					continue
				}
				all = append(all, st)
				if read {
					go st.read()
				}
				if read && repo == a {
					reading = append(reading, st)
				} else if read {
					others = append(others, st)
				}
			}
			return nil
		}
		over := func(repo, cap string) error {
			st, code, took, err := t.c.openStream(ctx, repo)
			switch {
			case err != nil:
				return err
			case st != nil:
				st.close()
				overAccepted++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: a stream past the %s cap was accepted", round+1, cap))
			case code != http.StatusServiceUnavailable:
				fail("round %d: a stream past the %s cap answered %d, want 503", round+1, cap, code)
			default:
				refused = append(refused, took)
			}
			return nil
		}
		err := open(a, slowStreams, false)
		if err == nil {
			err = open(a, repoStreams-slowStreams, true)
		}
		if err == nil {
			err = over(a, "repo")
		}
		if err == nil {
			err = open(b, memberStreams-repoStreams, true)
		}
		if err == nil {
			err = over(other, "member")
		}
		if err != nil {
			for _, st := range all {
				st.close()
			}
			return nil, err
		}

		var mu sync.Mutex
		filed := map[string]time.Time{}
		parallel(sseCards, sseWriters, func(i int) {
			at := time.Now()
			key, err := t.c.fileTask(ctx, a, fmt.Sprintf("sse round %d card %d", round+1, i+1))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fail("round %d: file a card: %v", round+1, err)
				return
			}
			filed[key] = at
		})
		deadline := time.Now().Add(settleTimeout)
		for !seenAll(reading, filed) && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				deadline = time.Now()
			case <-time.After(25 * time.Millisecond):
			}
		}
		for _, st := range reading {
			for key, at := range filed {
				if got, ok := st.got(key); ok {
					latencies = append(latencies, got.Sub(at))
				} else {
					missed++
				}
			}
		}
		for _, st := range others {
			for key := range filed {
				if _, ok := st.got(key); ok {
					leaked++
				}
			}
		}
		for _, st := range all {
			st.close()
			st.mu.Lock()
			resyncs += st.resyncs
			st.mu.Unlock()
		}
		for _, st := range append(reading, others...) {
			<-st.done
		}
		if err := settleGauge(ctx, t.c, streamsMetric, func(n float64) bool { return n == 0 }); err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("round %d: the event streams were not given back: %v", round+1, err))
		}
	}
	if missed > 0 {
		s.Failures = append(s.Failures, fmt.Sprintf("the reading streams missed %d change events", missed))
	}
	s.DurationSeconds = time.Since(began).Seconds()
	s.Requests = rounds * (memberStreams + 2 + sseCards)
	s.ErrorRate = float64(s.Errors) / float64(s.Requests)
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(latencies)
	r := percentiles(refused)
	s.Metrics = map[string]float64{
		"latency_p50_ms":    s.Latency.P50,
		"latency_p95_ms":    s.Latency.P95,
		"latency_p99_ms":    s.Latency.P99,
		"error_rate":        s.ErrorRate,
		"missed_events":     float64(missed),
		"leaked_events":     float64(leaked),
		"resyncs":           float64(resyncs),
		"over_cap_accepted": float64(overAccepted),
		"refused_p95_ms":    r.P95,
	}
	return s, nil
}

// seenAll reports whether every stream saw every key.
func seenAll(streams []*stream, keys map[string]time.Time) bool {
	for _, st := range streams {
		for k := range keys {
			if _, ok := st.got(k); !ok {
				return false
			}
		}
	}
	return true
}
