package server

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

// heartbeat is the interval between ": ping" comments on an idle event stream.
var heartbeat = 25 * time.Second

const subscriberBuffer = 16

// The caps on open event streams: maxStreams on the whole server, above what one workspace may
// hold, so a workspace that fills its own cap leaves the others theirs; then per workspace, per
// member of it, and per repo.
var maxStreams, maxWorkspaceStreams, maxMemberStreams, maxRepoStreams = 1024, 64, 32, 16

// Change tells a board that a repo's data changed and should be refetched.
type Change struct {
	Repo string   `json:"repo"`           // "" only for Kind "repos"
	Kind string   `json:"kind"`           // "cards" | "rules" | "repos" | "resync" | "runs"; "members" stays on the server
	Keys []string `json:"keys,omitempty"` // card keys touched, informational

	// Workspace is the id of the workspace the change belongs to: only its streams receive it.
	// EveryWorkspace sends it to every workspace's, for a change that names no repository; a
	// change without one is dropped.
	Workspace int64 `json:"-"`
	// About is, for Kind "repos", the repo it concerns: only streams that see it receive it.
	// "" concerns the workspace's repositories as a whole.
	About string `json:"-"`
	// Member, when set, sends the change only to that member's streams (see streamMember).
	Member string `json:"-"`
}

// EveryWorkspace is the Workspace of a change for every workspace's streams.
const EveryWorkspace int64 = -1

// Subscriber is who opens an event stream: of which repo (AllRepos for every one) in which
// workspace, by which member (see streamMember).
type Subscriber struct {
	Workspace int64
	Member    string
	Repo      string
}

// streamMember is the key a member's streams are counted and addressed by: their GitHub user
// id, else their login, else "" (local mode without sign-in, or an agent).
func streamMember(id int64, login string) string {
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
	mu     sync.Mutex
	ws     map[int64]*streams
	total  int
	wake   []chan struct{} // Watch channels, signalled on every card change
}

