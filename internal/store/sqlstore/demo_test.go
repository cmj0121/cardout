package sqlstore

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func openFixed(t *testing.T, now *time.Time) *SQL {
	t.Helper()
	return openStore(t, WithClock(func() time.Time { return *now }))
}

func TestSeedDemoEmpty(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s := openFixed(t, &now)
	seeded, err := s.SeedDemo(ctx)
	if err != nil || !seeded {
		t.Fatalf("SeedDemo = %v, %v; want true, nil", seeded, err)
	}

	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantRepos := []core.Repo{
		{Hash: repoA, Name: "cmj/cardout", NextID: 12, URL: new("https://example.invalid/cmj/cardout"), ReadStatus: core.ReadUnknown, TokenSource: core.TokenNone, Review: core.ReviewApproved},
		{Hash: repoB, Name: "cmj/wisdom", NextID: 7, URL: new("https://example.invalid/cmj/wisdom"), ReadStatus: core.ReadUnknown, TokenSource: core.TokenNone, Review: core.ReviewApproved},
	}
	if !reflect.DeepEqual(repos, wantRepos) {
		t.Fatalf("ListRepos = %+v, want %+v", repos, wantRepos)
	}

	wantStatus := map[string][]string{
		repoA: {"queued", "queued", "verifying", "processing", "blocked", "merged", "merged", "closed", "initial", "initial", "planning"},
		repoB: {"queued", "queued", "blocked", "merged", "closed", "initial"},
	}
	for repo, want := range wantStatus {
		cards, err := s.ListCards(ctx, core.CardFilter{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, len(cards))
		counted := map[string]int{}
		for i, c := range cards {
			c = full(t, s, c)
			if c.ID != i+1 || c.Rank != int64(i) {
				t.Errorf("%s card %d: id %d rank %d, want id %d rank %d", repo, i, c.ID, c.Rank, i+1, i)
			}
			if len(c.Activity) == 0 || c.CreatedAt != c.Activity[0].At || c.UpdatedAt != c.Activity[len(c.Activity)-1].At {
				t.Errorf("%s: createdAt/updatedAt %s/%s do not match activity", c.Key, c.CreatedAt, c.UpdatedAt)
			}
			if c.HierarchyViolation != nil {
				t.Errorf("%s: demo card misplaced: %s", c.Key, *c.HierarchyViolation)
			}
			got[i] = c.Status
			counted[c.Status]++
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s statuses = %v, want %v", repo, got, want)
		}
		counts, err := s.Counts(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range core.Statuses {
			if counts[st] != counted[st] {
				t.Errorf("%s Counts[%s] = %d, ListCards has %d", repo, st, counts[st], counted[st])
			}
		}
	}

	c, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	wantPick := &core.Pick{At: "2026-11-20T14:05:00.000Z", Agent: "claude-code", LeaseUntil: "2026-11-29T12:00:00.000Z"}
	if !reflect.DeepEqual(c.Pick, wantPick) {
		t.Errorf("pick = %+v, want %+v", c.Pick, wantPick)
	}
	if c.Parent == nil || *c.Parent != ka(2) || c.Branch == nil || *c.Branch != "feat/oauth-callback" ||
		c.PR == nil || *c.PR != "https://github.com/cmj/cardout/pull/17" {
		t.Errorf("parent/branch/pr = %v/%v/%v", c.Parent, c.Branch, c.PR)
	}
	wantActivity := []core.Event{
		{At: "2026-11-05T08:10:00.000Z", Actor: core.Actor{Kind: "agent", Name: "claude-code"}, Kind: "created", Text: "Created task"},
		{At: "2026-11-20T14:05:00.000Z", Actor: core.Actor{Kind: "agent", Name: "claude-code"}, Kind: "pick", Text: "picked at 2026-11-20T14:05:00Z by claude-code"},
		{At: "2026-11-20T14:06:00.000Z", Actor: core.Actor{Kind: "agent", Name: "claude-code"}, Kind: "status", Text: "Working on branch feat/oauth-callback", From: "initial", To: "processing"},
		{At: "2026-11-21T09:30:00.000Z", Actor: core.Actor{Kind: "agent", Name: "claude-code"}, Kind: "status", Text: "Opened PR #17; running review", From: "processing", To: "verifying"},
	}
	if !reflect.DeepEqual(c.Activity, wantActivity) {
		t.Errorf("activity = %+v, want %+v", c.Activity, wantActivity)
	}

	if c, err := s.GetCard(ctx, ka(8)); err != nil || c.Status != "closed" || c.Activity[1].Kind != "close" || c.Activity[1].To != "closed" {
		t.Errorf("A8 = %+v, %v", c, err)
	}
	if c, err := s.GetCard(ctx, ka(5)); err != nil || c.Pick != nil || len(c.AC) != 0 || c.AC == nil {
		t.Errorf("A5 pick/ac = %+v/%v, %v", c.Pick, c.AC, err)
	}

	for _, key := range []string{ka(5), kb(3)} {
		wantCause(t, getCard(t, s, key), core.BlockQuestion)
	}

	if c, err := s.GetCard(ctx, kb(2)); err != nil || c.Pick != nil || len(c.Activity) != 2 || c.Branch == nil || *c.Branch != "feat/skill-index" {
		t.Errorf("B2 pick/activity/branch = %+v/%+v/%v, %v; want no pick", c.Pick, c.Activity, c.Branch, err)
	}
	for _, repo := range []string{repoA, repoB} {
		cards, _ := s.ListCards(ctx, core.CardFilter{Repo: repo})
		for _, c := range cards {
			if c.Pick != nil && c.Type != "task" && c.Type != "bug" {
				t.Errorf("%s (%s) is picked", c.Key, c.Type)
			}
		}
	}

	now = now.Add(24 * time.Hour)
	if c, err := s.GetCard(ctx, ka(3)); err != nil || c.Pick != nil {
		t.Errorf("after 24h pick = %+v, %v; want expired", c.Pick, err)
	}
}

func TestSeedDemoNotEmpty(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	addRepo(t, s, "0000ABCD", "mine")
	seeded, err := s.SeedDemo(ctx)
	if err != nil || seeded {
		t.Fatalf("SeedDemo = %v, %v; want false, nil", seeded, err)
	}
	repos, err := s.ListRepos(ctx)
	if err != nil || len(repos) != 1 {
		t.Fatalf("ListRepos = %+v, %v; want only the existing repo", repos, err)
	}
}

func TestSeedDemoCardWithoutActivity(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	data := `{"repos":[{"hash":"` + repoA + `","name":"x","cards":[{"id":1,"type":"task","status":"initial","subject":"s","ac":[],"activity":[]}]}]}`
	if seeded, err := s.seed(ctx, []byte(data)); err == nil || seeded {
		t.Fatalf("seed = %v, %v; want an error", seeded, err)
	}
	if repos, err := s.ListRepos(ctx); err != nil || len(repos) != 0 {
		t.Fatalf("ListRepos = %+v, %v; want rolled back", repos, err)
	}
}

func TestSeedDemoTwice(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if seeded, err := s.SeedDemo(ctx); err != nil || !seeded {
		t.Fatalf("first SeedDemo = %v, %v", seeded, err)
	}
	if seeded, err := s.SeedDemo(ctx); err != nil || seeded {
		t.Fatalf("second SeedDemo = %v, %v; want false, nil", seeded, err)
	}
	cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA})
	if err != nil || len(cards) != 11 {
		t.Fatalf("ListCards = %d cards, %v; want 11", len(cards), err)
	}
}
