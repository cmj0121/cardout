package sqlstore

import (
	"context"
	"database/sql"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

// migrationProvider opens a fresh database on the current backend with a goose provider over
// the store's migrations, migrated to nothing yet.
func migrationProvider(t *testing.T) (*sql.DB, *goose.Provider) {
	t.Helper()
	cfg := testDB(t)
	var (
		db   *sql.DB
		err  error
		opts []goose.ProviderOption
	)
	dialect := goose.DialectSQLite3
	if backend == "postgres" {
		dialect = goose.DialectPostgres
		db, err = sql.Open("pgx", cfg.DSN)
	} else {
		db, err = openSQLiteDB(cfg.DSN)
		opts = append(opts, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fsys, err := fs.Sub(migrations.FS, backend)
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(dialect, db, fsys, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return db, p
}

// TestMigrationWorkspaces runs migration 15 up and down, on the current backend: every repo
// joins the default workspace, and the down migration keeps the repos and their URLs unique.
func TestMigrationWorkspaces(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t)
	if _, err := p.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id, url) VALUES ('" + repoA + "', 'a', 3, 'https://h/o/a')",
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoB + "', 'legacy', 1)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('CO-" + repoA + "-1', '" + repoA + "', 1, 'task', 'initial', 'x', 1, 't', 't')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 15); err != nil {
		t.Fatalf("up: %v", err)
	}
	if got := dumpRows(t, db, "SELECT id, slug, name, plan, state FROM workspaces"); !slices.Equal(got, []string{"[1 default Default unlimited ok]"}) {
		t.Fatalf("workspaces = %v", got)
	}
	got := dumpRows(t, db, "SELECT r.hash, w.slug FROM repos r JOIN workspaces w ON w.id = r.workspace_id ORDER BY r.hash")
	if want := []string{"[" + repoA + " default]", "[" + repoB + " default]"}; !slices.Equal(got, want) {
		t.Fatalf("repo workspaces = %v, want %v", got, want)
	}
	if _, err := db.Exec("INSERT INTO repos (hash, name, workspace_id) VALUES ('0000000F', 'x', 99)"); err == nil {
		t.Fatal("a repo joined a missing workspace")
	}
	if _, err := db.Exec("INSERT INTO workspaces (slug, name, created_at) VALUES ('second', 'Second', 't')"); err != nil {
		t.Fatalf("second workspace: %v", err)
	}
	if got := dumpRows(t, db, "SELECT id FROM workspaces WHERE slug = 'second'"); !slices.Equal(got, []string{"[2]"}) {
		t.Fatalf("second workspace id = %v", got)
	}
	if _, err := db.Exec("DELETE FROM workspaces WHERE slug = 'second'"); err != nil {
		t.Fatal(err)
	}

	if _, err := p.DownTo(ctx, 14); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT workspace_id FROM repos"); err == nil {
		t.Fatal("workspace_id survived the down migration")
	}
	if _, err := db.Exec("SELECT 1 FROM workspaces"); err == nil {
		t.Fatal("workspaces survived the down migration")
	}
	got = dumpRows(t, db, "SELECT r.hash, r.next_id, r.url, c.key FROM repos r LEFT JOIN cards c ON c.repo = r.hash ORDER BY r.hash")
	if want := []string{"[" + repoA + " 3 https://h/o/a CO-" + repoA + "-1]", "[" + repoB + " 1 <nil> <nil>]"}; !slices.Equal(got, want) {
		t.Fatalf("repos after down = %v, want %v", got, want)
	}
	_, err := db.Exec("INSERT INTO repos (hash, name, url) VALUES ('0000000C', 'c', 'https://h/o/a')")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate url after down = %v, want a unique violation", err)
	}
	if _, err := p.UpTo(ctx, 15); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// addWorkspace adds a workspace by hand, as the workspace API does not exist yet.