func NewBroker(logger zerolog.Logger) *Broker {
	return &Broker{logger: logger, ws: map[int64]*streams{}}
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
	if c.Kind == "cards" || c.Kind == "resync" {
		for _, w := range b.wake {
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

// Watch returns a channel that receives a signal, coalesced, after cards change in any repo.
func (b *Broker) Watch() <-chan struct{} {
	w := make(chan struct{}, 1)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wake = append(b.wake, w)
	return w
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
	if b.total >= maxStreams || ws.total >= maxWorkspaceStreams || ws.members[s.Member] >= maxMemberStreams ||
		len(ws.repos[s.Repo]) >= maxRepoStreams {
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

// events streams a repo's Changes as Server-Sent Events.
func (a *api) events(c *gin.Context) {
	if a.drain.Draining() {
		refuseDraining(c)
		return
	}
	hash := c.Param("hash")
	if _, err := findRepo(c.Request.Context(), a.st, hash); err != nil {
		a.fail(c, err)
		return
	}
	a.stream(c, hash)
}

// allEvents streams the Changes of every repo as Server-Sent Events.
func (a *api) allEvents(c *gin.Context) {
	if a.drain.Draining() {
		refuseDraining(c)
		return
	}
	a.stream(c, AllRepos)
}

// visible is the set of repos a stream's caller sees in its workspace, so a stream sends only
// their Changes; it is read again on each change to the repositories and to access.
type visible struct {
	st     store.Store
	ctx    context.Context // the request's, scoped to the workspace and limited to the caller's grants
	hashes map[string]bool
}

func (v *visible) load() error {
	repos, err := v.st.ListRepos(v.ctx)
	if err != nil {
		return err
	}
	v.hashes = make(map[string]bool, len(repos))
	for _, r := range repos {
		v.hashes[r.Hash] = true
	}
	return nil
}

// sees reports whether ch belongs on the stream. A change to the repositories reloads the set
// and does when it concerns no one repo, or one seen before or after; a resync of every repo
// does; a change to one repo only when it is seen.
func (v *visible) sees(ch Change) bool {
	if ch.Kind == "repos" {
		before := v.hashes
		_ = v.load() // a failed read keeps the set as it was
		return ch.About == "" || before[ch.About] || v.hashes[ch.About]
	}
	if ch.Repo == "" {
		return true
	}
	return v.hashes[ch.Repo]
}

// recheck reads the caller's role in the stream's workspace again, with the repos it now sees:
// false when they are no longer a member, their session is signed out or expired, their agent
// token is revoked or expired, or they no longer see the stream's repo. changed reports whether
// the set of repos changed. A failed read keeps the stream as it was.
func (a *api) recheck(c *gin.Context, base context.Context, hash string, v *visible) (ok, changed bool) {
	if cred, _ := c.Get(credKey); cred == "session" && a.au != nil {
		ck, err := c.Request.Cookie(sessionCookie)
		if err != nil {
			return false, false
		}
		s, err := a.au.lookup(base, ck.Value)
		if store.CodeOf(err) == store.NotFound {
			return false, false
		}
		if err != nil {
			return true, false
		}
		c.Set(callerKey, a.au.caller(s))
	}
	if who := a.caller(c); who.Token != nil {
		_, value, _ := strings.Cut(c.Request.Header.Get("Authorization"), " ")
		t, err := a.st.AgentTokenAuth(base, value)
		if store.CodeOf(err) == store.NotFound {
			return false, false
		}
		if err != nil {
			return true, false
		}
		who.Token = &t
		c.Set(callerKey, who)
	}
	role, err := a.role(base, c, routeSlug(c))
	if store.CodeOf(err) == store.NotFound {
		return false, false
	}
	if err != nil {
		return true, false
	}
	before := v.hashes
	v.ctx = a.limit(base, c, role)
	if v.load() != nil {
		return true, false
	}
	if hash != AllRepos && !v.hashes[hash] {
		return false, false
	}
	return true, !maps.Equal(before, v.hashes)
}

// stream sends hash's Changes (AllRepos for every repo's) that the caller sees, until the client
// goes away, the server begins shutting down, or the caller no longer reaches the stream, which
// an access change (Kind "members") and each ping check; no stream starts once the drain has
// begun.
func (a *api) stream(c *gin.Context, hash string) {
	ctx := c.Request.Context()
	ws, _ := store.WorkspaceOf(ctx)
	v := &visible{st: a.st, ctx: ctx}
	if err := v.load(); err != nil {
		a.fail(c, err)
		return
	}
	base := store.InWorkspace(context.Background(), ws)
	who := a.caller(c)
	changes, cancel, ok := a.broker.Subscribe(Subscriber{Workspace: ws, Member: streamMember(who.ID, who.Login), Repo: hash})
	if !ok {
		reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Int64("workspace", ws).Msg("event stream refused: too many live streams")
		errorJSON(c, http.StatusServiceUnavailable, "unavailable", "too many live streams")
		return
	}
	defer cancel()
	start, reason := time.Now(), "write error"
	reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Msg("event stream started")
	defer func() {
		reqLog(c.Request.Context(), &a.logger).Debug().Str("repo", hash).Dur("duration", time.Since(start)).Str("reason", reason).Msg("event stream ended")
	}()

	stop := stopDone(ctx)
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Time{}) // ErrNotSupported leaves no deadline to lift

	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	send := func(block string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(2 * heartbeat)) // without deadlines, the write error ends the stream
		if _, err := c.Writer.WriteString(block); err != nil {
			return false
		}
		c.Writer.Flush()
		return true
	}
	if !send("retry: 3000\n\nevent: ready\ndata: {}\n\n") {
		return
	}
	change := func(ch Change) string {
		data, _ := json.Marshal(ch)
		return "event: change\ndata: " + string(data) + "\n\n"
	}

	ping := time.NewTicker(heartbeat)
	defer ping.Stop()
	for {
		var block string
		select {
		case <-ctx.Done():
			reason = "client gone"
			return
		case <-stop:
			reason = "server stop"
			return
		case ch := <-changes:
			if ch.Kind == "members" {
				ok, changed := a.recheck(c, base, hash, v)
				if !ok {
					reason = "access revoked"
					return
				}
				if !changed {
					continue
				}
				block = change(Change{Kind: "repos"})
				break
			}
			if !v.sees(ch) {
				continue
			}
			block = change(ch)
		case <-ping.C:
			if ok, _ := a.recheck(c, base, hash, v); !ok {
				reason = "access revoked"
				return
			}
			block = ": ping\n\n"
		}
		if !send(block) {
			return
		}
	}
}

type notifying struct {
	st store.Store
	b  *Broker

	mu    sync.Mutex
	homes map[string]int64 // repo hash -> the id of its workspace; a repo never moves
}

// Notifying returns st with every successful mutation published on b, to the workspace of the
// repo it changed.
func Notifying(st store.Store, b *Broker) store.Store {
	return &notifying{st: st, b: b, homes: map[string]int64{}}
}

// home is the id of the workspace owning repo hash; 0, which Publish drops, when it cannot be read.
func (n *notifying) home(ctx context.Context, hash string) int64 {
	n.mu.Lock()
	id, ok := n.homes[hash]
	n.mu.Unlock()
	if ok {
		return id
	}
	id, err := n.st.RepoWorkspace(ctx, hash)
	if err != nil {
		reqLog(ctx, &n.b.logger).Warn().Err(err).Str("repo", hash).Msg("workspace of a changed repo unread; no change published")
		return 0
	}
	n.mu.Lock()
	n.homes[hash] = id
	n.mu.Unlock()
	return id
}

// forget drops hash from the cache of homes, once the repo is gone.
func (n *notifying) forget(hash string) {
	n.mu.Lock()
	delete(n.homes, hash)
	n.mu.Unlock()
}

// inRepo publishes c to the workspace of c.Repo.
func (n *notifying) inRepo(ctx context.Context, c Change) {
	c.Workspace = n.home(ctx, c.Repo)
	n.b.Publish(c)
}

// repos publishes a change to the repositories, about repo hash, to its workspace.
func (n *notifying) repos(ctx context.Context, hash string) {
	n.b.Publish(Change{Kind: "repos", Workspace: n.home(ctx, hash), About: hash})
}

// access publishes a change to who reaches what in workspace: its open streams read it again.
func (n *notifying) access(workspace int64) {
	n.b.Publish(Change{Kind: "members", Workspace: workspace})
}

// switched tells member's open boards, in any workspace, that their workspaces changed.
func (n *notifying) switched(member string) {
	if member != "" {
		n.b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace, Member: member})
	}
}

func (n *notifying) card(ctx context.Context) func(store.Card, error) (store.Card, error) {
	return func(c store.Card, err error) (store.Card, error) {
		if err == nil {
			n.publish(ctx, c)
		}
		return c, err
	}
}

// publish announces a change to c.
func (n *notifying) publish(ctx context.Context, c store.Card) {
	n.inRepo(ctx, Change{Repo: c.Repo, Kind: "cards", Keys: []string{c.Key}})
}

func cardKeys(cs []store.Card) []string {
	keys := make([]string, len(cs))
	for i, c := range cs {
		keys[i] = c.Key
	}
	return keys
}

func (n *notifying) ListRepos(ctx context.Context) ([]store.Repo, error) {
	return n.st.ListRepos(ctx)
}

func (n *notifying) PublicRepos(ctx context.Context) ([]store.Repo, error) {
	return n.st.PublicRepos(ctx)
}

func (n *notifying) PublicRepo(ctx context.Context, hash string) (store.Repo, error) {
	return n.st.PublicRepo(ctx, hash)
}

func (n *notifying) CreateRepo(ctx context.Context, in store.NewRepo) (store.Repo, error) {
	r, err := n.st.CreateRepo(ctx, in)
	if err == nil {
		n.repos(ctx, r.Hash)
	}
	return r, err
}

func (n *notifying) ListCards(ctx context.Context, f store.CardFilter) ([]store.Card, error) {
	return n.st.ListCards(ctx, f)
}

func (n *notifying) Counts(ctx context.Context, repo string) (map[string]int, error) {
	return n.st.Counts(ctx, repo)
}

func (n *notifying) Overview(ctx context.Context) ([]store.RepoOverview, error) {
	return n.st.Overview(ctx)
}

func (n *notifying) GetCard(ctx context.Context, key string) (store.Card, error) {
	return n.st.GetCard(ctx, key)
}

func (n *notifying) ResolveKey(ctx context.Context, key, repo string) (string, error) {
	return n.st.ResolveKey(ctx, key, repo)
}

func (n *notifying) Ancestors(ctx context.Context, key string) ([]store.Card, error) {
	return n.st.Ancestors(ctx, key)
}

func (n *notifying) Tree(ctx context.Context, key string) (store.Node, error) {
	return n.st.Tree(ctx, key)
}

func (n *notifying) CreateCard(ctx context.Context, in store.NewCard, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.CreateCard(ctx, in, by))
}

