// The card mutations the decorator publishes: cards, trees, issues, merges and run reports.

package notify

import (
	"context"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func (n *notifying) ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error) {
	return n.st.ListCards(ctx, f)
}

func (n *notifying) ListCardsPage(ctx context.Context, f core.CardFilter, limit int, cursor string) (core.CardPage, error) {
	return n.st.ListCardsPage(ctx, f, limit, cursor)
}

func (n *notifying) Counts(ctx context.Context, repo string) (map[string]int, error) {
	return n.st.Counts(ctx, repo)
}

func (n *notifying) Overview(ctx context.Context) ([]core.RepoOverview, error) {
	return n.st.Overview(ctx)
}

func (n *notifying) GetCard(ctx context.Context, key string) (core.Card, error) {
	return n.st.GetCard(ctx, key)
}

func (n *notifying) ResolveKey(ctx context.Context, key, repo string) (string, error) {
	return n.st.ResolveKey(ctx, key, repo)
}

func (n *notifying) Ancestors(ctx context.Context, key string) ([]core.Card, error) {
	return n.st.Ancestors(ctx, key)
}

func (n *notifying) Tree(ctx context.Context, key string) (core.Node, error) {
	return n.st.Tree(ctx, key)
}

func (n *notifying) CreateCard(ctx context.Context, in core.NewCard, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.CreateCard(ctx, in, by))
}

// UpdateCard publishes the card as complete unless the patch names a parent or a type: either
// may change the cards above and beneath it.
func (n *notifying) UpdateCard(ctx context.Context, key string, p core.CardPatch, by core.Actor) (core.Card, error) {
	c, err := n.st.UpdateCard(ctx, key, p, by)
	if err != nil {
		return c, err
	}
	if p.SetParent || p.Type != nil {
		n.publish(ctx, c)
	} else {
		n.wrote(ctx, c.Repo, c.Key)
	}
	return c, nil
}

func (n *notifying) PreviewEdit(ctx context.Context, key string, p core.TextPatch) (core.CardEdit, error) {
	return n.st.PreviewEdit(ctx, key, p)
}

func (n *notifying) EditCard(ctx context.Context, key string, e core.CardEdit, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.EditCard(ctx, key, e, by))
}

// ConvertCard publishes every card a conversion changed; a dry run changes none.
func (n *notifying) ConvertCard(ctx context.Context, key string, in core.Convert, by core.Actor) (core.Conversion, error) {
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

// MoveCard publishes the moved card alone, complete, as a move writes that card's rank only;
// one that respaced the repository (out.Respaced) rewrote every rank, so it publishes a resync.
func (n *notifying) MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) (core.Moved, error) {
	out, err := n.st.MoveCard(ctx, key, t, by)
	if err != nil {
		return out, err
	}
	cards := out.Cards
	if out.Respaced && len(cards) > 0 {
		n.inRepo(ctx, Change{Repo: cards[0].Repo, Kind: "resync"})
		return out, nil
	}
	i := slices.IndexFunc(cards, func(c core.Card) bool { return c.Key == key })
	if i >= 0 {
		n.wrote(ctx, cards[i].Repo, key)
		return out, nil
	}
	moved, err := n.st.GetCard(ctx, key)
	if err != nil {
		ev := n.log.Of(ctx, &n.b.logger).Warn().Err(err).Str("key", key)
		if len(cards) == 0 {
			ev.Msg("re-read after move failed; no change published")
			return out, nil
		}
		ev.Str("repo", cards[0].Repo).Msg("re-read after move failed; resync published")
		n.inRepo(ctx, Change{Repo: cards[0].Repo, Kind: "resync"})
		return out, nil
	}
	n.inRepo(ctx, Change{Repo: moved.Repo, Kind: "cards", Keys: []string{key}})
	return out, nil
}

func (n *notifying) Comment(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.Comment(ctx, key, text, by))
}

func (n *notifying) Reply(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.Reply(ctx, key, text, by))
}

func (n *notifying) CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	closed, err := n.st.CloseCard(ctx, key, text, by)
	if err == nil {
		n.wrote(ctx, closed.Repo, append([]string{closed.Key}, closed.StackedBlocked...)...)
	}
	return closed, err
}

func (n *notifying) CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	closed, err := n.st.CloseLanded(ctx, key, text, by)
	if err == nil {
		n.wrote(ctx, closed.Repo, append([]string{closed.Key}, closed.StackedRestarted...)...)
	}
	return closed, err
}

func (n *notifying) CloseMerged(ctx context.Context, repo, text string, by core.Actor) ([]core.Card, error) {
	cards, err := n.st.CloseMerged(ctx, repo, text, by)
	if err == nil && len(cards) > 0 {
		n.wrote(ctx, repo, cardKeys(cards)...)
	}
	return cards, err
}

func (n *notifying) Unblock(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.Unblock(ctx, key, to, text, by))
}

func (n *notifying) QueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return n.cards(ctx)(n.st.QueueCard(ctx, key, text, by))
}

func (n *notifying) UnqueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return n.cards(ctx)(n.st.UnqueueCard(ctx, key, text, by))
}

