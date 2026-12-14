package sqlstore

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func newIssue(n int, typ, subject string) core.NewIssue {
	return core.NewIssue{
		Issue: core.Issue{Number: n, URL: fmt.Sprintf("https://github.com/cmj/cardout/issues/%d", n)},
		Type:  typ, Subject: subject, Summary: "body of " + subject,
	}
}

func TestImportIssuesFilesInitialLinkedCards(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	out, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(3, "task", "first"), newIssue(5, "bug", "second")}, human)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 0 || !slices.Equal(keys(out.Imported), []string{ka(9), ka(10)}) {
		t.Fatalf("import = %v skipped %d", keys(out.Imported), out.Skipped)
	}
	for i, want := range []struct {
		n            int
		typ, subject string
	}{{3, "task", "first"}, {5, "bug", "second"}} {
		c := out.Imported[i]
		if c.Status != "initial" || c.Type != want.typ || c.Subject != want.subject || c.Summary != "body of "+want.subject || len(c.AC) != 0 {
			t.Fatalf("card %d = %+v", i, c)
		}
		if c.Issue == nil || c.Issue.Number != want.n || c.Issue.URL != fmt.Sprintf("https://github.com/cmj/cardout/issues/%d", want.n) {
			t.Fatalf("card %d issue = %+v", i, c.Issue)
		}
		if e := full(t, s, c).Activity[0]; e.Kind != "created" || e.Text != fmt.Sprintf("Created %s from GitHub issue #%d", want.typ, want.n) || e.Actor != human {
			t.Fatalf("card %d created event = %+v", i, e)
		}
	}
	got, err := s.GetCard(ctx, ka(9))
	if err != nil || got.Issue == nil || got.Issue.Number != 3 {
		t.Fatalf("GetCard issue = %+v, %v", got.Issue, err)
	}
	if plain, _ := s.GetCard(ctx, ka(1)); plain.Issue != nil {
		t.Fatalf("a card filed by hand has issue %+v", plain.Issue)
	}
	ranked, err := s.ranked(ctx, s.db, repoA)
	if err != nil {
		t.Fatal(err)
	}
	wantRanks(t, ranked)
	if n := len(ranked); ranked[n-2].Key != ka(9) || ranked[n-1].Key != ka(10) {
		t.Fatalf("order = %v, want the imports at the bottom", keys(ranked))
	}
}

func TestImportIssuesSkipsLinkedIssues(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	if _, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "one")}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseCard(ctx, ka(9), "not now", human); err != nil {
		t.Fatal(err)
	}
	out, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "one"), newIssue(2, "task", "two"), newIssue(2, "task", "two")}, human)
	if err != nil {
		t.Fatal(err)
	}
	if out.Skipped != 2 || !slices.Equal(keys(out.Imported), []string{ka(10)}) {
		t.Fatalf("again = %v skipped %d", keys(out.Imported), out.Skipped)
	}
	out, err = s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "one"), newIssue(2, "task", "two")}, human)
	if err != nil || out.Skipped != 2 || len(out.Imported) != 0 || out.Imported == nil {
		t.Fatalf("third = %+v, %v", out, err)
	}
	// The same issue number in another repository is another issue.
	out, err = s.ImportIssues(ctx, repoB, []core.NewIssue{newIssue(1, "task", "one")}, human)
	if err != nil || len(out.Imported) != 1 || out.Skipped != 0 {
		t.Fatalf("repo B = %+v, %v", out, err)
	}
	if _, err := s.db.Exec(s.q("UPDATE cards SET issue_number = 2 WHERE key = ?"), ka(9)); err == nil {
		t.Fatal("two cards of one repository were linked to one issue")
	}
}

func TestImportIssuesRejects(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	for name, tc := range map[string]struct {
		repo   string
		issues []core.NewIssue
		by     core.Actor
		code   core.Code
	}{
		"agent":        {repoA, []core.NewIssue{newIssue(1, "task", "x")}, core.Actor{Kind: "agent", Name: "bot"}, core.Forbidden},
		"unknown repo": {"FFFFFFFF", []core.NewIssue{newIssue(1, "task", "x")}, human, core.Invalid},
		"number":       {repoA, []core.NewIssue{newIssue(0, "task", "x")}, human, core.Invalid},
		"url":          {repoA, []core.NewIssue{{Issue: core.Issue{Number: 1, URL: "javascript:alert(1)"}, Type: "task", Subject: "x"}}, human, core.Invalid},
		"type":         {repoA, []core.NewIssue{newIssue(1, "epic2", "x")}, human, core.Invalid},
		"subject":      {repoA, []core.NewIssue{newIssue(1, "task", " ")}, human, core.Invalid},
		"one bad":      {repoA, []core.NewIssue{newIssue(1, "task", "ok"), newIssue(2, "task", "")}, human, core.Invalid},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.ImportIssues(ctx, tc.repo, tc.issues, tc.by)
			wantCode(t, err, tc.code)
		})
	}
	n, err := s.Counts(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if total := n["initial"] + n["queued"]; total != 8 {
		t.Fatalf("counts after rejected imports = %v", n)
	}
}