func (n *notifying) UpdateCard(ctx context.Context, key string, p store.CardPatch, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.UpdateCard(ctx, key, p, by))
}

// ConvertCard publishes every card a conversion changed; a dry run changes none.
func (n *notifying) ConvertCard(ctx context.Context, key string, in store.Convert, by store.Actor) (store.Conversion, error) {
	conv, err := n.st.ConvertCard(ctx, key, in, by)
	if err != nil || conv.DryRun || len(conv.Changes) == 0 {
		return conv, err
	}
	keys := make([]string, len(conv.Changes))
	for i, c := range conv.Changes {
		keys[i] = c.Key
	}
	n.inRepo(ctx, Change{Repo: conv.Repo, Kind: "cards", Keys: keys})
	return conv, nil
}

func (n *notifying) MoveCard(ctx context.Context, key string, t store.Target, by store.Actor) ([]store.Card, error) {
	cards, err := n.st.MoveCard(ctx, key, t, by)
	if err != nil {
		return cards, err
	}
	i := slices.IndexFunc(cards, func(c store.Card) bool { return c.Key == key })
	moved := store.Card{}
	if i >= 0 {
		moved = cards[i]
	} else if moved, err = n.st.GetCard(ctx, key); err != nil {
		ev := reqLog(ctx, &n.b.logger).Warn().Err(err).Str("key", key)
		if len(cards) == 0 {
			ev.Msg("re-read after move failed; no change published")
			return cards, nil
		}
		ev.Str("repo", cards[0].Repo).Msg("re-read after move failed; resync published")
		n.inRepo(ctx, Change{Repo: cards[0].Repo, Kind: "resync"})
		return cards, nil
	}
	n.inRepo(ctx, Change{Repo: moved.Repo, Kind: "cards", Keys: []string{key}})
	return cards, nil
}

