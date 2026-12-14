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

var runner = core.Actor{Kind: "agent", Name: "claude-run"}

func TestRunReport(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	in := core.NewRunReport{Repo: repoA, Reason: " backlog empty ", Text: "## Done\n\n- two cards",
		Cards: []core.RunCard{{Key: ka(3), Outcome: "landed"}, {Key: " " + ka(4) + " ", Outcome: "blocked", Reason: " needs a human "}}}
	r, err := s.CreateRunReport(ctx, in, runner)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.RunCard{{Key: ka(3), Outcome: "landed"}, {Key: ka(4), Outcome: "blocked", Reason: "needs a human"}}
	if r.ID == 0 || r.Repo != repoA || r.Agent != "claude-run" || r.Run != "claude-run" || r.Reason != "backlog empty" ||
		r.Text != in.Text || !slices.Equal(r.Cards, want) || r.At == "" {
		t.Fatalf("CreateRunReport = %+v", r)
	}
	second, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: repoA, Run: "nightly", Reason: "stopped"}, runner)
	if err != nil || second.Run != "nightly" || second.Cards == nil || len(second.Cards) != 0 {
		t.Fatalf("second = %+v, %v", second, err)
	}
	got, err := s.ListRunReports(ctx, repoA, 10)
	if err != nil || len(got) != 2 || got[0].ID != second.ID || got[1].ID != r.ID || !slices.Equal(got[1].Cards, want) ||
		got[0].Cards == nil || got[1].At != r.At {
		t.Fatalf("ListRunReports = %+v, %v", got, err)
	}
	if got, err := s.ListRunReports(ctx, repoA, 1); err != nil || len(got) != 1 || got[0].ID != second.ID {
		t.Fatalf("ListRunReports limit 1 = %+v, %v", got, err)
	}
	if got, err := s.ListRunReports(ctx, repoB, 10); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ListRunReports of a repo without reports = %+v, %v", got, err)
	}
}

func TestRunReportRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	ok := core.NewRunReport{Repo: repoA, Reason: "done"}
	with := func(f func(*core.NewRunReport)) core.NewRunReport {
		in := ok
		f(&in)
		return in
	}
	many := make([]core.RunCard, core.MaxRunCards+1)
	for i := range many {
		many[i] = core.RunCard{Key: ka(3), Outcome: "landed"}
	}
	for name, tc := range map[string]struct {
		in   core.NewRunReport
		by   core.Actor
		code core.Code
	}{
		"human":          {ok, human, core.Invalid},
		"no reason":      {with(func(in *core.NewRunReport) { in.Reason = " " }), runner, core.Invalid},
		"long reason":    {with(func(in *core.NewRunReport) { in.Reason = strings.Repeat("r", core.MaxRunReason+1) }), runner, core.Invalid},
		"long run":       {with(func(in *core.NewRunReport) { in.Run = strings.Repeat("r", core.MaxRunName+1) }), runner, core.Invalid},
		"long text":      {with(func(in *core.NewRunReport) { in.Text = strings.Repeat("界", core.MaxRunText+1) }), runner, core.Invalid},
		"too many cards": {with(func(in *core.NewRunReport) { in.Cards = many }), runner, core.Invalid},
		"other repo key": {with(func(in *core.NewRunReport) { in.Cards = []core.RunCard{{Key: kb(1), Outcome: "landed"}} }), runner, core.Invalid},
		"bad key":        {with(func(in *core.NewRunReport) { in.Cards = []core.RunCard{{Key: "CO-x", Outcome: "landed"}} }), runner, core.Invalid},
		"no outcome":     {with(func(in *core.NewRunReport) { in.Cards = []core.RunCard{{Key: ka(3)}} }), runner, core.Invalid},
		"long outcome": {with(func(in *core.NewRunReport) {
			in.Cards = []core.RunCard{{Key: ka(3), Outcome: strings.Repeat("o", core.MaxRunOutcome+1)}}
		}), runner, core.Invalid},
		"long card cause": {with(func(in *core.NewRunReport) {
			in.Cards = []core.RunCard{{Key: ka(3), Outcome: "x", Reason: strings.Repeat("r", core.MaxRunReason+1)}}
		}), runner, core.Invalid},
		"unknown repo": {with(func(in *core.NewRunReport) { in.Repo = "0000000F" }), runner, core.NotFound},
	} {
		if _, err := s.CreateRunReport(ctx, tc.in, tc.by); core.CodeOf(err) != tc.code {
			t.Errorf("%s: err = %v, want %s", name, err, tc.code)
		}
	}
	if _, err := s.CreateRunReport(ctx, with(func(in *core.NewRunReport) { in.Text = strings.Repeat("界", core.MaxRunText) }), runner); err != nil {
		t.Errorf("text at the limit: %v", err)
	}
	for _, limit := range []int{0, core.MaxRunReports + 1} {
		if _, err := s.ListRunReports(ctx, repoA, limit); core.CodeOf(err) != core.Invalid {
			t.Errorf("ListRunReports limit %d = %v, want invalid", limit, err)
		}
	}
	if _, err := s.ListRunReports(ctx, "0000000F", 1); core.CodeOf(err) != core.NotFound {
		t.Errorf("ListRunReports unknown repo = %v, want not_found", err)
	}
}

func TestRunReportKeepsNewest(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	var last core.RunReport
	for range core.MaxRunReports + 3 {
		r, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: repoA, Reason: "done"}, runner)
		if err != nil {
			t.Fatal(err)
		}
		last = r
	}
	if _, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: repoB, Reason: "done"}, runner); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListRunReports(ctx, repoA, core.MaxRunReports)
	if err != nil || len(got) != core.MaxRunReports || got[0].ID != last.ID {
		t.Fatalf("kept %d reports, newest %d, %v", len(got), got[0].ID, err)
	}
	if n := dumpRows(t, s.db, "SELECT COUNT(*) FROM run_reports"); !slices.Equal(n, []string{"[101]"}) {
		t.Fatalf("rows = %v, want 101", n)
	}
}

// TestMigrationRunReports runs migration 13 up and down over a board with data, on the current backend.
func TestMigrationRunReports(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 2)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'verifying', 'kept', 0, 'a', 'b')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const cols = "SELECT key, status, subject FROM cards"
	before := dumpRows(t, db, cols)
	if _, err := p.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO run_reports (repo, agent, run, reason, at) VALUES ('" + repoA + "', 'a', 'r', 'done', 't')"); err != nil {
		t.Fatalf("insert after up: %v", err)
	}
	if got := dumpRows(t, db, "SELECT text, cards FROM run_reports"); !slices.Equal(got, []string{"[ []]"}) {
		t.Fatalf("defaults after up = %v", got)
	}
	if _, err := p.DownTo(ctx, 12); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := db.Exec("SELECT id FROM run_reports"); err == nil {
		t.Fatal("run_reports survived the down migration")
	}
	if got := dumpRows(t, db, cols); !slices.Equal(got, before) {
		t.Fatalf("rows after down = %v, want %v", got, before)
	}
	if _, err := p.UpTo(ctx, 13); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
