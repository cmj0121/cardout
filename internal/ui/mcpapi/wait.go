// card_wait: the long poll for ready cards, its slots and the order it answers them in.

package mcpapi

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// A waiting card_wait re-reads the store when cards change in its workspace, and otherwise on a
// fallback tick.
var (
	// waitMinInterval is the least time between two re-reads of one card_wait, however many
	// changes arrive: comments and lease renewals publish too, so a busy workspace would otherwise
	// make each waiter read more than a fixed poll did. A change inside it is read at its end.
	waitMinInterval = 500 * time.Millisecond
	// waitFallback is how long a card_wait goes without a change before it re-reads anyway. It
	// covers what makes a card ready with no card change published: a lease expiring, a rules
	// change of the handle time, repositories registered, approved or deleted, and members' or grants'
	// changes. All are rare and none is urgent, so they wait for the tick instead of each waking
	// every waiter. A user deactivated does wake them, as it must end the calls of their tokens.
	waitFallback = 10 * time.Second
)

// waker tells a watcher that cards changed in a workspace, as notify.Broker does.
type waker interface {
	Wake(workspace int64) (_ <-chan struct{}, cancel func())
}

// maxWaiters caps the card_wait calls in progress server-wide; of agent tokens, maxWorkspaceWaiters
// caps those of one workspace and maxTokenWaiters those of one token, so no one token or workspace
// takes every slot. More are Busy.
var (
	maxWaiters          int64 = 16
	maxWorkspaceWaiters int64 = 8
	maxTokenWaiters     int64 = 4
)

const (
	maxWaitExclude = 500
	maxWaitSeconds = 120
	maxRepos       = 100
)

type cardWaitIn struct {
	Repo           string   `json:"repo,omitempty" jsonschema:"repository hash; the same as repos with one hash"`
	Repos          []string `json:"repos,omitempty" jsonschema:"repository hashes (at most 100), with repo if set; with neither, every repository you can access"`
	Exclude        []string `json:"exclude,omitempty" jsonschema:"card keys to ignore (at most 500)"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" jsonschema:"how long to wait, 1..120 seconds; default 60"`
	QueuedBy       string   `json:"queued_by,omitempty" jsonschema:"human (default): only cards last queued by a person; any: also cards an agent queued"`
	Agent          string   `json:"agent,omitempty" jsonschema:"your agent name; when set, only cards whose step is for any agent or for one your name starts with"`
	Model          string   `json:"model,omitempty" jsonschema:"the model you run on; when set, only cards whose step is for any model or for one it matches, as card_pick checks it"`
	Goals          bool     `json:"goals,omitempty" jsonschema:"true: also unpicked verifying epics and stories, whose own acceptance criteria wait for a goal verification; queued_by then looks at the tasks and bugs beneath each"`
	Plan           bool     `json:"plan,omitempty" jsonschema:"true: also unpicked empty epics and stories, with no cards beneath them, queued or planning to be planned into tasks; queued_by looks at each one's own queue event, as for a task"`
}

// slots counts the calls of one kind in progress, by whatever its caps count.
type slots struct {
	mu   sync.Mutex
	held map[any]int64
}

// slotCap lets at most limit calls in progress count as one key: a workspaceSlots, a tokenSlots, a
// session or, for every call, serverSlots.
type slotCap struct {
	key   any
	limit int64
}

type (
	serverSlots    struct{}
	workspaceSlots int64
	tokenSlots     int64
)

// callerCaps are the caps on ctx's caller: server on every call and, for an agent token,
// workspace on its workspace's calls and token on its own. A call without one (local mode, the
// static bearer) counts only server-wide.
func callerCaps(ctx context.Context, server, workspace, token int64) []slotCap {
	caps := []slotCap{{serverSlots{}, server}}
	if t := reqctx.TokenOf(ctx); t != nil {
		caps = append(caps, slotCap{workspaceSlots(t.Workspace), workspace}, slotCap{tokenSlots(t.ID), token})
	}
	return caps
}

// take takes one slot under every one of caps, or none and !ok when one is full. release gives it back.
func (s *slots) take(caps ...slotCap) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range caps {
		if s.held[c.key] >= c.limit {
			return nil, false
		}
	}
	if s.held == nil {
		s.held = map[any]int64{}
	}
	for _, c := range caps {
		s.held[c.key]++
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range caps {
			if s.held[c.key]--; s.held[c.key] == 0 {
				delete(s.held, c.key)
			}
		}
	}, true
}

var errTooManyWaiters = &core.Error{Code: core.Busy, Message: "too many waiters"}

// holdWaiter takes a card_wait slot for ctx's caller, Busy when the server already holds
// maxWaiters or, for an agent token, its workspace or the token itself holds as many as it may.
// release gives the slot back.
func (m *mcpTools) holdWaiter(ctx context.Context) (release func(), err error) {
	free, ok := m.waits.take(callerCaps(ctx, maxWaiters, maxWorkspaceWaiters, maxTokenWaiters)...)
	if !ok {
		return nil, errTooManyWaiters
	}
	m.waiters.Add(1)
	return func() {
		free()
		m.waiters.Add(-1)
	}, nil
}

