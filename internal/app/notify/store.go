// The store decorator: its publishing helpers, and the store's own life cycle.

package notify

import (
	"context"
	"database/sql"
	"sync"

	"github.com/cmj0121/cardout/internal/app/logctx"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// notifying is a store that publishes on b what each mutation changed.
type notifying struct {
	st  store.Store
	b   *Broker
	log logctx.Func // picks the logger of the request a mutation runs for

	mu    sync.Mutex
	homes map[string]int64 // repo hash -> the id of its workspace; a repo never moves
}

// Wrap returns st with every successful mutation published on b, to the workspace of the
// repo it changed. log picks the logger of the request a failed re-read is logged for; nil
// logs with the broker's.
func Wrap(st store.Store, b *Broker, log logctx.Func) store.Store {
	return &notifying{st: st, b: b, log: log, homes: map[string]int64{}}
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
		n.log.Of(ctx, &n.b.logger).Warn().Err(err).Str("repo", hash).Msg("workspace of a changed repo unread; no change published")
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

// card passes on the card of a write that changed that card alone, and publishes it as complete.
func (n *notifying) card(ctx context.Context) func(core.Card, error) (core.Card, error) {
	return func(c core.Card, err error) (core.Card, error) {
		if err == nil {
			n.wrote(ctx, c.Repo, c.Key)
		}
		return c, err
	}
}

// wrote publishes a complete change: keys are every card of repo the write created or changed
// (see Change.Complete). A write that changed none says so with no keys, which is not complete.
func (n *notifying) wrote(ctx context.Context, repo string, keys ...string) {
	n.inRepo(ctx, Change{Repo: repo, Kind: "cards", Keys: keys, Complete: len(keys) > 0})
}

// publish announces a change to c that may not be the whole of its write.
func (n *notifying) publish(ctx context.Context, c core.Card) {
	n.inRepo(ctx, Change{Repo: c.Repo, Kind: "cards", Keys: []string{c.Key}})
}

func cardKeys(cs []core.Card) []string {
	keys := make([]string, len(cs))
	for i, c := range cs {
		keys[i] = c.Key
	}
	return keys
}

// cards publishes one change per returned card. A lone card is its write's whole change, so it
// is complete; of several, each change names one of the cards the write changed, so none is.
func (n *notifying) cards(ctx context.Context) func([]core.Card, error) ([]core.Card, error) {
	return func(cards []core.Card, err error) ([]core.Card, error) {
		if err == nil && len(cards) == 1 {
			n.wrote(ctx, cards[0].Repo, cards[0].Key)
		} else if err == nil {
			for _, c := range cards {
				n.publish(ctx, c)
			}
		}
		return cards, err
	}
}

// nodeKeys lists the keys of nd and every card beneath it, depth first.
func nodeKeys(nd core.Node) []string {
	keys := []string{nd.Card.Key}
	for _, ch := range nd.Children {
		keys = append(keys, nodeKeys(ch)...)
	}
	return keys
}

// merged returns a pass-through of a merge result that publishes the cards it changed.
func (n *notifying) merged(ctx context.Context, repo string) func(core.MergeResult, error) (core.MergeResult, error) {
	return func(res core.MergeResult, err error) (core.MergeResult, error) {
		if err == nil {
			keys := append(append(append([]string{}, res.Merged...), res.Counted...), res.Blocked...)
			keys = append(keys, res.Restarted...)
			n.wrote(ctx, repo, keys...)
		}
		return res, err
	}
}

// republish re-reads key after a write that returns no card and publishes it; what is logged
// as the write's name when the re-read fails.
func (n *notifying) republish(ctx context.Context, key, what string) {
	c, err := n.st.GetCard(ctx, key)
	if err != nil {
		n.log.Of(ctx, &n.b.logger).Warn().Err(err).Str("key", key).Msg("re-read after " + what + " failed; no change published")
		return
	}
	n.publish(ctx, c)
}

func (n *notifying) Ready(ctx context.Context) error {
	return n.st.Ready(ctx)
}

func (n *notifying) Stats() sql.DBStats { return n.st.Stats() }

func (n *notifying) TableRows(ctx context.Context) (map[string]int64, error) {
	return n.st.TableRows(ctx)
}

func (n *notifying) Close() error {
	return n.st.Close()
}
