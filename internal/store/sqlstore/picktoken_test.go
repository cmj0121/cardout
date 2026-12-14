package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

// pickTokenHash reads key's stored pick token hash.
func pickTokenHash(t *testing.T, s *SQL, key string) sql.NullString {
	t.Helper()
	var h sql.NullString
	if err := s.db.QueryRow(s.q("SELECT pick_token_hash FROM cards WHERE key = ?"), key).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPickTokenStoredAsHash(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	card := mustPick(t, s, ka(3), agentA)
	token := card.PickToken
	if len(token) != 43 {
		t.Fatalf("token %q: want 43 base64url characters (256 bits)", token)
	}
	sum := sha256.Sum256([]byte(token))
	if h := pickTokenHash(t, s, ka(3)); !h.Valid || h.String != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored hash = %v, want the SHA-256 of the token", h)
	}

	by := agentA
	by.Token = token
	if _, err := s.Comment(ctx, ka(3), "working", by); err != nil {
		t.Fatal(err)
	}
	read, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	if read.PickToken != "" {
		t.Fatal("a read of the card carries the pick token")
	}
	for what, v := range map[string]any{"picked card": card, "event actor": by, "read card": read} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), token) {
			t.Fatalf("%s JSON carries the token: %s", what, b)
		}
	}
	for _, row := range dumpRows(t, s.db, "SELECT * FROM cards") {
		if strings.Contains(row, token) {
			t.Fatalf("cards row holds the token: %s", row)
		}
	}
	for _, row := range dumpRows(t, s.db, "SELECT * FROM activity") {
		if strings.Contains(row, token) {
			t.Fatalf("activity row holds the token: %s", row)
		}
	}
	board, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(board)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), token) || strings.Contains(string(b), hex.EncodeToString(sum[:])) {
		t.Fatal("the board export carries the token or its hash")
	}

	giveAC(t, s, ka(5))
	queue(t, s, ka(5))
	if other := mustPick(t, s, ka(5), agentA); other.PickToken == token || other.PickToken == "" {
		t.Fatalf("second pick token = %q, want a fresh one", other.PickToken)
	}
}

func TestHolderActionsNeedPickToken(t *testing.T) {
	ctx := context.Background()
	actions := []struct {
		name   string
		status string // the card's status before the action
		run    func(s *SQL, by core.Actor) error
	}{
		{"status", "queued", func(s *SQL, by core.Actor) error {
			_, err := s.SetStatus(ctx, ka(3), "planning", "plan", by)
			return err
		}},
		{"comment", "queued", func(s *SQL, by core.Actor) error { _, err := s.Comment(ctx, ka(3), "note", by); return err }},
		{"link", "queued", func(s *SQL, by core.Actor) error {
			_, err := s.LinkCard(ctx, ka(3), new("feat/x"), nil, by)
			return err
		}},
		{"renew", "queued", func(s *SQL, by core.Actor) error { _, err := s.RenewCard(ctx, ka(3), by); return err }},
		{"pass", "verifying", func(s *SQL, by core.Actor) error { _, err := s.PassCard(ctx, ka(3), "green", by); return err }},
		{"fail", "verifying", func(s *SQL, by core.Actor) error { _, err := s.FailVerify(ctx, ka(3), "red", by); return err }},
		{"block", "queued", func(s *SQL, by core.Actor) error { _, err := s.BlockCard(ctx, ka(3), "stuck", "", by); return err }},
		{"close", "queued", func(s *SQL, by core.Actor) error { _, err := s.CloseCard(ctx, ka(3), "dup", by); return err }},
		{"release", "queued", func(s *SQL, by core.Actor) error { _, err := s.ReleaseCard(ctx, ka(3), "", by); return err }},
	}
	for _, a := range actions {
		t.Run(a.name, func(t *testing.T) {
			s := fixture(t)
			giveAC(t, s, ka(3))
			queue(t, s, ka(3))
			holder := hold(t, s, ka(3), agentA)
			setStatus(t, s, ka(3), a.status)
			before, _ := s.GetCard(ctx, ka(3))

			wrong := agentA
			wrong.Token = strings.Repeat("A", len(holder.Token))
			for _, by := range []core.Actor{agentA, wrong, {Kind: "agent", Name: "claude", Token: holder.Token + "x"}} {
				wantCode(t, a.run(s, by), core.Forbidden)
			}
			if after, _ := s.GetCard(ctx, ka(3)); len(after.Activity) != len(before.Activity) || after.Status != before.Status {
				t.Fatalf("refused %s changed the card: %+v", a.name, after)
			}
			if err := a.run(s, holder); err != nil {
				t.Fatalf("%s with the pick token: %v", a.name, err)
			}
		})
	}
}

