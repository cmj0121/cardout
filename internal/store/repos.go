// The repositories a board is kept for.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

// Repos is the repositories: their settings, their token and how the last read of them went.
type Repos interface {
	ListRepos(ctx context.Context) ([]core.Repo, error)
	// ListReadable returns the approved repositories with a URL, in ListRepos order.
	ListReadable(ctx context.Context) ([]core.Repo, error)
	// PublicRepos returns the approved repositories whose seo.visibility is public, in ListRepos
	// order, from one query.
	PublicRepos(ctx context.Context) ([]core.Repo, error)
	// PublicRepo returns repo hash; NotFound unless it exists, is approved and is public.
	PublicRepo(ctx context.Context, hash string) (core.Repo, error)
	CreateRepo(ctx context.Context, in core.NewRepo) (core.Repo, error)
	UpdateRepo(ctx context.Context, hash string, p core.RepoPatch) (core.Repo, error)
	// DeleteRepo removes, for a human only and in one transaction, repo hash with its cards, their
	// activity and dependencies, its run reports, rules and token. NotFound when there is no such repo.
	DeleteRepo(ctx context.Context, hash string, by core.Actor) error
	// RepoToken is the repo's own token, else the one it borrows from a linked GitHub account
	// while that account is a member of the repo's workspace (or of no one's, in a default
	// workspace without members) and not deactivated, "" when none; for gitsrc only.
	RepoToken(ctx context.Context, hash string) (string, error)
	SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error
}

// RepoLister is the one read FindRepo needs of the store.
type RepoLister interface {
	ListRepos(ctx context.Context) ([]core.Repo, error)
}

// FindRepo returns the repo with hash among those ctx reaches, or a NotFound error.
func FindRepo(ctx context.Context, st RepoLister, hash string) (core.Repo, error) {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return core.Repo{}, err
	}
	for _, r := range repos {
		if r.Hash == hash {
			return r, nil
		}
	}
	return core.Repo{}, &core.Error{Code: core.NotFound, Message: "repository " + hash + " not found"}
}
