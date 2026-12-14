package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestMergeDue(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	passed(t, s, ka(3))
	passed(t, s, ka(4))
	passed(t, s, ka(5))
	setStatus(t, s, ka(4), "closed")
	setStatus(t, s, ka(5), "blocked")
	setStatus(t, s, ka(7), "planning")
	setStatus(t, s, ka(8), "merged")
	mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: "task 9"})
	queue(t, s, ka(9))
	if _, err := s.db.Exec(s.q("UPDATE cards SET merge_due_at = '2099-01-01T00:00:00.000Z' WHERE key = ?"), ka(7)); err != nil {
		t.Fatal(err)
	}

	due, open, err := s.MergeDue(ctx, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(due), []string{ka(3)}) || !slices.Equal(open, []string{ka(3), ka(7), ka(9)}) {
		t.Fatalf("due = %v, open = %v", keys(due), open)
	}
	if _, err := s.MergeReport(ctx, repoA, nil, []string{ka(3)}, agentA); err != nil {
		t.Fatal(err)
	}
	if due, _, _ := s.MergeDue(ctx, repoA); len(due) != 0 {
		t.Fatalf("due before interval = %v", keys(due))
	}
	clock.advance(15 * time.Minute)
	if due, _, _ := s.MergeDue(ctx, repoA); !slices.Equal(keys(due), []string{ka(3)}) {
		t.Fatalf("due after interval = %v", keys(due))
	}
	_, _, err = s.MergeDue(ctx, "00000000")
	wantCode(t, err, core.Invalid)
}

func TestMergeReport(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nmerge_check:\n  interval: 10m\n  limit: 2\n")
	passed(t, s, ka(3))
	passed(t, s, ka(4))
	setStatus(t, s, ka(7), "planning")
	setStatus(t, s, ka(8), "closed")

	res, err := s.MergeReport(ctx, repoA, []string{ka(3), ka(7), ka(8), ka(2), kb(1), ka(99)}, []string{ka(3), ka(4), ka(5)}, agentA)
	if err != nil {
		t.Fatal(err)
	}
	want := core.MergeResult{
		Merged:    []string{ka(3), ka(7)},
		Counted:   []string{ka(4)},
		Blocked:   []string{},
		Skipped:   []string{ka(8), ka(2), kb(1), ka(99), ka(5)},
		Restarted: []string{},
	}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("res = %+v", res)
	}
	c3, _ := s.GetCard(ctx, ka(3))
	if c3.Status != "merged" || c3.Pick != nil || last(c3).Kind != "merge" || last(c3).From != "verifying" {
		t.Fatalf("c3 = %+v", c3)
	}
	c4, _ := s.GetCard(ctx, ka(4))
	if e := last(c4); c4.Status != "verifying" || c4.MergeChecks != 1 || c4.MergeDueAt == nil ||
		*c4.MergeDueAt != plusMinutes(t, e.At, 10) || e.Kind != "merge" || c4.Pick == nil {
		t.Fatalf("c4 = %+v", c4)
	}

	res, _ = s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
	if !slices.Equal(res.Skipped, []string{ka(4)}) {
		t.Fatalf("not due = %+v", res)
	}
	clock.advance(10 * time.Minute)
	res, _ = s.MergeReport(ctx, repoA, nil, []string{ka(4)}, agentA)
	if !slices.Equal(res.Blocked, []string{ka(4)}) {
		t.Fatalf("limit = %+v", res)
	}
	c4, _ = s.GetCard(ctx, ka(4))
	if c4.Status != "blocked" || c4.Pick != nil || c4.MergeChecks != 2 {
		t.Fatalf("c4 = %+v", c4)
	}
	c4, err = s.Unblock(ctx, ka(4), "verifying", "retry", human)
	if err != nil || c4.MergeChecks != 0 || c4.MergeDueAt != nil || c4.PassedAt != nil {
		t.Fatalf("unblocked = %+v, %v", c4, err)
	}

	_, err = s.MergeReport(ctx, repoA, nil, nil, human)
	wantCode(t, err, core.Invalid)
	_, err = s.MergeReport(ctx, "00000000", nil, nil, agentA)
	wantCode(t, err, core.Invalid)
}

func TestMergeReportBySystem(t *testing.T) {
	s := fixture(t)
	if _, err := s.MergeReport(context.Background(), repoA, nil, nil, core.System); err != nil {
		t.Fatalf("MergeReport by system: %v", err)
	}
	_, err := s.MergeReport(context.Background(), repoA, nil, nil, human)
	wantCode(t, err, core.Invalid)
}

func TestSetVerifyBase(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase != nil {
		t.Fatalf("new card verifyBase = %v", *c.VerifyBase)
	}
	before, _ := s.GetCard(ctx, ka(3))
	sha1, sha256 := strings.Repeat("a1", 20), strings.Repeat("0f", 32)
	for _, sha := range []string{sha1, sha256} {
		if err := s.SetVerifyBase(ctx, ka(3), &sha); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCard(ctx, ka(3))
		if c.VerifyBase == nil || *c.VerifyBase != sha || c.UpdatedAt != before.UpdatedAt || len(c.Activity) != len(before.Activity) {
			t.Fatalf("after SetVerifyBase(%s) = %+v", sha, c)
		}
	}
	setStatus(t, s, ka(3), "blocked")
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase == nil || *c.VerifyBase != sha256 {
		t.Fatalf("status change dropped verifyBase: %+v", c.VerifyBase)
	}
	js, _ := json.Marshal(before)
	if !bytes.Contains(js, []byte(`"verifyBase":null`)) {
		t.Fatalf("card JSON = %s", js)
	}
	if err := s.SetVerifyBase(ctx, ka(3), nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCard(ctx, ka(3)); c.VerifyBase != nil {
		t.Fatalf("cleared verifyBase = %v", *c.VerifyBase)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A1", 20), strings.Repeat("a", 41), strings.Repeat("g", 40)} {
		wantCode(t, s.SetVerifyBase(ctx, ka(3), &bad), core.Invalid)
	}
	wantCode(t, s.SetVerifyBase(ctx, "CO-FFFFFFFF-1", &sha1), core.NotFound)
}