func addWorkspace(t *testing.T, s *SQL, slug string) int64 {
	t.Helper()
	if _, err := s.db.Exec(s.q("INSERT INTO workspaces (slug, name, plan, created_at) VALUES (?, ?, 'unlimited', 't')"), slug, slug); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.db.QueryRow(s.q("SELECT id FROM workspaces WHERE slug = ?"), slug).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func repoWorkspace(t *testing.T, s *SQL, hash string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestCreateRepoURLPerWorkspace: a URL is unique within a workspace, not across them.
func TestCreateRepoURLPerWorkspace(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	const url = "https://github.com/cmj0121/cardout"
	first, err := s.CreateRepo(ctx, core.NewRepo{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if ws := repoWorkspace(t, s, first.Hash); ws != core.DefaultWorkspace {
		t.Fatalf("workspace = %d, want the default", ws)
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: core.DefaultWorkspace})
	wantCode(t, err, core.Conflict)
	if want := "repository " + url + " already exists as " + first.Hash; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}

	other := addWorkspace(t, s, "other")
	second, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: other})
	if err != nil {
		t.Fatalf("same URL in another workspace: %v", err)
	}
	if second.Hash == first.Hash {
		t.Fatalf("both workspaces got hash %s", first.Hash)
	}
	if ws := repoWorkspace(t, s, second.Hash); ws != other {
		t.Fatalf("workspace = %d, want %d", ws, other)
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: other})
	wantCode(t, err, core.Conflict)
	if !strings.HasSuffix(err.Error(), " "+second.Hash) {
		t.Fatalf("err = %q, want the other workspace's hash %s", err, second.Hash)
	}
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/a/b", Workspace: 99}); err == nil {
		t.Fatal("created a repo in a missing workspace")
	}
}

// TestUpdateRepoURLPerWorkspace: a legacy repo claims its URL within its own workspace.
func TestUpdateRepoURLPerWorkspace(t *testing.T) {
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	ctx := context.Background()
	const url = "https://github.com/cmj0121/cardout"
	taken := addRepo(t, s, repoA, "a")
	other := addWorkspace(t, s, "other")
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, workspace_id, name) VALUES (?, ?, 'legacy'), (?, ?, 'legacy')"),
		repoB, other, "0000000C", core.DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	_, err := s.UpdateRepo(ctx, "0000000C", core.RepoPatch{SetURL: true, URL: *taken.URL})
	wantCode(t, err, core.Conflict)
	if _, err := s.UpdateRepo(ctx, repoB, core.RepoPatch{SetURL: true, URL: *taken.URL}); err != nil {
		t.Fatalf("taken URL in another workspace: %v", err)
	}
	if _, err := s.UpdateRepo(ctx, "0000000C", core.RepoPatch{SetURL: true, URL: url}); err != nil {
		t.Fatal(err)
	}
}

// TestImportURLClashesOnlyInDefault: an imported repo joins the default workspace, so a URL
// another workspace uses does not clash.
func TestImportURLClashesOnlyInDefault(t *testing.T) {
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	ctx := context.Background()
	other := addWorkspace(t, s, "other")
	url := testURL("00ABCDEF")
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: other}); err != nil {
		t.Fatal(err)
	}
	at := "2026-06-01T00:00:00.000Z"
	b := core.BoardFile{
		Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at,
		Repositories: []core.BoardRepo{{Hash: "00ABCDEF", Name: "x", NextID: 1, URL: &url, ReadStatus: core.ReadUnknown}},
	}
	if _, err := s.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatalf("import: %v", err)
	}
	if ws := repoWorkspace(t, s, "00ABCDEF"); ws != core.DefaultWorkspace {
		t.Fatalf("imported workspace = %d, want the default", ws)
	}
}

// shared opens a store that creates workspaces on the current backend, as PostgreSQL does.
func shared(t *testing.T, opts ...Option) *SQL {
	t.Helper()
	s := openStore(t, opts...)
	s.single = false
	return s
}

func TestCreateWorkspaceSQLite(t *testing.T) {
	s := open(t)
	if backend != "sqlite" {
		t.Skip("SQLite only")
	}
	_, err := s.CreateWorkspace(context.Background(), core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3})
	wantCode(t, err, core.Conflict)
}

