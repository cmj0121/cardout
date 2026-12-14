package sqlstore

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func TestLinkInstallation(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	acme := addWorkspace(t, s, "acme")

	_, err := s.WorkspaceInstallation(ctx, core.DefaultWorkspace)
	wantCode(t, err, core.NotFound)
	for _, bad := range []core.Installation{{ID: 0, Account: "octo"}, {ID: 7, Account: " "}} {
		_, err := s.LinkInstallation(ctx, core.DefaultWorkspace, bad)
		wantCode(t, err, core.Invalid)
	}

	first, err := s.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo"})
	if err != nil || first.ID != 7 || first.Account != "octo" || first.CreatedAt == "" {
		t.Fatalf("LinkInstallation = %+v, %v", first, err)
	}
	again, err := s.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 7, Account: "octo-renamed"})
	if err != nil || again.CreatedAt != first.CreatedAt || again.Account != "octo-renamed" {
		t.Fatalf("linking again = %+v, %v", again, err)
	}
	// another workspace, even one scoped to itself, cannot take it
	for _, c := range []context.Context{ctx, store.InWorkspace(ctx, acme)} {
		_, err = s.LinkInstallation(c, acme, core.Installation{ID: 7, Account: "octo"})
		wantCode(t, err, core.Conflict)
	}
	if _, err := s.WorkspaceInstallation(ctx, acme); core.CodeOf(err) != core.NotFound {
		t.Fatalf("acme after the conflict = %v", err)
	}
	if got, err := s.WorkspaceInstallation(ctx, core.DefaultWorkspace); err != nil || got.ID != 7 || got.Account != "octo-renamed" {
		t.Fatalf("WorkspaceInstallation = %+v, %v", got, err)
	}

	// a new installation replaces the workspace's old one, which is then free
	if _, err := s.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 8, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LinkInstallation(store.InWorkspace(ctx, acme), acme, core.Installation{ID: 7, Account: "acme"}); err != nil || got.ID != 7 {
		t.Fatalf("the freed installation = %+v, %v", got, err)
	}
	if got, err := s.WorkspaceInstallation(ctx, core.DefaultWorkspace); err != nil || got.ID != 8 {
		t.Fatalf("default after the replace = %+v, %v", got, err)
	}
}

func TestDeleteWorkspaceDropsInstallation(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	if !s.MultiWorkspace() {
		t.Skip("deleting a workspace needs PostgreSQL")
	}
	w, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "gone", OwnerID: 5, Owner: "octo", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.WorkspaceID(ctx, w.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkInstallation(ctx, id, core.Installation{ID: 9, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(ctx, "gone", "gone", 5); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkInstallation(ctx, core.DefaultWorkspace, core.Installation{ID: 9, Account: "octo"}); err != nil {
		t.Fatalf("installation of a deleted workspace = %v", err)
	}
}

// TestRepoTokenBorrowsOnlyFromMembers: a repo borrows a sign-in's token only while that account
// is a member of the repo's workspace, or the repo is in a default workspace without members.
func TestRepoTokenBorrowsOnlyFromMembers(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok_octo")
	acme := addWorkspace(t, s, "acme")
	link := func(ws int64, url string) core.Repo {
		t.Helper()
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: ws, TokenLogin: new("octo")})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	def, other := link(core.DefaultWorkspace, "https://github.com/octo/a"), link(acme, "https://github.com/octo/b")
	token := func(hash string) string {
		t.Helper()
		tok, err := s.RepoToken(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if got := token(def.Hash); got != "tok_octo" {
		t.Fatalf("default workspace without members = %q", got)
	}
	if got := token(other.Hash); got != "" {
		t.Fatalf("a workspace octo is not a member of = %q", got)
	}
	member := func(ws int64, login string) {
		t.Helper()
		if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, 'admin')"), ws, userID(login), login); err != nil {
			t.Fatal(err)
		}
	}
	member(acme, "octo")
	if got := token(other.Hash); got != "tok_octo" {
		t.Fatalf("a member's own workspace = %q", got)
	}
	member(core.DefaultWorkspace, "hubot")
	if got := token(def.Hash); got != "" {
		t.Fatalf("a default workspace with members octo is not one of = %q", got)
	}
}
