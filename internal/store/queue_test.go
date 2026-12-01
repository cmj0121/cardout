package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestQueueTask(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()

	moved, err := s.QueueCard(ctx, ka(3), " ready to go ", human)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || moved[0].Key != ka(3) || moved[0].Status != "queued" {
		t.Fatalf("moved = %+v", moved)
	}
	e := last(moved[0])
	if e.Kind != "queue" || e.Text != "ready to go" || e.From != "initial" || e.To != "queued" || e.Actor != human || moved[0].UpdatedAt != e.At {
		t.Fatalf("event = %+v", e)
	}
	_, err = s.QueueCard(ctx, ka(3), "", human)
	wantCode(t, err, Forbidden)

	moved, err = s.QueueCard(ctx, ka(8), "", Actor{Kind: "agent", Name: " claude "})
	if err != nil || len(moved) != 1 {
		t.Fatalf("agent queue = %+v, %v", moved, err)
	}
	if e := last(moved[0]); e.Text != "Queued" || e.Actor != agentA {
		t.Fatalf("agent queue event = %+v", e)
	}
	_, err = s.QueueCard(ctx, ka(5), "", Actor{Kind: "agent", Name: " "})
	wantCode(t, err, Invalid)
	_, err = s.QueueCard(ctx, ka(5), strings.Repeat("x", MaxEventText+1), human)
	wantCode(t, err, Invalid)
	_, err = s.QueueCard(ctx, ka(99), "", human)
	wantCode(t, err, NotFound)

	setPick(t, s, ka(4))
	_, err = s.QueueCard(ctx, ka(4), "", human)
	wantCode(t, err, Forbidden)
	if err == nil || !strings.Contains(err.Error(), "held by claude") {
		t.Fatalf("held queue err = %v", err)
	}

	moved, err = s.UnqueueCard(ctx, ka(8), "", human)
	if err != nil || len(moved) != 1 || moved[0].Status != "initial" {
		t.Fatalf("unqueue = %+v, %v", moved, err)
	}
	if e := last(moved[0]); e.Kind != "unqueue" || e.Text != "Unqueued" || e.From != "queued" || e.To != "initial" {
		t.Fatalf("unqueue event = %+v", e)
	}
	_, err = s.UnqueueCard(ctx, ka(8), "", human)
	wantCode(t, err, Forbidden)

	giveAC(t, s, ka(3))
	mustPick(t, s, ka(3), agentA)
	_, err = s.UnqueueCard(ctx, ka(3), "", human)
	wantCode(t, err, Forbidden)
	if c, _ := s.GetCard(ctx, ka(3)); c.Status != "queued" || c.Pick == nil {
		t.Fatalf("refused unqueue changed the card: %+v", c)
	}
}

func TestQueueEpicAndStory(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(5), "planning")
	setPick(t, s, ka(4))

	moved, err := s.QueueCard(ctx, ka(1), "go", agentA)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(moved), []string{ka(3), ka(7), ka(8)}) {
		t.Fatalf("queued = %v", keys(moved))
	}
	for _, c := range moved {
		if e := last(c); c.Status != "queued" || e.Kind != "queue" || e.Text != "go" || e.Actor != agentA {
			t.Fatalf("%s: status %s, event %+v", c.Key, c.Status, e)
		}
	}
	for _, k := range []string{ka(1), ka(2), ka(6)} {
		c, _ := s.GetCard(ctx, k)
		if c.Status != "queued" || !c.Derived || last(c).Kind == "queue" {
			t.Fatalf("parent %s = %s, derived %v, last event %+v", k, c.Status, c.Derived, last(c))
		}
	}
	_, err = s.QueueCard(ctx, ka(1), "", human)
	wantCode(t, err, Invalid)
	if err == nil || err.Error() != "nothing to queue" {
		t.Fatalf("empty queue err = %v", err)
	}

	moved, err = s.UnqueueCard(ctx, ka(2), "", human)
	if err != nil || !slices.Equal(keys(moved), []string{ka(3)}) || moved[0].Status != "initial" {
		t.Fatalf("unqueue story = %v, %v", keys(moved), err)
	}
	_, err = s.UnqueueCard(ctx, ka(2), "", human)
	wantCode(t, err, Invalid)

	if _, err := s.MoveCard(ctx, ka(8), Target{Before: ka(7)}, human); err != nil {
		t.Fatal(err)
	}
	moved, err = s.UnqueueCard(ctx, ka(1), "", human)
	if err != nil || !slices.Equal(keys(moved), []string{ka(8), ka(7)}) {
		t.Fatalf("unqueue epic = %v, %v", keys(moved), err)
	}
}