func (n *notifying) Comment(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.Comment(ctx, key, text, by))
}

func (n *notifying) CloseCard(ctx context.Context, key, text string, by store.Actor) (store.Closed, error) {
	closed, err := n.st.CloseCard(ctx, key, text, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: closed.Repo, Kind: "cards", Keys: append([]string{closed.Key}, closed.StackedBlocked...)})
	}
	return closed, err
}

func (n *notifying) CloseLanded(ctx context.Context, key, text string, by store.Actor) (store.Closed, error) {
	closed, err := n.st.CloseLanded(ctx, key, text, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: closed.Repo, Kind: "cards", Keys: append([]string{closed.Key}, closed.StackedRestarted...)})
	}
	return closed, err
}

func (n *notifying) CloseMerged(ctx context.Context, repo, text string, by store.Actor) ([]store.Card, error) {
	cards, err := n.st.CloseMerged(ctx, repo, text, by)
	if err == nil && len(cards) > 0 {
		n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: cardKeys(cards)})
	}
	return cards, err
}

func (n *notifying) Unblock(ctx context.Context, key, to, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.Unblock(ctx, key, to, text, by))
}

func (n *notifying) QueueCard(ctx context.Context, key, text string, by store.Actor) ([]store.Card, error) {
	return n.cards(ctx)(n.st.QueueCard(ctx, key, text, by))
}

func (n *notifying) UnqueueCard(ctx context.Context, key, text string, by store.Actor) ([]store.Card, error) {
	return n.cards(ctx)(n.st.UnqueueCard(ctx, key, text, by))
}

// cards publishes one change per returned card.
func (n *notifying) cards(ctx context.Context) func([]store.Card, error) ([]store.Card, error) {
	return func(cards []store.Card, err error) ([]store.Card, error) {
		if err == nil {
			for _, c := range cards {
				n.publish(ctx, c)
			}
		}
		return cards, err
	}
}

func (n *notifying) GetRules(ctx context.Context, repo string) (store.Rules, error) {
	return n.st.GetRules(ctx, repo)
}

