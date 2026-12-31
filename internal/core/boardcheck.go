// The checks a board file must pass before it is imported, none of which needs a database.

package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ValidateBoard checks b against the format, normalising in place what an import stores: canonical
// URLs, trimmed text, defaulted rules and block causes.
func ValidateBoard(b BoardFile) error {
	if b.Format != BoardFormat {
		return Errorf(Invalid, "board format %q is not %s", b.Format, BoardFormat)
	}
	if b.Version < LegacyBoardVersion || b.Version > BoardVersion {
		return Errorf(Invalid, "board version %d is not supported", b.Version)
	}
	if _, err := parseStamp(b.ExportedAt, "exportedAt"); err != nil {
		return err
	}
	seenHash := map[string]bool{}
	seenURL := map[string]string{}
	for i := range b.Repositories {
		r := &b.Repositories[i]
		if !ValidHash(r.Hash) {
			return Errorf(Invalid, "repository hash %q is not 8 hex digits", r.Hash)
		}
		if seenHash[r.Hash] {
			return Errorf(Invalid, "repository %s is listed twice", r.Hash)
		}
		seenHash[r.Hash] = true
		if r.Workspace != "" && b.Version < workspaceBoardVersion {
			return Errorf(Invalid, "repository %s names a workspace, which a version %d board file cannot", r.Hash, b.Version)
		}
		if r.Review != "" && b.Version < reviewBoardVersion {
			return Errorf(Invalid, "repository %s has a review state, which a version %d board file cannot", r.Hash, b.Version)
		}
		if r.Review != "" && r.Review != ReviewPending && r.Review != ReviewApproved && r.Review != ReviewRejected {
			return Errorf(Invalid, "repository %s has review state %q", r.Hash, r.Review)
		}
		if _, err := RequireText(r.Name, "name", MaxRepoName); err != nil {
			return err
		}
		if r.URL != nil {
			u, err := ParseRepoURL(*r.URL)
			if err != nil {
				return err
			}
			r.URL = &u.Canonical
			// a URL is unique within a workspace (repos_url), not across them
			key := SlugOrDefault(r.Workspace) + " " + u.Canonical
			if other, ok := seenURL[key]; ok {
				return Errorf(Invalid, "repository URL %s is used by %s and %s", u.Canonical, other, r.Hash)
			}
			seenURL[key] = r.Hash
		}
		if r.ReadStatus != "" && r.ReadStatus != ReadUnknown && r.ReadStatus != ReadOK && r.ReadStatus != ReadUnreadable && r.ReadStatus != ReadNoURL {
			return Errorf(Invalid, "repository %s has read status %s", r.Hash, r.ReadStatus)
		}
		for _, p := range []struct {
			v    *string
			what string
		}{
			{r.LastReadAt, "lastReadAt"},
			{r.CursorAt, "cursorAt"},
			{r.LastCheckAt, "lastCheckAt"},
		} {
			if p.v != nil {
				if _, err := parseStamp(*p.v, p.what); err != nil {
					return err
				}
			}
		}
		if (r.CursorSHA == "") != (r.CursorAt == nil) {
			return Errorf(Invalid, "repository %s cursor needs both cursorSha and cursorAt, or neither", r.Hash)
		}
		if r.Rules != nil {
			if _, err := parseStamp(r.RulesSyncedAt, "rulesSyncedAt"); err != nil {
				return err
			}
			if _, err := RequireText(r.RulesSyncedBy, "rulesSyncedBy", MaxAgentName); err != nil {
				return err
			}
			if r.RulesSource != "" && r.RulesSource != SourceRemote && r.RulesSource != SourceAgent {
				return Errorf(Invalid, "repository %s has a bad rulesSource %s", r.Hash, r.RulesSource)
			}
			*r.Rules = NormalizeStoredRules(*r.Rules)
			if err := checkBoardRules(r.Hash, r.Rules); err != nil {
				return err
			}
		} else if r.RulesSyncedAt != "" || r.RulesSyncedBy != "" || r.RulesSource != "" {
			return Errorf(Invalid, "repository %s has rules sync fields but no rules", r.Hash)
		}
		if err := validateCards(r.Hash, r.NextID, r.Cards); err != nil {
			return err
		}
	}
	return nil
}

// legacyBranch is CheckBranch as it was before 10b574d tightened it to validBranch (which also
// refuses a trailing .lock and a leading or trailing /): a card's branch stored then must still import.
func legacyBranch(branch string) (string, error) {
	b, err := RequireText(branch, "branch", MaxBranch)
	if err != nil {
		return "", err
	}
	if !BranchChars(b) || strings.HasPrefix(b, "-") || strings.Contains(b, "..") {
		return "", Errorf(Invalid, "bad branch %s", b)
	}
	return b, nil
}

