package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

// heartbeat is the interval between ": ping" comments on an idle event stream.
var heartbeat = 25 * time.Second

const subscriberBuffer = 16

// maxStreams and maxRepoStreams cap the open event streams, in total and per repo.
var maxStreams, maxRepoStreams = 64, 16

// Change tells a board that a repo's data changed and should be refetched.
type Change struct {
	Repo string   `json:"repo"`           // "" only for Kind "repos"
	Kind string   `json:"kind"`           // "cards" | "rules" | "repos" | "resync" | "runs"; "members" stays on the server
	Keys []string `json:"keys,omitempty"` // card keys touched, informational
}

// Broker fans out Changes to the subscribers of each repo.
type Broker struct {
	logger zerolog.Logger
	mu     sync.Mutex
	subs   map[string]map[chan Change]struct{}
	total  int
	wake   []chan struct{} // Watch channels, signalled on every card change
}

func NewBroker(logger zerolog.Logger) *Broker {
	return &Broker{logger: logger, subs: map[string]map[chan Change]struct{}{}}
}

// AllRepos subscribes to the Changes of every repo, as the overview's stream does.
const AllRepos = ""

// Publish delivers c to the subscribers of c.Repo and of AllRepos, or to every
// subscriber for Kind "repos" and "members", without blocking. A subscriber that falls behind loses changes
// and gets one Kind "resync" in their place.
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
	for repo, subs := range b.subs {
		if c.Kind != "repos" && c.Kind != "members" && repo != c.Repo && repo != AllRepos {
			continue
		}
		for ch := range subs {
			if deliver(ch, c, repo) {
				b.logger.Debug().Str("repo", repo).Str("kind", c.Kind).Msg("event subscriber overflowed; resync sent")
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

// Subscribe returns the Changes of repo and a function that ends the
// subscription and closes the channel; it may be called more than once.
// ok is false, with no subscription made, when maxStreams or maxRepoStreams
// is reached.
func (b *Broker) Subscribe(repo string) (_ <-chan Change, cancel func(), ok bool) {
	ch := make(chan Change, subscriberBuffer)
	b.mu.Lock()
	if b.total >= maxStreams || len(b.subs[repo]) >= maxRepoStreams {
		b.mu.Unlock()
		return nil, nil, false
	}
	if b.subs[repo] == nil {
		b.subs[repo] = map[chan Change]struct{}{}
	}
	b.subs[repo][ch] = struct{}{}
	b.total++
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.subs[repo], ch)
			b.total--
			if len(b.subs[repo]) == 0 {
				delete(b.subs, repo)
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
	a.stream(c, hash, nil)
}

// stillMember reports, for a stream c opened, whether its caller is still a member of the
// stream's workspace; a failed read keeps the stream.
func (a *api) stillMember(c *gin.Context) bool {
	_, err := a.role(c.Request.Context(), c, routeSlug(c))
	return store.CodeOf(err) != store.NotFound
}

// allEvents streams the Changes of every repo as Server-Sent Events.
func (a *api) allEvents(c *gin.Context) {
	if a.drain.Draining() {
		refuseDraining(c)
		return
	}
	v := &visible{st: a.st}
	if err := v.load(c.Request.Context()); err != nil {
		a.fail(c, err)
		return
	}
	a.stream(c, AllRepos, v)
}

// visible is the set of repos a request's workspace sees, so a stream of every repo's Changes
// sends only theirs; it is read again on each change to the repositories.
type visible struct {
	st     store.Store
	hashes map[string]bool
}

func (v *visible) load(ctx context.Context) error {
	repos, err := v.st.ListRepos(ctx)
	if err != nil {
		return err
	}
	v.hashes = make(map[string]bool, len(repos))
	for _, r := range repos {
		v.hashes[r.Hash] = true
	}
	return nil
}

// sees reports whether ch belongs on the stream: a change to the repositories, or a resync,
// always does, and reloads the set; a change to one repo only when the workspace sees it.
func (v *visible) sees(ctx context.Context, ch Change) bool {
	if ch.Repo == "" || ch.Kind == "repos" {
		_ = v.load(ctx) // a failed read keeps the set as it was
		return true
	}
	return v.hashes[ch.Repo]
}

// stream sends hash's Changes (AllRepos for every repo's, those v sees when v is set) until
// the client goes away, the server begins shutting down, or the caller is no longer a member of
// the workspace, which a members change and each ping check; no stream starts once the drain
// has begun.
func (a *api) stream(c *gin.Context, hash string, v *visible) {
	ctx := c.Request.Context()
	changes, cancel, ok := a.broker.Subscribe(hash)
	if !ok {
		a.logger.Debug().Str("repo", hash).Msg("event stream refused: too many live streams")
		errorJSON(c, http.StatusServiceUnavailable, "unavailable", "too many live streams")
		return
	}
	defer cancel()
	start, reason := time.Now(), "write error"
	a.logger.Debug().Str("repo", hash).Msg("event stream started")
	defer func() {
		a.logger.Debug().Str("repo", hash).Dur("duration", time.Since(start)).Str("reason", reason).Msg("event stream ended")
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
				if !a.stillMember(c) {
					reason = "access revoked"
					return
				}
				continue
			}
			if v != nil && !v.sees(ctx, ch) {
				continue
			}
			data, _ := json.Marshal(ch)
			block = "event: change\ndata: " + string(data) + "\n\n"
		case <-ping.C:
			if !a.stillMember(c) {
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
}

// Notifying returns st with every successful mutation published on b.
func Notifying(st store.Store, b *Broker) store.Store {
	return &notifying{st: st, b: b}
}

func (n *notifying) card(c store.Card, err error) (store.Card, error) {
	if err == nil {
		n.publish(c)
	}
	return c, err
}

// publish announces a change to c.
func (n *notifying) publish(c store.Card) {
	n.b.Publish(Change{Repo: c.Repo, Kind: "cards", Keys: []string{c.Key}})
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
		n.b.Publish(Change{Kind: "repos"})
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
	return n.card(n.st.CreateCard(ctx, in, by))
}

func (n *notifying) UpdateCard(ctx context.Context, key string, p store.CardPatch, by store.Actor) (store.Card, error) {
	return n.card(n.st.UpdateCard(ctx, key, p, by))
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
		ev := n.b.logger.Warn().Err(err).Str("key", key)
		if len(cards) == 0 {
			ev.Msg("re-read after move failed; no change published")
			return cards, nil
		}
		ev.Str("repo", cards[0].Repo).Msg("re-read after move failed; resync published")
		n.b.Publish(Change{Repo: cards[0].Repo, Kind: "resync"})
		return cards, nil
	}
	n.b.Publish(Change{Repo: moved.Repo, Kind: "cards", Keys: []string{key}})
	return cards, nil
}

func (n *notifying) Comment(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.Comment(ctx, key, text, by))
}

func (n *notifying) CloseCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.CloseCard(ctx, key, text, by))
}