func TestCreateWorkspace(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	for _, slug := range []string{"", "ab", "1abc", "-abc", "Abc", "a_bc", "a.bc", "a" + strings.Repeat("b", 40)} {
		_, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: slug, OwnerID: 101, Owner: "alice", Limit: 3})
		wantCode(t, err, core.Invalid)
	}
	_, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", Limit: 3})
	wantCode(t, err, core.Forbidden)
	_, err = s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice"})
	wantCode(t, err, core.Quota)
	_, err = s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "default", OwnerID: 101, Owner: "alice", Limit: 3})
	wantCode(t, err, core.Conflict)
	_, err = s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", Name: strings.Repeat("x", core.MaxWorkspaceName+1), OwnerID: 101, Owner: "alice", Limit: 3})
	wantCode(t, err, core.Invalid)

	w, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if w.Slug != "acme" || w.Name != "acme" || w.Role != core.RoleOwner || w.CreatedAt == "" {
		t.Fatalf("created = %+v", w)
	}
	_, err = s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 102, Owner: "bob", Limit: 2})
	wantCode(t, err, core.Conflict)
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme-2", Name: " Acme Two ", OwnerID: 101, Owner: "alice", Limit: 2}); err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme-3", OwnerID: 101, Owner: "alice", Limit: 2})
	wantCode(t, err, core.Quota)
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "bobs", OwnerID: 102, Owner: "bob", Limit: 2}); err != nil {
		t.Fatalf("another login's quota: %v", err)
	}

	got, err := s.ListWorkspaces(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, w := range got {
		rows = append(rows, w.Slug+" "+w.Name+" "+w.Role)
	}
	if want := []string{"default Default ", "acme acme owner", "acme-2 Acme Two owner"}; !slices.Equal(rows, want) {
		t.Fatalf("alice's workspaces = %q, want %q", rows, want)
	}
	if got, err := s.ListWorkspaces(ctx, 103); err != nil || len(got) != 1 || got[0].Slug != "default" {
		t.Fatalf("carol's workspaces = %+v, %v", got, err)
	}
}

func TestDeleteWorkspace(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	const url = "https://github.com/cmj0121/cardout"
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "other", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, err := s.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.WorkspaceID(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, 102, 'bob', 'admin')"), acme); err != nil {
		t.Fatal(err)
	}
	gone, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: acme})
	if err != nil {
		t.Fatal(err)
	}
	if gone.Workspace != "acme" {
		t.Fatalf("repo workspace = %q, want acme", gone.Workspace)
	}
	kept, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Workspace: other})
	if err != nil {
		t.Fatal(err)
	}
	home, err := s.CreateRepo(ctx, core.NewRepo{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if home.Workspace != "" {
		t.Fatalf("default repo workspace = %q, want none", home.Workspace)
	}
	for _, r := range []core.Repo{gone, kept, home} {
		c, err := s.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "x"}, human)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Comment(ctx, c.Key, "note", human); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SyncRules(ctx, r.Hash, []byte("version: 1\nverify: [make test]\n"), core.SourceAgent, core.Actor{Kind: "agent", Name: "a"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: r.Hash, Run: "r", Reason: "done"}, core.Actor{Kind: "agent", Name: "a"}); err != nil {
			t.Fatal(err)
		}
	}

	wantCode(t, s.DeleteWorkspace(ctx, "missing", "missing", 101), core.NotFound)
	wantCode(t, s.DeleteWorkspace(ctx, "acme", "acme", 103), core.NotFound)
	wantCode(t, s.DeleteWorkspace(ctx, "default", "default", 101), core.Conflict)
	wantCode(t, s.DeleteWorkspace(ctx, "acme", "acme", 102), core.Forbidden)
	wantCode(t, s.DeleteWorkspace(ctx, "acme", "Acme", 101), core.Invalid)
	wantCode(t, s.DeleteWorkspace(ctx, "acme", "", 101), core.Invalid)
	if err := s.DeleteWorkspace(ctx, "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"cards", "run_reports", "repo_rules", "repo_rules_log"} {
		col := "repo"
		got := dumpRows(t, s.db, "SELECT "+col+" FROM "+table+" ORDER BY "+col)
		if want := sortedHashes(home.Hash, kept.Hash); !slices.Equal(got, want) {
			t.Errorf("%s repos = %v, want %v", table, got, want)
		}
	}
	got := dumpRows(t, s.db, "SELECT c.repo FROM activity a JOIN cards c ON c.key = a.card GROUP BY c.repo ORDER BY c.repo")
	if want := sortedHashes(home.Hash, kept.Hash); !slices.Equal(got, want) {
		t.Errorf("activity repos = %v, want %v", got, want)
	}
	if n := dumpRows(t, s.db, "SELECT COUNT(*) FROM activity WHERE card NOT IN (SELECT key FROM cards)"); !slices.Equal(n, []string{"[0]"}) {
		t.Errorf("orphan activity = %v", n)
	}
	if got := dumpRows(t, s.db, "SELECT hash FROM repos ORDER BY hash"); !slices.Equal(got, sortedHashes(home.Hash, kept.Hash)) {
		t.Errorf("repos = %v", got)
	}
	if got := dumpRows(t, s.db, "SELECT slug FROM workspaces ORDER BY id"); !slices.Equal(got, []string{"[default]", "[other]"}) {
		t.Errorf("workspaces = %v", got)
	}
	if got := dumpRows(t, s.db, "SELECT login FROM members ORDER BY login"); !slices.Equal(got, []string{"[alice]"}) {
		t.Errorf("members = %v", got)
	}
	wantCode(t, s.DeleteWorkspace(ctx, "acme", "acme", 101), core.NotFound)
	if _, err := s.WorkspaceID(ctx, "acme"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("WorkspaceID after delete = %v", err)
	}
}

