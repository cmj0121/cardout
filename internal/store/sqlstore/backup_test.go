package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// backupBoard is a SQLite board with a sealed repo token, a workspace key, an agent token
// and a sign-in session, the data make export leaves out.
type backupBoard struct {
	cfg    Config
	s      *SQL
	token  string
	cookie string
}

func newBackupBoard(t *testing.T) backupBoard {
	t.Helper()
	if backend != "sqlite" {
		t.Skip("backup and restore are SQLite only")
	}
	cfg := Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
	s, err := Open(context.Background(), cfg, WithSecret(testBox(t, strings.Repeat("k", 32))))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	addRepo(t, s, repoA, "cmj/cardout")
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "kept"})
	if _, err := s.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/cmj/private", Token: new("ghp_secret")}); err != nil {
		t.Fatal(err)
	}
	addAlice(t, s, core.RoleMember)
	_, value := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessWrite, AllRepos: true})
	return backupBoard{cfg: cfg, s: s, token: value, cookie: signIn(t, s, "octo", "tok_secret")}
}

// tableCounts maps every table of the SQLite file at path to its row count.
func tableCounts(t *testing.T, path string) map[string]int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, row := range names {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM "` + row + `"`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", row, err)
		}
		counts[row] = n
	}
	return counts
}

func TestBackupCopiesEveryTable(t *testing.T) {
	b := newBackupBoard(t)
	dst := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(context.Background(), b.cfg, dst); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dst); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, %v", fi, err)
	}
	want, got := tableCounts(t, b.cfg.DSN), tableCounts(t, dst)
	for _, table := range []string{"agent_tokens", "sessions", "github_accounts", "workspaces", "repos", "cards"} {
		if want[table] == 0 {
			t.Fatalf("source table %s is empty or missing: %v", table, want)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("backup tables = %v, want %v", got, want)
	}
	for table, n := range want {
		if got[table] != n {
			t.Fatalf("backup %s rows = %d, want %d", table, got[table], n)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestBackupWhileWriting(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := b.s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "busy"}, human); err != nil {
				t.Error(err)
				return
			}
		}
	})
	dir := t.TempDir()
	for i := range 5 {
		if err := Backup(ctx, b.cfg, filepath.Join(dir, fmt.Sprintf("b%d.db", i))); err != nil {
			close(stop)
			wg.Wait()
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	for i := range 5 {
		if _, err := CheckBackup(ctx, filepath.Join(dir, fmt.Sprintf("b%d.db", i))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackupRefuses(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	dst := filepath.Join(t.TempDir(), "backup.db")
	if err := os.WriteFile(dst, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantCode(t, Backup(ctx, b.cfg, dst), core.Invalid)
	if got, _ := os.ReadFile(dst); string(got) != "keep" {
		t.Fatalf("existing file overwritten: %q", got)
	}
	wantCode(t, Backup(ctx, Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "none.db")}, dst+"2"), core.NotFound)
	wantCode(t, Backup(ctx, Config{Driver: "postgres", DSN: "postgres://x"}, dst+"3"), core.Invalid)
}

func TestRestoreKeepsBoardTokensAndSessions(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(ctx, b.cfg, backup); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, b.s, core.NewCard{Repo: repoA, Type: "task", Subject: "after the backup"})
	if err := b.s.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	previous, err := Restore(ctx, b.cfg, backup, now)
	if err != nil {
		t.Fatal(err)
	}
	if previous != b.cfg.DSN+".pre-restore-20261207T010203.000Z" {
		t.Fatalf("previous = %q", previous)
	}
	if n := tableCounts(t, previous)["cards"]; n != 2 {
		t.Fatalf("pre-restore copy has %d cards, want 2", n)
	}

	s := openConfig(t, b.cfg, WithSecret(testBox(t, strings.Repeat("k", 32))))
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil || len(cards) != 1 || cards[0].Subject != "kept" {
		t.Fatalf("cards = %+v, %v", cards, err)
	}
	if _, err := s.AgentTokenAuth(ctx, b.token); err != nil {
		t.Fatalf("AgentTokenAuth = %v", err)
	}
	if tok, err := s.SessionToken(ctx, b.cookie); err != nil || tok != "tok_secret" {
		t.Fatalf("SessionToken = %q, %v", tok, err)
	}
	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if r.HasToken {
			if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_secret" {
				t.Fatalf("RepoToken = %q, %v", tok, err)
			}
		}
	}
}

func TestRestoreRefusesABadBackup(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Now()

	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, b.cfg, junk, now); err == nil {
		t.Fatal("restored a file that is not a database")
	}

	empty := filepath.Join(dir, "empty.db")
	db, err := sql.Open("sqlite", empty)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE other (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = Restore(ctx, b.cfg, empty, now)
	wantCode(t, err, core.Invalid)

	newer := filepath.Join(dir, "newer.db")
	if err := Backup(ctx, b.cfg, newer); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, 1)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = Restore(ctx, b.cfg, newer, now)
	wantCode(t, err, core.Invalid)

	_, err = Restore(ctx, Config{Driver: "postgres", DSN: "postgres://x"}, newer, now)
	wantCode(t, err, core.Invalid)
	if left, _ := filepath.Glob(b.cfg.DSN + ".pre-restore-*"); len(left) != 0 {
		t.Fatalf("a refused restore touched the database: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(b.cfg.DSN), ".*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestRestoreWithoutADatabase(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(ctx, b.cfg, backup); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "fresh.db")}
	previous, err := Restore(ctx, cfg, backup, time.Now())
	if err != nil || previous != "" {
		t.Fatalf("Restore = %q, %v", previous, err)
	}
	if fi, err := os.Stat(cfg.DSN); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("restored mode = %v, %v", fi, err)
	}
	openConfig(t, cfg)
}

// oldFiles writes files, by suffix, as the database in a new directory, and returns it with a
// good backup to restore over it.
func oldFiles(t *testing.T, files map[string][]byte) (cfg Config, backup string) {
	t.Helper()
	b := newBackupBoard(t)
	backup = filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(context.Background(), b.cfg, backup); err != nil {
		t.Fatal(err)
	}
	cfg = Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
	for suffix, data := range files {
		if err := os.WriteFile(cfg.DSN+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cfg, backup
}

// wantFiles checks the directory of path holds exactly files, by suffix of path.
func wantFiles(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != len(files) {
		t.Errorf("files = %v, %v, want %d", entries, err, len(files))
	}
	for suffix, want := range files {
		if got, err := os.ReadFile(path + suffix); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %d bytes, %v, want the %d it had", path+suffix, len(got), err, len(want))
		}
	}
}

func TestRestoreUnreadMovesTheFilesAsTheyAre(t *testing.T) {
	b := newBackupBoard(t)
	live := func(suffix string) []byte {
		data, err := os.ReadFile(b.cfg.DSN + suffix)
		if err != nil || len(data) == 0 {
			t.Fatalf("read %q: %d bytes, %v", suffix, len(data), err)
		}
		return data
	}
	wal, shm := live("-wal"), live("-shm")
	if _, err := b.s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	pages := live("")
	for i := 4096; i < len(pages); i++ {
		pages[i] ^= 0x5a
	}
	junk := []byte(strings.Repeat("not a database ", 1000))
	now := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	const aside = ".pre-restore-20261207T010203.000Z.damaged"
	for name, files := range map[string]map[string][]byte{
		"not SQLite":          {"": junk},
		"damaged pages":       {"": pages},
		"with its -wal":       {"": pages, "-wal": wal, "-shm": shm},
		"with a -journal":     {"": junk, "-journal": junk},
		"stray -wal, no main": {"-wal": wal},
		"no database":         {},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, backup := oldFiles(t, files)
			want := map[string][]byte{}
			var err error
			if want[""], err = os.ReadFile(backup); err != nil {
				t.Fatal(err)
			}
			for suffix, data := range files {
				want[aside+suffix] = data
			}
			moved, err := RestoreUnread(context.Background(), cfg, backup, now)
			if err != nil || len(moved) != len(files) {
				t.Fatalf("RestoreUnread = %v, %v", moved, err)
			}
			for _, path := range moved {
				if _, ok := files[strings.TrimPrefix(path, cfg.DSN+aside)]; !ok {
					t.Errorf("moved names %s", path)
				}
			}
			wantFiles(t, cfg.DSN, want)
			cards, err := openConfig(t, cfg).ListCards(context.Background(), core.CardFilter{Repo: repoA})
			if err != nil || len(cards) != 1 {
				t.Fatalf("cards = %+v, %v", cards, err)
			}
		})
	}
}

func TestRestoreOverADamagedDatabaseNamesTheFlag(t *testing.T) {
	files := map[string][]byte{"": []byte(strings.Repeat("not a database ", 1000))}
	cfg, backup := oldFiles(t, files)
	if _, err := Restore(context.Background(), cfg, backup, time.Now()); err == nil || !strings.Contains(err.Error(), "--replace-damaged") {
		t.Fatalf("Restore = %v, want it to name --replace-damaged", err)
	}
	wantFiles(t, cfg.DSN, files)
}

func TestRestoreUnreadRefusals(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	junk := []byte("not a database")
	// a -wal at the new name would join the database moved there, even when there is none to move
	taken := ".pre-restore-" + now.UTC().Format(snapshotLayout) + ".damaged-wal"
	files := map[string][]byte{"": junk, taken: []byte("keep")}
	cfg, backup := oldFiles(t, files)
	_, err := RestoreUnread(ctx, cfg, backup, now)
	wantCode(t, err, core.Invalid)
	wantFiles(t, cfg.DSN, files)

	if _, err := RestoreUnread(ctx, cfg, cfg.DSN, now.Add(time.Second)); err == nil {
		t.Error("restored a file that is not a database")
	}
	wantFiles(t, cfg.DSN, files)

	_, err = RestoreUnread(ctx, Config{Driver: "postgres", DSN: "postgres://x"}, backup, now)
	wantCode(t, err, core.Invalid)
}

func TestSwapUndoesAFailedMove(t *testing.T) {
	old := map[string][]byte{"": []byte("main"), "-wal": []byte("wal")}
	cfg, _ := oldFiles(t, old)
	aside := []move{{cfg.DSN + "-wal", cfg.DSN + ".old-wal"}, {cfg.DSN, cfg.DSN + ".old"}}
	if err := swap(append(aside, move{cfg.DSN + ".none", cfg.DSN})); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("swap = %v, want not-exist", err)
	}
	wantFiles(t, cfg.DSN, old)

	// two moves to one name: once the second is undone, nothing is left there to undo the first
	err := swap([]move{{cfg.DSN + "-wal", cfg.DSN + ".old"}, aside[1], {cfg.DSN + ".none", cfg.DSN}})
	if err == nil || !strings.HasSuffix(err.Error(), "; "+cfg.DSN+"-wal is now at "+cfg.DSN+".old") {
		t.Fatalf("swap that cannot be undone = %v, want it to say where the -wal is, and only that", err)
	}
}

// A symlinked database is replaced as Restore does: the link goes, what it points to stays.
func TestRestoreUnreadMovesALinkNotItsTarget(t *testing.T) {
	old := map[string][]byte{"": []byte("main"), "-wal": []byte("wal")}
	target, backup := oldFiles(t, old)
	cfg := Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "link.db")}
	if err := os.Symlink(target.DSN, cfg.DSN); err != nil {
		t.Skipf("no symlink here: %v", err)
	}
	moved, err := RestoreUnread(context.Background(), cfg, backup, time.Now())
	if err != nil || len(moved) != 1 {
		t.Fatalf("RestoreUnread = %v, %v", moved, err)
	}
	if to, err := os.Readlink(moved[0]); err != nil || to != target.DSN {
		t.Errorf("moved link points to %q, %v", to, err)
	}
	wantFiles(t, target.DSN, old)
	openConfig(t, cfg)
}

func TestSnapshotKeepsTheNewest(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "snapshots")
	if backend == "sqlite" {
		path, err := Snapshot(ctx, Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "none.db")}, dir, 2, time.Now())
		if err != nil || path != "" {
			t.Fatalf("Snapshot without a database = %q, %v", path, err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("snapshot dir created without a database: %v", err)
		}
	}
	b := newBackupBoard(t)
	_, err := Snapshot(ctx, b.cfg, dir, 0, time.Now())
	wantCode(t, err, core.Invalid)
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	var made []string
	for i := range 4 {
		path, err := Snapshot(ctx, b.cfg, dir, 2, start.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, path)
	}
	if made[0] != filepath.Join(dir, "cardout-20261207T000000.000Z.db") {
		t.Fatalf("snapshot name = %s", made[0])
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 2 || left[0] != made[2] || left[1] != made[3] {
		t.Fatalf("kept %v, want the newest two of %v", left, made)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("snapshot dir = %v, %v", fi, err)
	}
}

// A backup, restore or snapshot that cannot write where it is told fails and leaves no partial file.
func TestBackupFailsWithoutItsFolders(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	dir := t.TempDir()
	if err := Backup(ctx, b.cfg, filepath.Join(dir, "none", "backup.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Backup into a missing folder = %v, want not-exist", err)
	}
	if _, err := CheckBackup(ctx, filepath.Join(dir, "none.db")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CheckBackup of a missing file = %v, want not-exist", err)
	}
	good := filepath.Join(dir, "good.db")
	if err := Backup(ctx, b.cfg, good); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, Config{Driver: "sqlite", DSN: filepath.Join(dir, "none", "cardout.db")}, good, time.Now()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Restore into a missing folder = %v, want not-exist", err)
	}
	// a file where the snapshot folder should be
	if path, err := Snapshot(ctx, b.cfg, good, 2, time.Now()); err == nil || path != "" {
		t.Errorf("Snapshot into a file = %q, %v, want an error", path, err)
	}
	path, err := Snapshot(ctx, Config{Driver: "postgres", DSN: "postgres://x"}, filepath.Join(dir, "snapshots"), 2, time.Now())
	wantCode(t, err, core.Invalid)
	if path != "" {
		t.Errorf("Snapshot of PostgreSQL = %q", path)
	}
	// a database path beneath a file is an error of its own, not "no database"
	err = Backup(ctx, Config{Driver: "sqlite", DSN: filepath.Join(good, "cardout.db")}, filepath.Join(dir, "other.db"))
	if err == nil || core.CodeOf(err) == core.NotFound {
		t.Errorf("Backup of a path beneath a file = %v, want the file system's error", err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 1 || left[0] != good {
		t.Errorf("files left behind: %v, want only %s", left, good)
	}
	if hidden, _ := filepath.Glob(filepath.Join(dir, ".*")); len(hidden) != 0 {
		t.Errorf("temp files left behind: %v", hidden)
	}
}
