// Package notify publishes what changed on a board: a Broker fans the changes out to the
// subscribers of each workspace, and Wrap makes a store publish every mutation it takes.
package notify

import (
	"strconv"
	"sync"

	"github.com/rs/zerolog"
)

// subscriberBuffer is how many changes wait for one subscriber before it is sent a resync.
const subscriberBuffer = 16

// Caps are the caps on open subscriptions: Total on the whole broker, above what one workspace
// may hold, so a workspace that fills its own cap leaves the others theirs; then per workspace,
// per member of it, and per repo.
type Caps struct {
	Total, Workspace, Member, Repo int
}

// DefaultCaps are the caps a server runs with.
var DefaultCaps = Caps{Total: 1024, Workspace: 64, Member: 32, Repo: 16}

// Change tells a board that a repo's data changed and should be refetched.
type Change struct {
	Repo string   `json:"repo"`           // "" only for Kind "repos"
	Kind string   `json:"kind"`           // "cards" | "rules" | "repos" | "resync" | "runs"; "members" stays on the server
	Keys []string `json:"keys,omitempty"` // card keys touched
	// Complete, only for Kind "cards", says Keys names every card the write created or changed
	// and that it deleted, re-parented, re-typed or re-ranked no other: a board then reads only
	// those cards again (core.Touched) instead of the whole repository. A write to an epic or
	// story above a named card counts as named, as reading a card again reads its ancestors.
	Complete bool `json:"complete,omitempty"`

	// Workspace is the id of the workspace the change belongs to: only its streams receive it.
	// EveryWorkspace sends it to every workspace's, for a change that names no repository; a
	// change without one is dropped.
	Workspace int64 `json:"-"`
	// About is, for Kind "repos", the repo it concerns: only streams that see it receive it.
	// "" concerns the workspace's repositories as a whole.
	About string `json:"-"`
	// Member, when set, sends the change only to that member's streams (see MemberKey).
	Member string `json:"-"`
}

// EveryWorkspace is the Workspace of a change for every workspace's streams.
const EveryWorkspace int64 = -1

// Subscriber is who opens an event stream: of which repo (AllRepos for every one) in which
// workspace, by which member (see MemberKey).
type Subscriber struct {
	Workspace int64
	Member    string
	Repo      string
}

// MemberKey is the key a member's streams are counted and addressed by: their GitHub user
// id, else their login, else "" (local mode without sign-in, or an agent).
func MemberKey(id int64, login string) string {
	switch {
	case id > 0:
		return "u:" + strconv.FormatInt(id, 10)
	case login != "":
		return "l:" + login
	}
	return ""
}

// streams are one workspace's open subscriptions.
type streams struct {
	repos   map[string]map[chan Change]string // repo -> channel -> member
	total   int
	members map[string]int
}

// Broker fans out Changes to the subscribers of each repo, kept apart per workspace.
type Broker struct {
	logger zerolog.Logger
	caps   Caps
	mu     sync.Mutex
	ws     map[int64]*streams
	total  int
	wake   map[chan struct{}]int64 // Wake channels, each with the workspace it watches
}

// NewBroker returns a broker with no subscriber that lets at most caps subscribe.
func NewBroker(logger zerolog.Logger, caps Caps) *Broker {
	return &Broker{logger: logger, caps: caps, ws: map[int64]*streams{}, wake: map[chan struct{}]int64{}}
}

// AllRepos subscribes to the Changes of every repo, as the overview's stream does.
const AllRepos = ""

// Publish delivers c, within c.Workspace, to the subscribers of c.Repo and of AllRepos, or to
// every subscriber for Kind "repos" and "members", without blocking; with c.Member set, only to
// that member's. A subscriber that falls behind loses changes and gets one Kind "resync" in
// their place.
func (b *Broker) Publish(c Change) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c.Kind == "cards" || c.Kind == "resync" || c.Kind == "members" && c.Workspace == EveryWorkspace {
		for w, id := range b.wake {
			if id != EveryWorkspace && id != c.Workspace && c.Workspace != EveryWorkspace {
				continue
			}
			select {
			case w <- struct{}{}:
			default:
			}
		}
	}
	if c.Workspace == 0 {
		b.logger.Warn().Str("repo", c.Repo).Str("kind", c.Kind).Msg("change without a workspace dropped")
		return
	}
	for id, ws := range b.ws {
		if c.Workspace != EveryWorkspace && id != c.Workspace {
			continue
		}
		for repo, subs := range ws.repos {
			if c.Kind != "repos" && c.Kind != "members" && repo != c.Repo && repo != AllRepos {
				continue
			}
			for ch, member := range subs {
				if c.Member != "" && member != c.Member {
					continue
				}
				if deliver(ch, c, repo) {
					b.logger.Debug().Str("repo", repo).Str("kind", c.Kind).Msg("event subscriber overflowed; resync sent")
				}
			}
		}
	}
}

// deliver keeps the last buffer slot for a "resync": Publish is the only sender
// and holds the lock, so len(ch) only shrinks between the check and the send.
// It reports whether c was replaced by a "resync".
func deliver(ch chan Change, c Change, repo string) bool {
	switch n := len(ch); {
	case n < cap(ch)-1:
		ch <- c
	case n == cap(ch)-1:
		ch <- Change{Repo: repo, Kind: "resync"}
		return true
	}
	return false
}

// Wake returns a channel that receives a signal, coalesced, after cards change (Kind "cards" or
// "resync") in workspace, or in any with EveryWorkspace, and after an access change of every
// workspace (Kind "members": a user deactivated, whose waiting calls end), and a function that ends
// the watch; it may be called more than once. Wakes are not counted against the caps.
func (b *Broker) Wake(workspace int64) (_ <-chan struct{}, cancel func()) {
	w := make(chan struct{}, 1)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wake[w] = workspace
	return w, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.wake, w)
	}
}

// Streams returns the number of open subscriptions.
func (b *Broker) Streams() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// Subscribe returns the Changes s may receive and a function that ends the subscription and
// closes the channel; it may be called more than once. ok is false, with no subscription made,
// when a cap is reached: the server's, s's workspace's, its member's or its repo's.
func (b *Broker) Subscribe(s Subscriber) (_ <-chan Change, cancel func(), ok bool) {
	ch := make(chan Change, subscriberBuffer)
	b.mu.Lock()
	ws := b.ws[s.Workspace]
	if ws == nil {
		ws = &streams{repos: map[string]map[chan Change]string{}, members: map[string]int{}}
	}
	if b.total >= b.caps.Total || ws.total >= b.caps.Workspace || ws.members[s.Member] >= b.caps.Member ||
		len(ws.repos[s.Repo]) >= b.caps.Repo {
		b.mu.Unlock()
		return nil, nil, false
	}
	b.ws[s.Workspace] = ws
	if ws.repos[s.Repo] == nil {
		ws.repos[s.Repo] = map[chan Change]string{}
	}
	ws.repos[s.Repo][ch] = s.Member
	ws.total++
	ws.members[s.Member]++
	b.total++
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(ws.repos[s.Repo], ch)
			if len(ws.repos[s.Repo]) == 0 {
				delete(ws.repos, s.Repo)
			}
			if ws.members[s.Member]--; ws.members[s.Member] == 0 {
				delete(ws.members, s.Member)
			}
			b.total--
			if ws.total--; ws.total == 0 {
				delete(b.ws, s.Workspace)
			}
			close(ch)
		})
	}, true
}