func (n *notifying) UpdateRepo(ctx context.Context, hash string, p store.RepoPatch) (store.Repo, error) {
	r, err := n.st.UpdateRepo(ctx, hash, p)
	if err == nil {
		n.repos(ctx, hash)
	}
	return r, err
}

func (n *notifying) DeleteRepo(ctx context.Context, hash string, by store.Actor) error {
	ws := n.home(ctx, hash)
	err := n.st.DeleteRepo(ctx, hash, by)
	if err == nil {
		n.b.Publish(Change{Kind: "repos", Workspace: ws, About: hash})
		n.forget(hash)
	}
	return err
}

func (n *notifying) ListWorkspaces(ctx context.Context, user int64) ([]store.Workspace, error) {
	return n.st.ListWorkspaces(ctx, user)
}

func (n *notifying) MultiWorkspace() bool { return n.st.MultiWorkspace() }

func (n *notifying) MemberOf(ctx context.Context, user int64, login string) (int, error) {
	return n.st.MemberOf(ctx, user, login)
}

func (n *notifying) ListMembers(ctx context.Context, workspace int64) ([]store.Member, error) {
	return n.st.ListMembers(ctx, workspace)
}

// AddMember publishes a members change, so the workspace's open streams read their access
// again, and tells the new member's boards their workspaces changed.
func (n *notifying) AddMember(ctx context.Context, workspace int64, by string, m store.Member) (store.Member, error) {
	out, err := n.st.AddMember(ctx, workspace, by, m)
	if err == nil {
		n.access(workspace)
		n.switched(streamMember(out.UserID, out.Login))
	}
	return out, err
}

// SetMemberRole publishes a members change, as AddMember.
func (n *notifying) SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (store.Member, error) {
	out, err := n.st.SetMemberRole(ctx, workspace, by, user, role)
	if err == nil {
		n.access(workspace)
	}
	return out, err
}

// RemoveMember publishes a members change: the removed member's open streams of the workspace end.
func (n *notifying) RemoveMember(ctx context.Context, workspace int64, by string, user int64) error {
	err := n.st.RemoveMember(ctx, workspace, by, user)
	if err == nil {
		n.access(workspace)
		n.switched(streamMember(user, ""))
	}
	return err
}

func (n *notifying) EnsureOwner(ctx context.Context, workspace, user int64, login string) error {
	return n.st.EnsureOwner(ctx, workspace, user, login)
}

// CreateWorkspace tells its owner's open boards, so they offer the new workspace.
func (n *notifying) CreateWorkspace(ctx context.Context, in store.NewWorkspace) (store.Workspace, error) {
	w, err := n.st.CreateWorkspace(ctx, in)
	if err == nil {
		n.switched(streamMember(in.OwnerID, in.Owner))
	}
	return w, err
}

// DeleteWorkspace ends the workspace's open streams, as its members are gone, and tells its
// members' boards elsewhere that their workspaces changed.
func (n *notifying) DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error {
	id, _ := n.st.WorkspaceID(ctx, slug)
	var members []store.Member
	if id != 0 {
		members, _ = n.st.ListMembers(ctx, id)
	}
	err := n.st.DeleteWorkspace(ctx, slug, confirm, user)
	if err == nil && id != 0 {
		n.access(id)
		for _, m := range members {
			n.switched(streamMember(m.UserID, m.Login))
		}
		n.mu.Lock()
		maps.DeleteFunc(n.homes, func(_ string, ws int64) bool { return ws == id })
		n.mu.Unlock()
	}
	return err
}

func (n *notifying) CheckGitHost(ctx context.Context, workspace, host string) error {
	return n.st.CheckGitHost(ctx, workspace, host)
}

func (n *notifying) WorkspaceID(ctx context.Context, slug string) (int64, error) {
	return n.st.WorkspaceID(ctx, slug)
}

func (n *notifying) SetPlan(ctx context.Context, p store.Plan) (store.Plan, error) {
	return n.st.SetPlan(ctx, p)
}

func (n *notifying) AssignPlan(ctx context.Context, slug, plan string) (store.WorkspacePlan, error) {
	return n.st.AssignPlan(ctx, slug, plan)
}

