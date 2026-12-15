package mergecheck

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// TestRefreshChecksGitHost: a repository outside the default workspace whose host is no longer
// one of the allowed git hosts, such as one written before its import checked them, is recorded
// unreadable without the server reading it; one in the default workspace is read as before.
func TestRefreshChecksGitHost(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	url := "https://git.internal.invalid/o/r"
	st := apptest.OpenStoreAt(t, path)
	if _, err := st.CreateRepo(ctx, core.NewRepo{URL: apptest.RepoURL}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	// written as a board import did before it checked the host
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('acme', 'acme', 'unlimited', 't')",
		"INSERT INTO repos (hash, workspace_id, name, next_id, url, read_status) " +
			"SELECT '" + apptest.RepoB + "', id, 'r', 1, '" + url + "', 'unknown' FROM workspaces WHERE slug = 'acme'",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st = apptest.OpenStoreAt(t, path) // github.com alone from now on
	rd := apptest.NewReader()
	mc := New(st, rd, repocreds.New(st, nil, nil), zerolog.Nop())
	repo, ok, err := mc.Refresh(ctx, apptest.RepoB)
	if err != nil || ok {
		t.Fatalf("refresh = %v, %v", ok, err)
	}
	if repo.ReadStatus != core.ReadUnreadable || repo.LastReadError == nil || !strings.Contains(*repo.LastReadError, "is not allowed") {
		t.Fatalf("repo = %+v", repo)
	}
	for _, src := range rd.Probed() {
		if src.URL == url {
			t.Fatalf("the server read %s", url)
		}
	}
	if _, ok, err := mc.Refresh(store.AllowReadOnly(ctx), apptest.RepoA); err != nil || !ok {
		t.Fatalf("default refresh = %v, %v", ok, err)
	}
}
