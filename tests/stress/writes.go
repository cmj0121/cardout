// The write scenario: agents racing for the same cards, and the consistency check of what they leave.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const writesName = "concurrent_writes"

// concurrent_writes load: writeAgents agents race for the same writeCards cards of one repo each
// round; the one whose pick wins works the card through to its pass.
var (
	writeAgents = 16
	writeCards  = 24
)

// workSteps are the holder calls a card's winner makes after its pick, in order.
var workSteps = []struct {
	tool string
	args map[string]any
}{
	{"card_status", map[string]any{"to": "planning", "text": "cardout-stress: planning"}},
	{"card_status", map[string]any{"to": "processing", "text": "cardout-stress: processing"}},
	{"card_comment", map[string]any{"text": "cardout-stress: built"}},
	{"card_status", map[string]any{"to": "verifying", "text": "cardout-stress: verifying"}},
	{"card_pass", map[string]any{"text": "cardout-stress: passed"}},
}

// callTool calls tool and returns its text, whether it is a tool error, and how long it took.
func callTool(ctx context.Context, sess *mcp.ClientSession, tool string, args map[string]any) (text string, isErr bool, took time.Duration, err error) {
	t := time.Now()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	took = time.Since(t)
	if err != nil {
		return "", false, took, err
	}
	return toolText(res), res.IsError, took, nil
}

// cardState is the part of a card the consistency check reads.
type cardState struct {
	Key      string  `json:"key"`
	Status   string  `json:"status"`
	PassedAt *string `json:"passedAt"`
	Pick     *struct {
		Agent string `json:"agent"`
	} `json:"pick"`
	Activity []struct {
		Kind  string `json:"kind"`
		Actor struct {
			Name string `json:"name"`
		} `json:"actor"`
	} `json:"activity"`
}

// inconsistency says what is wrong with a card that winner alone worked, "" when nothing is:
// it must be verifying and passed, held by winner, with one pick, three status moves, one
// comment and one pass, all by winner.
func (c cardState) inconsistency(winner string) string {
	var problems []string
	if c.Status != "verifying" || c.PassedAt == nil {
		problems = append(problems, fmt.Sprintf("status %s, passed %t", c.Status, c.PassedAt != nil))
	}
	if c.Pick == nil || c.Pick.Agent != winner {
		problems = append(problems, "not held by "+winner)
	}
	want := map[string]int{"pick": 1, "status": 3, "comment": 1, "pass": 1}
	got := map[string]int{}
	for _, a := range c.Activity {
		if _, ok := want[a.Kind]; !ok {
			continue
		}
		got[a.Kind]++
		if a.Actor.Name != winner {
			problems = append(problems, fmt.Sprintf("a %s by %s", a.Kind, a.Actor.Name))
		}
	}
	for _, k := range []string{"pick", "status", "comment", "pass"} {
		if got[k] != want[k] {
			problems = append(problems, fmt.Sprintf("%d %s events, want %d", got[k], k, want[k]))
		}
	}
	return strings.Join(problems, "; ")
}

