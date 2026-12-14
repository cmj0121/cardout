// The card_wait caps scenario: the per-token and per-workspace limits on waiting calls.

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const capsName = "card_wait_caps"

// card_wait_caps load: of the calls agent tokens make, cardout serves at most tokenWaiters per
// token and workspaceWaiters per workspace at once and answers the rest busy, while another token,
// or a token of another workspace, still gets a slot. The tokens are minted the way a person
// mints them: signed in to the service-mode cardout through the fake GitHub, on the card API.
// SQLite holds one workspace, so the other-workspace check runs on PostgreSQL only.
var (
	tokenWaiters     = 4
	workspaceWaiters = 8
)

// otherMember creates otherWorkspace for the other-workspace check.
const (
	otherMember    = "stress-other"
	otherWorkspace = "stress-caps"
)

// capsGroup is one agent token's card_wait sessions: holders hold a slot each round, and an
// overflow session, when there is one, calls past a cap.
type capsGroup struct {
	repo     string
	holders  []*mcp.ClientSession
	overflow *mcp.ClientSession
	queuer   *client // files and queues the round's card in repo, as a person
}

// runCardWaitCaps fills token A's slots and checks a fifth call is busy, then fills token B's
// (the same workspace) and checks token C's call, the workspace's ninth, is busy; on PostgreSQL a
// token of another workspace then still holds a slot. A card queued in each repository releases
// every waiter, whose latency is measured.
func runCardWaitCaps(ctx context.Context, t *target, rounds int) (*Scenario, error) {
	if t.svc == nil || t.owner == nil {
		return nil, fmt.Errorf("%s needs the service-mode cardout", capsName)
	}
	owner, err := t.svc.signIn(ctx, stressOwner)
	if err != nil {
		return nil, err
	}
	repo, err := owner.c.registerRepo(ctx, "cardout-stress", "card-wait-caps")
	if err != nil {
		return nil, err
	}
	var closers []*mcp.ClientSession
	defer func() {
		for _, s := range closers {
			s.Close()
		}
	}()
	group := func(m *member, slug, repo, name string, holders int, overflow bool) (*capsGroup, error) {
		tok, err := m.createToken(ctx, slug, name)
		if err != nil {
			return nil, err
		}
		agent := m.agent(slug, tok)
		g := &capsGroup{repo: repo, queuer: m.c.in(slug)}
		n := holders
		if overflow {
			n++
		}
		for i := range n {
			sess, err := agent.session(ctx)
			if err != nil {
				return nil, err
			}
			closers = append(closers, sess)
			if i < holders {
				g.holders = append(g.holders, sess)
			} else {
				g.overflow = sess
			}
		}
		return g, nil
	}
	a, err := group(owner, "", repo, "caps-a", tokenWaiters, true)
	if err != nil {
		return nil, err
	}
	b, err := group(owner, "", repo, "caps-b", workspaceWaiters-tokenWaiters, false)
	if err != nil {
		return nil, err
	}
	c, err := group(owner, "", repo, "caps-c", 0, true)
	if err != nil {
		return nil, err
	}
	var d *capsGroup
	if t.db == "postgres" {
		other, err := t.svc.signIn(ctx, otherMember)
		if err != nil {
			return nil, err
		}
		if err := other.createWorkspace(ctx, otherWorkspace); err != nil {
			return nil, err
		}
		otherRepo, err := other.c.in(otherWorkspace).registerRepo(ctx, "cardout-stress", "card-wait-caps-other")
		if err != nil {
			return nil, err
		}
		if d, err = group(other, otherWorkspace, otherRepo, "caps-d", 1, false); err != nil {
			return nil, err
		}
	}

	s := &Scenario{Name: capsName, Params: map[string]any{
		"rounds": rounds, "tokenWaiters": tokenWaiters, "workspaceWaiters": workspaceWaiters,
		"timeoutSeconds": waitSeconds, "otherWorkspace": d != nil,
	}}
	var latencies, tokenBusy, wsBusy []time.Duration
	refused := map[*capsGroup]int{}
	tokenAccepted, wsAccepted := 0, 0
	began := time.Now()
	for round := range rounds {
		fail := func(format string, args ...any) {
			s.Failures = append(s.Failures, fmt.Sprintf("round %d: ", round+1)+fmt.Sprintf(format, args...))
		}
		results := map[*capsGroup]chan waitResult{}
		held := 0
		hold := func(g *capsGroup, what string) {
			ch := make(chan waitResult, len(g.holders))
			results[g] = ch
			for _, sess := range g.holders {
				go func() { ch <- callWait(ctx, sess, g.repo, waitSeconds) }()
			}
			held += len(g.holders)
			want := float64(held)
			if err := settle(ctx, t.owner, func(n float64) bool { return n >= want }); err != nil {
				fail("%s did not all hold a slot: %v", what, err)
			}
		}
		overflow := func(g *capsGroup, what string, busy *[]time.Duration, accepted *int) {
			refusedBusy, took, err := callBusy(ctx, g.overflow, g.repo)
			switch {
			case err != nil:
				s.Errors++
				fail("%s failed instead of busy: %v", what, err)
			case refusedBusy:
				*busy = append(*busy, took)
			default:
				*accepted++
			}
		}

		hold(a, fmt.Sprintf("the %d waiters of token A", tokenWaiters))
		overflow(a, fmt.Sprintf("token A's call %d", tokenWaiters+1), &tokenBusy, &tokenAccepted)
		hold(b, "the waiters of token B, in the same workspace")
		overflow(c, fmt.Sprintf("token C's call, the workspace's %d", workspaceWaiters+1), &wsBusy, &wsAccepted)
		groups := []*capsGroup{a, b}
		if d != nil {
			hold(d, "the waiter of a token in another workspace")
			groups = append(groups, d)
		}

		// one card per repository: a, b and c share the default workspace's
		queued, keys := map[string]time.Time{}, map[string]string{}
		for _, g := range groups {
			if _, done := keys[g.repo]; done {
				continue
			}
			key, err := g.queuer.fileTask(ctx, g.repo, fmt.Sprintf("card_wait_caps round %d", round+1))
			if err != nil {
				return nil, err
			}
			queued[g.repo] = time.Now()
			if err := g.queuer.queue(ctx, key); err != nil {
				return nil, err
			}
			keys[g.repo] = key
		}
		for _, g := range groups {
			key := keys[g.repo]
			for range g.holders {
				r := <-results[g]
				switch {
				case r.err != nil:
					s.Errors++
					refused[g]++
					fail("waiter: %v", r.err)
				case len(r.keys) != 1 || r.keys[0] != key:
					s.Errors++
					fail("waiter returned %v, want [%s]", r.keys, key)
				default:
					latencies = append(latencies, r.at.Sub(queued[g.repo]))
				}
			}
		}
		for _, g := range groups {
			if key, ok := keys[g.repo]; ok {
				delete(keys, g.repo)
				if err := g.queuer.closeCard(ctx, key); err != nil {
					return nil, err
				}
			}
		}
		if err := settle(ctx, t.owner, func(n float64) bool { return n == 0 }); err != nil {
			fail("card_wait slots were not given back: %v", err)
		}
	}
	s.DurationSeconds = time.Since(began).Seconds()
	perRound := len(a.holders) + len(b.holders) + 2
	if d != nil {
		perRound += len(d.holders)
	}
	s.Requests = rounds * perRound
	s.ErrorRate = float64(s.Errors) / float64(s.Requests)
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(latencies)
	tb, wb := percentiles(tokenBusy), percentiles(wsBusy)
	s.Metrics = map[string]float64{
		"latency_p50_ms":              s.Latency.P50,
		"latency_p95_ms":              s.Latency.P95,
		"latency_p99_ms":              s.Latency.P99,
		"error_rate":                  s.ErrorRate,
		"token_busy_p95_ms":           tb.P95,
		"token_busy_rejected":         float64(len(tokenBusy)),
		"token_overflow_accepted":     float64(tokenAccepted),
		"workspace_busy_p95_ms":       wb.P95,
		"workspace_busy_rejected":     float64(len(wsBusy)),
		"workspace_overflow_accepted": float64(wsAccepted),
		"other_token_refused":         float64(refused[b]),
		"other_workspace_refused":     float64(refused[d]),
	}
	return s, nil
}
