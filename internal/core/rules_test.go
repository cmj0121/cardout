// Tests of .cardout.yaml parsing.

package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseRulesDefaults(t *testing.T) {
	hash, name, r, err := ParseRules([]byte("version: 1\nrepo:\n  hash: 3f9a1b2c\n"))
	if err != nil {
		t.Fatal(err)
	}
	if hash != "3F9A1B2C" || name != "" || !reflect.DeepEqual(r, DefaultRules()) || r.Verify == nil || r.AutoMerge {
		t.Fatalf("hash = %s, name = %q, rules = %+v", hash, name, r)
	}
}

func TestParseRulesFull(t *testing.T) {
	text := `version: 1
repo:
  hash: 3F9A1B2C
  name: " cardout "
git:
  default_branch: trunk
  trailer: Card-Out
verify:
  - make test
  - " go vet ./... "
blocked:
  max_retries: 5
  max_review_rounds: 7
  on_missing_ac: false
handle_time: 2h
merge_check:
  interval: 1m
  limit: 100
seo:
  visibility: public
agents:
  parallel: 8
  auto_merge: true
  merge_method: squash
  auto_queued_by: any
  language: zh-tw
  skills: [wisdom:code, wisdom:review, plugin/skill_x-1]
github:
  issue_sync: all
`
	hash, name, r, err := ParseRules([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	want := Rules{
		DefaultBranch: "trunk", Trailer: "Card-Out", Verify: []string{"make test", "go vet ./..."},
		MaxRetries: 5, MaxReviewRounds: 7, OnMissingAC: false, HandleTime: 120, MergeInterval: 1, MergeLimit: 100, Visibility: "public", Parallel: 8, AutoMerge: true,
		MergeMethod: "squash", AutoQueuedBy: "any", Language: "zh-TW", Skills: []string{"wisdom:code", "wisdom:review", "plugin/skill_x-1"},
		IssueSync: "all",
	}
	if hash != "3F9A1B2C" || name != "cardout" || !reflect.DeepEqual(r, want) {
		t.Fatalf("hash = %s, name = %q, rules = %+v", hash, name, r)
	}
}

func TestParseRulesBounds(t *testing.T) {
	base := "version: 1\nrepo:\n  hash: 3F9A1B2C\n"
	ok := []string{
		"handle_time: 5m", "handle_time: 24h", "merge_check:\n  interval: 24h",
		"blocked:\n  max_retries: 1", "blocked:\n  max_retries: 20",
		"blocked:\n  max_review_rounds: 1", "blocked:\n  max_review_rounds: 20", "merge_check:\n  limit: 1",
		"git:\n  trailer: " + strings.Repeat("a", 64), "git:\n  default_branch: " + strings.Repeat("b", 200),
		"git:\n  default_branch: main", "git:\n  default_branch: release/1.x",
		"verify:\n" + strings.Repeat("  - x\n", 20), "verify:\n  - " + strings.Repeat("v", 1000),
		"repo:\n  hash: 3F9A1B2C\n  name: " + strings.Repeat("n", 200),
		"seo:\n  visibility: public", "seo:\n  visibility: private", "seo: {}",
		"agents:\n  parallel: 1", "agents:\n  parallel: 8", "agents: {}",
		"agents:\n  auto_queued_by: human", "agents:\n  auto_queued_by: any",
		"agents:\n  merge_method: merge", "agents:\n  merge_method: rebase", "agents:\n  merge_method: squash",
		"agents:\n  language: en", "agents:\n  language: zh-TW", "agents:\n  language: zh-Hant-TW", "agents:\n  language: ja",
		"agents:\n  skills: []", "agents:\n  skills:\n    - wisdom:code\n    - code-review", "agents:\n  skills: [a/b:c_d-e]",
		"agents:\n  skills: " + skillList(20), "agents:\n  skills: [" + strings.Repeat("s", 100) + "]",
	}
	for _, extra := range ok {
		text := base + extra + "\n"
		if strings.HasPrefix(extra, "repo:") {
			text = "version: 1\n" + extra + "\n"
		}
		if _, _, _, err := ParseRules([]byte(text)); err != nil {
			t.Errorf("%q: %v", extra, err)
		}
	}
	bad := []string{
		"bogus: 1",
		"handle_time: 4m", "handle_time: 25h", "handle_time: 90s", "handle_time: soon",
		"merge_check:\n  interval: 30s", "merge_check:\n  interval: 25h",
		"merge_check:\n  limit: 0", "merge_check:\n  limit: 101",
		"blocked:\n  max_retries: 0", "blocked:\n  max_retries: 21",
		"blocked:\n  max_review_rounds: 0", "blocked:\n  max_review_rounds: 21", "blocked:\n  max_review_rounds: -1",
		"git:\n  trailer: " + strings.Repeat("a", 65), "git:\n  trailer: \"Card Out\"", "git:\n  trailer: \"\"",
		"git:\n  default_branch: " + strings.Repeat("b", 201), "git:\n  default_branch: \"my branch\"", "git:\n  default_branch: \"\"",
		"git:\n  default_branch: \"-x\"", "git:\n  default_branch: \"a;b\"", "git:\n  default_branch: \"$(x)\"",
		"git:\n  default_branch: a..b", "git:\n  default_branch: main/", "git:\n  default_branch: /main",
		"git:\n  default_branch: x.lock",
		"seo:\n  visibility: Public", "seo:\n  visibility: \"\"", "seo:\n  visibility: hidden", "seo:\n  index: true",
		"agents:\n  parallel: 0", "agents:\n  parallel: 9", "agents:\n  parallel: -1", "agents:\n  parallel: two", "agents:\n  serial: 1",
		"agents:\n  auto_queued_by: agent", "agents:\n  auto_queued_by: \"\"", "agents:\n  auto_queued_by: Human",
		"agents:\n  auto_queued_by: [human]",
		"agents:\n  merge_method: ff", "agents:\n  merge_method: \"\"", "agents:\n  merge_method: Merge",
		"agents:\n  merge_method: [merge]", "agents:\n  merge_method: true",
		"agents:\n  language: \"\"", "agents:\n  language: zh_TW", "agents:\n  language: Chinese", "agents:\n  language: english",
		"agents:\n  language: und", "agents:\n  language: e", "agents:\n  language: \"zh TW\"", "agents:\n  language: 42",
		"agents:\n  language: zh-TW-" + strings.Repeat("a", 30), "agents:\n  language: [en]",
		"agents:\n  skills: wisdom:code", "agents:\n  skills: {wisdom: code}", "agents:\n  skills: [[a]]",
		"agents:\n  skills: [\"\"]", "agents:\n  skills: [~]", "agents:\n  skills: [\"wisdom code\"]",
		"agents:\n  skills: [\"wisdom.code\"]", "agents:\n  skills: [\"skill;rm\"]", "agents:\n  skills: [\"技能\"]",
		"agents:\n  skills: [" + strings.Repeat("s", 101) + "]", "agents:\n  skills: " + skillList(21),
		"agents:\n  skills: [wisdom:code, wisdom:code]",
		"verify:\n" + strings.Repeat("  - x\n", 21), "verify:\n  - " + strings.Repeat("v", 1001), "verify:\n  - \" \"",
	}
	for _, extra := range bad {
		_, _, _, err := ParseRules([]byte(base + extra + "\n"))
		wantCode(t, err, Invalid)
	}
	for _, text := range []string{
		"version: 1\nrepo:\n  hash: 3F9A1B2C\n  extra: 1\n",
		"", "version: 2\nrepo:\n  hash: 3F9A1B2C\n", "repo:\n  hash: 3F9A1B2C\n",
		"version: 1\nrepo:\n  hash: 3F9A1B2C\n  name: \" \"\n",
		"version: 1\nrepo:\n  hash: 3F9A1B2C\n  name: " + strings.Repeat("n", 201) + "\n",
		"version: 1\nrepo: [\n",
		base + "# " + strings.Repeat("x", MaxRulesText) + "\n",
	} {
		_, _, _, err := ParseRules([]byte(text))
		wantCode(t, err, Invalid)
	}
}

func TestParseRulesVisibility(t *testing.T) {
	base := "version: 1\nrepo:\n  hash: 3F9A1B2C\n"
	for extra, want := range map[string]string{"": "private", "seo: {}\n": "private", "seo:\n  visibility: private\n": "private", "seo:\n  visibility: public\n": "public"} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.Visibility != want {
			t.Errorf("%q: visibility = %q, %v; want %q", extra, r.Visibility, err, want)
		}
	}
	_, _, _, err := ParseRules([]byte(base + "seo:\n  visibility: secret\n"))
	if err == nil || !strings.Contains(err.Error(), "seo.visibility must be public or private") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRulesHashOptional(t *testing.T) {
	for _, text := range []string{"version: 1\n", "version: 1\nrepo:\n  name: cmj/cardout\n"} {
		got, _, r, err := ParseRules([]byte(text))
		if err != nil || got != "" || r.Trailer != "Cardout" {
			t.Errorf("%q: yaml hash = %q, rules = %+v, %v", text, got, r, err)
		}
	}
	_, name, _, err := ParseRules([]byte("version: 1\nrepo:\n  name: cmj/cardout\n"))
	if err != nil || name != "cmj/cardout" {
		t.Errorf("name = %q, %v", name, err)
	}
}

// An older file may still carry repo.hash: it is read without error and the key is ignored.
func TestParseRulesLegacyHashIgnored(t *testing.T) {
	for text, want := range map[string]string{
		"version: 1\nrepo:\n  hash: 3f9a1b2c\n":      "3F9A1B2C",
		"version: 1\nrepo:\n  hash: not-a-hash\n":    "",
		"version: 1\nrepo:\n  hash: 12345678\n":      "",
		"version: 1\nrepo:\n  hash: [a, b]\n":        "",
		"version: 1\nrepo:\n  hash: ''\n  name: x\n": "",
	} {
		got, _, r, err := ParseRules([]byte(text))
		if err != nil || got != want || r.Trailer != "Cardout" {
			t.Errorf("%q: yaml hash = %q, %v; want %q", text, got, err, want)
		}
	}
}

func TestParseRulesParallel(t *testing.T) {
	base := "version: 1\nrepo:\n  hash: 3F9A1B2C\n"
	for extra, want := range map[string]int{"": 3, "agents: {}\n": 3, "agents:\n  parallel: 1\n": 1, "agents:\n  parallel: 5\n": 5} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.Parallel != want {
			t.Errorf("%q: parallel = %d, %v; want %d", extra, r.Parallel, err, want)
		}
	}
	for _, n := range []string{"0", "9"} {
		_, _, _, err := ParseRules([]byte(base + "agents:\n  parallel: " + n + "\n"))
		if err == nil || !strings.Contains(err.Error(), "agents.parallel must be 1..8") {
			t.Errorf("parallel %s: err = %v", n, err)
		}
	}
}

func TestParseRulesAutoQueuedBy(t *testing.T) {
	base := "version: 1\n"
	for extra, want := range map[string]string{
		"": "human", "agents: {}\n": "human", "agents:\n  auto_queued_by: human\n": "human",
		"agents:\n  auto_queued_by: any\n": "any",
	} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.AutoQueuedBy != want {
			t.Errorf("%q: autoQueuedBy = %q, %v; want %q", extra, r.AutoQueuedBy, err, want)
		}
	}
	_, _, _, err := ParseRules([]byte(base + "agents:\n  auto_queued_by: agent\n"))
	if err == nil || !strings.Contains(err.Error(), "agents.auto_queued_by must be human or any") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRulesMergeMethod(t *testing.T) {
	base := "version: 1\n"
	for extra, want := range map[string]string{
		"": "merge", "agents: {}\n": "merge", "agents:\n  merge_method: merge\n": "merge",
		"agents:\n  merge_method: rebase\n": "rebase", "agents:\n  merge_method: squash\n": "squash",
	} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.MergeMethod != want {
			t.Errorf("%q: mergeMethod = %q, %v; want %q", extra, r.MergeMethod, err, want)
		}
	}
	_, _, _, err := ParseRules([]byte(base + "agents:\n  merge_method: fast-forward\n"))
	if err == nil || !strings.Contains(err.Error(), "agents.merge_method must be merge, rebase or squash") {
		t.Fatalf("err = %v", err)
	}
	err = ParseDefaults([]byte(base + "agents:\n  merge_method: ff\n"))
	if err == nil || !strings.Contains(err.Error(), "agents.merge_method") || !strings.Contains(err.Error(), "defaults_yaml") {
		t.Fatalf("defaults err = %v", err)
	}
	home := []byte(base + "agents:\n  merge_method: rebase\n")
	_, _, r, sources, err := MergeRules(home, []byte(base+"agents:\n  auto_merge: true\n"))
	if err != nil || r.MergeMethod != "rebase" || sources["agents.merge_method"] != FromHome {
		t.Fatalf("home: rules = %+v, sources = %v, %v", r, sources, err)
	}
	_, _, r, sources, err = MergeRules(home, []byte(base+"agents:\n  merge_method: squash\n"))
	if err != nil || r.MergeMethod != "squash" || sources["agents.merge_method"] != FromRepo {
		t.Fatalf("repo over home: rules = %+v, sources = %v, %v", r, sources, err)
	}
	_, _, r, sources, err = MergeRules(nil, nil)
	if err != nil || r.MergeMethod != "merge" || sources["agents.merge_method"] != FromBuiltIn {
		t.Fatalf("built-in: rules = %+v, sources = %v, %v", r, sources, err)
	}
}