func (n *notifying) CloseMerged(ctx context.Context, repo, text string, by store.Actor) ([]store.Card, error) {
	cards, err := n.st.CloseMerged(ctx, repo, text, by)
	if err == nil && len(cards) > 0 {
		n.b.Publish(Change{Repo: repo, Kind: "cards", Keys: cardKeys(cards)})
	}
	return cards, err
}

func (n *notifying) Unblock(ctx context.Context, key, to, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.Unblock(ctx, key, to, text, by))
}

func (n *notifying) QueueCard(ctx context.Context, key, text string, by store.Actor) ([]store.Card, error) {
	return n.cards(n.st.QueueCard(ctx, key, text, by))
}

func (n *notifying) UnqueueCard(ctx context.Context, key, text string, by store.Actor) ([]store.Card, error) {
	return n.cards(n.st.UnqueueCard(ctx, key, text, by))
}

// cards publishes one change per returned card.
func (n *notifying) cards(cards []store.Card, err error) ([]store.Card, error) {
	if err == nil {
		for _, c := range cards {
			n.publish(c)
		}
	}
	return cards, err
}

func (n *notifying) GetRules(ctx context.Context, repo string) (store.Rules, error) {
	return n.st.GetRules(ctx, repo)
}

func (n *notifying) UpdateRepo(ctx context.Context, hash string, p store.RepoPatch) (store.Repo, error) {
	r, err := n.st.UpdateRepo(ctx, hash, p)
	if err == nil {
		n.b.Publish(Change{Kind: "repos"})
	}
	return r, err
}