// checkBoardRules holds a file's rules to the ranges a .cardout.yaml may set and normalises their steps.
func checkBoardRules(hash string, r *Rules) error {
	// Looser than validBranch, which 10b574d made git.default_branch's rule: a database from before
	// may hold a value such as x..y that validBranch refuses, and its export must still import. The
	// characters stay those of branchPattern, since agents paste the value into shell commands.
	if !BranchChars(r.DefaultBranch) || utf8.RuneCountInString(r.DefaultBranch) > MaxBranch {
		return Errorf(Invalid, "repository %s rules defaultBranch %q must be 1..%d characters of [A-Za-z0-9._/-]", hash, r.DefaultBranch, MaxBranch)
	}
	for _, n := range []struct {
		what      string
		v, lo, hi int
	}{
		{"maxRetries", r.MaxRetries, 1, 20},
		{"maxReviewRounds", r.MaxReviewRounds, 1, 20},
		{"handleTimeMinutes", r.HandleTime, 5, 24 * 60},
		{"mergeIntervalMinutes", r.MergeInterval, 1, 24 * 60},
		{"mergeLimit", r.MergeLimit, 1, 100},
		{"parallel", r.Parallel, 1, 8},
	} {
		if n.v < n.lo || n.v > n.hi {
			return Errorf(Invalid, "repository %s rules %s is %d, it must be %d..%d", hash, n.what, n.v, n.lo, n.hi)
		}
	}
	if err := checkIssueSync(r.IssueSync, "issueSync"); err != nil {
		return Errorf(Invalid, "repository %s rules %s", hash, err.Error())
	}
	steps, err := CheckSteps(r.Steps, "steps")
	if err != nil {
		return Errorf(Invalid, "repository %s rules %s", hash, err.Error())
	}
	r.Steps = steps
	return nil
}

func validateCards(hash string, nextID int, cards []BoardCard) error {
	if nextID < 1 {
		return Errorf(Invalid, "repository %s nextId must be at least 1", hash)
	}
	ids := map[int]bool{}
	keys := map[string]bool{}
	maxID := 0
	for i := range cards {
		c := &cards[i]
		if c.ID < 1 || ids[c.ID] {
			return Errorf(Invalid, "repository %s has a bad card id %d", hash, c.ID)
		}
		ids[c.ID] = true
		if c.ID > maxID {
			maxID = c.ID
		}
		want := CardKey(hash, c.ID)
		if c.Key != want {
			return Errorf(Invalid, "card key %s does not match %s", c.Key, want)
		}
		if keys[c.Key] {
			return Errorf(Invalid, "card %s is listed twice", c.Key)
		}
		keys[c.Key] = true
		if !slices.Contains(Types, c.Type) {
			return Errorf(Invalid, "card %s has type %s", c.Key, c.Type)
		}
		if !slices.Contains(Statuses, c.Status) {
			return Errorf(Invalid, "card %s has status %s", c.Key, c.Status)
		}
		if _, err := RequireText(c.Subject, "subject", MaxSubject); err != nil {
			return err
		}
		if err := CheckLength(c.Summary, "summary", MaxSummary); err != nil {
			return err
		}
		c.Summary = strings.TrimSpace(c.Summary)
		if err := CheckAC(c.AC); err != nil {
			return err
		}
		c.AC = TrimAC(c.AC)
		if c.VerifyFailures < 0 || c.ReviewRounds < 0 || c.MergeChecks < 0 || c.Round < 0 {
			return Errorf(Invalid, "card %s has a negative counter", c.Key)
		}
		if c.Rank > MaxRank || c.Rank < -MaxRank {
			return Errorf(Invalid, "card %s rank %d is out of range, it must be within ±%d", c.Key, c.Rank, MaxRank)
		}
		if err := CheckRoutine(c.Type, c.Routine); err != nil {
			return Errorf(Invalid, "card %s: %s", c.Key, err.Error())
		}
		var err error
		if c.BlockCause, err = CheckBlockCause(c.Key, c.Status, c.BlockCause); err != nil {
			return err
		}
		if c.Branch, err = CheckLink(c.Branch, legacyBranch); err != nil {
			return Errorf(Invalid, "card %s %s", c.Key, err.Error())
		}
		if c.PR, err = CheckLink(c.PR, CheckPR); err != nil {
			return Errorf(Invalid, "card %s %s", c.Key, err.Error())
		}
		for _, p := range []struct {
			v    *string
			what string
		}{
			{c.PassedAt, "passedAt"},
			{c.MergeDueAt, "mergeDueAt"},
		} {
			if p.v != nil {
				if _, err := parseStamp(*p.v, p.what); err != nil {
					return err
				}
			}
		}
		if c.VerifyBase != nil && *c.VerifyBase == "" {
			return Errorf(Invalid, "card %s verifyBase is empty", c.Key)
		}
		if _, err := parseStamp(c.CreatedAt, "createdAt"); err != nil {
			return err
		}
		if _, err := parseStamp(c.UpdatedAt, "updatedAt"); err != nil {
			return err
		}
		if c.Pick != nil {
			if _, err := parseStamp(c.Pick.At, "pick.at"); err != nil {
				return err
			}
			if _, err := parseStamp(c.Pick.LeaseAt, "pick.leaseAt"); err != nil {
				return err
			}
			if _, err := RequireText(c.Pick.Agent, "pick.agent", MaxAgentName); err != nil {
				return err
			}
		}
		if c.Activity == nil {
			c.Activity = []Event{}
		}
		for _, e := range c.Activity {
			if err := validateEvent(c.Key, e); err != nil {
				return err
			}
		}
	}
	if nextID <= maxID {
		return Errorf(Invalid, "repository %s nextId %d is not above card id %d", hash, nextID, maxID)
	}
	issues := map[int]bool{}
	for i := range cards {
		c := &cards[i]
		agent, err := CheckCardAgent(c.Agent)
		if err != nil {
			return err
		}
		model, err := CheckCardModel(c.Model)
		if err != nil {
			return err
		}
		c.Agent, c.Model = agent, model
		if c.Steps, err = CheckSteps(c.Steps, "steps"); err != nil {
			return Errorf(Invalid, "card %s %s", c.Key, err.Error())
		}
		if c.Issue != nil {
			issue, err := CheckIssue(*c.Issue)
			if err != nil {
				return Errorf(Invalid, "card %s %s", c.Key, err.Error())
			}
			if issues[issue.Number] {
				return Errorf(Invalid, "card %s issue #%d is linked to another card", c.Key, issue.Number)
			}
			issues[issue.Number] = true
			c.Issue = &issue
		}
		if c.Parent == nil {
			continue
		}
		if *c.Parent == c.Key || !keys[*c.Parent] {
			return Errorf(Invalid, "card %s parent %s is not in this repository", c.Key, *c.Parent)
		}
	}
	if err := checkStacks(cards); err != nil {
		return err
	}
	if err := checkBoardDeps(cards); err != nil {
		return err
	}
	if _, err := OrderBoardCards(cards); err != nil {
		return err
	}
	return nil
}

