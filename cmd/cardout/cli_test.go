package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// useSQLite points the database settings at a fresh SQLite file and returns its path.
func useSQLite(t *testing.T) string {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cardout.db")
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, dsn)
	return dsn
}

// holdLeader takes the leader lock of dsn until the test ends.
func holdLeader(t *testing.T, dsn string) {
	t.Helper()
	release, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

// swapFile replaces *std with a temp file holding input for the test, and returns that file.
func swapFile(t *testing.T, std **os.File, input string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "std")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	old := *std
	*std = f
	t.Cleanup(func() {
		*std = old
		f.Close()
	})
	return f
}

func TestBoardCommandsRejectUnknownDriver(t *testing.T) {
	cmds := map[string]interface{ Run(zerolog.Logger) error }{
		"export":  &ExportCmd{File: "-"},
		"import":  &ImportCmd{File: "-", OnConflict: core.OnConflictRefuse},
		"down-to": &MigrateDownToCmd{Version: 1},
		"version": &MigrateVersionCmd{},
	}
	for name, cmd := range cmds {
		t.Setenv(dbDriverEnv, "mysql")
		t.Setenv(dbDSNEnv, "x")
		if err := cmd.Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("%s with driver mysql: err = %v", name, err)
		}
	}
}

func TestExportToStdout(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), useSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := swapFile(t, &os.Stdout, "")
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	board, err := core.ReadBoard(out)
	if err != nil {
		t.Fatalf("stdout is not a board file: %v", err)
	}
	if len(board.Repositories) != 0 {
		t.Fatalf("empty database exported %d repositories", len(board.Repositories))
	}
}

func TestExportErrors(t *testing.T) {
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "open sqlite database") {
		t.Fatalf("export from an unopenable database: err = %v", err)
	}

	st, err := sqlstore.OpenSQLite(context.Background(), useSQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	path := filepath.Join(t.TempDir(), "missing", "board.json")
	if err := (&ExportCmd{File: path}).Run(zerolog.Nop()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export into a missing directory: err = %v", err)
	}
}

// TestExportDoesNotMigrate: export refuses a database whose schema is not this binary's,
// or that has none, and leaves its schema as it found it.
func TestExportDoesNotMigrate(t *testing.T) {
	ctx := context.Background()
	dsn := useSQLite(t)
	if err := (&ExportCmd{File: "-"}).Run(zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "no CardOut schema") {
		t.Fatalf("export from a fresh database: err = %v", err)
	}
	if _, err := os.Stat(dsn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused export left a file at %s: %v", dsn, err)
	}

	cfg := sqlstore.Config{Driver: "sqlite", DSN: dsn}
	st, err := sqlstore.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := st.SchemaVersion(ctx)
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	older, err := sqlstore.MigrateDownTo(ctx, cfg, 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(dbDSNEnv, dsn)
	err = (&ExportCmd{File: "-"}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("schema is at version %d and this binary expects %d", older, latest)) {
		t.Fatalf("export from an older schema: err = %v", err)
	}
	st, err = sqlstore.Open(ctx, cfg, sqlstore.WithoutMigrate())
	if err == nil {
		st.Close()
		t.Fatal("the refused export migrated the schema")
	}
}

func TestImportFromStdin(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cli/stdin", Name: "stdin"}); err != nil {
		t.Fatal(err)
	}
	board, err := st.ExportBoard(context.Background())
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	if err := core.WriteBoard(&text, board); err != nil {
		t.Fatal(err)
	}

	dst := useSQLite(t)
	swapFile(t, &os.Stdin, text.String())
	if err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	st, err = sqlstore.OpenSQLite(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ExportBoard(context.Background())
	if err != nil || len(got.Repositories) != 1 || got.Repositories[0].Name != "stdin" {
		t.Fatalf("imported board = %+v, %v", got.Repositories, err)
	}
}

func TestImportRefusesUnknownWorkspace(t *testing.T) {
	useSQLite(t)
	swapFile(t, &os.Stdin, `{"format":"cardout-board","version":3,"exportedAt":"2026-06-01T00:00:00.000Z","repositories":[
		{"hash":"00ABCDEF","workspace":"acme","name":"x","nextId":1,"url":null,"defaultBranch":null,"readStatus":"unknown",
		"lastReadError":null,"lastReadAt":null,"rulesHash":null,"cursorAt":null,"lastCheckAt":null,"rules":null,"cards":[]}]}`)
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "unknown workspace acme; create it first") {
		t.Fatalf("import into a missing workspace: err = %v", err)
	}
}

