package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// TestScopedStoreSeesOneWorkspace: a context scoped to a workspace lists and finds only its
// repos and cards; another workspace's hash and key answer as missing, on both backends.
func TestScopedStoreSeesOneWorkspace(t *testing.T) {
	s := shared(t)
	acme, def, other := twoWorkspaces(t, s)
	ctx := context.Background()
	in := store.InWorkspace(ctx, acme)
	inDefault := store.InWorkspace(ctx, core.DefaultWorkspace)

	hashes := func(ctx context.Context) []string {
		repos, err := s.ListRepos(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range repos {
			out = append(out, r.Hash)
		}
		return out
	}
	if got := hashes(in); !slices.Equal(got, []string{other}) {
		t.Fatalf("acme repos = %v, want %v", got, []string{other})
	}
	if got := hashes(inDefault); !slices.Equal(got, []string{def}) {
		t.Fatalf("default repos = %v, want %v", got, []string{def})
	}
	if got := hashes(ctx); len(got) != 2 {
		t.Fatalf("unscoped repos = %v, want both", got)
	}
	if got, err := s.ListReadable(in); err != nil || len(got) != 1 || got[0].Hash != other {
		t.Fatalf("acme readable = %v, %v", got, err)
	}
	ov, err := s.Overview(in)
	if err != nil || len(ov) != 1 || ov[0].Hash != other {
		t.Fatalf("acme overview = %v, %v", ov, err)
	}

	defKey, otherKey := "CO-"+def+"-1", "CO-"+other+"-1"
	if c, err := s.GetCard(in, otherKey); err != nil || len(c.Activity) == 0 {
		t.Fatalf("own card = %v, %v", c, err)
	}
	_, err = s.GetCard(in, defKey)
	wantCode(t, err, core.NotFound)
	_, err = s.GetCard(inDefault, otherKey)
	wantCode(t, err, core.NotFound)
	_, err = s.Comment(in, defKey, "x", human)
	wantCode(t, err, core.NotFound)
	_, err = s.ListCards(in, core.CardFilter{Repo: def})
	wantCode(t, err, core.NotFound)
	_, err = s.Counts(in, def)
	wantCode(t, err, core.NotFound)
	_, err = s.GetRules(in, def)
	wantCode(t, err, core.NotFound)
	_, err = s.ListRunReports(in, def, 10)
	wantCode(t, err, core.NotFound)
	_, err = s.CreateCard(in, core.NewCard{Repo: def, Type: "task", Subject: "x"}, human)
	wantCode(t, err, core.NotFound)
	_, err = s.RepoToken(in, def)
	wantCode(t, err, core.NotFound)
	// the default workspace keeps its answer for a repo it cannot see: the unknown repository's
	_, err = s.ListCards(inDefault, core.CardFilter{Repo: other})
	wantCode(t, err, core.Invalid)
	if key, err := s.ResolveKey(in, "CO-1", ""); err != nil || key != otherKey {
		t.Fatalf("ResolveKey CO-1 in acme = %q, %v; want %s", key, err, otherKey)
	}
	if got, err := s.ListCards(in, core.CardFilter{Repo: other}); err != nil || len(got) != 1 {
		t.Fatalf("acme cards = %v, %v", got, err)
	}
}

// TestRowSecurityPolicies: on PostgreSQL a transaction that sets app.workspace_id reads only that
// workspace's rows of the six tables, even with no filter at all, and cannot write a row into
// another workspace. The queries run as a role the policies bind: the connection's own, the
// tables' owner, unless it is a superuser, when they run as a plain role made for the test.
func TestRowSecurityPolicies(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	s := shared(t)
	acme, def, other := twoWorkspaces(t, s)
	ctx := context.Background()
	for ws, repo := range map[int64]string{core.DefaultWorkspace: def, acme: other} {
		if _, err := s.AddMember(ctx, ws, core.RoleOwner, core.Member{UserID: alice, Login: "alice", Role: core.RoleMember}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetGrant(ctx, ws, core.Grant{SubjectKind: core.GrantMember, Subject: strconv.FormatInt(alice, 10), Repo: repo, Access: core.AccessRead}); err != nil {
			t.Fatal(err)
		}
	}

	var forced int
	if err := s.db.QueryRow(`SELECT count(*) FROM pg_class WHERE relrowsecurity AND relforcerowsecurity
		AND relnamespace = current_schema()::regnamespace
		AND relname IN ('repos', 'cards', 'activity', 'repo_rules', 'repo_rules_log', 'run_reports', 'repo_grants')`).Scan(&forced); err != nil || forced != 7 {
		t.Fatalf("tables with forced row security = %d, %v; want 7", forced, err)
	}

	on, err := s.RowSecurity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var role string // "" = the connection's own
	if !on {
		b := make([]byte, 4)
		rand.Read(b)
		role = "cardout_rls_" + hex.EncodeToString(b)
		var schema string
		if err := s.db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			"CREATE ROLE " + role + " NOLOGIN",
			"GRANT USAGE ON SCHEMA " + schema + " TO " + role,
			"GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA " + schema + " TO " + role,
		} {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		t.Cleanup(func() {
			_, _ = s.db.Exec("DROP OWNED BY " + role)
			_, _ = s.db.Exec("DROP ROLE " + role)
		})
	}
	asRole := func(tx *sql.Tx) {
		t.Helper()
		if role == "" {
			return
		}
		if _, err := tx.Exec("SET LOCAL ROLE " + role); err != nil {
			t.Fatal(err)
		}
	}

	// count runs query unfiltered as role, scoped to workspace ("" = unscoped).
	count := func(workspace, query string) int {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer rollback(tx)
		asRole(tx)
		if _, err := tx.Exec("SELECT set_config('app.workspace_id', $1, true)", workspace); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := tx.QueryRow(query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	acmeID := strconv.FormatInt(acme, 10)
	for _, tc := range []struct{ table, own string }{
		{"repos", "hash = '" + other + "'"},
		{"cards", "repo = '" + other + "'"},
		{"activity", "card LIKE 'CO-" + other + "-%'"},
		{"repo_rules", "repo = '" + other + "'"},
		{"repo_rules_log", "repo = '" + other + "'"},
		{"run_reports", "repo = '" + other + "'"},
		{"repo_grants", "repo = '" + other + "'"},
	} {
		all := count("", "SELECT count(*) FROM "+tc.table)
		own := count("", "SELECT count(*) FROM "+tc.table+" WHERE "+tc.own)
		if own == 0 || all <= own {
			t.Fatalf("%s: %d rows of %d are acme's; the fixture needs both workspaces", tc.table, own, all)
		}
		if got := count(acmeID, "SELECT count(*) FROM "+tc.table); got != own {
			t.Errorf("%s scoped to acme: %d rows, want acme's %d", tc.table, got, own)
		}
		if got := count("1", "SELECT count(*) FROM "+tc.table+" WHERE NOT ("+tc.own+")"); got != all-own {
			t.Errorf("%s scoped to default: %d rows, want %d", tc.table, got, all-own)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	asRole(tx)
	if _, err := tx.Exec("SELECT set_config('app.workspace_id', $1, true)", acmeID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO repos (hash, name, workspace_id) VALUES ('0000000D', 'x', 1)"); err == nil {
		t.Fatal("a transaction scoped to acme wrote a repo into the default workspace")
	}
}

// TestRowSecurityReported: a SQLite store has no row-level security; on PostgreSQL it is
// enforced unless the connection's role skips it.
func TestRowSecurityReported(t *testing.T) {
	s := openStore(t)
	on, err := s.RowSecurity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if backend == "sqlite" && on {
		t.Fatal("SQLite reported row-level security")
	}
	if backend == "postgres" {
		var bypass bool
		if err := s.db.QueryRow("SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&bypass); err != nil {
			t.Fatal(err)
		}
		if on == bypass {
			t.Fatalf("RowSecurity = %v for a role that bypasses it: %v", on, bypass)
		}
	}
}

// TestMigrationRowSecurity runs migration 17 down and up again on the current backend.
func TestMigrationRowSecurity(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t)
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	policies := func() []string {
		if backend != "postgres" {
			return nil
		}
		return dumpRows(t, db, "SELECT count(*) FROM pg_policies WHERE schemaname = current_schema()")
	}
	if got := policies(); backend == "postgres" && !slices.Equal(got, []string{"[6]"}) {
		t.Fatalf("policies after up = %v", got)
	}
	if _, err := p.DownTo(ctx, 16); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := policies(); backend == "postgres" && !slices.Equal(got, []string{"[0]"}) {
		t.Fatalf("policies after down = %v", got)
	}
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestBypassesRLS: the probe is false on SQLite without opening anything; on PostgreSQL it
// agrees with the store about the test role, is false for a plain role, and migrates nothing.
func TestBypassesRLS(t *testing.T) {
	ctx := context.Background()
	if backend == "sqlite" {
		path := filepath.Join(t.TempDir(), "cardout.db")
		got, err := BypassesRLS(ctx, Config{Driver: "sqlite", DSN: path})
		if err != nil || got {
			t.Fatalf("BypassesRLS on SQLite = %v, %v", got, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the probe touched %s: %v", path, err)
		}
		return
	}
	cfg := testDB(t)
	got, err := BypassesRLS(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sql.Open("pgx", cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var tables int
	if err := admin.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("the probe left %d tables behind: %v", tables, err)
	}
	var bypass bool
	if err := admin.QueryRow(bypassesRLSQuery).Scan(&bypass); err != nil || got != bypass {
		t.Fatalf("BypassesRLS = %v, the role bypasses = %v, %v", got, bypass, err)
	}
	if !bypass {
		return // the test role cannot create another
	}
	b := make([]byte, 4)
	rand.Read(b)
	role, password := "cardout_probe_"+hex.EncodeToString(b), hex.EncodeToString(b)+"pw"
	if _, err := admin.Exec("CREATE ROLE " + role + " LOGIN PASSWORD '" + password + "'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db, err := sql.Open("pgx", os.Getenv(pgDSNEnv))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("DROP ROLE " + role); err != nil {
			t.Errorf("drop role %s: %v", role, err)
		}
	})
	u, err := url.Parse(cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	if got, err := BypassesRLS(ctx, Config{Driver: "postgres", DSN: u.String()}); err != nil || got {
		t.Fatalf("BypassesRLS as a plain role = %v, %v", got, err)
	}
}

// TestBypassesRLSErrors: a DSN that does not parse, a server that is not there and a context
// already cancelled are errors, none of them showing the DSN's password.
func TestBypassesRLSErrors(t *testing.T) {
	const password = "hunter2-probe"
	for name, dsn := range map[string]string{
		"unparseable": "postgres://cardout:" + password + "@127.0.0.1:notaport/cardout",
		"unreachable": "postgres://cardout:" + password + "@127.0.0.1:1/cardout?sslmode=disable&connect_timeout=2",
	} {
		got, err := BypassesRLS(context.Background(), Config{Driver: "postgres", DSN: dsn})
		if err == nil || got {
			t.Fatalf("%s: BypassesRLS = %v, %v, want an error", name, got, err)
		}
		if !strings.Contains(err.Error(), "row-level security check") || strings.Contains(err.Error(), password) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if backend != "postgres" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := BypassesRLS(ctx, testDB(t)); err == nil || got {
		t.Fatalf("BypassesRLS on a cancelled context = %v, %v, want an error", got, err)
	}
}

// TestBypassesRLSDeadline: a server that accepts the connection and then says nothing is given
// up on after probeTimeout, whatever the DSN's own connect_timeout allows.
func TestBypassesRLSDeadline(t *testing.T) {
	old := probeTimeout
	probeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { probeTimeout = old })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				close(held)
				return
			}
			held <- c // kept open and never answered
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		for c := range held {
			c.Close()
		}
	})
	dsn := "postgres://cardout:hunter2-stall@" + ln.Addr().String() + "/cardout?sslmode=disable&connect_timeout=60"
	start := time.Now()
	got, err := BypassesRLS(context.Background(), Config{Driver: "postgres", DSN: dsn})
	if err == nil || got || !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("BypassesRLS on a silent server = %v, %v, want the deadline", got, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("BypassesRLS took %s on a silent server", took)
	}
}