// checkStacks rejects a stackedOn that names the card itself or anything but another task or bug
// of its repository, or that closes a loop.
func checkStacks(cards []BoardCard) error {
	types := map[string]string{}
	for _, c := range cards {
		types[c.Key] = c.Type
	}
	stacked := map[string]string{}
	for _, c := range cards {
		if c.StackedOn == nil {
			continue
		}
		if t := types[*c.StackedOn]; *c.StackedOn == c.Key || (t != "task" && t != "bug") {
			return Errorf(Invalid, "card %s stackedOn %s is not another task or bug of this repository", c.Key, *c.StackedOn)
		}
		stacked[c.Key] = *c.StackedOn
	}
	for key := range stacked {
		seen := map[string]bool{key: true}
		for b, ok := stacked[key]; ok; b, ok = stacked[b] {
			if seen[b] {
				return Errorf(Invalid, "card %s stackedOn forms a cycle", key)
			}
			seen[b] = true
		}
	}
	return nil
}

// checkBoardDeps rejects a dependsOn on anything but a task or bug, or naming the card itself,
// a repeat or anything but another task or bug of its repository, or one that closes a loop.
func checkBoardDeps(cards []BoardCard) error {
	types := map[string]string{}
	deps := map[string][]string{}
	for _, c := range cards {
		types[c.Key] = c.Type
		deps[c.Key] = c.DependsOn
	}
	for _, c := range cards {
		if len(c.DependsOn) == 0 {
			continue
		}
		if c.Type != "task" && c.Type != "bug" {
			return Errorf(Invalid, "card %s is not a task or bug but has dependsOn", c.Key)
		}
		if len(c.DependsOn) > MaxDepends {
			return Errorf(Invalid, "card %s depends on more than %d cards", c.Key, MaxDepends)
		}
		for i, d := range c.DependsOn {
			if t := types[d]; d == c.Key || (t != "task" && t != "bug") || slices.Contains(c.DependsOn[:i], d) {
				return Errorf(Invalid, "card %s dependsOn %s is not another task or bug of this repository", c.Key, d)
			}
		}
	}
	// Depth-first search with colours: 1 = on the current path, 2 = done.
	state := map[string]int{}
	var visit func(k string) bool
	visit = func(k string) bool {
		switch state[k] {
		case 1:
			return false
		case 2:
			return true
		}
		state[k] = 1
		for _, d := range deps[k] {
			if !visit(d) {
				return false
			}
		}
		state[k] = 2
		return true
	}
	for _, c := range cards {
		if !visit(c.Key) {
			return Errorf(Invalid, "card %s dependsOn forms a cycle", c.Key)
		}
	}
	return nil
}