func TestParseRulesLanguage(t *testing.T) {
	base := "version: 1\n"
	for extra, want := range map[string]string{
		"": "", "agents: {}\n": "", "agents:\n  language: zh-TW\n": "zh-TW", "agents:\n  language: zh-tw\n": "zh-TW",
		"agents:\n  language: EN\n": "en", "agents:\n  language: pt-BR\n": "pt-BR",
	} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.Language != want {
			t.Errorf("%q: language = %q, %v; want %q", extra, r.Language, err, want)
		}
	}
	_, _, _, err := ParseRules([]byte(base + "agents:\n  language: klingon\n"))
	if err == nil || !strings.Contains(err.Error(), "agents.language must be a language tag") {
		t.Fatalf("err = %v", err)
	}
}

// skillList is a YAML flow list of n distinct skill names.
func skillList(n int) string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("s%d", i)
	}
	return "[" + strings.Join(names, ", ") + "]"
}

func TestParseRulesSkills(t *testing.T) {
	base := "version: 1\n"
	for extra, want := range map[string][]string{
		"": {}, "agents: {}\n": {}, "agents:\n  skills: []\n": {}, "agents:\n  skills:\n": {},
		"agents:\n  skills: [wisdom:code, wisdom:review]\n":            {"wisdom:code", "wisdom:review"},
		"agents:\n  skills:\n    - wisdom:commit\n    - wisdom:code\n": {"wisdom:commit", "wisdom:code"},
	} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.Skills == nil || !reflect.DeepEqual(r.Skills, want) {
			t.Errorf("%q: skills = %#v, %v; want %v", extra, r.Skills, err, want)
		}
	}
	for extra, msg := range map[string]string{
		"agents:\n  skills: [\"wisdom code\"]\n":     "agents.skills must list skill names",
		"agents:\n  skills: " + skillList(21) + "\n": "agents.skills has 21 items, the limit is 20",
		"agents:\n  skills: [a, a]\n":                "agents.skills lists a twice",
		"agents:\n  skills: wisdom:code\n":           "bad rules",
	} {
		_, _, _, err := ParseRules([]byte(base + extra))
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: err = %v, want %q", extra, err, msg)
		}
	}
}