func TestImportErrors(t *testing.T) {
	useSQLite(t)
	swapFile(t, &os.Stdin, "{not json")
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if err == nil || !strings.HasPrefix(err.Error(), "import: ") || core.CodeOf(err) != core.Invalid {
		t.Fatalf("import of bad JSON from stdin: err = %v", err)
	}

	missing := filepath.Join(t.TempDir(), "none.json")
	if err := (&ImportCmd{File: missing, OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("import of a missing file: err = %v", err)
	}

	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&ImportCmd{File: missing, OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop()); err == nil || strings.Contains(err.Error(), "server holds") {
		t.Fatalf("import with an unlockable database: err = %v", err)
	}
}

func TestImportRefusedWhileServerHoldsLock(t *testing.T) {
	holdLeader(t, useSQLite(t))
	err := (&ImportCmd{File: "-", OnConflict: core.OnConflictRefuse}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "stop it before import") {
		t.Fatalf("import under a held lock: err = %v", err)
	}
}

// TestMigrateVersion: make up reads the schema version from stdout before a switch, while the
// running server holds the leader lock.
func TestMigrateVersion(t *testing.T) {
	dsn := useSQLite(t)
	read := func() string {
		t.Helper()
		out := swapFile(t, &os.Stdout, "")
		if err := (&MigrateVersionCmd{}).Run(zerolog.Nop()); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(); got != "0\n" {
		t.Fatalf("no database: stdout %q, want 0", got)
	}
	st, err := sqlstore.OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := st.SchemaVersion(context.Background())
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	holdLeader(t, dsn)
	t.Setenv(dbDSNEnv, dsn)
	if got, want := read(), fmt.Sprintf("%d\n", latest); got != want {
		t.Fatalf("stdout %q, want %q", got, want)
	}
}

func TestMigrateDownToErrors(t *testing.T) {
	dsn := useSQLite(t)
	st, err := sqlstore.OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	t.Setenv(dbDSNEnv, dsn)
	err = (&MigrateDownToCmd{Version: 0}).Run(zerolog.Nop())
	if core.CodeOf(err) != core.Invalid {
		t.Fatalf("down-to 0: err = %v", err)
	}

	holdLeader(t, dsn)
	t.Setenv(dbDSNEnv, dsn)
	err = (&MigrateDownToCmd{Version: 1}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "stop it before migrate down-to") {
		t.Fatalf("down-to under a held lock: err = %v", err)
	}

	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "missing", "cardout.db"))
	if err := (&MigrateDownToCmd{Version: 1}).Run(zerolog.Nop()); err == nil || strings.Contains(err.Error(), "server holds") {
		t.Fatalf("down-to with an unlockable database: err = %v", err)
	}
}

func TestDBFlagHintKeepsOtherErrors(t *testing.T) {
	if err := dbFlagHint(nil); err != nil {
		t.Fatalf("dbFlagHint(nil) = %v", err)
	}
	other := errors.New("unknown flag --dbx")
	if err := dbFlagHint(other); err != other {
		t.Fatalf("dbFlagHint(%v) = %v, want it unchanged", other, err)
	}
}

func TestIsTTY(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	if isTTY(f) {
		t.Fatal("a regular file is a TTY")
	}
	f.Close()
	if isTTY(f) {
		t.Fatal("a closed file is a TTY")
	}
}

func TestStandbyListenInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if s, err := listenStandby(ln.Addr().String(), nil, zerolog.Nop()); err == nil {
		s.shutdown()
		t.Fatal("standby bound an address already in use")
	}
}

func TestStandbyProbes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	drain := &reqctx.Drain{}
	s, err := listenStandby(addr, drain, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown()
	base := "http://" + addr

	probe := func(method, path string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}

	if code, _ := probe(http.MethodPost, "/healthz"); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz = %d, want 405", code)
	}
	if code, body := probe(http.MethodHead, "/healthz"); code != http.StatusOK || body != "" {
		t.Fatalf("HEAD /healthz = %d %q, want 200 with no body", code, body)
	}
	s.markReady()
	if code, body := probe(http.MethodGet, "/readyz"); code != http.StatusOK || body != `{"status":"ready"}` {
		t.Fatalf("ready /readyz = %d %s", code, body)
	}
	drain.Start()
	if code, body := probe(http.MethodGet, "/readyz"); code != http.StatusServiceUnavailable || body != `{"status":"draining"}` {
		t.Fatalf("draining /readyz = %d %s", code, body)
	}
}