func (n *notifying) WorkspacePlan(ctx context.Context, workspace int64) (store.WorkspacePlan, error) {
	return n.st.WorkspacePlan(ctx, workspace)
}

func (n *notifying) SettleWorkspaces(ctx context.Context) ([]store.WorkspacePlan, error) {
	return n.st.SettleWorkspaces(ctx)
}

func (n *notifying) RepoToken(ctx context.Context, hash string) (string, error) {
	return n.st.RepoToken(ctx, hash)
}

func (n *notifying) SetRepoRead(ctx context.Context, hash string, st store.RepoRead) error {
	err := n.st.SetRepoRead(ctx, hash, st)
	if err == nil {
		n.repos(ctx, hash)
	}
	return err
}

func (n *notifying) ListReadable(ctx context.Context) ([]store.Repo, error) {
	return n.st.ListReadable(ctx)
}

func (n *notifying) SetVerifyBase(ctx context.Context, key string, sha *string) error {
	if err := n.st.SetVerifyBase(ctx, key, sha); err != nil {
		return err
	}
	n.republish(ctx, key, "verify base")
	return nil
}

func (n *notifying) SyncRules(ctx context.Context, repo string, text []byte, source string, by store.Actor) (store.Repo, store.Rules, error) {
	r, rules, err := n.st.SyncRules(ctx, repo, text, source, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Hash, Kind: "rules"})
		n.repos(ctx, r.Hash)
	}
	return r, rules, err
}

func (n *notifying) SyncDefaults(ctx context.Context, repo string, defaults []byte, by store.Actor) (store.Repo, store.Rules, error) {
	r, rules, err := n.st.SyncDefaults(ctx, repo, defaults, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Hash, Kind: "rules"})
		n.repos(ctx, r.Hash)
	}
	return r, rules, err
}

func (n *notifying) RulesSources(ctx context.Context, repo string) (map[string]string, string, error) {
	return n.st.RulesSources(ctx, repo)
}

func (n *notifying) CreateTree(ctx context.Context, repo string, parent *string, root store.NewTree, by store.Actor) (store.Node, error) {
	node, err := n.st.CreateTree(ctx, repo, parent, root, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: nodeKeys(node)})
	}
	return node, err
}

func (n *notifying) FileTrees(ctx context.Context, repo string, parent *string, roots []store.NewTree, queue bool, by store.Actor) ([]store.Node, error) {
	nodes, err := n.st.FileTrees(ctx, repo, parent, roots, queue, by)
	if err == nil {
		var keys []string
		for _, nd := range nodes {
			keys = append(keys, nodeKeys(nd)...)
		}
		n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: keys})
	}
	return nodes, err
}

// nodeKeys lists the keys of nd and every card beneath it, depth first.
func nodeKeys(nd store.Node) []string {
	keys := []string{nd.Card.Key}
	for _, ch := range nd.Children {
		keys = append(keys, nodeKeys(ch)...)
	}
	return keys
}

func (n *notifying) ImportIssues(ctx context.Context, repo string, issues []store.NewIssue, by store.Actor) (store.IssueImport, error) {
	out, err := n.st.ImportIssues(ctx, repo, issues, by)
	if err == nil && len(out.Imported) > 0 {
		n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: cardKeys(out.Imported)})
	}
	return out, err
}

func (n *notifying) PickCard(ctx context.Context, key string, model *string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.PickCard(ctx, key, model, by))
}

func (n *notifying) ReleaseCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.ReleaseCard(ctx, key, text, by))
}

func (n *notifying) RenewCard(ctx context.Context, key string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.RenewCard(ctx, key, by))
}

func (n *notifying) SetStatus(ctx context.Context, key, to, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.SetStatus(ctx, key, to, text, by))
}

func (n *notifying) FailVerify(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.FailVerify(ctx, key, text, by))
}

func (n *notifying) RequestChanges(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.RequestChanges(ctx, key, text, by))
}

func (n *notifying) PassCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.PassCard(ctx, key, text, by))
}

func (n *notifying) BlockCard(ctx context.Context, key, text, cause string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.BlockCard(ctx, key, text, cause, by))
}

func (n *notifying) LinkCard(ctx context.Context, key string, branch, pr *string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.LinkCard(ctx, key, branch, pr, by))
}

