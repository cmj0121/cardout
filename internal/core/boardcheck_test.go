package core

import (
	"strings"
	"testing"
)

const (
	boardHash  = "0A1B2C3D"
	boardStamp = "2026-01-02T03:04:05.000Z"
)

// validBoard is a board file ValidateBoard accepts: one repository with rules, a story and
// a picked task beneath it.
func validBoard() BoardFile {
	rules := DefaultRules()
	event := Event{At: boardStamp, Actor: Actor{Kind: "human", Name: "alice"}, Kind: "created", Text: "Created"}
	return BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: boardStamp, Repositories: []BoardRepo{{
		Hash: boardHash, Name: "repo", NextID: 3, URL: new("https://github.com/o/r"), ReadStatus: ReadOK,
		Rules: &rules, RulesSyncedAt: boardStamp, RulesSyncedBy: "merge-check", RulesSource: SourceRemote,
		Cards: []BoardCard{
			{Key: CardKey(boardHash, 1), ID: 1, Type: "story", Status: "initial", Subject: "story",
				CreatedAt: boardStamp, UpdatedAt: boardStamp, Activity: []Event{event}},
			{Key: CardKey(boardHash, 2), ID: 2, Type: "task", Status: "processing", Subject: "task", Rank: 1,
				Parent: new(CardKey(boardHash, 1)), CreatedAt: boardStamp, UpdatedAt: boardStamp,
				Pick: &BoardPick{At: boardStamp, Agent: "claude", LeaseAt: boardStamp}, Activity: []Event{event}},
		},
	}}}
}

func TestValidateBoard(t *testing.T) {
	b := validBoard()
	r := &b.Repositories[0]
	// what a file from before these fields leaves out is filled in
	*r.Rules = Rules{DefaultBranch: "main", MaxRetries: 3, HandleTime: 30, MergeInterval: 15, MergeLimit: 5,
		Steps: &Steps{Plan: &StepSetting{Agent: new(" Codex ")}, Verify: &StepSetting{}}}
	r.Cards[1].Activity = nil
	r.Cards[0].Activity = append(r.Cards[0].Activity, Event{At: boardStamp, Actor: Actor{Kind: "agent", Name: "claude"}, Kind: "reply", Text: "yes"})
	r.Cards[1].Summary, r.Cards[1].AC = "  why  ", []string{" done "}
	if err := ValidateBoard(b); err != nil {
		t.Fatal(err)
	}
	want := DefaultRules()
	if got := *r.Rules; got.Verify == nil || got.Skills == nil || got.Visibility != "private" || got.Parallel != want.Parallel ||
		got.MaxReviewRounds != want.MaxReviewRounds {
		t.Errorf("rules = %+v", got)
	}
	if got := r.Rules.Steps; got == nil || got.Text() != "plan (codex)" {
		t.Errorf("rules steps = %s", got.Text())
	}
	if c := r.Cards[1]; c.Activity == nil || c.Summary != "why" || c.AC[0] != "done" {
		t.Errorf("card = %+v", c)
	}
}

// TestValidateBoardReview: a version 3 file may name a workspace, and a version 4 one may carry
// each review state or none.
func TestValidateBoardReview(t *testing.T) {
	b := validBoard()
	b.Version, b.Repositories[0].Workspace = 3, "team"
	if err := ValidateBoard(b); err != nil {
		t.Errorf("version 3 with a workspace: %v", err)
	}
	for _, review := range []string{"", ReviewPending, ReviewApproved, ReviewRejected} {
		b := validBoard()
		b.Version, b.Repositories[0].Review = 4, review
		if err := ValidateBoard(b); err != nil {
			t.Errorf("version 4 with review %q: %v", review, err)
		}
	}
}