// wait reads the store for ready cards, again after each change to its workspace's cards (at
// most once per waitMinInterval) and every waitFallback without one, until there is a card, the
// timeout, the drain or server stop (both answer no cards), or ctx ends. The call was let in by its
// agent token once, so each read first asks whether the token still is: one expired, revoked or
// of a deactivated member ends the call with NotFound.
func (m *mcpTools) wait(ctx context.Context, in cardWaitIn) (cardListOut, error) {
	timeout := in.TimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	if timeout < 1 || timeout > maxWaitSeconds {
		return cardListOut{}, reqctx.Invalid(fmt.Sprintf("timeout_seconds must be 1..%d", maxWaitSeconds))
	}
	if len(in.Exclude) > maxWaitExclude {
		return cardListOut{}, reqctx.Invalid(fmt.Sprintf("exclude may hold at most %d keys", maxWaitExclude))
	}
	anyQueuer := in.QueuedBy == "any"
	if in.QueuedBy != "" && in.QueuedBy != "human" && !anyQueuer {
		return cardListOut{}, reqctx.Invalid("queued_by must be human or any")
	}
	if in.Agent != "" {
		if _, err := agentActor(in.Agent); err != nil {
			return cardListOut{}, err
		}
	}
	model, err := core.CheckModel(in.Model)
	if err != nil {
		return cardListOut{}, err
	}
	repos, access, err := m.repos(ctx, in.Repo, in.Repos)
	if err != nil {
		return cardListOut{}, err
	}
	for _, repo := range repos {
		if !access[repo] {
			return cardListOut{}, repoNotFound(repo)
		}
	}
	release, err := m.holdWaiter(ctx)
	if err != nil {
		return cardListOut{}, err
	}
	defer release()
	none := cardListOut{Cards: []listedCard{}}
	if m.drain.Draining() {
		return none, nil
	}
	stop := reqctx.StopDone(ctx)
	excluded := make(map[string]bool, len(in.Exclude))
	for _, k := range in.Exclude {
		excluded[k] = true
	}
	deadline := time.NewTimer(time.Duration(timeout) * time.Second)
	defer deadline.Stop()
	// watch before the first read, so a change between a read and the wait for the next is kept
	workspace, scoped := store.WorkspaceOf(ctx)
	if !scoped {
		workspace = notify.EveryWorkspace
	}
	woken, unwatch := m.wake.Wake(workspace)
	defer unwatch()
	next := time.NewTimer(waitFallback)
	defer next.Stop()
	every := in.Repo == "" && len(in.Repos) == 0
	token := reqctx.TokenOf(ctx)
	for {
		if token != nil {
			if err := m.st.AgentTokenLive(ctx, token.ID); err != nil {
				return cardListOut{}, err
			}
		}
		if every {
			// with none named, follow the repositories registered or deleted while waiting
			if repos, _, err = m.repos(ctx, "", nil); err != nil {
				return cardListOut{}, err
			}
		}
		out, err := m.ready(ctx, repos, excluded, anyQueuer, in.Agent, model, in.Goals, in.Plan)
		if err != nil || len(out.Cards) > 0 {
			return out, err
		}
		read := time.Now()
		next.Reset(waitFallback)
		for again := false; !again; {
			select {
			case <-ctx.Done():
				return cardListOut{}, ctx.Err()
			case <-m.drain.Done():
				return none, nil
			case <-stop:
				return none, nil
			case <-deadline.C:
				return none, nil
			case <-woken:
				// a change inside the minimum interval is read when the interval ends
				if left := waitMinInterval - time.Since(read); left > 0 {
					next.Reset(left)
				} else {
					again = true
				}
			case <-next.C:
				again = true
			}
		}
	}
}

// accessibleRepos lists the repositories the caller may read, in ListRepos order: today every
// repository of its workspace. Per-repository grants narrow the list here.
func (m *mcpTools) accessibleRepos(ctx context.Context) ([]core.Repo, error) {
	return m.st.ListRepos(ctx)
}