func sortedHashes(hashes ...string) []string {
	out := make([]string, len(hashes))
	for i, h := range hashes {
		out[i] = "[" + h + "]"
	}
	slices.Sort(out)
	return out
}

// TestGitHosts: only a server with the default workspace alone keeps every host ParseRepoURL takes.
func TestGitHosts(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	if err := s.CheckGitHost(ctx, "", "example.invalid"); err != nil {
		t.Fatalf("default alone: %v", err)
	}
	addRepo(t, s, repoA, "a")
	wantCode(t, s.CheckGitHost(ctx, "missing", "github.com"), core.NotFound)
	_, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/a/b", Workspace: 99})
	wantCode(t, err, core.NotFound)

	acme := addWorkspace(t, s, "acme")
	for _, ws := range []string{"", "acme"} {
		err := s.CheckGitHost(ctx, ws, "example.invalid")
		wantCode(t, err, core.Invalid)
		if !strings.Contains(err.Error(), "github.com") {
			t.Fatalf("err = %v, want the allowed hosts", err)
		}
		if err := s.CheckGitHost(ctx, ws, "GitHub.com"); err != nil {
			t.Fatalf("%q github.com: %v", ws, err)
		}
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: testURL(repoB)})
	wantCode(t, err, core.Invalid)
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: "https://10.0.0.1/o/r", Workspace: acme})
	wantCode(t, err, core.Invalid)
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, workspace_id, name) VALUES (?, ?, 'legacy')"), repoB, acme); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateRepo(ctx, repoB, core.RepoPatch{SetURL: true, URL: "https://169.254.169.254/o/r"})
	wantCode(t, err, core.Invalid)
	if _, err := s.UpdateRepo(ctx, repoB, core.RepoPatch{SetURL: true, URL: "https://github.com/o/r"}); err != nil {
		t.Fatal(err)
	}

	custom := shared(t, WithGitHosts([]string{" Git.Example.com ", ""}))
	addWorkspace(t, custom, "acme")
	if err := custom.CheckGitHost(ctx, "acme", "git.example.com"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, custom.CheckGitHost(ctx, "acme", "github.com"), core.Invalid)
}