func TestQueuedCardMerges(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	queue(t, s, ka(3))
	res, err := s.MergeReport(ctx, repoA, []string{ka(3)}, nil, agentA)
	if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) {
		t.Fatalf("merge report = %+v, %v", res, err)
	}
}

// dumpRows returns every row of query, each formatted as one string.
func dumpRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%v", vals))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigrationQueuedPostgres(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	ctx := context.Background()
	cfg := testDB(t)
	db, err := sql.Open("pgx", cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fsys, err := fs.Sub(migrations, "migrations/postgres")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 3)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, pick_at, pick_agent, lease_at, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'initial', 'h', 0, 'p', 'claude', 'l', 'a', 'b')",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(2) + "', '" + repoA + "', 2, 'task', 'initial', 'u', 1, 'a', 'b')",
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s := openConfig(t, cfg)
	got := dumpRows(t, s.db, "SELECT key, status FROM cards ORDER BY key")
	if want := []string{"[" + ka(1) + " queued]", "[" + ka(2) + " initial]"}; !slices.Equal(got, want) {
		t.Fatalf("cards after the migration = %v, want %v", got, want)
	}
}

func TestMigrationQueued(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	db, err := openSQLiteDB(path)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := fs.Sub(migrations, "migrations/sqlite")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		"INSERT INTO github_accounts (login, name, avatar_url, token_ct, token_salt, token_nonce, updated_at) VALUES ('octo', '', '', x'00', x'00', x'00', 'x')",
		"INSERT INTO sessions (id_hash, login, created_at, expires_at, owner_email) VALUES ('h', 'octo', 'a', 'b', 'o@example.invalid')",
		"INSERT INTO repos (hash, name, next_id, url, token_login, default_branch, read_status) VALUES ('" + repoA + "', 'a', 4, 'https://example.invalid/a', 'octo', 'main', 'ok')",
		"INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES ('" + repoA + "', '{}', 'x', 'claude')",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'epic', 'initial', 'e', 0, 'a', 'b')",
		"INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at, lease_at, passed_at, verify_failures, merge_checks, merge_due_at, verify_base) " +
			"VALUES ('" + ka(2) + "', '" + repoA + "', 2, 'task', 'verifying', 't', 's', '[\"ok\"]', '" + ka(1) + "', 1, 'p', 'claude', 'feat/x', 'https://example.invalid/pr/1', 'a', 'b', 'l', 'pa', 1, 2, 'md', 'vb')",
		"INSERT INTO cards (key, repo, id, type, status, subject, parent, rank, created_at, updated_at) VALUES ('" + ka(3) + "', '" + repoA + "', 3, 'bug', 'blocked', 'b', '" + ka(1) + "', 2, 'a', 'b')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text, from_status, to_status) VALUES ('" + ka(2) + "', 'a', 'agent', 'claude', 'status', 'x', 'processing', 'verifying')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text) VALUES ('" + ka(3) + "', 'a', 'human', 'local', 'created', 'x')",
		// held while initial (pickable before v6): the migration moves it to queued
		"INSERT INTO cards (key, repo, id, type, status, subject, parent, rank, pick_at, pick_agent, lease_at, created_at, updated_at) VALUES ('" + ka(4) + "', '" + repoA + "', 4, 'task', 'initial', 'h', '" + ka(1) + "', 3, 'p', 'claude', 'l', 'a', 'b')",
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	tables := []string{"repos", "cards", "activity", "repo_rules", "github_accounts", "sessions"}
	cols := map[string]string{} // the columns each table had before the migrations; later ones add more
	for _, tbl := range tables {
		rows, err := db.Query("SELECT * FROM " + tbl + " LIMIT 0")
		if err != nil {
			t.Fatal(err)
		}
		names, err := rows.Columns()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		cols[tbl] = strings.Join(names, ", ")
	}
	dump := func(db *sql.DB, tbl string) []string {
		q := "SELECT " + cols[tbl] + " FROM " + tbl
		if tbl == "cards" {
			q = "SELECT " + cardColsV6 + " FROM cards WHERE key <> '" + ka(4) + "'"
		}
		return dumpRows(t, db, q+" ORDER BY 1")
	}
	before := map[string][]string{}
	for _, tbl := range tables {
		before[tbl] = dump(db, tbl)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.SchemaVersion(ctx); err != nil || v != 21 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
	if got := dumpRows(t, s.db, "SELECT DISTINCT agent, model, issue_number, issue_url FROM cards"); !slices.Equal(got, []string{"[<nil> <nil> <nil> <nil>]"}) {
		t.Fatalf("agent, model and issue of migrated cards = %v, want all NULL", got)
	}
	if err := s.Ready(ctx); err != nil {
		t.Fatalf("Ready = %v", err)
	}
	for _, tbl := range tables {
		if got := dump(s.db, tbl); !reflect.DeepEqual(got, before[tbl]) {
			t.Fatalf("%s rows changed:\n got %v\nwant %v", tbl, got, before[tbl])
		}
	}
	if got := dumpRows(t, s.db, "SELECT status, pick_agent FROM cards WHERE key = '"+ka(4)+"'"); !slices.Equal(got, []string{"[queued claude]"}) {
		t.Fatalf("held initial card after the migration = %v", got)
	}
	if fk := dumpRows(t, s.db, "PRAGMA foreign_key_check"); len(fk) != 0 {
		t.Fatalf("foreign_key_check = %v", fk)
	}
	var on int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
		t.Fatalf("foreign_keys = %d, %v", on, err)
	}
	idx := dumpRows(t, s.db, "SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'cards' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if !slices.Equal(idx, []string{"[cards_parent]", "[cards_repo_issue]", "[cards_repo_rank]"}) {
		t.Fatalf("cards indexes = %v", idx)
	}
	if _, err := s.db.Exec("INSERT INTO cards (key, repo, id, type, status, subject, parent, rank, created_at, updated_at) VALUES ('" + ka(9) + "', '" + repoA + "', 9, 'task', 'initial', 'x', 'CO-00000000-1', 3, 'a', 'b')"); err == nil {
		t.Fatal("a missing parent was accepted after the migration")
	}
	if _, err := s.db.Exec("UPDATE cards SET status = 'bogus' WHERE key = ?", ka(3)); err == nil {
		t.Fatal("a bad status was accepted after the migration")
	}
	if _, err := s.Unblock(ctx, ka(3), "queued", "ready", human); err != nil {
		t.Fatalf("queued after the migration: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	for _, v := range []int64{0, 21, 22, 99} {
		_, err := MigrateDownTo(ctx, Config{Driver: "sqlite", DSN: path}, v)
		wantCode(t, err, Invalid)
	}
	if v, err := MigrateDownTo(ctx, Config{Driver: "sqlite", DSN: path}, 5); err != nil || v != 5 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, err = openSQLiteDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, k := range []string{ka(3), ka(4)} {
		var st string
		if err := db.QueryRow("SELECT status FROM cards WHERE key = ?", k).Scan(&st); err != nil || st != "initial" {
			t.Fatalf("%s status after down = %q, %v", k, st, err)
		}
	}
	if _, err := db.Exec("UPDATE cards SET status = 'queued' WHERE key = ?", ka(3)); err == nil {
		t.Fatal("queued was accepted after the down migration")
	}
	if fk := dumpRows(t, db, "PRAGMA foreign_key_check"); len(fk) != 0 {
		t.Fatalf("foreign_key_check after down = %v", fk)
	}
}
