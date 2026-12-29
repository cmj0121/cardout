package sqlstore

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func issueSyncYAML(mode string) []byte {
	return []byte("version: 1\ngithub:\n  issue_sync: " + mode + "\n")
}

// setMode puts repo in mode as a read of its default branch does.
func setMode(t *testing.T, s *SQL, repo, mode string) {
	t.Helper()
	if _, _, err := s.SyncRules(context.Background(), repo, issueSyncYAML(mode), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	wantMode(t, s, repo, mode)
}

// wantMode checks the mode in force and that the column equals it.
func wantMode(t *testing.T, s *SQL, repo, mode string) {
	t.Helper()
	r, err := s.GetRules(context.Background(), repo)
	if err != nil || r.IssueSync != mode {
		t.Fatalf("issueSync = %q, %v; want %q", r.IssueSync, err, mode)
	}
	var column string
	if err := s.db.QueryRow(s.q("SELECT issue_sync FROM repo_rules WHERE repo = ?"), repo).Scan(&column); err != nil || column != mode {
		t.Fatalf("issue_sync column = %q, %v; want %q", column, err, mode)
	}
}

// TestAgentCannotRaiseIssueSync: neither text an agent sends turns on filing issues, but it keeps
// one in force and may lower it.
func TestAgentCannotRaiseIssueSync(t *testing.T) {
	ctx := context.Background()
	for route, tc := range map[string]struct {
		send func(s *SQL, mode string) (core.Rules, error)
		from string
	}{
		"rules_yaml": {func(s *SQL, mode string) (core.Rules, error) {
			_, r, err := s.SyncRules(ctx, repoA, issueSyncYAML(mode), core.SourceAgent, agentA)
			return r, err
		}, core.FromRepo},
		"defaults_yaml": {func(s *SQL, mode string) (core.Rules, error) {
			_, r, err := s.SyncDefaults(ctx, repoA, issueSyncYAML(mode), agentA)
			return r, err
		}, core.FromHome},
	} {
		t.Run(route, func(t *testing.T) {
			s := fixture(t)
			send := func(mode, want, source string) {
				t.Helper()
				r, err := tc.send(s, mode)
				if err != nil || r.IssueSync != want {
					t.Fatalf("sending %s = %q, %v; want %q", mode, r.IssueSync, err, want)
				}
				wantMode(t, s, repoA, want)
				sources, _, err := s.RulesSources(ctx, repoA)
				if err != nil {
					t.Fatal(err)
				}
				wantSources(t, sources, map[string]string{"github.issue_sync": source})
			}
			send("all", "linked", core.FromBuiltIn)
			send("off", "off", tc.from)
			send("all", "linked", core.FromBuiltIn)

			setMode(t, s, repoA, "all")
			if route == "defaults_yaml" {
				// The home defaults show only where the repository's file is silent; its rules keep all.
				if _, err := s.db.Exec("UPDATE repo_rules SET text = '', defaults = NULL"); err != nil {
					t.Fatal(err)
				}
			}
			send("all", "all", tc.from)
			send("linked", "linked", tc.from)
			send("all", "linked", core.FromBuiltIn)
		})
	}
}

// TestRemoteReadKeepsHomeDefaultsLowered: a read of a file without the key does not raise what the
// stored home defaults ask for.
func TestRemoteReadKeepsHomeDefaultsLowered(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if _, _, err := s.SyncDefaults(ctx, repoA, issueSyncYAML("all"), agentA); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\n"), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	wantMode(t, s, repoA, "linked")
	setMode(t, s, repoA, "all")
}

// TestImportCannotRaiseIssueSync: a board file's all is stored as linked, its other modes as they
// are, and the next read of the default branch turns all on.
func TestImportCannotRaiseIssueSync(t *testing.T) {
	ctx := context.Background()
	src := fixture(t)
	for mode, want := range map[string]string{"all": "linked", "linked": "linked", "off": "off"} {
		setMode(t, src, repoA, mode)
		board, err := src.ExportBoard(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dst := openConfig(t, testDB(t))
		for range 2 {
			if _, err := dst.ImportBoard(ctx, board, core.OnConflictReplace); err != nil {
				t.Fatal(err)
			}
			wantMode(t, dst, repoA, want)
			setMode(t, dst, repoA, "all")
		}
	}
}

// TestIssueSyncOff: a repository that is off has nothing due, takes no room in the batch, and once
// on again sends only what happens from then on.
func TestIssueSyncOff(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	issues := make([]core.NewIssue, 60)
	for i := range issues {
		issues[i] = newIssue(i+1, "task", fmt.Sprintf("issue %d", i+1))
	}
	out, err := s.ImportIssues(ctx, repoA, issues, human)
	if err != nil || len(out.Imported) != len(issues) {
		t.Fatalf("imported %d, %v", len(out.Imported), err)
	}
	failed, plain := out.Imported[0].Key, out.Imported[1].Key
	if err := s.IssueSyncFailed(ctx, failed, "GitHub is unavailable", clock.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "off")
	if c := getCard(t, s, failed); c.Issue == nil || c.Issue.Sync != nil {
		t.Fatalf("issue once off = %+v, want no failure", c.Issue)
	}
	clock.advance(time.Minute)
	other, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/other"})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.ImportIssues(ctx, other.Hash, []core.NewIssue{newIssue(1, "task", "theirs")}, human)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{theirs.Imported[0].Key}
	if got, _ := dueKeys(t, s); !slices.Equal(got, want) {
		t.Fatalf("due while off = %v, want %v", got, want)
	}

	if _, err := s.Comment(ctx, plain, "while off", human); err != nil {
		t.Fatal(err)
	}
	// A sync under way when the mode changed may still record its failure.
	if err := s.IssueSyncFailed(ctx, plain, "late", clock.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "linked")
	if c := getCard(t, s, plain); c.Issue.Sync != nil {
		t.Fatalf("failure kept after off: %+v", c.Issue.Sync)
	}
	if got, _ := dueKeys(t, s); !slices.Equal(got, want) {
		t.Fatalf("due after off = %v, want nothing replayed", got)
	}
	if _, err := s.Comment(ctx, plain, "on again", human); err != nil {
		t.Fatal(err)
	}
	got, kinds := dueKeys(t, s)
	if !slices.Contains(got, plain) || len(got) != 2 || !slices.Equal(kinds[plain], []string{"comment"}) {
		t.Fatalf("due after a new comment = %v %v", got, kinds)
	}

	// Between linked and all, what is pending stays pending.
	setMode(t, s, repoA, "all")
	setMode(t, s, repoA, "linked")
	if got, _ := dueKeys(t, s); !slices.Contains(got, plain) {
		t.Fatalf("due after all and back = %v", got)
	}
}

// TestIssueSyncOffKeepsCursor: leaving off never moves a cursor back.
func TestIssueSyncOffKeepsCursor(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "one")}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueSynced(ctx, ka(9), 1<<40); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repoA, "off")
	setMode(t, s, repoA, "linked")
	var seq int64
	if err := s.db.QueryRow(s.q("SELECT issue_sync_seq FROM cards WHERE key = ?"), ka(9)).Scan(&seq); err != nil || seq != 1<<40 {
		t.Fatalf("cursor = %d, %v", seq, err)
	}
}