func TestValidateBoardRejects(t *testing.T) {
	task := func(b *BoardFile) *BoardCard { return &b.Repositories[0].Cards[1] }
	repo := func(b *BoardFile) *BoardRepo { return &b.Repositories[0] }
	event := func(b *BoardFile) *Event { return &task(b).Activity[0] }
	for _, tc := range []struct {
		say    string
		mutate func(b *BoardFile)
	}{
		{"board format", func(b *BoardFile) { b.Format = "other" }},
		{"board version 99 is not supported", func(b *BoardFile) { b.Version = 99 }},
		{"exportedAt must be a UTC timestamp", func(b *BoardFile) { b.ExportedAt = "yesterday" }},
		{"is not 8 hex digits", func(b *BoardFile) { repo(b).Hash = "xyz" }},
		{"is listed twice", func(b *BoardFile) { b.Repositories = append(b.Repositories, *repo(b)) }},
		{"names a workspace", func(b *BoardFile) { b.Version, repo(b).Workspace = LegacyBoardVersion, "team" }},
		{"names a workspace", func(b *BoardFile) { b.Version, repo(b).Workspace = 2, "team" }},
		{"has a review state, which a version 3 board file cannot", func(b *BoardFile) { b.Version, repo(b).Review = 3, ReviewApproved }},
		{`has review state "maybe"`, func(b *BoardFile) { repo(b).Review = "maybe" }},
		{"name is required", func(b *BoardFile) { repo(b).Name = " " }},
		{"bad repository URL", func(b *BoardFile) { repo(b).URL = new("not a url") }},
		{"is used by", func(b *BoardFile) {
			other := *repo(b)
			other.Hash, other.Cards = "FFFFFFFF", nil
			b.Repositories = append(b.Repositories, other)
		}},
		{"has read status", func(b *BoardFile) { repo(b).ReadStatus = "fine" }},
		{"lastReadAt must be", func(b *BoardFile) { repo(b).LastReadAt = new("x") }},
		{"cursorAt must be", func(b *BoardFile) { repo(b).CursorSHA, repo(b).CursorAt = "abc", new("x") }},
		{"lastCheckAt must be", func(b *BoardFile) { repo(b).LastCheckAt = new("x") }},
		{"cursor needs both", func(b *BoardFile) { repo(b).CursorSHA = "abc" }},
		{"rulesSyncedAt must be", func(b *BoardFile) { repo(b).RulesSyncedAt = "" }},
		{"rulesSyncedBy is required", func(b *BoardFile) { repo(b).RulesSyncedBy = "" }},
		{"bad rulesSource", func(b *BoardFile) { repo(b).RulesSource = "guess" }},
		{"rules defaultBranch", func(b *BoardFile) { repo(b).Rules.DefaultBranch = "a b" }},
		{"rules maxRetries is 0", func(b *BoardFile) { repo(b).Rules.MaxRetries = 0 }},
		{"repository " + boardHash + " rules issueSync must be off, linked or all", func(b *BoardFile) { repo(b).Rules.IssueSync = "some" }},
		{"rules parallel is 9", func(b *BoardFile) { repo(b).Rules.Parallel = 9 }},
		{"repository " + boardHash + " rules steps.verify.agent must start with", func(b *BoardFile) {
			repo(b).Rules.Steps = &Steps{Verify: &StepSetting{Agent: new("no good")}}
		}},
		{"rules sync fields but no rules", func(b *BoardFile) { repo(b).Rules = nil }},
		{"nextId must be at least 1", func(b *BoardFile) { repo(b).NextID = 0 }},
		{"bad card id 0", func(b *BoardFile) { task(b).ID = 0 }},
		{"bad card id 1", func(b *BoardFile) { task(b).ID = 1 }},
		{"does not match", func(b *BoardFile) { task(b).Key = "CO-FFFFFFFF-2" }},
		{"has type chore", func(b *BoardFile) { task(b).Type = "chore" }},
		{"has status done", func(b *BoardFile) { task(b).Status = "done" }},
		{"subject is required", func(b *BoardFile) { task(b).Subject = "" }},
		{"summary is", func(b *BoardFile) { task(b).Summary = strings.Repeat("s", MaxSummary+1) }},
		{"ac has", func(b *BoardFile) { task(b).AC = make([]string, MaxACItems+1) }},
		{"negative counter", func(b *BoardFile) { task(b).Round = -1 }},
		{"rank 4503599627370497 is out of range", func(b *BoardFile) { task(b).Rank = MaxRank + 1 }},
		{"rank -4503599627370497 is out of range", func(b *BoardFile) { task(b).Rank = -MaxRank - 1 }},
		{"only a task can be routine", func(b *BoardFile) { b.Repositories[0].Cards[0].Routine = true }},
		{"has block cause bored", func(b *BoardFile) { task(b).Status, task(b).BlockCause = "blocked", new("bored") }},
		{"bad branch", func(b *BoardFile) { task(b).Branch = new("-x") }},
		{"pr must be an http or https URL", func(b *BoardFile) { task(b).PR = new("ftp://x/1") }},
		{"passedAt must be", func(b *BoardFile) { task(b).PassedAt = new("x") }},
		{"mergeDueAt must be", func(b *BoardFile) { task(b).MergeDueAt = new("x") }},
		{"verifyBase is empty", func(b *BoardFile) { task(b).VerifyBase = new("") }},
		{"createdAt must be", func(b *BoardFile) { task(b).CreatedAt = "" }},
		{"updatedAt must be", func(b *BoardFile) { task(b).UpdatedAt = "" }},
		{"pick.at must be", func(b *BoardFile) { task(b).Pick.At = "" }},
		{"pick.leaseAt must be", func(b *BoardFile) { task(b).Pick.LeaseAt = "" }},
		{"pick.agent is required", func(b *BoardFile) { task(b).Pick.Agent = "" }},
		{"activity.at must be", func(b *BoardFile) { event(b).At = "" }},
		{"has activity actor robot", func(b *BoardFile) { event(b).Actor.Kind = "robot" }},
		{"activity actor is required", func(b *BoardFile) { event(b).Actor.Name = "" }},
		{"activity member is", func(b *BoardFile) { event(b).Actor.Member = strings.Repeat("m", MaxRepoName+1) }},
		{"has activity kind party", func(b *BoardFile) { event(b).Kind = "party" }},
		{"activity is", func(b *BoardFile) { event(b).Text = strings.Repeat("t", MaxEventText+1) }},
		{"has activity status done", func(b *BoardFile) { event(b).To = "done" }},
		{"is not above card id", func(b *BoardFile) { repo(b).NextID = 2 }},
		{"agent must start with a letter", func(b *BoardFile) { task(b).Agent = new("no good") }},
		{"model must start with", func(b *BoardFile) { task(b).Model = new("no good") }},
		{"steps.plan.model must start with", func(b *BoardFile) {
			task(b).Steps = &Steps{Plan: &StepSetting{Model: new("no good")}}
		}},
		{"issue number must be positive", func(b *BoardFile) { task(b).Issue = &Issue{URL: "https://github.com/o/r/issues/1"} }},
		{"is linked to another card", func(b *BoardFile) {
			issue := Issue{Number: 1, URL: "https://github.com/o/r/issues/1"}
			b.Repositories[0].Cards[0].Issue, task(b).Issue = &issue, &issue
		}},
		{"is not in this repository", func(b *BoardFile) { task(b).Parent = new("CO-0A1B2C3D-9") }},
		{"stackedOn", func(b *BoardFile) { task(b).StackedOn = new(CardKey(boardHash, 1)) }},
		{"is not a task or bug but has dependsOn", func(b *BoardFile) {
			b.Repositories[0].Cards[0].DependsOn = []string{CardKey(boardHash, 2)}
		}},
		{"has a parent cycle", func(b *BoardFile) {
			b.Repositories[0].Cards[0].Parent = new(CardKey(boardHash, 2))
		}},
	} {
		b := validBoard()
		tc.mutate(&b)
		err := ValidateBoard(b)
		if CodeOf(err) != Invalid || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v", tc.say, err)
		}
	}
}

func TestNormalizeRules(t *testing.T) {
	r, err := NormalizeRules(`{"defaultBranch":"trunk"}`)
	if err != nil || r.DefaultBranch != "trunk" || r.Verify == nil || r.Visibility != "private" {
		t.Errorf("rules = %+v, %v", r, err)
	}
	for text, want := range map[string]string{`{}`: "linked", `{"issueSync":""}`: "linked", `{"issueSync":"off"}`: "off", `{"issueSync":"all"}`: "all"} {
		if r, err := NormalizeRules(text); err != nil || r.IssueSync != want {
			t.Errorf("%s: issueSync = %q, %v; want %q", text, r.IssueSync, err, want)
		}
	}
	if r := NormalizeStoredRules(Rules{}); r.IssueSync != "linked" {
		t.Errorf("issueSync of empty rules = %q", r.IssueSync)
	}
	if _, err := NormalizeRules(strings.Repeat(" ", MaxRulesText+1)); CodeOf(err) != Invalid {
		t.Errorf("too long: %v", err)
	}
	if _, err := NormalizeRules("{"); err == nil || CodeOf(err) != "" {
		t.Errorf("bad JSON: %v", err)
	}
}
