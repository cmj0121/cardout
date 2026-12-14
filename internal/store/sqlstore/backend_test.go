package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// pgDSNEnv names a PostgreSQL database; when set, the suite runs again on it.
const pgDSNEnv = "CARDOUT_TEST_PG_DSN"

// backend is the driver the running pass of the suite opens stores on.
var backend = "sqlite"

func TestMain(m *testing.M) {
	code := m.Run()
	if os.Getenv(pgDSNEnv) != "" {
		backend = "postgres"
		fmt.Println("--- store suite on postgres")
		if c := m.Run(); c != 0 {
			code = c
		}
	}
	os.Exit(code)
}

// openStore opens a fresh store on the current backend.
func openStore(t *testing.T, opts ...Option) *SQL {
	t.Helper()
	return openConfig(t, testDB(t), opts...)
}

// testDB names a fresh database on the current backend: a temp SQLite file, or a
// PostgreSQL schema of its own, dropped when the test ends. Opening it twice opens
// the same data.
func testDB(t *testing.T) Config {
	t.Helper()
	if backend == "postgres" {
		return Config{Driver: "postgres", DSN: pgSchema(t)}
	}
	return Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
}

// openConfig opens cfg and closes the store when the test ends.
func openConfig(t *testing.T, cfg Config, opts ...Option) *SQL {
	t.Helper()
	s, err := Open(context.Background(), cfg, opts...)
	if err != nil {
		t.Fatalf("Open %s: %v", backend, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// pgSchema creates schema t_<rand> and returns a DSN whose every connection uses it.
func pgSchema(t *testing.T) string {
	t.Helper()
	base := os.Getenv(pgDSNEnv)
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	b := make([]byte, 6)
	rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("%s must be a postgres:// URL", pgDSNEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// sqliteOnly skips a test that inspects the SQLite file on the postgres pass.
func sqliteOnly(t *testing.T) {
	t.Helper()
	if backend != "sqlite" {
		t.Skip("inspects the SQLite file")
	}
}

func TestPostgresSchemaOnEveryConnection(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	s := open(t)
	ctx := context.Background()
	var want string
	if err := s.db.QueryRow("SELECT current_schema()").Scan(&want); err != nil || len(want) < 3 || want[:2] != "t_" {
		t.Fatalf("current_schema = %q, %v", want, err)
	}
	conns := make([]*sql.Conn, 5)
	for i := range conns {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		var got string
		if err := c.QueryRowContext(ctx, "SELECT current_schema()").Scan(&got); err != nil || got != want {
			t.Fatalf("conn %d current_schema = %q, %v; want %q", i, got, err, want)
		}
	}
}

func TestConcurrentCreateAndMove(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	first := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "first"})
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			c, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: fmt.Sprintf("c%d", i)}, human)
			if err != nil {
				errs <- fmt.Errorf("CreateCard %d: %w", i, err)
				return
			}
			if _, err := s.MoveCard(ctx, c.Key, core.Target{Before: first.Key}, human); err != nil {
				errs <- fmt.Errorf("MoveCard %s: %w", c.Key, err)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != n+1 {
		t.Fatalf("%d cards, want %d", len(cards), n+1)
	}
	ids := map[int]bool{}
	for _, c := range cards {
		if ids[c.ID] {
			t.Fatalf("duplicate id %d", c.ID)
		}
		ids[c.ID] = true
	}
	slices.SortFunc(cards, func(a, b core.Card) int { return a.Rank - b.Rank })
	wantRanks(t, cards)
	if cards[n].Key != first.Key {
		t.Fatalf("last card = %s, want %s", cards[n].Key, first.Key)
	}
}

func TestConcurrentURLClaimConflicts(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	for i := range 10 {
		legacy := fmt.Sprintf("0000000%X", i)
		if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)"), legacy); err != nil {
			t.Fatal(err)
		}
		u := fmt.Sprintf("https://example.invalid/race/r%d", i)
		var wg sync.WaitGroup
		var createErr, updateErr error
		wg.Go(func() { _, createErr = s.CreateRepo(ctx, core.NewRepo{URL: u}) })
		wg.Go(func() { _, updateErr = s.UpdateRepo(ctx, legacy, core.RepoPatch{SetURL: true, URL: u}) })
		wg.Wait()
		switch {
		case createErr == nil && updateErr == nil:
			t.Fatalf("round %d: both claimed %s", i, u)
		case createErr == nil:
			wantCode(t, updateErr, core.Conflict)
		case updateErr == nil:
			wantCode(t, createErr, core.Conflict)
		default:
			t.Fatalf("round %d: create %v, update %v", i, createErr, updateErr)
		}
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "a")
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "x"})
	want, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again := openConfig(t, cfg)
	if v, err := again.SchemaVersion(ctx); err != nil || v != want {
		t.Fatalf("SchemaVersion after reopen = %d, %v; want %d", v, err, want)
	}
	if card, err := again.GetCard(ctx, ka(1)); err != nil || card.Subject != "x" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	if err := again.Ready(ctx); err != nil {
		t.Fatalf("Ready after reopen = %v", err)
	}
}

