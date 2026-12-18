package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

var boss = core.Actor{Kind: "human", Name: "boss"}

// decisions returns the review actions of workspace's audit log, 0 for the server-wide one, oldest first.
func decisions(t *testing.T, s *SQL, workspace int64) []core.AuditEntry {
	t.Helper()
	return slices.DeleteFunc(auditOf(t, s, workspace), func(e core.AuditEntry) bool {
		return e.Action != core.AuditRepoApprove && e.Action != core.AuditRepoReject
	})
}

// pendingRepo adds a repository at url to workspace that waits for its review.
func pendingRepo(t *testing.T, s *SQL, workspace int64, url string) core.Repo {
	t.Helper()
	r, err := s.CreateRepo(context.Background(), core.NewRepo{URL: url, Workspace: workspace, Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestDecideRepo: every step between the states, who and when it records, and one audit row in each
// log for a step that changes the state and none for one that does not or is refused.
func TestDecideRepo(t *testing.T) {
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	s := openFixed(t, &now)
	s.single = false
	acme := addWorkspace(t, s, "acme")
	const url = "https://github.com/o/wait"
	// scoped to another workspace, which must not hide the repository
	ctx := store.InWorkspace(context.Background(), core.DefaultWorkspace)
	for _, tc := range []struct {
		name    string
		steps   []bool // approve
		review  string
		refused bool // the last step
		rows    []string
	}{
		{"approve", []bool{true}, core.ReviewApproved, false, []string{core.AuditRepoApprove}},
		{"reject", []bool{false}, core.ReviewRejected, false, []string{core.AuditRepoReject}},
		{"approve twice", []bool{true, true}, core.ReviewApproved, false, []string{core.AuditRepoApprove}},
		{"reject twice", []bool{false, false}, core.ReviewRejected, false, []string{core.AuditRepoReject}},
		{"reject then approve", []bool{false, true}, core.ReviewApproved, false, []string{core.AuditRepoReject, core.AuditRepoApprove}},
		{"approve then reject", []bool{true, false}, core.ReviewApproved, true, []string{core.AuditRepoApprove}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, server := len(decisions(t, s, acme)), len(decisions(t, s, 0))
			r := pendingRepo(t, s, acme, url)
			var decided string // when the last change was made
			for i, approve := range tc.steps {
				now = now.Add(time.Minute)
				by := boss
				if i > 0 {
					by.Name = "second"
				}
				got, changed, err := s.DecideRepo(ctx, r.Hash, url, approve, by)
				if want := i < len(tc.rows); changed != want {
					t.Errorf("step %d changed = %v, want %v", i, changed, want)
				}
				if tc.refused && i == len(tc.steps)-1 {
					wantCode(t, err, core.Conflict)
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if i < len(tc.rows) {
					decided = now.Format(core.TimeLayout)
					if core.Deref(got.ReviewedBy) != by.Name {
						t.Errorf("step %d decided by %q", i, core.Deref(got.ReviewedBy))
					}
				}
				listed, _, err := s.AdminRepos(ctx, core.AdminQuery{Workspace: "acme"})
				if err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0], got) {
					t.Errorf("step %d answered %+v, listed %+v, %v", i, got, listed, err)
				}
			}
			if got := reviewOf(t, s, r.Hash); got.Review != tc.review || core.Deref(got.ReviewedAt) != decided {
				t.Errorf("review = %+v, want %s at %s", got, tc.review, decided)
			}
			own, all := decisions(t, s, acme)[before:], decisions(t, s, 0)[server:]
			if !slices.Equal(actions(own), tc.rows) || !slices.Equal(actions(all), tc.rows) {
				t.Fatalf("audit = %q, server-wide %q, want %q", actions(own), actions(all), tc.rows)
			}
			for i, e := range own {
				d := detail(t, e)
				if d["repo"] != r.Hash || d["url"] != url || d["workspace"] != "acme" || string(all[i].Detail) != string(e.Detail) || all[i].Actor != e.Actor {
					t.Errorf("row = %+v %s", e.Actor, e.Detail)
				}
			}
			if own[0].Actor != boss {
				t.Errorf("actor = %+v", own[0].Actor)
			}
			if err := s.DeleteRepo(context.Background(), r.Hash, human); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestDecideRepoRefused: without a URL, for another one, for a repository that has none or does
// not exist, nothing is decided and nothing is logged.
func TestDecideRepoRefused(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	const url = "https://github.com/o/wait"
	r := pendingRepo(t, s, core.DefaultWorkspace, url)
	legacyRepo(t, s, repoA)
	if _, err := s.db.Exec(s.q("UPDATE repos SET review = 'pending' WHERE hash = ?"), repoA); err != nil {
		t.Fatal(err)
	}
	for _, approve := range []bool{true, false} {
		for _, tc := range []struct {
			hash, url string
			code      core.Code
		}{
			{r.Hash, "", core.Invalid}, {r.Hash, "https://github.com/o/other", core.Conflict}, {r.Hash, url + "/", core.Conflict},
			{repoA, "", core.Invalid}, {repoA, url, core.Conflict}, {repoB, url, core.NotFound},
			// not hashes: the names of other locks, and text PostgreSQL refuses
			{workspacesLock, url, core.NotFound}, {reposLock, url, core.NotFound}, {"\xff", url, core.NotFound}, {"", url, core.NotFound},
		} {
			got, changed, err := s.DecideRepo(ctx, tc.hash, tc.url, approve, boss)
			if core.CodeOf(err) != tc.code || changed || !reflect.DeepEqual(got, core.AdminRepo{}) {
				t.Errorf("%s at %q, approve %v = %+v, %v; want %s", tc.hash, tc.url, approve, got, err, tc.code)
			}
		}
	}
	for _, hash := range []string{r.Hash, repoA} {
		if got := reviewOf(t, s, hash); got.Review != core.ReviewPending || got.ReviewedBy != nil {
			t.Errorf("review of %s = %+v", hash, got)
		}
	}
	if rows := append(decisions(t, s, core.DefaultWorkspace), decisions(t, s, 0)...); len(rows) != 0 {
		t.Errorf("refused decisions were audited: %+v", rows)
	}
}

// TestDecideRepoAfterImport: an import that swaps the URL behind a repository's hash, after the
// admin saw the old one, leaves their decision a conflict.
func TestDecideRepoAfterImport(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	const seen, swapped = "https://github.com/o/seen", "https://github.com/o/swapped"
	r := pendingRepo(t, s, core.DefaultWorkspace, seen)
	file, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	board := strings.ReplaceAll(boardJSON(t, file), seen, swapped)
	if _, err := s.ImportWorkspace(ctx, core.DefaultWorkspace, strings.NewReader(board),
		core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "default"}); err != nil {
		t.Fatal(err)
	}
	// whatever state the import leaves it in
	if _, err := s.db.Exec(s.q("UPDATE repos SET review = 'pending' WHERE hash = ?"), r.Hash); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.DecideRepo(ctx, r.Hash, seen, true, boss)
	wantCode(t, err, core.Conflict)
	if got := reviewOf(t, s, r.Hash); got.Review != core.ReviewPending {
		t.Fatalf("review = %+v", got)
	}
	if _, _, err := s.DecideRepo(ctx, r.Hash, swapped, true, boss); err != nil {
		t.Fatal(err)
	}
}

// TestDecideRepoAtOnce: of admins who decide at once, the same decision is recorded once, and an
// approval is the result whichever way round it and a rejection land.
func TestDecideRepoAtOnce(t *testing.T) {
	s := open(t)
	const url = "https://github.com/o/wait"
	for _, opposed := range []bool{false, true} {
		r := pendingRepo(t, s, core.DefaultWorkspace, url)
		before := len(decisions(t, s, 0))
		errs := make([]error, 8)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() {
				_, _, errs[i] = s.DecideRepo(context.Background(), r.Hash, url, !opposed || i%2 == 0, boss)
			})
		}
		wg.Wait()
		for i, err := range errs {
			if rejects := opposed && i%2 == 1; err != nil && (!rejects || core.CodeOf(err) != core.Conflict) {
				t.Errorf("opposed %v, decision %d = %v", opposed, i, err)
			}
		}
		rows := actions(decisions(t, s, 0)[before:])
		want := []string{core.AuditRepoApprove}
		if opposed && len(rows) == 2 { // a rejection landed first
			want = []string{core.AuditRepoReject, core.AuditRepoApprove}
		}
		if got := reviewOf(t, s, r.Hash); got.Review != core.ReviewApproved || !slices.Equal(rows, want) {
			t.Errorf("opposed %v: review = %+v, audit = %q", opposed, got, rows)
		}
		if err := s.DeleteRepo(context.Background(), r.Hash, human); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDecideRepoReadOnly: a read-only workspace's repositories are still reviewed.
func TestDecideRepoReadOnly(t *testing.T) {
	s, clock := fixtureClock(t)
	const url = "https://github.com/o/wait"
	r := pendingRepo(t, s, core.DefaultWorkspace, url)
	overDefault(t, s)
	clock.advance(core.DefaultGraceDays*24*time.Hour + time.Minute)
	if _, err := s.SettleWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantState(t, s, core.DefaultWorkspace, core.StateReadOnly)
	got, _, err := s.DecideRepo(store.InWorkspace(context.Background(), core.DefaultWorkspace), r.Hash, url, true, boss)
	if err != nil || got.Review != core.ReviewApproved {
		t.Fatalf("DecideRepo = %+v, %v", got, err)
	}
}

// TestAdminReposReview: the list is filtered by the state, and the overview counts the pending ones.
func TestAdminReposReview(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	want := map[string]string{}
	for _, review := range []string{core.ReviewPending, core.ReviewApproved, core.ReviewRejected} {
		url := "https://github.com/o/" + review
		r := pendingRepo(t, s, core.DefaultWorkspace, url)
		if review != core.ReviewPending {
			if _, _, err := s.DecideRepo(ctx, r.Hash, url, review == core.ReviewApproved, boss); err != nil {
				t.Fatal(err)
			}
		}
		want[review] = r.Hash
	}
	for review, hash := range want {
		repos, total, err := s.AdminRepos(ctx, core.AdminQuery{Review: review})
		if err != nil || total != 1 || len(repos) != 1 || repos[0].Hash != hash || repos[0].Review != review {
			t.Errorf("%s = %+v of %d, %v", review, repos, total, err)
		}
	}
	if o, err := s.AdminOverview(ctx); err != nil || o.PendingRepos != 1 || o.Repos.Total != 3 {
		t.Errorf("overview = %+v, %v", o, err)
	}
}

// TestDecideRepoRowSecurity: on PostgreSQL, as a role the row-level security policies bind, an admin
// whose request is scoped to acme still lists, counts and decides on another workspace's
// repository, and writes both audit rows.
func TestDecideRepoRowSecurity(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	s := shared(t)
	ctx := context.Background()
	acme := addWorkspace(t, s, "acme")
	const url = "https://github.com/o/wait"
	r := pendingRepo(t, s, core.DefaultWorkspace, url)
	if on, err := s.RowSecurity(ctx); err != nil {
		t.Fatal(err)
	} else if !on {
		// one connection, which the role then stays set on
		s.db.SetMaxOpenConns(1)
		b := make([]byte, 4)
		rand.Read(b)
		role := "cardout_rls_" + hex.EncodeToString(b)
		var schema string
		if err := s.db.QueryRow("SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, q := range []string{"RESET ROLE", "DROP OWNED BY " + role, "DROP ROLE " + role} {
				if _, err := s.db.Exec(q); err != nil {
					t.Errorf("%s: %v", q, err)
				}
			}
		})
		for _, q := range []string{
			"CREATE ROLE " + role + " NOLOGIN",
			"GRANT USAGE ON SCHEMA " + schema + " TO " + role,
			"GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA " + schema + " TO " + role,
			"SET ROLE " + role,
		} {
			if _, err := s.db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	if on, err := s.RowSecurity(ctx); err != nil || !on {
		t.Fatalf("row security = %v, %v; the test needs a role it binds", on, err)
	}

	in := store.InWorkspace(ctx, acme)
	// the policies hide the repository from a read that keeps acme's scope
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	err = s.scope(in, tx)
	if err == nil {
		err = tx.QueryRow(s.q("SELECT COUNT(*) FROM repos WHERE hash = ?"), r.Hash).Scan(&seen)
	}
	rollback(tx)
	if err != nil || seen != 0 {
		t.Fatalf("scoped to acme, %d rows, %v; want the repository hidden", seen, err)
	}

	if o, err := s.AdminOverview(in); err != nil || o.PendingRepos != 1 {
		t.Fatalf("overview = %+v, %v", o, err)
	}
	if repos, total, err := s.AdminRepos(in, core.AdminQuery{Review: core.ReviewPending}); err != nil || total != 1 || repos[0].Hash != r.Hash {
		t.Fatalf("pending = %+v of %d, %v", repos, total, err)
	}
	if got, _, err := s.DecideRepo(in, r.Hash, url, true, boss); err != nil || got.Review != core.ReviewApproved {
		t.Fatalf("DecideRepo = %+v, %v", got, err)
	}
	for _, ws := range []int64{core.DefaultWorkspace, 0} {
		if rows := decisions(t, s, ws); len(rows) != 1 {
			t.Errorf("audit of workspace %d = %+v", ws, rows)
		}
	}
}

// TestDecideRepoWaitsForImport: a decision takes reposLock before the repository's own lock, so one
// made while an import deletes and re-inserts the repository under its hash waits, then reads
// what the import left: another URL is a conflict, and the same one is decided, not lost.
func TestDecideRepoWaitsForImport(t *testing.T) {
	if backend != "postgres" {
		t.Skip("SQLite has one writer")
	}
	s := open(t)
	ctx := context.Background()
	const seen, swapped = "https://github.com/o/seen", "https://github.com/o/swapped"
	for _, tc := range []struct {
		url    string // the repository's once the import is done
		code   core.Code
		review string
	}{{swapped, core.Conflict, core.ReviewPending}, {seen, "", core.ReviewApproved}} {
		r := pendingRepo(t, s, core.DefaultWorkspace, seen)
		done := make(chan error, 1)
		// the first lock an import takes; the repository's own, which it takes next, is left free here
		// so that only this one can hold the decision up
		err := s.write(ctx, reposLock, func(tx *sql.Tx) error {
			if err := s.deleteRepo(ctx, tx, r.Hash); err != nil {
				return err
			}
			// as cardout import leaves one: closed, with nobody who asked
			if _, err := tx.ExecContext(ctx, s.q("INSERT INTO repos (hash, name, url, review) VALUES (?, 'again', ?, 'pending')"), r.Hash, tc.url); err != nil {
				return err
			}
			go func() {
				_, _, err := s.DecideRepo(ctx, r.Hash, seen, true, boss)
				done <- err
			}()
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				var waits bool
				if err := tx.QueryRowContext(ctx, s.q("SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted "+
					"AND (classid::bigint << 32 | objid::bigint) = hashtextextended(?, 0))"), reposLock).Scan(&waits); err != nil {
					return err
				}
				if waits {
					break
				}
				if time.Now().After(deadline) {
					t.Error("the decision does not wait for reposLock")
					return nil
				}
			}
			var free bool
			if err := tx.QueryRowContext(ctx, s.q("SELECT pg_try_advisory_xact_lock(hashtextextended(?, 0))"), r.Hash).Scan(&free); err != nil {
				return err
			}
			if !free {
				t.Error("the decision holds the repository's lock while it waits for reposLock")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; core.CodeOf(err) != tc.code && (err != nil || tc.code != "") {
			t.Errorf("decision on %s after the import left %s = %v, want %q", seen, tc.url, err, tc.code)
		}
		if got := reviewOf(t, s, r.Hash); got.Review != tc.review || got.ReviewRequestedBy != nil {
			t.Errorf("review = %+v, want %s", got, tc.review)
		}
		if err := s.DeleteRepo(ctx, r.Hash, human); err != nil {
			t.Fatal(err)
		}
	}
}
