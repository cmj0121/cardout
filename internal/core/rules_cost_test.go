// Tests that hostile .cardout.yaml text cannot make parsing expensive.

package core

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// parseCost is ParseRules' error and the bytes it allocated.
func parseCost(text string) (uint64, error) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, _, err := ParseRules([]byte(text))
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, err
}

// Without checkCost the costly forms allocate 11 MB to 170 MB at 8 KiB, growing with the square of
// the size; with it every form stays under 4 MB. Runs of < and quoted tabs cost time instead, so
// their rejection is what counts. Only checkCost, which never parses, sees 64 KiB.
func TestParseRulesHostileCost(t *testing.T) {
	const hash = "version: 1\nrepo:\n  hash: "
	fill := func(size int, start, unit string) string {
		return start + strings.Repeat(unit, (size-len(start))/len(unit))
	}
	for name, form := range map[string]struct{ start, unit, want string }{
		"flow sequences":    {hash, "[", "YAML tokens"},
		"flow maps":         {hash, "{", "YAML tokens"},
		"keyed flow maps":   {hash, "{a: ", "YAML tokens"},
		"mixed flow":        {hash, "[{a: ", "YAML tokens"},
		"compact dashes":    {hash + "\n    ", "- ", "YAML tokens"},
		"complex keys":      {hash + "\n    ", "? ", "YAML tokens"},
		"anchors":           {hash, "[&a ", "YAML tokens"},
		"tags":              {hash, "!!seq [", "YAML tokens"},
		"long key":          {hash + "{" + strings.Repeat("k", 4<<10) + ": [", "1,", "YAML tokens"},
		"aliases":           {hash + "\n    - &a 1\n", "    - *a\n", "YAML tokens"},
		"merges":            {hash + "\n    - &a {" + strings.Trim(skillList(600), "[]") + "}\n", "    - <<: *a\n", "YAML tokens"},
		"< runs":            {hash, "<", "tabs or <"},
		"quoted tabs":       {hash + "\"", "\t", "tabs or <"},
		"quoted tabs, text": {hash + "\"", "\t\t\ta", "tabs or <"},
		"blank lines":       {hash + "|\n    a", "\n", "blank lines"},
		"blank CRLF lines":  {hash + "|\r\n    a", " \r\n", "blank lines"},
	} {
		used, err := parseCost(fill(8<<10, form.start, form.unit))
		if CodeOf(err) != Invalid || !strings.Contains(err.Error(), form.want) {
			t.Errorf("%s: err = %v, want invalid naming %s", name, err, form.want)
		}
		if used > 8<<20 {
			t.Errorf("%s: 8 KiB allocated %d bytes", name, used)
		}
		if err := checkCost([]byte(fill(MaxRulesText, form.start, form.unit))); CodeOf(err) != Invalid {
			t.Errorf("%s: 64 KiB err = %v, want invalid", name, err)
		}
	}
}

// Indentation spends the size limit itself, so it nests at most a few hundred levels.
func TestParseRulesIndentedNestingCost(t *testing.T) {
	for _, entry := range []string{"a:\n", "-\n"} {
		text := "version: 1\nrepo:\n  hash:\n"
		for indent := 4; len(text)+indent+len(entry) <= MaxRulesText; indent++ {
			text += strings.Repeat(" ", indent) + entry
		}
		if used, err := parseCost(text); used > 64<<20 {
			t.Errorf("%q: allocated %d bytes, err = %v", entry, used, err)
		}
	}
}

// Each level uses the one before twice, so the unchecked cost doubles per level: 16 levels take
// about 36 MB and 30 levels would take 600 GB.
func TestParseRulesAliasCost(t *testing.T) {
	text := "version: 1\nrepo:\n  hash:\n    a0: &a0 {x: 1}\n"
	for i := 1; i < 16; i++ {
		text += fmt.Sprintf("    a%d: &a%d\n      <<: [*a%d, *a%d]\n", i, i, i-1, i-1)
	}
	used, err := parseCost(text)
	if CodeOf(err) != Invalid || !strings.Contains(err.Error(), "YAML aliases") {
		t.Errorf("err = %v, want invalid naming the aliases", err)
	}
	if used > 8<<20 {
		t.Errorf("allocated %d bytes", used)
	}
}

