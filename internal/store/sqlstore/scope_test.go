package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"slices"
	"strconv"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// twoWorkspaces fills the default workspace and acme with a repo each, holding a card with a
// comment, rules and a run report; it returns acme's id and the two repo hashes.
func twoWorkspaces(t *testing.T, s *SQL) (acme int64, def, other string) {
	t.Helper()
	ctx := context.Background()
	acme = addWorkspace(t, s, "acme")
	for i, ws := range []int64{core.DefaultWorkspace, acme} {
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/r" + string(rune('a'+i)), Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "s"}, human)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Comment(ctx, c.Key, "hello", human); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SyncRules(ctx, r.Hash, []byte("version: 1\n"), core.SourceAgent, agentA); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: r.Hash, Reason: "done"}, agentA); err != nil {
			t.Fatal(err)
		}
		if ws == core.DefaultWorkspace {
			def = r.Hash
		} else {
			other = r.Hash
		}
	}
	return acme, def, other
}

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