func validateEvent(key string, e Event) error {
	if _, err := parseStamp(e.At, "activity.at"); err != nil {
		return err
	}
	switch e.Actor.Kind {
	case "human", "agent", "system":
	default:
		return Errorf(Invalid, "card %s has activity actor %s", key, e.Actor.Kind)
	}
	if _, err := RequireText(e.Actor.Name, "activity actor", MaxAgentName); err != nil {
		return err
	}
	if err := CheckLength(e.Actor.Member, "activity member", MaxRepoName); err != nil {
		return err
	}
	if !eventKinds[e.Kind] {
		return Errorf(Invalid, "card %s has activity kind %s", key, e.Kind)
	}
	if err := CheckLength(e.Text, "activity", MaxEventText); err != nil {
		return err
	}
	for _, st := range []string{e.From, e.To} {
		if st != "" && !slices.Contains(Statuses, st) {
			return Errorf(Invalid, "card %s has activity status %s", key, st)
		}
	}
	return nil
}

var eventKinds = map[string]bool{
	"created": true, "reorder": true, "comment": true, "close": true, "status": true,
	"edit": true, "pick": true, "release": true, "renew": true, "fail": true,
	"pass": true, "block": true, "merge": true, "rules": true, "link": true,
	"queue": true, "unqueue": true, "reinit": true, "reply": true,
}

// OrderBoardCards returns cards with every parent before its children, keeping the given order
// otherwise; Invalid when the parents loop.
func OrderBoardCards(cards []BoardCard) ([]BoardCard, error) {
	byKey := map[string]BoardCard{}
	for _, c := range cards {
		byKey[c.Key] = c
	}
	seen := map[string]bool{}
	var out []BoardCard
	var visit func(c BoardCard, stack map[string]bool) error
	visit = func(c BoardCard, stack map[string]bool) error {
		if seen[c.Key] {
			return nil
		}
		if stack[c.Key] {
			return Errorf(Invalid, "card %s has a parent cycle", c.Key)
		}
		stack[c.Key] = true
		if c.Parent != nil {
			if err := visit(byKey[*c.Parent], stack); err != nil {
				return err
			}
		}
		delete(stack, c.Key)
		seen[c.Key] = true
		out = append(out, c)
		return nil
	}
	for _, c := range cards {
		if err := visit(c, map[string]bool{}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func parseStamp(v, what string) (time.Time, error) {
	t, err := time.Parse(TimeLayout, v)
	if err != nil {
		return time.Time{}, Errorf(Invalid, "%s must be a UTC timestamp such as 2026-01-02T03:04:05.000Z", what)
	}
	return t, nil
}

// NormalizeRules parses rules stored as JSON over the defaults, as NormalizeStoredRules leaves them.
func NormalizeRules(text string) (Rules, error) {
	if len(text) > MaxRulesText {
		return Rules{}, Errorf(Invalid, "rules are %d bytes, the limit is %d", len(text), MaxRulesText)
	}
	r := DefaultRules()
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return Rules{}, fmt.Errorf("rules: %w", err)
	}
	return NormalizeStoredRules(r), nil
}

// NormalizeStoredRules fills what rules stored by an older version lack.
func NormalizeStoredRules(r Rules) Rules {
	if r.Verify == nil {
		r.Verify = []string{}
	}
	if r.Skills == nil {
		r.Skills = []string{}
	}
	if r.Visibility == "" {
		r.Visibility = "private"
	}
	if r.Parallel == 0 {
		r.Parallel = DefaultRules().Parallel
	}
	// A file exported before review rounds has no maxReviewRounds; read it as the store does.
	if r.MaxReviewRounds == 0 {
		r.MaxReviewRounds = DefaultRules().MaxReviewRounds
	}
	if r.IssueSync == "" {
		r.IssueSync = DefaultRules().IssueSync
	}
	return r
}

// SlugOrDefault is slug, or the default workspace's slug when it is empty.
func SlugOrDefault(slug string) string {
	if slug == "" {
		return "default"
	}
	return slug
}
