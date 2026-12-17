package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func seedBoard(t *testing.T, dsn, subject string) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlstore.OpenSQLite(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/cli/" + subject, Name: subject})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: subject}, core.Actor{Kind: "human", Name: "ada"}); err != nil {
		t.Fatal(err)
	}
}

func boardSubjects(t *testing.T, dsn string) []string {
	t.Helper()
	st, err := sqlstore.OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repos, err := st.ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range repos {
		cards, err := st.ListCards(context.Background(), core.CardFilter{Repo: r.Hash})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cards {
			out = append(out, c.Subject)
		}
	}
	return out
}

// runOn runs cmd on the SQLite database at dsn; dbConfig clears the DSN variable each run.
func runOn(t *testing.T, dsn string, cmd interface{ Run(zerolog.Logger) error }) error {
	t.Helper()
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, dsn)
	return cmd.Run(zerolog.Nop())
}

func TestBackupRestoreCommands(t *testing.T) {
	dsn := useSQLite(t)
	seedBoard(t, dsn, "before")
	file := filepath.Join(t.TempDir(), "backup.db")
	if err := runOn(t, dsn, &BackupCmd{File: file}); err != nil {
		t.Fatal(err)
	}
	seedBoard(t, dsn, "after")

	if err := runOn(t, dsn, &RestoreCmd{File: file}); err != nil {
		t.Fatal(err)
	}
	if got := boardSubjects(t, dsn); len(got) != 1 || got[0] != "before" {
		t.Fatalf("restored cards = %v", got)
	}
	kept, _ := filepath.Glob(dsn + ".pre-restore-*")
	if len(kept) != 1 {
		t.Fatalf("pre-restore copies = %v", kept)
	}
}

func TestBackupRestoreThroughPipes(t *testing.T) {
	dsn := useSQLite(t)
	seedBoard(t, dsn, "piped")
	out := swapFile(t, &os.Stdout, "")
	if err := runOn(t, dsn, &BackupCmd{File: "-"}); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(out)
	if err != nil || !strings.HasPrefix(string(data), "SQLite format 3\x00") {
		t.Fatalf("stdout is not a SQLite file: %d bytes, %v", len(data), err)
	}

	fresh := useSQLite(t)
	swapFile(t, &os.Stdin, string(data))
	if err := runOn(t, fresh, &RestoreCmd{File: "-"}); err != nil {
		t.Fatal(err)
	}
	if got := boardSubjects(t, fresh); len(got) != 1 || got[0] != "piped" {
		t.Fatalf("restored cards = %v", got)
	}
	for _, d := range []string{filepath.Dir(dsn), filepath.Dir(fresh)} {
		if left, _ := filepath.Glob(filepath.Join(d, ".cardout-*")); len(left) != 0 {
			t.Fatalf("staging left in %s: %v", d, left)
		}
	}
}

func TestRestoreRefusesWhileServing(t *testing.T) {
	dsn := useSQLite(t)
	seedBoard(t, dsn, "live")
	file := filepath.Join(t.TempDir(), "backup.db")
	if err := runOn(t, dsn, &BackupCmd{File: file}); err != nil {
		t.Fatal(err)
	}
	holdLeader(t, dsn)
	if err := runOn(t, dsn, &RestoreCmd{File: file}); err == nil || !strings.Contains(err.Error(), "stop it before restore") {
		t.Fatalf("restore under a running server: err = %v", err)
	}
}

func TestRestoreReplaceDamaged(t *testing.T) {
	dsn := useSQLite(t)
	seedBoard(t, dsn, "good")
	file := filepath.Join(t.TempDir(), "backup.db")
	if err := runOn(t, dsn, &BackupCmd{File: file}); err != nil {
		t.Fatal(err)
	}
	junk := strings.Repeat("not a database ", 1000)
	if err := os.WriteFile(dsn, []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runOn(t, dsn, &RestoreCmd{File: file}); err == nil || !strings.Contains(err.Error(), "--replace-damaged") {
		t.Fatalf("restore without the flag: err = %v", err)
	}

	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"restore", "--file", file, "--replace-damaged"}); err != nil {
		t.Fatal(err)
	}
	release, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	err = runOn(t, dsn, &cli.Restore)
	release()
	if err == nil || !strings.Contains(err.Error(), "stop it before restore") {
		t.Fatalf("restore under a running server: err = %v", err)
	}
	if got, _ := os.ReadFile(dsn); string(got) != junk {
		t.Fatal("a refused restore changed the database")
	}

	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, dsn)
	var logs strings.Builder
	if err := cli.Restore.Run(zerolog.New(&logs)); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(dsn + ".pre-restore-*")
	if len(kept) != 1 || !strings.Contains(logs.String(), kept[0]) {
		t.Fatalf("moved files = %v, log = %s", kept, logs.String())
	}
	if got, _ := os.ReadFile(kept[0]); string(got) != junk {
		t.Fatalf("moved %d bytes, want the old file", len(got))
	}
	if got := boardSubjects(t, dsn); len(got) != 1 || got[0] != "good" {
		t.Fatalf("restored cards = %v", got)
	}

	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, "postgres://cardout@127.0.0.1:1/cardout")
	if err := cli.Restore.Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "pg_restore") {
		t.Fatalf("restore on postgres: err = %v", err)
	}
}

func TestSnapshotCommand(t *testing.T) {
	dsn := useSQLite(t)
	if err := runOn(t, dsn, &SnapshotCmd{Dir: "snapshots", Keep: 2}); err != nil {
		t.Fatalf("snapshot without a database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dsn), "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("snapshot dir made without a database: %v", err)
	}
	seedBoard(t, dsn, "snap")
	for range 3 {
		if err := runOn(t, dsn, &SnapshotCmd{Dir: "snapshots", Keep: 2}); err != nil {
			t.Fatal(err)
		}
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(dsn), "snapshots", "cardout-*.db"))
	if len(left) != 2 {
		t.Fatalf("snapshots kept = %v, want 2", left)
	}
}

func TestBackupCommandsRefusePostgres(t *testing.T) {
	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, "postgres://cardout@127.0.0.1:1/cardout")
	err := (&BackupCmd{File: filepath.Join(t.TempDir(), "b.db")}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "pg_dump") {
		t.Fatalf("backup on postgres: err = %v", err)
	}
	const secretDSN = "postgres://cardout:hunter2secret@127.0.0.1:1/cardout"
	t.Setenv(dbDSNEnv, secretDSN)
	var logs strings.Builder
	piped := (&BackupCmd{File: "-"}).Run(zerolog.New(&logs))
	if piped == nil || piped.Error() != err.Error() {
		t.Fatalf("backup to stdout on postgres: err = %v, want %v", piped, err)
	}
	if said := piped.Error() + logs.String(); strings.Contains(said, "hunter2secret") || strings.Contains(said, "127.0.0.1:1") {
		t.Fatalf("backup to stdout on postgres leaks the DSN: %s", said)
	}
	if left, _ := filepath.Glob("postgres:*"); len(left) != 0 {
		t.Fatalf("staging left for a postgres DSN: %v", left)
	}
	t.Setenv(dbDSNEnv, "postgres://cardout@127.0.0.1:1/cardout")
	err = (&RestoreCmd{File: filepath.Join(t.TempDir(), "b.db")}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "pg_restore") {
		t.Fatalf("restore on postgres: err = %v", err)
	}
	t.Setenv(dbDSNEnv, "postgres://cardout@127.0.0.1:1/cardout")
	err = (&SnapshotCmd{Dir: t.TempDir(), Keep: 1}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "pg_dump") {
		t.Fatalf("snapshot on postgres: err = %v", err)
	}
}