func (n *notifying) DeleteRepo(ctx context.Context, hash string, by store.Actor) error {
	err := n.st.DeleteRepo(ctx, hash, by)
	if err == nil {
		n.b.Publish(Change{Kind: "repos"})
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

// AddMember publishes a members change, so open streams read their access again.
func (n *notifying) AddMember(ctx context.Context, workspace int64, by string, m store.Member) (store.Member, error) {
	out, err := n.st.AddMember(ctx, workspace, by, m)
	if err == nil {
		n.b.Publish(Change{Kind: "members"})
	}
	return out, err
}

// SetMemberRole publishes a members change, as AddMember.
func (n *notifying) SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (store.Member, error) {
	out, err := n.st.SetMemberRole(ctx, workspace, by, user, role)
	if err == nil {
		n.b.Publish(Change{Kind: "members"})
	}
	return out, err
}

// RemoveMember publishes a members change: the removed member's open streams of the workspace end.
func (n *notifying) RemoveMember(ctx context.Context, workspace int64, by string, user int64) error {
	err := n.st.RemoveMember(ctx, workspace, by, user)
	if err == nil {
		n.b.Publish(Change{Kind: "members"})
	}
	return err
}

func (n *notifying) EnsureOwner(ctx context.Context, workspace, user int64, login string) error {
	return n.st.EnsureOwner(ctx, workspace, user, login)
}

// CreateWorkspace publishes a repos change, so an open board offers the new workspace.
func (n *notifying) CreateWorkspace(ctx context.Context, in store.NewWorkspace) (store.Workspace, error) {
	w, err := n.st.CreateWorkspace(ctx, in)
	if err == nil {
		n.b.Publish(Change{Kind: "repos"})
	}
	return w, err
}

// DeleteWorkspace publishes a repos change: the workspace's repos went with it.
func (n *notifying) DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error {
	err := n.st.DeleteWorkspace(ctx, slug, confirm, user)
	if err == nil {
		n.b.Publish(Change{Kind: "repos"})
	}
	return err
}

func (n *notifying) CheckGitHost(ctx context.Context, workspace, host string) error {
	return n.st.CheckGitHost(ctx, workspace, host)
}

func (n *notifying) WorkspaceID(ctx context.Context, slug string) (int64, error) {
	return n.st.WorkspaceID(ctx, slug)
}

func (n *notifying) RepoToken(ctx context.Context, hash string) (string, error) {
	return n.st.RepoToken(ctx, hash)
}

func (n *notifying) SetRepoRead(ctx context.Context, hash string, st store.RepoRead) error {
	err := n.st.SetRepoRead(ctx, hash, st)
	if err == nil {
		n.b.Publish(Change{Kind: "repos"})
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
		n.b.Publish(Change{Repo: r.Hash, Kind: "rules"})
		n.b.Publish(Change{Kind: "repos"})
	}
	return r, rules, err
}

func (n *notifying) CreateTree(ctx context.Context, repo string, parent *string, root store.NewTree, by store.Actor) (store.Node, error) {
	node, err := n.st.CreateTree(ctx, repo, parent, root, by)
	if err == nil {
		var keys []string
		var walk func(store.Node)
		walk = func(nd store.Node) {
			keys = append(keys, nd.Card.Key)
			for _, ch := range nd.Children {
				walk(ch)
			}
		}
		walk(node)
		n.b.Publish(Change{Repo: repo, Kind: "cards", Keys: keys})
	}
	return node, err
}

func (n *notifying) ImportIssues(ctx context.Context, repo string, issues []store.NewIssue, by store.Actor) (store.IssueImport, error) {
	out, err := n.st.ImportIssues(ctx, repo, issues, by)
	if err == nil && len(out.Imported) > 0 {
		n.b.Publish(Change{Repo: repo, Kind: "cards", Keys: cardKeys(out.Imported)})
	}
	return out, err
}

func (n *notifying) PickCard(ctx context.Context, key string, by store.Actor) (store.Card, error) {
	return n.card(n.st.PickCard(ctx, key, by))
}

func (n *notifying) ReleaseCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.ReleaseCard(ctx, key, text, by))
}