func TestPickEndClearsTokenHash(t *testing.T) {
	ctx := context.Background()
	ends := map[string]func(t *testing.T, s *SQL, by core.Actor) error{
		"release": func(_ *testing.T, s *SQL, by core.Actor) error {
			_, err := s.ReleaseCard(ctx, ka(3), "", by)
			return err
		},
		"block": func(_ *testing.T, s *SQL, by core.Actor) error {
			_, err := s.BlockCard(ctx, ka(3), "stuck", "", by)
			return err
		},
		"close": func(_ *testing.T, s *SQL, by core.Actor) error {
			_, err := s.CloseCard(ctx, ka(3), "dup", by)
			return err
		},
		"merge": func(t *testing.T, s *SQL, by core.Actor) error {
			setStatus(t, s, ka(3), "verifying")
			if _, err := s.PassCard(ctx, ka(3), "green", by); err != nil {
				return err
			}
			_, err := s.MergeReport(ctx, repoA, []string{ka(3)}, []string{ka(3)}, core.System)
			return err
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			giveAC(t, s, ka(3))
			queue(t, s, ka(3))
			if err := end(t, s, hold(t, s, ka(3), agentA)); err != nil {
				t.Fatal(err)
			}
			if h := pickTokenHash(t, s, ka(3)); h.Valid {
				t.Fatalf("pick token hash kept after %s: %v", name, h)
			}
		})
	}
}

func TestPickTokenAfterLeaseExpiry(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	first := hold(t, s, ka(3), agentA)
	if _, err := s.SetStatus(ctx, ka(3), "planning", "plan", first); err != nil {
		t.Fatal(err)
	}

	clock.advance(30 * time.Minute)
	second := hold(t, s, ka(3), agentB)
	if second.Token == first.Token {
		t.Fatal("the repick reused the expired token")
	}
	sameName := agentA
	sameName.Token = second.Token
	for _, by := range []core.Actor{first, {Kind: "agent", Name: "codex", Token: first.Token}} {
		_, err := s.Comment(ctx, ka(3), "late", by)
		wantCode(t, err, core.Forbidden)
		_, err = s.SetStatus(ctx, ka(3), "processing", "late", by)
		wantCode(t, err, core.Forbidden)
	}
	_, err := s.Comment(ctx, ka(3), "not mine", sameName)
	wantCode(t, err, core.Forbidden)
	if _, err := s.SetStatus(ctx, ka(3), "processing", "build", second); err != nil {
		t.Fatal(err)
	}

	clock.advance(30 * time.Minute)
	if _, err := s.Comment(ctx, ka(3), "ping", human); err != nil {
		t.Fatal(err)
	}
	if h := pickTokenHash(t, s, ka(3)); h.Valid {
		t.Fatalf("expired pick kept its token hash: %v", h)
	}
}

func TestPickWithoutTokenHashIsRefused(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	setStatus(t, s, ka(3), "processing")
	setPick(t, s, ka(3))
	if _, err := s.db.Exec(s.q("UPDATE cards SET lease_at = ? WHERE key = ?"), s.stamp(), ka(3)); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "anything"} {
		_, err := s.Comment(ctx, ka(3), "x", core.Actor{Kind: "agent", Name: "claude", Token: token})
		wantCode(t, err, core.Forbidden)
	}
}

func TestMigrationPickToken(t *testing.T) {
	ctx := context.Background()
	var db *sql.DB
	var p *goose.Provider
	var err error
	if backend == "postgres" {
		if db, err = sql.Open("pgx", testDB(t).DSN); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fsys, _ := fs.Sub(migrations.FS, "postgres")
		p, err = goose.NewProvider(goose.DialectPostgres, db, fsys)
	} else {
		if db, err = openSQLiteDB(filepath.Join(t.TempDir(), "cardout.db")); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		fsys, _ := fs.Sub(migrations.FS, "sqlite")
		p, err = goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		"INSERT INTO repos (hash, name, next_id) VALUES ('" + repoA + "', 'a', 3)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, pick_at, pick_agent, lease_at, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'processing', 'held', 0, 'p', 'claude', 'l', 'a', 'b')",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, parent, created_at, updated_at) VALUES ('" + ka(2) + "', '" + repoA + "', 2, 'task', 'queued', 'free', 1, '" + ka(1) + "', 'a', 'b')",
		"INSERT INTO activity (card, at, actor_kind, actor_name, kind, text) VALUES ('" + ka(1) + "', 'a', 'agent', 'claude', 'pick', 'Picked')",
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	fkClean := func(when string) {
		t.Helper()
		if backend == "sqlite" {
			if fk := dumpRows(t, db, "PRAGMA foreign_key_check"); len(fk) != 0 {
				t.Fatalf("foreign_key_check %s = %v", when, fk)
			}
		}
	}
	want := []string{"[" + ka(1) + " claude <nil>]", "[" + ka(2) + " <nil> <nil>]"}
	for round := 0; round < 2; round++ {
		if _, err := p.UpTo(ctx, 10); err != nil {
			t.Fatal(err)
		}
		if got := dumpRows(t, db, "SELECT key, pick_agent, pick_token_hash FROM cards ORDER BY key"); !slices.Equal(got, want) {
			t.Fatalf("cards after up = %v, want %v", got, want)
		}
		fkClean("after up")
		if _, err := p.DownTo(ctx, 9); err != nil {
			t.Fatalf("down: %v", err)
		}
		if _, err := db.Exec("SELECT pick_token_hash FROM cards"); err == nil {
			t.Fatal("pick_token_hash survived the down migration")
		}
		if got := dumpRows(t, db, "SELECT key, pick_agent FROM cards ORDER BY key"); !slices.Equal(got, []string{"[" + ka(1) + " claude]", "[" + ka(2) + " <nil>]"}) {
			t.Fatalf("cards after down = %v", got)
		}
		fkClean("after down")
	}
}
