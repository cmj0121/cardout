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

// TestSyncRulesKeepsAgentRulesWithoutRemoteFile: a remote sync with no .cardout.yaml keeps the
// rules an agent sent, and a remote sync with the file takes over again.
func TestSyncRulesKeepsAgentRulesWithoutRemoteFile(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()

	repo, _, err := s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System)
	if err != nil || deref(repo.RulesSource) != core.SourceRemote || deref(repo.RulesSyncedBy) != core.System.Name || repo.RulesSyncedAt == nil {
		t.Fatalf("first remote sync = %+v, %v", repo, err)
	}

	agentText := []byte("version: 1\nverify:\n  - from agent\n")
	repo, rules, err := s.SyncRules(ctx, repoA, agentText, core.SourceAgent, agentA)
	if err != nil || deref(repo.RulesSource) != core.SourceAgent || deref(repo.RulesSyncedBy) != agentA.Name ||
		!slices.Equal(rules.Verify, []string{"from agent"}) {
		t.Fatalf("agent sync = %+v, %+v, %v", repo, rules, err)
	}
	sentAt := deref(repo.RulesSyncedAt)

	logRows := func() []string { return dumpRows(t, s.db, "SELECT count(*) FROM repo_rules_log") }
	before := logRows()
	repo, rules, err = s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System)
	if err != nil || deref(repo.RulesSource) != core.SourceAgent || deref(repo.RulesSyncedBy) != agentA.Name ||
		deref(repo.RulesSyncedAt) != sentAt || !slices.Equal(rules.Verify, []string{"from agent"}) {
		t.Fatalf("remote sync without a file = %+v, %+v, %v", repo, rules, err)
	}
	if got, _ := s.GetRules(ctx, repoA); !slices.Equal(got.Verify, []string{"from agent"}) {
		t.Fatalf("GetRules after a remote sync without a file = %+v", got)
	}
	if after := logRows(); !slices.Equal(after, before) {
		t.Fatalf("log rows %v -> %v: keeping the agent's rules logged a sync", before, after)
	}

	repo, rules, err = s.SyncRules(ctx, repoA, []byte("version: 1\nverify:\n  - from remote\n"), core.SourceRemote, core.System)
	if err != nil || deref(repo.RulesSource) != core.SourceRemote || !slices.Equal(rules.Verify, []string{"from remote"}) {
		t.Fatalf("remote sync with a file = %+v, %+v, %v", repo, rules, err)
	}
	repo, rules, err = s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System)
	if err != nil || deref(repo.RulesSource) != core.SourceRemote || len(rules.Verify) != 0 {
		t.Fatalf("remote sync after the file was removed = %+v, %+v, %v", repo, rules, err)
	}
	if other, _ := s.getRepo(ctx, s.db, repoB); other.RulesSource != nil || other.RulesSyncedBy != nil {
		t.Fatalf("unsynced repo = %+v", other)
	}
}

func TestSetRepoReadRulesFile(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if r, _ := s.getRepo(ctx, s.db, repoA); r.RulesFile != nil {
		t.Fatalf("rules file before any read = %v", *r.RulesFile)
	}
	for _, step := range []struct{ set, want string }{
		{core.RulesFileMissing, core.RulesFileMissing},
		{"", core.RulesFileMissing}, // empty keeps
		{core.RulesFilePresent, core.RulesFilePresent},
	} {
		if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, RulesFile: step.set}); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.getRepo(ctx, s.db, repoA); deref(r.RulesFile) != step.want {
			t.Fatalf("set %q: rules file = %q, want %q", step.set, deref(r.RulesFile), step.want)
		}
	}
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, RulesFile: "gone"}), core.Invalid)
}

func TestBoardKeepsRulesSource(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(board.Repositories, func(r core.BoardRepo) bool { return r.Hash == repoA })
	if i < 0 || board.Repositories[i].RulesSource != core.SourceAgent {
		t.Fatalf("exported repo = %+v", board.Repositories)
	}
	dst := openConfig(t, testDB(t))
	if _, err := dst.ImportBoard(ctx, board, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if r, _ := dst.getRepo(ctx, dst.db, repoA); deref(r.RulesSource) != core.SourceAgent {
		t.Fatalf("imported rules source = %v", r.RulesSource)
	}

	board.Repositories[i].RulesSource = "web"
	_, err = openConfig(t, testDB(t)).ImportBoard(ctx, board, core.OnConflictRefuse)
	wantCode(t, err, core.Invalid)
}

// TestMigrationRulesSource runs migration 14 up and down, on the current backend: the source of
// the rules in force is backfilled from the last sync logged.
func TestMigrationRulesSource(t *testing.T) {
	ctx := context.Background()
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
	defer db.Close()
	fsys, err := fs.Sub(migrations.FS, backend)
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(dialect, db, fsys, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	repoC := strings.Repeat("C", 8)
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 1)",
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoB + "', 'b', 1)",
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoC + "', 'c', 1)",
		"INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES ('" + repoA + "', '{}', 't', 'claude')",
		"INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES ('" + repoB + "', '{}', 't', 'merge-check')",
		"INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES ('" + repoC + "', '{}', 't', 'claude')",
		"INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules, source) VALUES ('" + repoA + "', 't', 'system', 'merge-check', '{}', 'remote')",
		"INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules, source) VALUES ('" + repoA + "', 't', 'agent', 'claude', '{}', 'agent')",
		"INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules, source) VALUES ('" + repoB + "', 't', 'agent', 'claude', '{}', 'agent')",
		"INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, new_rules, source) VALUES ('" + repoB + "', 't', 'system', 'merge-check', '{}', 'remote')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	got := dumpRows(t, db, "SELECT repo, source FROM repo_rules ORDER BY repo")
	want := []string{"[" + repoA + " agent]", "[" + repoB + " remote]", "[" + repoC + " remote]"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("sources after the migration = %v, want %v", got, want)
	}
	if got := dumpRows(t, db, "SELECT DISTINCT rules_file FROM repos"); !slices.Equal(got, []string{"[<nil>]"}) {
		t.Fatalf("rules_file after the migration = %v", got)
	}
	if _, err := p.DownTo(ctx, 13); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT rules_file FROM repos"); err == nil {
		t.Fatal("rules_file survived the down migration")
	}
	if _, err := p.UpTo(ctx, 14); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