func (n *notifying) RenewCard(ctx context.Context, key string, by store.Actor) (store.Card, error) {
	return n.card(n.st.RenewCard(ctx, key, by))
}

func (n *notifying) SetStatus(ctx context.Context, key, to, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.SetStatus(ctx, key, to, text, by))
}

func (n *notifying) FailVerify(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.FailVerify(ctx, key, text, by))
}

func (n *notifying) PassCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.PassCard(ctx, key, text, by))
}

func (n *notifying) BlockCard(ctx context.Context, key, text string, by store.Actor) (store.Card, error) {
	return n.card(n.st.BlockCard(ctx, key, text, by))
}

func (n *notifying) LinkCard(ctx context.Context, key string, branch, pr *string, by store.Actor) (store.Card, error) {
	return n.card(n.st.LinkCard(ctx, key, branch, pr, by))
}

func (n *notifying) StackCard(ctx context.Context, key string, base *string, by store.Actor) (store.Card, error) {
	return n.card(n.st.StackCard(ctx, key, base, by))
}

func (n *notifying) DependCard(ctx context.Context, key string, deps []string, by store.Actor) (store.Card, error) {
	return n.card(n.st.DependCard(ctx, key, deps, by))
}

func (n *notifying) MergeDue(ctx context.Context, repo string) ([]store.Card, []string, error) {
	return n.st.MergeDue(ctx, repo)
}

func (n *notifying) MergeReport(ctx context.Context, repo string, landed, checked []string, by store.Actor) (store.MergeResult, error) {
	return n.merged(repo)(n.st.MergeReport(ctx, repo, landed, checked, by))
}

func (n *notifying) MergeCheck(ctx context.Context, repo string, scan store.MergeScan, by store.Actor) (store.MergeResult, error) {
	return n.merged(repo)(n.st.MergeCheck(ctx, repo, scan, by))
}

// merged returns a pass-through of a merge result that publishes the cards it changed.
func (n *notifying) merged(repo string) func(store.MergeResult, error) (store.MergeResult, error) {
	return func(res store.MergeResult, err error) (store.MergeResult, error) {
		if err == nil {
			keys := append(append(append([]string{}, res.Merged...), res.Counted...), res.Blocked...)
			keys = append(keys, res.Restarted...)
			n.b.Publish(Change{Repo: repo, Kind: "cards", Keys: keys})
		}
		return res, err
	}
}

func (n *notifying) CreateRunReport(ctx context.Context, in store.NewRunReport, by store.Actor) (store.RunReport, error) {
	r, err := n.st.CreateRunReport(ctx, in, by)
	if err == nil {
		n.b.Publish(Change{Repo: r.Repo, Kind: "runs"})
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
		n.b.logger.Warn().Err(err).Str("key", key).Msg("re-read after " + what + " failed; no change published")
		return
	}
	n.publish(c)
}

func (n *notifying) SignIn(ctx context.Context, a store.GitHubAccount, ttl time.Duration) (string, error) {
	return n.st.SignIn(ctx, a, ttl)
}

func (n *notifying) IssueSession(ctx context.Context, login, ownerEmail string, ttl time.Duration) (string, error) {
	return n.st.IssueSession(ctx, login, ownerEmail, ttl)
}

func (n *notifying) Session(ctx context.Context, cookie string) (store.Session, error) {
	return n.st.Session(ctx, cookie)
}

func (n *notifying) SessionToken(ctx context.Context, cookie string) (string, error) {
	return n.st.SessionToken(ctx, cookie)
}

func (n *notifying) OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error) {
	return n.st.OwnerLogin(ctx, ownerEmail)
}

// SignOut publishes repos after every successful forgetToken call, as it may have unlinked repos.
func (n *notifying) SignOut(ctx context.Context, cookie string, forgetToken bool) error {
	err := n.st.SignOut(ctx, cookie, forgetToken)
	if err == nil && forgetToken {
		n.b.Publish(Change{Kind: "repos"})
	}
	return err
}

func (n *notifying) Ready(ctx context.Context) error {
	return n.st.Ready(ctx)
}

func (n *notifying) Close() error {
	return n.st.Close()
}