// TestMigrationIssueSyncMode: rules stored before the mode read as linked, in the JSON and the
// column, and version 43 goes down and up again.
func TestMigrationIssueSyncMode(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	addRepo(t, s, repoA, "cmj/cardout")
	setMode(t, s, repoA, "off")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err := MigrateDownTo(ctx, cfg, 42); err != nil || v != 42 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}
	db, _ := providerOn(t, cfg)
	if _, err := db.Exec("SELECT issue_sync FROM repo_rules"); err == nil {
		t.Fatal("issue_sync survived the down migration")
	}
	if _, err := db.Exec(`UPDATE repo_rules SET rules = '{"defaultBranch":"trunk"}'`); err != nil {
		t.Fatal(err)
	}
	wantMode(t, openConfig(t, cfg), repoA, "linked")
}

// TestMigrationKeepsIssueSyncMode: a mode in rules kept through a downgrade is in force again after
// the upgrade, text that only looks like one is not, and malformed rules do not fail the upgrade.
func TestMigrationKeepsIssueSyncMode(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg)
	repos := map[string]string{}
	for _, name := range []string{"off", "all", "literal", "malformed"} {
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/" + name})
		if err != nil {
			t.Fatal(err)
		}
		repos[name] = r.Hash
	}
	if _, err := s.ImportIssues(ctx, repos["off"], []core.NewIssue{newIssue(1, "task", "one")}, human); err != nil {
		t.Fatal(err)
	}
	setMode(t, s, repos["off"], "off")
	setMode(t, s, repos["all"], "all")
	setMode(t, s, repos["malformed"], "linked")
	literal := "version: 1\nverify:\n  - 'echo \"issueSync\":\"off\"'\n  - 'echo \"issueSync\":\"all\"'\n"
	if _, _, err := s.SyncRules(ctx, repos["literal"], []byte(literal), core.SourceRemote, core.System); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE repo_rules SET rules = '{not json' WHERE repo = ?"), repos["malformed"]); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err := MigrateDownTo(ctx, cfg, 42); err != nil || v != 42 {
		t.Fatalf("MigrateDownTo = %d, %v", v, err)
	}

	s = openConfig(t, cfg)
	wantMode(t, s, repos["off"], "off")
	wantMode(t, s, repos["all"], "all")
	wantMode(t, s, repos["literal"], "linked")
	var column string
	if err := s.db.QueryRow(s.q("SELECT issue_sync FROM repo_rules WHERE repo = ?"), repos["malformed"]).Scan(&column); err != nil || column != "linked" {
		t.Fatalf("issue_sync of malformed rules = %q, %v", column, err)
	}
	if got, _ := dueKeys(t, s); len(got) != 0 {
		t.Fatalf("due after the upgrade = %v, want none while off", got)
	}
}
