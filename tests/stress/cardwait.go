// The card_wait scenario: fills every waiter slot, then measures how fast a queued card releases them.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const cardWaitName = "card_wait"

// card_wait load: cardout serves at most maxWaiters calls at once and answers the rest busy.
// Without agent tokens only the server-wide cap applies; card_wait_caps (cardwaitcaps.go) signs
// in and mints agent tokens to reach the per-workspace and per-token caps.
var (
	maxWaiters      = 16
	overflowWaiters = 8
	waitSeconds     = 30
	settleTimeout   = 15 * time.Second
)

const waitersMetric = "cardout_mcp_waiters"

type waitResult struct {
	keys []string
	at   time.Time
	err  error
}

// runCardWait fills every card_wait slot, checks that further calls are refused busy at once,
// then queues a card and measures how long each waiter takes to return it.
func runCardWait(ctx context.Context, c *client, rounds int) (*Scenario, error) {
	repo, err := c.registerRepo(ctx, "cardout-stress", "card-wait")
	if err != nil {
		return nil, err
	}
	sessions := make([]*mcp.ClientSession, maxWaiters+overflowWaiters)
	for i := range sessions {
		if sessions[i], err = c.session(ctx); err != nil {
			return nil, err
		}
		defer sessions[i].Close()
	}
	waiters, overflow := sessions[:maxWaiters], sessions[maxWaiters:]

	s := &Scenario{Name: cardWaitName, Params: map[string]any{
		"rounds": rounds, "waiters": maxWaiters, "overflow": overflowWaiters, "timeoutSeconds": waitSeconds,
	}}
	var latencies, busy []time.Duration
	accepted := 0
	began := time.Now()
	for round := range rounds {
		results := make(chan waitResult, len(waiters))
		for _, sess := range waiters {
			go func() { results <- callWait(ctx, sess, repo, waitSeconds) }()
		}
		if err := settle(ctx, c, func(n float64) bool { return n >= float64(maxWaiters) }); err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("round %d: the %d waiters did not all hold a slot: %v", round+1, maxWaiters, err))
		}

		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, sess := range overflow {
			wg.Go(func() {
				refused, d, err := callBusy(ctx, sess, repo)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					s.Errors++
					s.Failures = append(s.Failures, fmt.Sprintf("round %d: a call past the cap failed instead of busy: %v", round+1, err))
				case refused:
					busy = append(busy, d)
				default:
					accepted++
				}
			})
		}
		wg.Wait()

		key, err := c.fileTask(ctx, repo, fmt.Sprintf("card_wait round %d", round+1))
		if err != nil {
			return nil, err
		}
		queued := time.Now()
		if err := c.queue(ctx, key); err != nil {
			return nil, err
		}
		for range waiters {
			r := <-results
			switch {
			case r.err != nil:
				s.Errors++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: waiter: %v", round+1, r.err))
			case len(r.keys) != 1 || r.keys[0] != key:
				s.Errors++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: waiter returned %v, want [%s]", round+1, r.keys, key))
			default:
				latencies = append(latencies, r.at.Sub(queued))
			}
		}
		if err := c.closeCard(ctx, key); err != nil {
			return nil, err
		}
		if err := settle(ctx, c, func(n float64) bool { return n == 0 }); err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("round %d: card_wait slots were not given back: %v", round+1, err))
		}
	}
	s.DurationSeconds = time.Since(began).Seconds()
	s.Requests = rounds * len(sessions)
	s.ErrorRate = float64(s.Errors) / float64(s.Requests)
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(latencies)
	b := percentiles(busy)
	s.Metrics = map[string]float64{
		"latency_p50_ms":    s.Latency.P50,
		"latency_p95_ms":    s.Latency.P95,
		"latency_p99_ms":    s.Latency.P99,
		"error_rate":        s.ErrorRate,
		"busy_p95_ms":       b.P95,
		"busy_rejected":     float64(len(busy)),
		"overflow_accepted": float64(accepted),
	}
	return s, nil
}

// callBusy calls card_wait on repo for one second, as a call past a cap does, and reports
// whether it was refused busy and how long the answer took.
func callBusy(ctx context.Context, sess *mcp.ClientSession, repo string) (busy bool, took time.Duration, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t := time.Now()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "card_wait", Arguments: map[string]any{"repo": repo, "timeout_seconds": 1}})
	took = time.Since(t)
	if err != nil {
		return false, took, err
	}
	return res.IsError && strings.HasPrefix(toolText(res), "busy:"), took, nil
}

// callWait calls card_wait on repo and returns the keys it answered and when.
func callWait(ctx context.Context, sess *mcp.ClientSession, repo string, timeout int) waitResult {
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "card_wait", Arguments: map[string]any{"repo": repo, "timeout_seconds": timeout}})
	at := time.Now()
	if err != nil {
		return waitResult{at: at, err: err}
	}
	if res.IsError {
		return waitResult{at: at, err: errors.New(toolText(res))}
	}
	var out struct {
		Cards []struct {
			Key string `json:"key"`
		} `json:"cards"`
	}
	if err := json.Unmarshal([]byte(toolText(res)), &out); err != nil {
		return waitResult{at: at, err: fmt.Errorf("card_wait answer: %w", err)}
	}
	r := waitResult{at: at, keys: []string{}}
	for _, c := range out.Cards {
		r.keys = append(r.keys, c.Key)
	}
	return r
}

// settle polls the waiters gauge until ok holds, for at most settleTimeout.
func settle(ctx context.Context, c *client, ok func(float64) bool) error {
	return settleGauge(ctx, c, waitersMetric, ok)
}

// settleGauge polls the gauge metric until ok holds, for at most settleTimeout.
func settleGauge(ctx context.Context, c *client, metric string, ok func(float64) bool) error {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	var n float64
	var err error
	for {
		if n, err = c.gauge(ctx, metric); err == nil && ok(n) {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return err
			}
			return fmt.Errorf("%s is %g", metric, n)
		case <-time.After(25 * time.Millisecond):
		}
	}
}
