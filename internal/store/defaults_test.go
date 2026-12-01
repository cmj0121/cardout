package store

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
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
	for _, k := range RuleKeys {
		w := want[k]
		if w == "" {
			w = FromBuiltIn
		}
		if got[k] != w {
			t.Errorf("source of %s = %q, want %q (all: %v)", k, got[k], w, got)
		}
	}
	if len(got) != len(RuleKeys) {
		t.Errorf("sources has %d keys, want %d", len(got), len(RuleKeys))
	}
}

func TestMergeRulesHomeOnly(t *testing.T) {
	_, _, r, sources, err := MergeRules([]byte(homeDefaults), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultRules()
	want.Verify, want.Parallel, want.Language = []string{"make test", "make lint"}, 5, "zh-TW"
	want.Skills, want.MergeLimit = []string{"wisdom:code", "wisdom:review"}, 7
	if !slices.Equal(r.Verify, want.Verify) || !slices.Equal(r.Skills, want.Skills) ||
		r.Parallel != 5 || r.Language != "zh-TW" || r.MergeLimit != 7 || r.MergeInterval != want.MergeInterval ||
		r.Trailer != want.Trailer || r.HandleTime != want.HandleTime {
		t.Fatalf("rules = %+v, want %+v", r, want)
	}
	wantSources(t, sources, map[string]string{"verify": FromHome, "agents.parallel": FromHome,
		"agents.language": FromHome, "agents.skills": FromHome, "merge_check.limit": FromHome})
}

func TestMergeRulesDeepMerge(t *testing.T) {
	repo := `version: 1
repo:
  name: board
verify:
  - go test ./...
agents:
  parallel: 2
merge_check:
  interval: 5m
`
	_, name, r, sources, err := MergeRules([]byte(homeDefaults), []byte(repo))
	if err != nil {
		t.Fatal(err)
	}
	// verify, a list, is replaced whole; the agents and merge_check maps merge key by key.
	if name != "board" || !slices.Equal(r.Verify, []string{"go test ./..."}) || r.Parallel != 2 ||
		r.Language != "zh-TW" || !slices.Equal(r.Skills, []string{"wisdom:code", "wisdom:review"}) ||
		r.MergeLimit != 7 || r.MergeInterval != 5 {
		t.Fatalf("name = %q, rules = %+v", name, r)
	}
	wantSources(t, sources, map[string]string{"verify": FromRepo, "agents.parallel": FromRepo,
		"merge_check.interval": FromRepo, "agents.language": FromHome, "agents.skills": FromHome,
		"merge_check.limit": FromHome})

	// An empty list in the repository file still replaces the home list.
	_, _, r, sources, err = MergeRules([]byte(homeDefaults), []byte("version: 1\nverify: []\nagents:\n  skills: []\n"))
	if err != nil || len(r.Verify) != 0 || r.Verify == nil || len(r.Skills) != 0 || sources["verify"] != FromRepo {
		t.Fatalf("empty lists: rules = %+v, sources = %v, err = %v", r, sources, err)
	}
}

func TestMergeRulesInheritFalse(t *testing.T) {
	repo := "version: 1\ninherit: false\nagents:\n  parallel: 2\n"
	_, _, r, sources, err := MergeRules([]byte(homeDefaults), []byte(repo))
	if err != nil {
		t.Fatal(err)
	}
	_, _, alone, _ := ParseRules([]byte(repo))
	if !rulesEqual(r, alone) || r.Language != "" || len(r.Verify) != 0 {
		t.Fatalf("inherit: false rules = %+v, want %+v", r, alone)
	}
	wantSources(t, sources, map[string]string{"agents.parallel": FromRepo})
	// inherit: true is the default.
	_, _, r, _, err = MergeRules([]byte(homeDefaults), []byte("version: 1\ninherit: true\n"))
	if err != nil || r.Parallel != 5 {
		t.Fatalf("inherit: true rules = %+v, %v", r, err)
	}
}

func rulesEqual(a, b Rules) bool {
	return slices.Equal(a.Verify, b.Verify) && slices.Equal(a.Skills, b.Skills) &&
		a.Parallel == b.Parallel && a.Language == b.Language && a.MergeLimit == b.MergeLimit
}

func TestMergeRulesWithoutDefaults(t *testing.T) {
	text := "version: 1\nagents:\n  parallel: 4\n"
	h1, n1, want, err := ParseRules([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	h2, n2, r, sources, err := MergeRules(nil, []byte(text))
	if err != nil || h1 != h2 || n1 != n2 || !reflect.DeepEqual(r, want) {
		t.Fatalf("rules = %+v, want %+v, %v", r, want, err)
	}
	wantSources(t, sources, map[string]string{"agents.parallel": FromRepo})
	_, _, r, sources, err = MergeRules(nil, nil)
	if err != nil || !rulesEqual(r, DefaultRules()) {
		t.Fatalf("no files: %+v, %v", r, err)
	}
	wantSources(t, sources, nil)
}

func TestParseDefaultsErrors(t *testing.T) {
	for text, want := range map[string]string{
		"version: 1\nagents:\n  parallel: 99\n":  "agents.parallel must be 1..8",
		"version: 1\nrepo:\n  name: x\n":         "repo applies only",
		"version: 1\ninherit: false\n":           "inherit applies only",
		"version: 2\n":                           "rules version must be 1",
		"version: 1\nbogus: 1\n":                 "bogus",
		"version: 1\nagents:\n  language: x1\n":  "agents.language",
		"version: 1\nhandle_time: 1s\n":          "handle_time",
		"version: 1\nseo:\n  visibility: open\n": "seo.visibility",
	} {
		err := ParseDefaults([]byte(text))
		wantCode(t, err, Invalid)
		if err == nil || !strings.HasPrefix(err.Error(), defaultsFile+": ") || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseDefaults(%q) = %v, want %q naming the file", text, err, want)
		}
		_, _, _, _, err = MergeRules([]byte(text), []byte("version: 1\n"))
		if err == nil || !strings.HasPrefix(err.Error(), defaultsFile) {
			t.Errorf("MergeRules(%q) = %v, want the defaults' error", text, err)
		}
	}
	// A repository file's error reads as ParseRules' and comes first.
	_, _, _, _, err := MergeRules([]byte(homeDefaults), []byte("version: 1\nagents:\n  parallel: 0\n"))
	if err == nil || err.Error() != "agents.parallel must be 1..8" {
		t.Fatalf("repo error = %v", err)
	}
	if ParseDefaults([]byte(homeDefaults)) != nil {
		t.Fatal("good defaults rejected")
	}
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
	if _, r, err := s.SyncDefaults(ctx, repoA, nil, agentA); err != nil || !rulesEqual(r, DefaultRules()) {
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
	if err != nil || by != agentA.Name || sources["agents.parallel"] != FromRepo || sources["agents.language"] != FromHome {
		t.Fatalf("RulesSources = %v, %q, %v", sources, by, err)
	}

	// A remote read keeps the stored defaults under the new file, and who sent them.
	if _, r, err = s.SyncRules(ctx, repoA, []byte("version: 1\nverify:\n  - remote\n"), SourceRemote, System); err != nil ||
		r.Parallel != 5 || !slices.Equal(r.Verify, []string{"remote"}) {
		t.Fatalf("SyncRules over defaults = %+v, %v", r, err)
	}
	if _, by, _ = s.RulesSources(ctx, repoA); by != agentA.Name {
		t.Fatalf("defaults sent by %q after a remote read", by)
	}

	// Invalid defaults change nothing.
	_, _, err = s.SyncDefaults(ctx, repoA, []byte("version: 1\nagents:\n  parallel: 0\n"), agentA)
	wantCode(t, err, Invalid)
	if got, _ := s.GetRules(ctx, repoA); got.Parallel != 5 {
		t.Fatalf("rules after bad defaults = %+v", got)
	}

	// No defaults clears them: the rules are the file's alone again.
	if _, r, err = s.SyncDefaults(ctx, repoA, nil, agentA); err != nil || r.Parallel != 3 || r.Language != "" {
		t.Fatalf("cleared defaults = %+v, %v", r, err)
	}
	sources, by, _ = s.RulesSources(ctx, repoA)
	if by != "" || slices.Contains(slices.Collect(maps.Values(sources)), FromHome) {
		t.Fatalf("sources after clearing = %v, %q", sources, by)
	}
	_, _, err = s.SyncDefaults(ctx, "FFFFFFFF", nil, agentA)
	wantCode(t, err, Invalid)
	_, _, err = s.RulesSources(ctx, "FFFFFFFF")
	wantCode(t, err, Invalid)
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