func (n *notifying) StackCard(ctx context.Context, key string, base *string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.StackCard(ctx, key, base, by))
}

func (n *notifying) DependCard(ctx context.Context, key string, deps []string, by store.Actor) (store.Card, error) {
	return n.card(ctx)(n.st.DependCard(ctx, key, deps, by))
}

func (n *notifying) MergeDue(ctx context.Context, repo string) ([]store.Card, []string, error) {
	return n.st.MergeDue(ctx, repo)
}

func (n *notifying) MergeReport(ctx context.Context, repo string, landed, checked []string, by store.Actor) (store.MergeResult, error) {
	return n.merged(ctx, repo)(n.st.MergeReport(ctx, repo, landed, checked, by))
}

func (n *notifying) MergeCheck(ctx context.Context, repo string, scan store.MergeScan, by store.Actor) (store.MergeResult, error) {
	return n.merged(ctx, repo)(n.st.MergeCheck(ctx, repo, scan, by))
}

// merged returns a pass-through of a merge result that publishes the cards it changed.
func (n *notifying) merged(ctx context.Context, repo string) func(store.MergeResult, error) (store.MergeResult, error) {
	return func(res store.MergeResult, err error) (store.MergeResult, error) {
		if err == nil {
			keys := append(append(append([]string{}, res.Merged...), res.Counted...), res.Blocked...)
			keys = append(keys, res.Restarted...)
			n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: keys})
		}
		return res, err
	}
}

func (n *notifying) CreateRunReport(ctx context.Context, in store.NewRunReport, by store.Actor) (store.RunReport, error) {
	r, err := n.st.CreateRunReport(ctx, in, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Repo, Kind: "runs"})
	}
	return r, err
}

func (n *notifying) ListRunReports(ctx context.Context, repo string, limit int) ([]store.RunReport, error) {
	return n.st.ListRunReports(ctx, repo, limit)
}

func (n *notifying) IssueSyncDue(ctx context.Context, limit int) ([]store.IssueSync, error) {
	return n.st.IssueSyncDue(ctx, limit)
}

// IssueSynced publishes the card only when it clears a failure the board shows.
func (n *notifying) IssueSynced(ctx context.Context, key string, seq int64) (bool, error) {
	cleared, err := n.st.IssueSynced(ctx, key, seq)
	if err == nil && cleared {
		n.republish(ctx, key, "issue sync")
	}
	return cleared, err
}

func (n *notifying) IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error {
	if err := n.st.IssueSyncFailed(ctx, key, msg, next); err != nil {
		return err
	}
	n.republish(ctx, key, "issue sync")
	return nil
}

// republish re-reads key after a write that returns no card and publishes it; what is logged
// as the write's name when the re-read fails.
func (n *notifying) republish(ctx context.Context, key, what string) {
	c, err := n.st.GetCard(ctx, key)
	if err != nil {
		reqLog(ctx, &n.b.logger).Warn().Err(err).Str("key", key).Msg("re-read after " + what + " failed; no change published")
		return
	}
	n.publish(ctx, c)
}

func (n *notifying) SignIn(ctx context.Context, a store.GitHubAccount, ttl time.Duration) (string, error) {
	return n.st.SignIn(ctx, a, ttl)
}

func (n *notifying) Session(ctx context.Context, cookie string) (store.Session, error) {
	return n.st.Session(ctx, cookie)
}

func (n *notifying) SessionToken(ctx context.Context, cookie string) (string, error) {
	return n.st.SessionToken(ctx, cookie)
}

func (n *notifying) AccountGrant(ctx context.Context, login string) (store.AccountGrant, error) {
	return n.st.AccountGrant(ctx, login)
}

func (n *notifying) SetAccountGrant(ctx context.Context, login, prevRefresh string, g store.AccountGrant) (bool, error) {
	return n.st.SetAccountGrant(ctx, login, prevRefresh, g)
}

func (n *notifying) OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error) {
	return n.st.OwnerLogin(ctx, ownerEmail)
}

// SignOut publishes repos after every successful forgetToken call, as it may have unlinked repos
// of any workspace; the change names none.
func (n *notifying) SignOut(ctx context.Context, cookie string, forgetToken bool) error {
	err := n.st.SignOut(ctx, cookie, forgetToken)
	if err == nil && forgetToken {
		n.b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace})
	}
	return err
}