// Free text full of brackets, and a file that fills every list, are not nesting.
func TestParseRulesCostAllowsFreeText(t *testing.T) {
	brackets := strings.Repeat("[{- ? &a *a ", 60)
	var want []string
	text := "version: 1\n" + strings.Repeat("# "+brackets+"\n", 40) + "verify:\n"
	for i := range 20 {
		cmd := fmt.Sprintf("echo %d %s", i, strings.TrimSpace(brackets))
		want = append(want, cmd)
		text += []string{"  - '" + cmd + "'\n", "  - \"" + cmd + "\"\n", "  - |\n    " + cmd + "\n", "  - " + cmd + "\n"}[i%4]
	}
	text += "agents:\n  skills: " + skillList(MaxSkills) + "\n" + strings.Repeat("\n", 90)
	_, _, r, err := ParseRules([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Verify, want) || len(r.Skills) != MaxSkills {
		t.Fatalf("verify = %q, %d skills", r.Verify, len(r.Skills))
	}
}

// The longest commands allowed may be all tabs or all <: the bound on rereading is above them.
func TestParseRulesScanAllowsLongCommands(t *testing.T) {
	for _, c := range []string{"\t", "<"} {
		cmd := "x" + strings.Repeat(c, 990) + "x"
		text := "version: 1\nverify:\n" + strings.Repeat("  - |\n    "+cmd+"\n", 20)
		_, _, r, err := ParseRules([]byte(text))
		if err != nil {
			t.Fatalf("%q: %v", c, err)
		}
		if len(r.Verify) != 20 || r.Verify[19] != cmd {
			t.Errorf("%q: verify changed", c)
		}
	}
}

// Bytes that are not UTF-8 are refused anywhere in the file; other scripts are not.
func TestParseRulesUTF8Only(t *testing.T) {
	for _, text := range []string{"version: 1 # caf\xe9\n", "version: 1\nverify:\n  - |\n    \xff\n"} {
		if _, _, _, err := ParseRules([]byte(text)); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "UTF-8") {
			t.Errorf("%q: err = %v, want invalid naming UTF-8", text, err)
		}
	}
	if _, _, r, err := ParseRules([]byte("version: 1 # café\nverify:\n  - echo 看板\n")); err != nil || r.Verify[0] != "echo 看板" {
		t.Errorf("UTF-8 text: verify = %q, %v", r.Verify, err)
	}
}

// A file that sets every key, with every list full, stays within the limits.
func TestParseRulesCostAllowsEveryKey(t *testing.T) {
	text := `version: 1
inherit: true
repo: {hash: 3F9A1B2C, name: cardout}
git: {default_branch: trunk, trailer: Card-Out}
blocked: {max_retries: 5, max_review_rounds: 7, on_missing_ac: false}
handle_time: 2h
merge_check: {interval: 1m, limit: 100}
seo: {visibility: public}
github: {issue_sync: all}
verify:
` + strings.Repeat("  - make test\n", 20) + `agents:
  parallel: 8
  auto_merge: true
  merge_method: squash
  auto_queued_by: any
  language: zh-TW
  skills: ` + skillList(MaxSkills) + "\n  steps:\n"
	for _, step := range []string{StepPlan, StepProcess, StepVerify} {
		text += "    " + step + ": {agent: claude, model: opus, skills: " + skillList(MaxSkills) + "}\n"
	}
	_, _, r, sources, err := MergeRules(nil, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range RuleKeys {
		if sources[k] != FromRepo {
			t.Errorf("source of %s = %q, want %q", k, sources[k], FromRepo)
		}
	}
	if len(*r.Steps.Verify.Skills) != MaxSkills {
		t.Errorf("steps = %s", r.Steps.Text())
	}
}
