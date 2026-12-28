// Tests of the home defaults and their merge with a repository's rules.

package core

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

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

func TestBuiltInSources(t *testing.T) {
	wantSources(t, BuiltInSources(), nil)
}

func TestMergeRulesSteps(t *testing.T) {
	home := []byte(`version: 1
agents:
  steps:
    plan: {agent: claude, model: opus, skills: [a]}
    process: {model: sonnet}
    verify: {agent: codex}
`)
	_, _, r, sources, err := MergeRules(home, []byte("version: 1\nagents:\n  steps:\n    plan: {model: haiku}\n    verify: {}\n"))
	// A step is one unit: the repository's plan drops the home agent and skills, its empty verify the whole step.
	want := &Steps{Plan: &StepSetting{Model: new("haiku")}, Process: &StepSetting{Model: new("sonnet")}}
	if err != nil || !reflect.DeepEqual(r.Steps, want) {
		t.Fatalf("steps = %s, %v; want %s", r.Steps.Text(), err, want.Text())
	}
	wantSources(t, sources, map[string]string{"agents.steps.plan": FromRepo, "agents.steps.process": FromHome,
		"agents.steps.verify": FromRepo})

	_, _, r, sources, err = MergeRules(home, []byte("version: 1\nagents:\n  parallel: 2\n"))
	if err != nil || r.Steps.Text() != "plan (claude opus; a), process (sonnet), verify (codex)" {
		t.Fatalf("home only: steps = %s, %v", r.Steps.Text(), err)
	}
	wantSources(t, sources, map[string]string{"agents.parallel": FromRepo, "agents.steps.plan": FromHome,
		"agents.steps.process": FromHome, "agents.steps.verify": FromHome})

	// A bare key sets nothing: the home step stays.
	_, _, r, sources, err = MergeRules(home, []byte("version: 1\nagents:\n  steps:\n    verify:\n"))
	if err != nil || r.Steps == nil || !reflect.DeepEqual(r.Steps.Verify, &StepSetting{Agent: new("codex")}) ||
		sources["agents.steps.verify"] != FromHome {
		t.Fatalf("bare verify: steps = %s, sources = %v, %v", r.Steps.Text(), sources, err)
	}

	err = ParseDefaults([]byte("version: 1\nagents:\n  steps:\n    plan: {agent: 1x}\n"))
	if want := defaultsFile + ": agents.steps.plan.agent must start with a letter and hold only letters, digits and -"; err == nil || err.Error() != want {
		t.Fatalf("defaults err = %v, want %q", err, want)
	}
}