func (n *notifying) Ready(ctx context.Context) error {
	return n.st.Ready(ctx)
}

func (n *notifying) Close() error {
	return n.st.Close()
}

func (n *notifying) ListGrants(ctx context.Context, workspace int64) ([]store.Grant, error) {
	return n.st.ListGrants(ctx, workspace)
}

// SetGrant publishes an access change, so the workspace's open streams read what they see again.
func (n *notifying) SetGrant(ctx context.Context, workspace int64, g store.Grant) (store.Grant, error) {
	out, err := n.st.SetGrant(ctx, workspace, g)
	if err == nil {
		n.access(workspace)
	}
	return out, err
}

// RemoveGrant publishes an access change: a stream of the repo it took back ends.
func (n *notifying) RemoveGrant(ctx context.Context, workspace int64, kind, subject, repo string) error {
	err := n.st.RemoveGrant(ctx, workspace, kind, subject, repo)
	if err == nil {
		n.access(workspace)
	}
	return err
}

func (n *notifying) RepoAccess(ctx context.Context, workspace int64, kind, subject, repo string) (string, error) {
	return n.st.RepoAccess(ctx, workspace, kind, subject, repo)
}

func (n *notifying) RepoWorkspace(ctx context.Context, hash string) (int64, error) {
	return n.st.RepoWorkspace(ctx, hash)
}

func (n *notifying) CreateAgentToken(ctx context.Context, workspace int64, in store.NewAgentToken) (store.AgentToken, string, error) {
	return n.st.CreateAgentToken(ctx, workspace, in)
}

func (n *notifying) ListAgentTokens(ctx context.Context, workspace, user int64) ([]store.AgentToken, error) {
	return n.st.ListAgentTokens(ctx, workspace, user)
}

// RevokeAgentToken publishes an access change: the token's open streams end.
func (n *notifying) RevokeAgentToken(ctx context.Context, workspace, user, id int64) error {
	err := n.st.RevokeAgentToken(ctx, workspace, user, id)
	if err == nil {
		n.access(workspace)
	}
	return err
}

func (n *notifying) AgentTokenAuth(ctx context.Context, value string) (store.TokenAuth, error) {
	return n.st.AgentTokenAuth(ctx, value)
}

// LinkInstallation changes no repo or card, so it publishes nothing.
func (n *notifying) LinkInstallation(ctx context.Context, workspace int64, in store.Installation) (store.Installation, error) {
	return n.st.LinkInstallation(ctx, workspace, in)
}

func (n *notifying) WorkspaceInstallation(ctx context.Context, workspace int64) (store.Installation, error) {
	return n.st.WorkspaceInstallation(ctx, workspace)
}

func (n *notifying) InstallationWorkspace(ctx context.Context, id int64) (int64, error) {
	return n.st.InstallationWorkspace(ctx, id)
}

func (n *notifying) WebhookDeliverySeen(ctx context.Context, id string) (bool, error) {
	return n.st.WebhookDeliverySeen(ctx, id)
}

// WebhookDelivery changes no repo or card, so it publishes nothing.
func (n *notifying) WebhookDelivery(ctx context.Context, id string) (bool, error) {
	return n.st.WebhookDelivery(ctx, id)
}

// ExportWorkspace changes no repo or card, so it publishes nothing.
func (n *notifying) ExportWorkspace(ctx context.Context, workspace int64) (store.BoardFile, error) {
	return n.st.ExportWorkspace(ctx, workspace)
}

// ImportWorkspace publishes one repos change to workspace once an import is written: its boards
// read their repositories and cards again. A dry run or a refused import changes nothing.
func (n *notifying) ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt store.WorkspaceImport) (store.ImportPreview, error) {
	p, err := n.st.ImportWorkspace(ctx, workspace, r, opt)
	if err == nil && !opt.DryRun {
		for _, repo := range p.Replaced {
			n.forget(repo.Hash)
		}
		n.b.Publish(Change{Kind: "repos", Workspace: workspace})
	}
	return p, err
}

func (n *notifying) ListAudit(ctx context.Context, workspace, before int64, limit int) (store.AuditPage, error) {
	return n.st.ListAudit(ctx, workspace, before, limit)
}
