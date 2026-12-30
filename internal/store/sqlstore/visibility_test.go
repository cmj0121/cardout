package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// wantVisibility checks the visibility in force, where it comes from and whether the public pages
// list repo.
func wantVisibility(t *testing.T, s *SQL, repo, want, source string) {
	t.Helper()
	ctx := context.Background()
	r, err := s.GetRules(ctx, repo)
	if err != nil || r.Visibility != want {
		t.Fatalf("visibility = %q, %v; want %q", r.Visibility, err, want)
	}
	sources, _, err := s.RulesSources(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := sources[visibilityKey]; got != source {
		t.Fatalf("source = %q, want %q", got, source)
	}
	repos, err := s.PublicRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if listed := slices.ContainsFunc(repos, func(r core.Repo) bool { return r.Hash == repo }); listed != (want == "public") {
		t.Fatalf("listed as public = %v, want visibility %s", listed, want)
	}
}

// TestLosingTheFileMakesTheRepoPrivate: once the default branch's file no longer asks for public, or
// is gone, nothing an agent sent keeps the repository public: neither the home defaults nor the
// rules_yaml that stood in for the file while it could not be read. The agent's other rules stay.
func TestLosingTheFileMakesTheRepoPrivate(t *testing.T) {
	ctx := context.Background()
	public := []byte("version: 1\nseo:\n  visibility: public\n")
	sync := func(t *testing.T, s *SQL, text []byte, source string, by core.Actor) {
		t.Helper()
		if _, _, err := s.SyncRules(ctx, repoA, text, source, by); err != nil {
			t.Fatal(err)
		}
	}
	defaults := func(t *testing.T, s *SQL, text []byte) {
		t.Helper()
		if _, _, err := s.SyncDefaults(ctx, repoA, text, agentA); err != nil {
			t.Fatal(err)
		}
	}
	fromAgent := append(slices.Clone(public), "github:\n  issue_sync: all\nverify:\n  - from agent\n"...)
	for name, tc := range map[string]struct {
		agent  bool   // rules_yaml stood in for the file before it was lost
		file   []byte // what the next read of the default branch finds
		verify []string
	}{
		"home defaults, key removed":  {false, []byte("version: 1\n"), []string{}},
		"home defaults, file deleted": {false, nil, []string{}},
		"rules_yaml, key removed":     {true, []byte("version: 1\n"), []string{}},
		"rules_yaml, file deleted":    {true, nil, []string{"from agent"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			file := append(slices.Clone(public), "github:\n  issue_sync: all\n"...)
			sync(t, s, file, core.SourceRemote, core.System)
			defaults(t, s, public)
			if tc.agent {
				sync(t, s, fromAgent, core.SourceAgent, agentA)
			}
			wantVisibility(t, s, repoA, "public", core.FromRepo)

			audits := len(auditOf(t, s, core.DefaultWorkspace))
			for range 2 { // the second read finds nothing to lower
				sync(t, s, tc.file, core.SourceRemote, core.System)
				wantVisibility(t, s, repoA, "private", core.FromBuiltIn)
				wantMode(t, s, repoA, "linked")
			}
			if r, err := s.GetRules(ctx, repoA); err != nil || !slices.Equal(r.Verify, tc.verify) {
				t.Fatalf("verify = %v, %v; want %v", r.Verify, err, tc.verify)
			}
			after := auditOf(t, s, core.DefaultWorkspace)
			if len(after) != audits+2 {
				t.Fatalf("audit rows %d -> %d, want a rules.change and a repo.visibility more", audits, len(after))
			}
			added := after[audits:]
			change := added[slices.IndexFunc(added, func(e core.AuditEntry) bool { return e.Action == core.AuditRepoVisibility })]
			if d := detail(t, change); d["from"] != "public" || d["to"] != "private" || change.Actor.Name != core.System.Name {
				t.Fatalf("audit = %+v", change)
			}

			// neither text an agent sends makes it public again, but the file does
			for _, text := range [][]byte{public, append(slices.Clone(public), "verify:\n  - home\n"...)} {
				defaults(t, s, text)
				wantVisibility(t, s, repoA, "private", core.FromBuiltIn)
			}
			sync(t, s, fromAgent, core.SourceAgent, agentA)
			wantVisibility(t, s, repoA, "private", core.FromBuiltIn)
			sync(t, s, public, core.SourceRemote, core.System)
			wantVisibility(t, s, repoA, "public", core.FromRepo)
		})
	}
}

// TestLosingTheFileLowersOnlyVisibility: a repository that is public but files no issues keeps its
// issue sync mode when the file is gone.
func TestLosingTheFileLowersOnlyVisibility(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	text := []byte("version: 1\nseo:\n  visibility: public\ngithub:\n  issue_sync: \"off\"\n")
	for _, step := range []struct {
		text   []byte
		source string
	}{{text, core.SourceRemote}, {text, core.SourceAgent}, {nil, core.SourceRemote}} {
		if _, _, err := s.SyncRules(ctx, repoA, step.text, step.source, agentA); err != nil {
			t.Fatal(err)
		}
		wantMode(t, s, repoA, "off")
	}
	wantVisibility(t, s, repoA, "private", core.FromBuiltIn)
	sources, _, err := s.RulesSources(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if got := sources[issueSyncKey]; got != core.FromRepo {
		t.Fatalf("source of the mode = %q, want %q", got, core.FromRepo)
	}
}