// repos returns the hashes repo and repos name, repo first and without repeats, or every
// accessible repository when both are empty, with the set of hashes the caller may read.
func (m *mcpTools) repos(ctx context.Context, repo string, repos []string) ([]string, map[string]bool, error) {
	if len(repos) > maxRepos {
		return nil, nil, reqctx.Invalid(fmt.Sprintf("repos may hold at most %d hashes", maxRepos))
	}
	accessible, err := m.accessibleRepos(ctx)
	if err != nil {
		return nil, nil, err
	}
	access := make(map[string]bool, len(accessible))
	all := make([]string, 0, len(accessible))
	for _, r := range accessible {
		access[r.Hash] = true
		all = append(all, r.Hash)
	}
	named := repos
	if repo != "" {
		named = append([]string{repo}, repos...)
	}
	if len(named) == 0 {
		return all, access, nil
	}
	out := make([]string, 0, len(named))
	for _, h := range named {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, access, nil
}

func repoNotFound(hash string) error {
	return &core.Error{Code: core.NotFound, Message: "repository " + hash + " not found"}
}

// readyCard is a card card_wait may return, with when it was last queued.
type readyCard struct {
	listedCard
	queuedAt string
}

// ready lists the unpicked pickable tasks and bugs of repos not in excluded and not waiting on
// a dependency, each repository's in rank order, interleaved by when each was last queued; unless
// anyQueuer, only those whose latest queue event is not by an agent; with agent, only those it may pick;
// with model, only those an agent on that model may pick.
// With goals it also lists the unpicked verifying epics and stories, each queued as the latest
// queue event of the tasks and bugs beneath it. With plan it also lists the unpicked empty epics
// and stories in queued or planning, not waiting on a dependency, each queued as its own latest
// queue event. A repository that is not approved has none of these: a pick there is refused.
func (m *mcpTools) ready(ctx context.Context, repos []string, excluded map[string]bool, anyQueuer bool, agent, model string, goals, plan bool) (cardListOut, error) {
	queues := make([][]readyCard, 0, len(repos))
	for _, repo := range repos {
		f := core.CardFilter{Repo: repo, Status: core.Pickable, Type: []string{"task", "bug"}, Approved: true}
		switch {
		case goals:
			f = core.CardFilter{Repo: repo, Approved: true}
		case plan:
			f.Type = append(f.Type, "epic", "story")
		}
		cards, err := m.st.ListCards(ctx, f)
		if core.CodeOf(err) == core.NotApproved {
			continue
		}
		if err != nil {
			return cardListOut{}, err
		}
		var queue []readyCard
		for _, c := range cards {
			forAgent, forModel := c.PickPair()
			if c.Pick != nil || excluded[c.Key] || agent != "" && !core.AgentMatches(forAgent, agent) ||
				model != "" && !core.ModelMatches(forModel, model) {
				continue
			}
			var queued core.EventRef
			var ok bool
			switch {
			case plan && (c.Type == "epic" || c.Type == "story") && !c.Derived && (c.Status == "queued" || c.Status == "planning"):
				if len(c.WaitingOn) > 0 {
					continue
				}
				queued, ok = lastQueue(c)
			case c.Type == "epic" || c.Type == "story":
				if !goals || c.Status != "verifying" {
					continue
				}
				queued, ok = lastQueueBeneath(cards, c.Key)
				if anyQueuer && !ok {
					queued, ok = core.EventRef{At: c.UpdatedAt}, true
				}
			case !slices.Contains(core.Pickable, c.Status) || len(c.WaitingOn) > 0:
				continue
			default:
				queued, ok = lastQueue(c)
			}
			if !anyQueuer && (!ok || queued.Actor.Kind == "agent") {
				continue
			}
			queue = append(queue, readyCard{listedCard{Card: c}, queued.At})
		}
		queues = append(queues, queue)
	}
	return cardListOut{Cards: interleave(queues)}, nil
}

// lastQueueBeneath returns the latest queue event of the tasks and bugs beneath the card key
// among cards, and whether there is one.
func lastQueueBeneath(cards []core.Card, key string) (core.EventRef, bool) {
	parent := make(map[string]string, len(cards))
	for _, c := range cards {
		if c.Parent != nil {
			parent[c.Key] = *c.Parent
		}
	}
	var latest core.EventRef
	found := false
	for _, c := range cards {
		if c.Type != "task" && c.Type != "bug" {
			continue
		}
		under := false
		for p, ok := parent[c.Key]; ok && !under; p, ok = parent[p] {
			under = p == key
		}
		if !under {
			continue
		}
		if e, ok := lastQueue(c); ok && (!found || e.At > latest.At) {
			latest, found = e, true
		}
	}
	return latest, found
}

// interleave merges queues, each in rank order, taking at each step the head queued earliest
// (on a tie, the one of the earlier queue), so one busy repository cannot fill the list.
func interleave(queues [][]readyCard) []listedCard {
	out := []listedCard{}
	for {
		next := -1
		for i, q := range queues {
			if len(q) > 0 && (next < 0 || q[0].queuedAt < queues[next][0].queuedAt) {
				next = i
			}
		}
		if next < 0 {
			return out
		}
		out = append(out, queues[next][0].listedCard)
		queues[next] = queues[next][1:]
	}
}

// lastQueue returns c's latest queue event, and whether it has one.
func lastQueue(c core.Card) (core.EventRef, bool) {
	if c.LastQueue == nil {
		return core.EventRef{}, false
	}
	return *c.LastQueue, true
}