func (n *notifying) CreateTree(ctx context.Context, repo string, parent *string, root core.NewTree, by core.Actor) (core.Node, error) {
	node, err := n.st.CreateTree(ctx, repo, parent, root, by)
	if err == nil {
		n.wrote(ctx, repo, nodeKeys(node)...)
	}
	return node, err
}

func (n *notifying) FileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error) {
	nodes, err := n.st.FileTrees(ctx, repo, parent, roots, queue, by)
	if err == nil {
		var keys []string
		for _, nd := range nodes {
			keys = append(keys, nodeKeys(nd)...)
		}
		n.wrote(ctx, repo, keys...)
	}
	return nodes, err
}

func (n *notifying) ImportIssues(ctx context.Context, repo string, issues []core.NewIssue, by core.Actor) (core.IssueImport, error) {
	out, err := n.st.ImportIssues(ctx, repo, issues, by)
	if keys := append(cardKeys(out.Imported), out.Linked...); err == nil && len(keys) > 0 {
		n.wrote(ctx, repo, keys...)
	}
	return out, err
}

func (n *notifying) PickCard(ctx context.Context, key string, model *string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.PickCard(ctx, key, model, by))
}

func (n *notifying) ReleaseCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.ReleaseCard(ctx, key, text, by))
}

func (n *notifying) RenewCard(ctx context.Context, key string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.RenewCard(ctx, key, by))
}

func (n *notifying) SetStatus(ctx context.Context, key, to, text string, by core.Actor, skills ...string) (core.Card, error) {
	return n.card(ctx)(n.st.SetStatus(ctx, key, to, text, by, skills...))
}

func (n *notifying) FailVerify(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.FailVerify(ctx, key, text, by))
}

func (n *notifying) RequestChanges(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.RequestChanges(ctx, key, text, by))
}

func (n *notifying) PassCard(ctx context.Context, key, text string, by core.Actor, skills ...string) (core.Card, error) {
	return n.card(ctx)(n.st.PassCard(ctx, key, text, by, skills...))
}

func (n *notifying) BlockCard(ctx context.Context, key, text, cause string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.BlockCard(ctx, key, text, cause, by))
}

func (n *notifying) LinkCard(ctx context.Context, key string, branch, pr *string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.LinkCard(ctx, key, branch, pr, by))
}

func (n *notifying) StackCard(ctx context.Context, key string, base *string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.StackCard(ctx, key, base, by))
}

func (n *notifying) DependCard(ctx context.Context, key string, deps []string, by core.Actor) (core.Card, error) {
	return n.card(ctx)(n.st.DependCard(ctx, key, deps, by))
}

func (n *notifying) MergeDue(ctx context.Context, repo string) ([]core.Card, []string, error) {
	return n.st.MergeDue(ctx, repo)
}

func (n *notifying) MergeReport(ctx context.Context, repo string, landed, checked []string, by core.Actor) (core.MergeResult, error) {
	return n.merged(ctx, repo)(n.st.MergeReport(ctx, repo, landed, checked, by))
}

func (n *notifying) MergeCheck(ctx context.Context, repo string, scan core.MergeScan, by core.Actor) (core.MergeResult, error) {
	return n.merged(ctx, repo)(n.st.MergeCheck(ctx, repo, scan, by))
}

func (n *notifying) CreateRunReport(ctx context.Context, in core.NewRunReport, by core.Actor) (core.RunReport, error) {
	r, err := n.st.CreateRunReport(ctx, in, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Repo, Kind: "runs"})
	}
	return r, err
}

func (n *notifying) ListRunReports(ctx context.Context, repo string, limit int) ([]core.RunReport, error) {
	return n.st.ListRunReports(ctx, repo, limit)
}

func (n *notifying) IssueSyncDue(ctx context.Context, limit int) ([]core.IssueSync, error) {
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

func (n *notifying) IssueCreateDue(ctx context.Context, repo string, perRepo, limit int) ([]core.IssueCreate, error) {
	return n.st.IssueCreateDue(ctx, repo, perRepo, limit)
}

func (n *notifying) IssuesWaiting(ctx context.Context) (int, error) { return n.st.IssuesWaiting(ctx) }

func (n *notifying) IssueCreating(ctx context.Context, key string) (bool, error) {
	return n.st.IssueCreating(ctx, key)
}

// IssueCreated publishes the card on Conflict too: it no longer waits for an issue.
func (n *notifying) IssueCreated(ctx context.Context, key string, issue core.Issue) error {
	err := n.st.IssueCreated(ctx, key, issue)
	if err == nil || core.CodeOf(err) == core.Conflict {
		n.republish(ctx, key, "issue create")
	}
	return err
}

func (n *notifying) IssueCreateFailed(ctx context.Context, key, msg string, next time.Time, maybe bool) error {
	if err := n.st.IssueCreateFailed(ctx, key, msg, next, maybe); err != nil {
		return err
	}
	n.republish(ctx, key, "issue create")
	return nil
}

func (n *notifying) IssueCreateHold(ctx context.Context, repo string, until time.Time, refused string) (int, error) {
	return n.st.IssueCreateHold(ctx, repo, until, refused)
}
