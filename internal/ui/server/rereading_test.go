package server

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// namedUser is a store whose users are all octocat.
type namedUser struct{ apptest.FakeStore }

func (s namedUser) DeactivateUser(context.Context, int64) (core.User, error) {
	return core.User{Login: "octocat"}, s.Err
}

func (s namedUser) ReactivateUser(context.Context, int64) (core.User, error) {
	return core.User{Login: "octocat"}, s.Err
}

// TestRereadingAfterUserChange: deactivating and reactivating a user each re-read what borrows
// their sign-in, in every workspace whatever the request is scoped to; a failed change does not.
func TestRereadingAfterUserChange(t *testing.T) {
	ctx := store.InWorkspace(context.Background(), 2)
	var read []string
	reread := func(ctx context.Context, login string) {
		if ws, scoped := store.WorkspaceOf(ctx); scoped {
			t.Errorf("re-read scoped to workspace %d", ws)
		}
		read = append(read, login)
	}
	ok := rereading{Store: namedUser{}, reread: reread}
	if u, err := ok.DeactivateUser(ctx, 7); err != nil || u.Login != "octocat" {
		t.Fatalf("DeactivateUser = %+v, %v", u, err)
	}
	if u, err := ok.ReactivateUser(ctx, 7); err != nil || u.Login != "octocat" {
		t.Fatalf("ReactivateUser = %+v, %v", u, err)
	}
	if !slices.Equal(read, []string{"octocat", "octocat"}) {
		t.Fatalf("re-read = %v, want octocat after each change", read)
	}
	bad := rereading{Store: namedUser{apptest.FakeStore{Err: errors.New("boom")}}, reread: reread}
	if _, err := bad.DeactivateUser(ctx, 7); err == nil {
		t.Fatal("a failed DeactivateUser answered no error")
	}
	if _, err := bad.ReactivateUser(ctx, 7); err == nil || len(read) != 2 {
		t.Fatalf("failed changes = %v with %d re-reads, want an error and none more", err, len(read))
	}
}
