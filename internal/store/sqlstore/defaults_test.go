package sqlstore

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

const homeDefaults = `version: 1
verify:
  - make test
  - make lint
agents:
  parallel: 5
  language: zh-TW
  skills: [wisdom:code, wisdom:review]
merge_check:
  limit: 7
`

// wantSources checks the listed keys' sources; every other key must be built-in.
func wantSources(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	for _, k := range core.RuleKeys {
		w := want[k]
		if w == "" {
			w = core.FromBuiltIn
		}
		if got[k] != w {
			t.Errorf("source of %s = %q, want %q (all: %v)", k, got[k], w, got)
		}
	}
	if len(got) != len(core.RuleKeys) {
		t.Errorf("sources has %d keys, want %d", len(got), len(core.RuleKeys))
	}
}

func rulesEqual(a, b core.Rules) bool {
	return slices.Equal(a.Verify, b.Verify) && slices.Equal(a.Skills, b.Skills) &&
		a.Parallel == b.Parallel && a.Language == b.Language && a.MergeLimit == b.MergeLimit
}

func TestSyncDefaults(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()

	// Never synced: every key is built-in and nothing is stored for empty defaults.
	sources, by, err := s.RulesSources(ctx, repoA)
	if err != nil || by != "" {
		t.Fatal(by, err)
	}
	wantSources(t, sources, nil)
	if _, r, err := s.SyncDefaults(ctx, repoA, nil, agentA); err != nil || !rulesEqual(r, core.DefaultRules()) {
		t.Fatalf("SyncDefaults(nil) = %+v, %v", r, err)
	}

	syncRules(t, s, "version: 1\nagents:\n  parallel: 2\n")
	_, r, err := s.SyncDefaults(ctx, repoA, []byte(homeDefaults), agentA)
	if err != nil || r.Parallel != 2 || r.Language != "zh-TW" {
		t.Fatalf("SyncDefaults = %+v, %v", r, err)
	}
	if got, _ := s.GetRules(ctx, repoA); !rulesEqual(got, r) {
		t.Fatalf("GetRules = %+v, want %+v", got, r)
	}
	sources, by, err = s.RulesSources(ctx, repoA)
	if err != nil || by != agentA.Name || sources["agents.parallel"] != core.FromRepo || sources["agents.language"] != core.FromHome {
		t.Fatalf("RulesSources = %v, %q, %v", sources, by, err)
	}

	// A remote read keeps the stored defaults under the new file, and who sent them.
	if _, r, err = s.SyncRules(ctx, repoA, []byte("version: 1\nverify:\n  - remote\n"), core.SourceRemote, core.System); err != nil ||
		r.Parallel != 5 || !slices.Equal(r.Verify, []string{"remote"}) {
		t.Fatalf("SyncRules over defaults = %+v, %v", r, err)
	}
	if _, by, _ = s.RulesSources(ctx, repoA); by != agentA.Name {
		t.Fatalf("defaults sent by %q after a remote read", by)
	}

	// Invalid defaults change nothing.
	_, _, err = s.SyncDefaults(ctx, repoA, []byte("version: 1\nagents:\n  parallel: 0\n"), agentA)
	wantCode(t, err, core.Invalid)
	if got, _ := s.GetRules(ctx, repoA); got.Parallel != 5 {
		t.Fatalf("rules after bad defaults = %+v", got)
	}

	// No defaults clears them: the rules are the file's alone again.
	if _, r, err = s.SyncDefaults(ctx, repoA, nil, agentA); err != nil || r.Parallel != 3 || r.Language != "" {
		t.Fatalf("cleared defaults = %+v, %v", r, err)
	}
	sources, by, _ = s.RulesSources(ctx, repoA)
	if by != "" || slices.Contains(slices.Collect(maps.Values(sources)), core.FromHome) {
		t.Fatalf("sources after clearing = %v, %q", sources, by)
	}
	_, _, err = s.SyncDefaults(ctx, "FFFFFFFF", nil, agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.RulesSources(ctx, "FFFFFFFF")
	wantCode(t, err, core.Invalid)
}

// TestSyncDefaultsLegacyRow: rules synced before the file was kept get the defaults on their next sync.
func TestSyncDefaultsLegacyRow(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nagents:\n  parallel: 2\n")
	if _, err := s.db.Exec("UPDATE repo_rules SET text = NULL, sources = NULL"); err != nil {
		t.Fatal(err)
	}
	if _, r, err := s.SyncDefaults(ctx, repoA, []byte(homeDefaults), agentA); err != nil || r.Language != "" || r.Parallel != 2 {
		t.Fatalf("legacy SyncDefaults = %+v, %v", r, err)
	}
	if sources, _, err := s.RulesSources(ctx, repoA); err != nil || sources != nil {
		t.Fatalf("legacy sources = %v, %v", sources, err)
	}
	r := syncRules(t, s, "version: 1\nagents:\n  parallel: 2\n")
	if r.Language != "zh-TW" {
		t.Fatalf("next sync = %+v", r)
	}
}

// TestSyncStaleDefaults: stored home defaults a newer limit rejects fail a sync with what to do,
// and valid ones replace them, or none clear them, even when the stored file no longer parses either.
func TestSyncStaleDefaults(t *testing.T) {
	ctx := context.Background()
	stale := "version: 1\n" + strings.Repeat("\n", 150)
	file := []byte("version: 1\nagents:\n  parallel: 2\n")
	for name, text := range map[string]string{"valid file": string(file), "stale file": stale} {
		s := fixture(t)
		syncRules(t, s, string(file))
		if err := s.CheckDefaults(ctx, repoA); err != nil {
			t.Fatalf("%s: CheckDefaults without defaults = %v", name, err)
		}
		if _, err := s.db.Exec(s.q("UPDATE repo_rules SET defaults = ?, text = ?"), stale, text); err != nil {
			t.Fatal(err)
		}
		_, _, syncErr := s.SyncRules(ctx, repoA, file, core.SourceRemote, core.System)
		for _, err := range []error{syncErr, s.CheckDefaults(ctx, repoA)} {
			wantCode(t, err, core.Invalid)
			if !strings.Contains(err.Error(), "blank lines") || !strings.Contains(err.Error(), "run repo_sync with a fixed defaults_yaml") {
				t.Errorf("%s: err = %v, want the cause and what to do", name, err)
			}
		}
		// A file that takes no home defaults does not need them to parse.
		if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\ninherit: false\n"), core.SourceRemote, core.System); err != nil {
			t.Errorf("%s: inherit: false = %v", name, err)
		}
		if _, err := s.db.Exec(s.q("UPDATE repo_rules SET text = ?"), text); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SyncDefaults(ctx, repoA, nil, agentA); err != nil {
			t.Fatalf("%s: SyncDefaults(nil) = %v", name, err)
		}
		if _, r, err := s.SyncRules(ctx, repoA, file, core.SourceRemote, core.System); err != nil || r.Parallel != 2 || r.Language != "" {
			t.Errorf("%s: sync after clearing = %+v, %v", name, r, err)
		}
		if _, err := s.db.Exec(s.q("UPDATE repo_rules SET defaults = ?, text = ?"), stale, text); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SyncDefaults(ctx, repoA, []byte(homeDefaults), agentA); err != nil {
			t.Fatalf("%s: SyncDefaults = %v", name, err)
		}
		if _, r, err := s.SyncRules(ctx, repoA, file, core.SourceRemote, core.System); err != nil || r.Parallel != 2 || r.Language != "zh-TW" {
			t.Errorf("%s: next sync = %+v, %v", name, r, err)
		}
	}
}