func TestReposURLUniqueIndex(t *testing.T) {
	s := open(t)
	_, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, url) VALUES ('0000000A', 'x', 'https://h/a/b'), ('0000000B', 'y', 'https://h/a/b')"))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate url = %v, want a unique violation", err)
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name) VALUES ('0000000A', 'x'), ('0000000B', 'y'), ('0000000C', 'z')")); err != nil {
		t.Fatalf("several NULL urls: %v", err)
	}
}

func TestListReposByteOrder(t *testing.T) {
	s := open(t)
	names := []string{"b", "B", "a", "A", "_x", "Z", "ä", "a-b", "aB"}
	for i, name := range names {
		addRepo(t, s, fmt.Sprintf("1000000%X", i), name)
	}
	repos, err := s.ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(repos))
	for i, r := range repos {
		got[i] = r.Name
	}
	want := slices.Clone(names)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ListRepos order = %q, want %q", got, want)
	}
}

func TestPGConfigConnectTimeout(t *testing.T) {
	for dsn, want := range map[string]time.Duration{
		"postgres://u@db.invalid/cardout":                   defaultConnectTimeout,
		"postgres://u@db.invalid/cardout?connect_timeout=3": 3 * time.Second,
		"host=db.invalid user=u connect_timeout=25":         25 * time.Second,
	} {
		pc, err := pgConfig(dsn)
		if err != nil {
			t.Fatalf("pgConfig(%q): %v", dsn, err)
		}
		if pc.ConnectTimeout != want {
			t.Errorf("pgConfig(%q).ConnectTimeout = %v, want %v", dsn, pc.ConnectTimeout, want)
		}
	}
}

func TestWriteLockTimeoutIsBusy(t *testing.T) {
	if backend != "postgres" {
		t.Skip("advisory locks are postgres only")
	}
	s := open(t)
	ctx := context.Background()
	defer func(d time.Duration) { lockTimeout = d }(lockTimeout)
	lockTimeout = 200 * time.Millisecond

	holder, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	tx, err := holder.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const key = "0000ABCD"
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key); err != nil {
		t.Fatal(err)
	}

	ran := false
	start := time.Now()
	err = s.write(ctx, key, func(*sql.Tx) error { ran = true; return nil })
	wantCode(t, err, core.Busy)
	if ran {
		t.Error("fn ran without the lock")
	}
	if e := (*core.Error)(nil); errors.As(err, &e) && strings.Contains(e.Message, key) {
		t.Errorf("message %q names the key", e.Message)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("write waited %v, want about %v", d, lockTimeout)
	}

	tx.Rollback()
	if err := s.write(ctx, key, func(*sql.Tx) error { return nil }); err != nil {
		t.Errorf("write after release: %v", err)
	}
}
