package sqlstore

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

const repoEmpty = "C0FFEE00"

func TestOverview(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	addRepo(t, s, repoEmpty, "cmj/empty")
	if _, err := s.db.Exec(s.q("UPDATE cards SET ac = ? WHERE key = ?"), `["done"]`, ka(3)); err != nil {
		t.Fatal(err)
	}
	block := func(key, reason string) {
		t.Helper()
		setStatus(t, s, key, "queued")
		if _, err := s.BlockCard(ctx, key, reason, "", hold(t, s, key, agentA)); err != nil {
			t.Fatalf("BlockCard %s: %v", key, err)
		}
	}
	block(ka(3), "first reason")
	if _, err := s.Unblock(ctx, ka(3), "queued", "retry", human); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Hour)
	block(ka(3), "needs a human")
	setStatus(t, s, ka(4), "blocked") // no move to blocked recorded
	setStatus(t, s, ka(5), "verifying")
	setStatus(t, s, ka(7), "processing")
	setStatus(t, s, ka(8), "queued")
	setStatus(t, s, ka(1), "blocked") // an epic is not counted
	setStatus(t, s, kb(1), "planning")
	setStatus(t, s, ka(6), "merged") // a story is not counted either
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "to triage"})
	done := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "bug", Subject: "landed"})
	setStatus(t, s, done.Key, "merged")

	got, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Hash != repoA || got[1].Hash != repoEmpty || got[2].Hash != repoB {
		t.Fatalf("Overview repos = %+v", got)
	}
	a, empty, b := got[0], got[1], got[2]
	if a.Name != "cmj/cardout" || empty.Name != "cmj/empty" || b.Name != "cmj/wisdom" {
		t.Errorf("names = %q %q %q", a.Name, empty.Name, b.Name)
	}
	for _, tc := range []struct {
		name string
		got  map[string]int
		want map[string]int
	}{
		{"repoA", a.Counts, map[string]int{"initial": 1, "queued": 1, "planning": 0, "processing": 1, "verifying": 1, "merged": 1, "blocked": 2}},
		{"empty", empty.Counts, map[string]int{"initial": 0, "queued": 0, "planning": 0, "processing": 0, "verifying": 0, "merged": 0, "blocked": 0}},
		{"repoB", b.Counts, map[string]int{"initial": 0, "queued": 0, "planning": 1, "processing": 0, "verifying": 0, "merged": 0, "blocked": 0}},
	} {
		if !maps.Equal(tc.got, tc.want) {
			t.Errorf("%s counts = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	if empty.Blocked == nil || len(empty.Blocked) != 0 || b.Blocked == nil || len(b.Blocked) != 0 {
		t.Errorf("blocked of repos without blocked cards = %+v, %+v", empty.Blocked, b.Blocked)
	}
	if len(a.Blocked) != 2 {
		t.Fatalf("repoA blocked = %+v", a.Blocked)
	}
	last, bare := a.Blocked[0], a.Blocked[1]
	c3, err := s.GetCard(ctx, ka(3))
	if err != nil {
		t.Fatal(err)
	}
	wantAt := c3.Activity[len(c3.Activity)-1].At
	if last.Key != ka(3) || last.Subject != "task 3" || last.Reason != "needs a human" || last.At == nil || *last.At != wantAt {
		t.Errorf("blocked %s = %+v, want the last block at %s", ka(3), last, wantAt)
	}
	if bare.Key != ka(4) || bare.Subject != "task 4" || bare.Reason != "" || bare.At != nil {
		t.Errorf("blocked %s without an event = %+v", ka(4), bare)
	}
}

func TestOverviewWithoutRepos(t *testing.T) {
	got, err := openStore(t).Overview(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Overview of an empty board = %+v, %v", got, err)
	}
}