// runWrites has writeAgents agents race over MCP for the same queued cards of one repo, each
// card worked by the agent whose pick wins from pick to pass, and checks every card ends in the
// one state that winner left it in. A pick another agent already holds answers conflict, which
// is the expected contention and not an error.
func runWrites(ctx context.Context, t *target, rounds int) (*Scenario, error) {
	repo, err := t.c.registerRepo(ctx, "cardout-stress", "writes")
	if err != nil {
		return nil, err
	}
	sessions := make([]*mcp.ClientSession, writeAgents)
	for i := range sessions {
		if sessions[i], err = t.c.session(ctx); err != nil {
			return nil, err
		}
		defer sessions[i].Close()
	}
	s := &Scenario{Name: writesName, Params: map[string]any{"rounds": rounds, "agents": writeAgents, "cards": writeCards}}
	var mu sync.Mutex
	var latencies []time.Duration
	calls, contended, inconsistent := 0, 0, 0
	fail := func(format string, args ...any) {
		s.Errors++
		s.Failures = append(s.Failures, fmt.Sprintf(format, args...))
	}
	began := time.Now()
	for round := range rounds {
		keys := make([]string, writeCards)
		for i := range keys {
			key, err := t.c.fileTask(ctx, repo, fmt.Sprintf("concurrent_writes round %d card %d", round+1, i+1))
			if err != nil {
				return nil, err
			}
			if err := t.c.queue(ctx, key); err != nil {
				return nil, err
			}
			keys[i] = key
		}
		winners := map[string]string{}
		var wg sync.WaitGroup
		for i, sess := range sessions {
			agent := fmt.Sprintf("cardout-stress-%d", i+1)
			wg.Go(func() {
				for _, j := range rand.Perm(len(keys)) {
					key := keys[j]
					text, isErr, took, err := callTool(ctx, sess, "card_pick", map[string]any{"agent": agent, "key": key})
					mu.Lock()
					calls++
					switch {
					case err != nil:
						fail("round %d: %s picks %s: %v", round+1, agent, key, err)
					case isErr && strings.HasPrefix(text, "conflict:"):
						contended++
						latencies = append(latencies, took)
					case isErr:
						fail("round %d: %s picks %s: %s", round+1, agent, key, text)
					default:
						latencies = append(latencies, took)
						if w, ok := winners[key]; ok {
							fail("round %d: %s picked %s that %s holds", round+1, agent, key, w)
						}
						winners[key] = agent
					}
					mu.Unlock()
					if err != nil || isErr {
						continue
					}
					var picked struct {
						Status    string `json:"status"`
						PickToken string `json:"pick_token"`
					}
					_ = json.Unmarshal([]byte(text), &picked)
					work(ctx, sess, agent, key, picked.PickToken, func(took time.Duration, problem string) {
						mu.Lock()
						defer mu.Unlock()
						calls++
						if problem != "" {
							fail("round %d: %s", round+1, problem)
							return
						}
						latencies = append(latencies, took)
					})
				}
			})
		}
		wg.Wait()
		for _, key := range keys {
			var c cardState
			if err := t.c.api(ctx, http.MethodGet, "/cards/"+key, nil, &c); err != nil {
				return nil, err
			}
			if winners[key] == "" {
				inconsistent++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: no agent picked %s", round+1, key))
			} else if why := c.inconsistency(winners[key]); why != "" {
				inconsistent++
				s.Failures = append(s.Failures, fmt.Sprintf("round %d: %s: %s", round+1, key, why))
			}
		}
	}
	s.DurationSeconds = time.Since(began).Seconds()
	s.Requests = calls
	s.ErrorRate = float64(s.Errors) / float64(max(s.Requests, 1))
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(latencies)
	s.Metrics = map[string]float64{
		"latency_p50_ms":     s.Latency.P50,
		"latency_p95_ms":     s.Latency.P95,
		"latency_p99_ms":     s.Latency.P99,
		"error_rate":         s.ErrorRate,
		"inconsistent_cards": float64(inconsistent),
		"contended_picks":    float64(contended),
	}
	return s, nil
}

// work takes the card agent picked through workSteps, reporting each call to done with a problem
// ("" when it succeeded); it stops at the first problem.
func work(ctx context.Context, sess *mcp.ClientSession, agent, key, token string, done func(took time.Duration, problem string)) {
	for _, step := range workSteps {
		args := map[string]any{"agent": agent, "key": key, "pick_token": token}
		for k, v := range step.args {
			args[k] = v
		}
		text, isErr, took, err := callTool(ctx, sess, step.tool, args)
		switch {
		case err != nil:
			done(took, fmt.Sprintf("%s %s %s: %v", agent, step.tool, key, err))
			return
		case isErr:
			done(took, fmt.Sprintf("%s %s %s: %s", agent, step.tool, key, text))
			return
		}
		done(took, "")
	}
}