func TestParseRulesIssueSync(t *testing.T) {
	base := "version: 1\n"
	for extra, want := range map[string]string{
		"": "linked", "github: {}\n": "linked", "github:\n  issue_sync: off\n": "off",
		"github:\n  issue_sync: linked\n": "linked", "github:\n  issue_sync: all\n": "all",
	} {
		_, _, r, err := ParseRules([]byte(base + extra))
		if err != nil || r.IssueSync != want {
			t.Errorf("%q: issueSync = %q, %v; want %q", extra, r.IssueSync, err, want)
		}
	}
	for _, bad := range []string{"some", "All", `""`, "false", "[all]"} {
		text := []byte(base + "github:\n  issue_sync: " + bad + "\n")
		if _, _, _, err := ParseRules(text); CodeOf(err) != Invalid {
			t.Errorf("%s: err = %v", bad, err)
		}
		if err := ParseDefaults(text); CodeOf(err) != Invalid {
			t.Errorf("%s in the defaults: err = %v", bad, err)
		}
	}
	_, _, _, err := ParseRules([]byte(base + "github:\n  issue_sync: some\n"))
	if err == nil || !strings.Contains(err.Error(), "github.issue_sync must be off, linked or all") {
		t.Fatalf("err = %v", err)
	}
	home := []byte(base + "github:\n  issue_sync: off\n")
	for _, tc := range []struct{ repo, want, source string }{
		{"", "off", FromHome},
		{"github: {}\n", "off", FromHome},
		{"github:\n  issue_sync: all\n", "all", FromRepo},
		{"inherit: false\n", "linked", FromBuiltIn},
	} {
		_, _, r, sources, err := MergeRules(home, []byte(base+tc.repo))
		if err != nil || r.IssueSync != tc.want || sources["github.issue_sync"] != tc.source {
			t.Errorf("%q over home: issueSync = %q, source = %q, %v", tc.repo, r.IssueSync, sources["github.issue_sync"], err)
		}
	}
}

