package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestWritesGoThroughWrite fails when store code writes or opens a transaction on s.db
// anywhere but in writeTx() (behind write() and writeAlways()) and read().
func TestWritesGoThroughWrite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	direct := map[string]bool{"Exec": true, "ExecContext": true, "Begin": true, "BeginTx": true}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			allowed := fn.Recv != nil && (fn.Name.Name == "writeTx" || fn.Name.Name == "read")
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !direct[sel.Sel.Name] {
					return true
				}
				if db, ok := sel.X.(*ast.SelectorExpr); ok && db.Sel.Name == "db" && !(allowed && strings.HasPrefix(sel.Sel.Name, "Begin")) {
					t.Errorf("%s: %s calls db.%s outside writeTx()/read()", fset.Position(call.Pos()), fn.Name.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}

// writeAlwaysCallers are the only store functions that may write past a read-only workspace;
// see readonly.go.
var writeAlwaysCallers = map[string]bool{
	"DeleteRepo": true, "RemoveMember": true, "RevokeAgentToken": true, "DeleteWorkspace": true,
	"SetPlan": true, "AssignPlan": true, "SettleWorkspaces": true, "touchToken": true,
	"ExportWorkspace": true, "ImportWorkspace": true, "DecideRepo": true,
}

// TestWriteAlwaysCallers fails when a store function other than writeAlwaysCallers skips the
// read-only check, or one of them no longer does.
func TestWriteAlwaysCallers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "writeAlways" {
					return true
				}
				seen[fn.Name.Name] = true
				if !writeAlwaysCallers[fn.Name.Name] {
					t.Errorf("%s: %s skips the read-only check (writeAlways)", fset.Position(call.Pos()), fn.Name.Name)
				}
				return true
			})
		}
	}
	for name := range writeAlwaysCallers {
		if !seen[name] {
			t.Errorf("%s no longer calls writeAlways", name)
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

func TestCardLock(t *testing.T) {
	cases := map[string]string{
		"CO-0000000A-12": "0000000A",
		"CO-0000000A-":   "0000000A",
		"CO-bad-1":       "CO-bad-1",
		"0000000A-1":     "0000000A-1",
		"":               "",
	}
	for key, want := range cases {
		if got := cardLock(key); got != want {
			t.Errorf("cardLock(%q) = %q, want %q", key, got, want)
		}
	}
}

// pgCode gives the PostgreSQL errors a client can act on their code; any other error passes through.
func TestPGCode(t *testing.T) {
	unique := &pgconn.PgError{Code: "23505", TableName: "repos"}
	err := pgCode(fmt.Errorf("insert: %w", unique))
	wantCode(t, err, core.Conflict)
	if want := "the change conflicts with an existing repos"; err.Error() != want {
		t.Errorf("unique violation = %q, want %q", err, want)
	}
	err = pgCode(&pgconn.PgError{Code: "55P03"})
	wantCode(t, err, core.Busy)
	if want := "the repository is busy, try again later"; err.Error() != want {
		t.Errorf("lock timeout = %q, want %q", err, want)
	}
	other := &pgconn.PgError{Code: "42P01", Message: "no such table"}
	if got := pgCode(other); got != error(other) {
		t.Errorf("another PostgreSQL error = %v, want it unchanged", got)
	}
	plain := errors.New("boom")
	if got := pgCode(plain); got != plain {
		t.Errorf("a plain error = %v, want it unchanged", got)
	}
	if got := pgCode(nil); got != nil {
		t.Errorf("pgCode(nil) = %v", got)
	}
}
