// The event-stream caps scenario: the per-repo, per-workspace and server-wide limits on open streams.

package main

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const sseCapsName = "sse_caps"

// sse_caps load: above sse_fanout's repo and member caps, cardout holds at most workspaceStreams
// event streams per workspace and serverStreams on the whole server. Each stream counts against
// the member who opens it, an agent token's or the static bearer's included, so the scenario
// signs in as several members through the fake GitHub. The layout assumes, as cardout's caps do,
// that a member fills two repos, a workspace two members, and that the server cap less one full
// workspace is a whole number of members.
var (
	workspaceStreams  = 64
	serverStreams     = 1024
	workspacesPerUser = 64 // CARDOUT_WORKSPACES_PER_USER of the service-mode cardout
	capsOpeners       = 16 // streams opened at once
)

// The logins sse_caps signs in, besides stressOwner: two more members of the default workspace,
// and the owner of the workspaces that fill the server.
const (
	sseAdmin   = "stress-sse-admin"
	sseMember  = "stress-sse-member"
	sseFiller  = "stress-sse-filler"
	sseCapsTag = "sse-caps"
)

// opener is a member's client in one workspace with a repo whose streams it may open.
type opener struct {
	c    *client
	repo string
}

// runSSECaps fills the default workspace's event streams with two members, two repos each, and
// checks a third member's stream on a fresh repo is refused. On PostgreSQL another workspace's
// stream is then still accepted, and one login fills more workspaces, a repo and /events each,
// until the server holds serverStreams: a stream in one more workspace is refused, and accepted
// once any stream ends. SQLite holds one workspace, so the server-wide part runs on PostgreSQL.
func runSSECaps(ctx context.Context, t *target, rounds int) (*Scenario, error) {
	if t.svc == nil || t.owner == nil {
		return nil, fmt.Errorf("%s needs the service-mode cardout", sseCapsName)
	}
	owner, err := t.svc.signIn(ctx, stressOwner)
	if err != nil {
		return nil, err
	}
	for login, role := range map[string]string{sseAdmin: "admin", sseMember: ""} {
		if err := owner.addMember(ctx, "", login, role); err != nil {
			return nil, err
		}
	}
	admin, err := t.svc.signIn(ctx, sseAdmin)
	if err != nil {
		return nil, err
	}
	third, err := t.svc.signIn(ctx, sseMember)
	if err != nil {
		return nil, err
	}
	var repos []string
	for i := range 4 {
		h, err := owner.c.registerRepo(ctx, "cardout-stress", fmt.Sprintf("%s-%d", sseCapsTag, i+1))
		if err != nil {
			return nil, err
		}
		repos = append(repos, h)
	}
	// the default workspace: the owner on repos 0 and 1, the admin on 2 and 3
	home := []opener{{owner.c, repos[0]}, {owner.c, repos[1]}, {admin.c, repos[2]}, {admin.c, repos[3]}}
	over := opener{third.c, allRepos}

	global := t.db == "postgres"
	var fill []opener // the other workspaces, a repo and /events each, past the default one
	var probe opener  // one more workspace, which the server cap refuses
	if global {
		if fill, probe, err = fillWorkspaces(ctx, t.svc); err != nil {
			return nil, err
		}
	}

	workspaces := 1
	if global {
		workspaces += len(fill)/2 + 1
	}
	s := &Scenario{Name: sseCapsName, Params: map[string]any{
		"rounds": rounds, "workspaceStreams": workspaceStreams, "serverStreams": serverStreams,
		"repoStreams": repoStreams, "memberStreams": memberStreams,
		"otherWorkspace": global, "serverCap": global, "workspaces": workspaces,
	}}
	var opened, wsRefused, globalRefused []time.Duration
	wsAccepted, globalAccepted, otherRefused, reopenRefused := 0, 0, 0, 0
	began := time.Now()
	for round := range rounds {
		fail := func(format string, args ...any) {
			s.Failures = append(s.Failures, fmt.Sprintf("round %d: ", round+1)+fmt.Sprintf(format, args...))
		}
		var mu sync.Mutex
		var all []*stream
		open := func(o opener, n int) error {
			var firstErr error
			parallel(n, capsOpeners, func(int) {
				st, code, took, err := o.c.openStream(ctx, o.repo)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					firstErr = err
				case st == nil:
					s.Errors++
					fail("a stream under the caps was refused %d", code)
				default:
					all = append(all, st)
					opened = append(opened, took)
				}
			})
			return firstErr
		}
		// past reports whether a stream past a cap is refused, with how long that took, and counts
		// one accepted in accepted.
		past := func(o opener, what string, refused *[]time.Duration, accepted *int) error {
			st, code, took, err := o.c.openStream(ctx, o.repo)
			switch {
			case err != nil:
				return err
			case st != nil:
				all = append(all, st)
				*accepted++
				fail("%s was accepted", what)
			case code != http.StatusServiceUnavailable:
				s.Errors++
				fail("%s answered %d, want 503", what, code)
			default:
				*refused = append(*refused, took)
			}
			return nil
		}
		err := func() error {
			for _, o := range home {
				if err := open(o, repoStreams); err != nil {
					return err
				}
			}
			if err := past(over, fmt.Sprintf("the default workspace's stream %d", workspaceStreams+1), &wsRefused, &wsAccepted); err != nil {
				return err
			}
			if !global {
				return nil
			}
			st, code, took, err := fill[0].c.openStream(ctx, fill[0].repo)
			switch {
			case err != nil:
				return err
			case st == nil:
				otherRefused++
				fail("another workspace's stream was refused %d while the default one was full", code)
			default:
				all = append(all, st)
				opened = append(opened, took)
			}
			for i, o := range fill {
				n := repoStreams
				if i == 0 {
					n--
				}
				if err := open(o, n); err != nil {
					return err
				}
			}
			if err := past(probe, fmt.Sprintf("the server's stream %d", serverStreams+1), &globalRefused, &globalAccepted); err != nil {
				return err
			}
			if len(all) == 0 {
				return nil
			}
			all[0].close()
			all = all[1:]
			if err := settleGauge(ctx, t.owner, streamsMetric, func(n float64) bool { return n < float64(serverStreams) }); err != nil {
				fail("a closed stream was not given back: %v", err)
			}
			st, code, took, err = probe.c.openStream(ctx, probe.repo)
			switch {
			case err != nil:
				return err
			case st == nil:
				reopenRefused++
				fail("a stream after one ended was refused %d", code)
			default:
				all = append(all, st)
				opened = append(opened, took)
			}
			return nil
		}()
		for _, st := range all {
			st.close()
		}
		if err != nil {
			return nil, err
		}
		if err := settleGauge(ctx, t.owner, streamsMetric, func(n float64) bool { return n == 0 }); err != nil {
			fail("the event streams were not given back: %v", err)
		}
	}
	s.DurationSeconds = time.Since(began).Seconds()
	perRound := workspaceStreams + 1
	if global {
		perRound = serverStreams + 2
	}
	s.Requests = rounds * perRound
	s.ErrorRate = float64(s.Errors) / float64(s.Requests)
	s.Throughput = float64(s.Requests) / s.DurationSeconds
	s.Latency = percentiles(opened)
	wr, gr := percentiles(wsRefused), percentiles(globalRefused)
	s.Metrics = map[string]float64{
		"latency_p50_ms":              s.Latency.P50,
		"latency_p95_ms":              s.Latency.P95,
		"latency_p99_ms":              s.Latency.P99,
		"error_rate":                  s.ErrorRate,
		"workspace_refused":           float64(len(wsRefused)),
		"workspace_refused_p95_ms":    wr.P95,
		"workspace_overflow_accepted": float64(wsAccepted),
		"other_workspace_refused":     float64(otherRefused),
		"server_refused":              float64(len(globalRefused)),
		"server_refused_p95_ms":       gr.P95,
		"server_overflow_accepted":    float64(globalAccepted),
		"reopen_refused":              float64(reopenRefused),
	}
	return s, nil
}

// fillWorkspaces signs sseFiller in and creates the workspaces that, a repo and /events each at
// repoStreams, fill the server once the default workspace is full, and one more to probe with.
func fillWorkspaces(ctx context.Context, svc *client) (fill []opener, probe opener, err error) {
	filler, err := svc.signIn(ctx, sseFiller)
	if err != nil {
		return nil, opener{}, err
	}
	n := (serverStreams-workspaceStreams)/memberStreams + 1
	if n > workspacesPerUser {
		return nil, opener{}, fmt.Errorf("%d workspaces needed, over the %d one login may own", n, workspacesPerUser)
	}
	for i := range n {
		slug := fmt.Sprintf("%s-%02d", sseCapsTag, i+1)
		if err := filler.createWorkspace(ctx, slug); err != nil {
			return nil, opener{}, err
		}
		c := filler.c.in(slug)
		h, err := c.registerRepo(ctx, "cardout-stress", slug)
		if err != nil {
			return nil, opener{}, err
		}
		if i == n-1 {
			return fill, opener{c, h}, nil
		}
		fill = append(fill, opener{c, h}, opener{c, allRepos})
	}
	return fill, probe, nil
}
