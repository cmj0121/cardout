// The repository mutations the decorator publishes: repositories, their rules and their reads.

package notify

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

func (n *notifying) ListRepos(ctx context.Context) ([]core.Repo, error) {
	return n.st.ListRepos(ctx)
}

func (n *notifying) PublicRepos(ctx context.Context) ([]core.Repo, error) {
	return n.st.PublicRepos(ctx)
}

func (n *notifying) PublicRepo(ctx context.Context, hash string) (core.Repo, error) {
	return n.st.PublicRepo(ctx, hash)
}

func (n *notifying) CreateRepo(ctx context.Context, in core.NewRepo) (core.Repo, error) {
	r, err := n.st.CreateRepo(ctx, in)
	if err == nil {
		n.repos(ctx, r.Hash)
	}
	return r, err
}

func (n *notifying) GetRules(ctx context.Context, repo string) (core.Rules, error) {
	return n.st.GetRules(ctx, repo)
}

func (n *notifying) UpdateRepo(ctx context.Context, hash string, p core.RepoPatch) (core.Repo, error) {
	r, err := n.st.UpdateRepo(ctx, hash, p)
	if err == nil {
		n.repos(ctx, hash)
	}
	return r, err
}

func (n *notifying) DeleteRepo(ctx context.Context, hash string, by core.Actor) error {
	ws := n.home(ctx, hash)
	err := n.st.DeleteRepo(ctx, hash, by)
	if err == nil {
		n.b.Publish(Change{Kind: "repos", Workspace: ws, About: hash})
		n.forget(hash)
	}
	return err
}

// DecideRepo publishes the repo's change to its own workspace, whatever ctx is scoped to, unless
// the repo already had that state. An approval also publishes a resync: the cards it opens are
// ready for agents waiting on one.
func (n *notifying) DecideRepo(ctx context.Context, hash, url string, approve bool, by core.Actor) (core.AdminRepo, bool, error) {
	r, changed, err := n.st.DecideRepo(ctx, hash, url, approve, by)
	if err == nil && changed {
		n.repos(ctx, hash)
		if approve {
			n.inRepo(ctx, Change{Repo: hash, Kind: "resync"})
		}
	}
	return r, changed, err
}

func (n *notifying) RepoToken(ctx context.Context, hash string) (string, error) {
	return n.st.RepoToken(ctx, hash)
}

func (n *notifying) SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error {
	err := n.st.SetRepoRead(ctx, hash, st)
	if err == nil {
		n.repos(ctx, hash)
	}
	return err
}

func (n *notifying) ListReadable(ctx context.Context) ([]core.Repo, error) {
	return n.st.ListReadable(ctx)
}

func (n *notifying) SyncRules(ctx context.Context, repo string, text []byte, source string, by core.Actor) (core.Repo, core.Rules, error) {
	r, rules, err := n.st.SyncRules(ctx, repo, text, source, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Hash, Kind: "rules"})
		n.repos(ctx, r.Hash)
	}
	return r, rules, err
}

func (n *notifying) SyncDefaults(ctx context.Context, repo string, defaults []byte, by core.Actor) (core.Repo, core.Rules, error) {
	r, rules, err := n.st.SyncDefaults(ctx, repo, defaults, by)
	if err == nil {
		n.inRepo(ctx, Change{Repo: r.Hash, Kind: "rules"})
		n.repos(ctx, r.Hash)
	}
	return r, rules, err
}

func (n *notifying) CheckDefaults(ctx context.Context, repo string) error {
	return n.st.CheckDefaults(ctx, repo)
}

func (n *notifying) RulesSources(ctx context.Context, repo string) (map[string]string, string, error) {
	return n.st.RulesSources(ctx, repo)
}

func (n *notifying) RepoWorkspace(ctx context.Context, hash string) (int64, error) {
	return n.st.RepoWorkspace(ctx, hash)
}