func TestMergeRulesMaxReviewRounds(t *testing.T) {
	home := []byte("version: 1\nblocked:\n  max_review_rounds: 5\n  max_retries: 4\n")
	_, _, r, sources, err := MergeRules(home, []byte("version: 1\nblocked:\n  max_retries: 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	// blocked is a map: the repository's max_retries and the home max_review_rounds both apply.
	if r.MaxReviewRounds != 5 || r.MaxRetries != 2 ||
		sources["blocked.max_review_rounds"] != FromHome || sources["blocked.max_retries"] != FromRepo {
		t.Fatalf("rules = %+v, sources = %v", r, sources)
	}
	_, _, r, sources, err = MergeRules(home, []byte("version: 1\nblocked:\n  max_review_rounds: 1\n"))
	if err != nil || r.MaxReviewRounds != 1 || sources["blocked.max_review_rounds"] != FromRepo {
		t.Fatalf("repo over home: rules = %+v, sources = %v, %v", r, sources, err)
	}
	_, _, r, sources, err = MergeRules(nil, nil)
	if err != nil || r.MaxReviewRounds != 3 || sources["blocked.max_review_rounds"] != FromBuiltIn {
		t.Fatalf("built-in: rules = %+v, sources = %v, %v", r, sources, err)
	}
	err = ParseDefaults([]byte("version: 1\nblocked:\n  max_review_rounds: 0\n"))
	if err == nil || !strings.Contains(err.Error(), "blocked.max_review_rounds must be 1..20") {
		t.Fatalf("ParseDefaults = %v", err)
	}
}

// The YAML library panics on these; every entry point must answer invalid without the panic's text.
func TestParseRulesLibraryPanic(t *testing.T) {
	for _, text := range []string{
		"version: 1\nverify: !x\nhandle_time: 30m\n",
		"version: 1\nverify: !!seq ",
		"version: 1\nverify: !!str ---\n",
	} {
		_, _, _, rulesErr := ParseRules([]byte(text))
		_, _, _, _, fileErr := MergeRules(nil, []byte(text))
		_, _, _, _, homeErr := MergeRules([]byte(text), nil)
		for entry, err := range map[string]error{
			"ParseRules": rulesErr, "ParseDefaults": ParseDefaults([]byte(text)), "MergeRules file": fileErr, "MergeRules defaults": homeErr,
		} {
			if CodeOf(err) != Invalid || !strings.Contains(err.Error(), "tag (!name)") || strings.Contains(err.Error(), "nil pointer") {
				t.Errorf("%s(%q) = %v, want invalid saying what to look for", entry, text, err)
			}
		}
	}
}

func TestParseRulesSteps(t *testing.T) {
	base := "version: 1\nagents:\n"
	_, _, r, err := ParseRules([]byte(base + `  steps:
    plan:
      model: opus
      skills: [wisdom:architecture]
    process: {model: " sonnet ", skills: []}
    verify: {agent: Codex, skills: ["wisdom:review", "wisdom:test"]}
`))
	want := &Steps{
		Plan:    &StepSetting{Model: new("opus"), Skills: &[]string{"wisdom:architecture"}},
		Process: &StepSetting{Model: new("sonnet"), Skills: &[]string{}},
		Verify:  &StepSetting{Agent: new("codex"), Skills: &[]string{"wisdom:review", "wisdom:test"}},
	}
	if err != nil || !reflect.DeepEqual(r.Steps, want) {
		t.Fatalf("steps = %s, %v; want %s", r.Steps.Text(), err, want.Text())
	}
	for _, text := range []string{"  steps:\n", "  steps: {}\n", "  steps:\n    plan:\n", "  steps: {plan: {}, verify: {agent: \"\"}}\n"} {
		if _, _, r, err := ParseRules([]byte(base + text)); err != nil || !reflect.DeepEqual(r, DefaultRules()) {
			t.Errorf("%q: rules = %+v, %v; want the defaults", text, r, err)
		}
	}
	for text, msg := range map[string]string{
		"plan: {agent: 1claude}":                             "agents.steps.plan.agent must start with a letter and hold only letters, digits and -",
		"plan: {agent: " + strings.Repeat("a", 41) + "}":     "agents.steps.plan.agent is 41 characters, the limit is 40",
		"process: {model: gpt 5}":                            "agents.steps.process.model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -",
		"process: {model: " + strings.Repeat("m", 101) + "}": "agents.steps.process.model is 101 characters, the limit is 100",
		"verify: {skills: [wisdom code]}":                    "agents.steps.verify.skills must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code",
		"verify: {skills: " + skillList(21) + "}":            "agents.steps.verify.skills has 21 items, the limit is 20",
		"verify: {skills: [a, a]}":                           "agents.steps.verify.skills lists a twice",
	} {
		_, _, _, err := ParseRules([]byte(base + "  steps:\n    " + text + "\n"))
		if CodeOf(err) != Invalid || err.Error() != msg {
			t.Errorf("%q: err = %v, want %q", text, err, msg)
		}
	}
	for _, text := range []string{"land: {agent: codex}", "plan: {agents: codex}", "plan: codex", "plan: {skills: a}"} {
		_, _, _, err := ParseRules([]byte(base + "  steps:\n    " + text + "\n"))
		if CodeOf(err) != Invalid || !strings.HasPrefix(err.Error(), "bad rules: ") {
			t.Errorf("%q: err = %v, want bad rules", text, err)
		}
	}
}

// Rules without steps are stored as before there were any, and rules stored then still read.
func TestRulesJSONWithoutSteps(t *testing.T) {
	const stored = `{"defaultBranch":"main","trailer":"Cardout","verify":[],"maxRetries":3,"maxReviewRounds":3,"onMissingAc":true,` +
		`"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5,"visibility":"private","parallel":3,"autoMerge":false,` +
		`"mergeMethod":"merge","autoQueuedBy":"human","language":"","skills":[],"issueSync":"linked"}`
	if got, err := json.Marshal(DefaultRules()); err != nil || string(got) != stored {
		t.Errorf("rules = %s, %v; want %s", got, err, stored)
	}
	var r Rules
	if err := json.Unmarshal([]byte(stored), &r); err != nil || !reflect.DeepEqual(r, DefaultRules()) {
		t.Errorf("stored rules = %+v, %v", r, err)
	}
}
