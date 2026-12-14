package store

import (
	"context"
	"errors"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// listed is a RepoLister answering repos, or err.
type listed struct {
	repos []core.Repo
	err   error
}

func (l listed) ListRepos(context.Context) ([]core.Repo, error) { return l.repos, l.err }

func TestFindRepo(t *testing.T) {
	ctx := context.Background()
	st := listed{repos: []core.Repo{{Hash: "AAAA0001"}, {Hash: "BBBB0002"}}}
	if r, err := FindRepo(ctx, st, "BBBB0002"); err != nil || r.Hash != "BBBB0002" {
		t.Fatalf("FindRepo = %+v, %v", r, err)
	}
	if _, err := FindRepo(ctx, st, "CCCC0003"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("an unknown hash = %v, want not_found", err)
	}
	boom := errors.New("boom")
	if _, err := FindRepo(ctx, listed{err: boom}, "AAAA0001"); !errors.Is(err, boom) {
		t.Fatalf("a failed list = %v, want its error", err)
	}
}
