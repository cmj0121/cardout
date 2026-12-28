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
	"github.com/cmj0121/cardout/internal/store"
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

// TestMoveStoresVerifyBase: a move to verifying, by the holder or an unblock, stores the head its
// context carries, with no event of its own; a card keeps the first one it got.
func TestMoveStoresVerifyBase(t *testing.T) {
	s := fixture(t)
	repo, err := s.getRepo(context.Background(), s.db, repoA)
	if err != nil {
		t.Fatal(err)
	}
	sha1, sha2 := strings.Repeat("a1", 20), strings.Repeat("0f", 32)
	first, later := store.WithVerifyBase(context.Background(), repo, sha1), store.WithVerifyBase(context.Background(), repo, sha2)
	want := func(c core.Card, err error, status, base string, events int) {
		t.Helper()
		if err != nil || c.Status != status || core.Deref(c.VerifyBase) != base || len(c.Activity) != events {
			t.Fatalf("card = %s, base %q, %d events, %v; want %s, %q, %d", c.Status, core.Deref(c.VerifyBase), len(c.Activity), err, status, base, events)
		}
	}
	giveAC(t, s, ka(3))
	queue(t, s, ka(3))
	claude := hold(t, s, ka(3), agentA)
	n := len(getCard(t, s, ka(3)).Activity)
	if js, _ := json.Marshal(getCard(t, s, ka(3))); !bytes.Contains(js, []byte(`"verifyBase":null`)) {
		t.Fatalf("card JSON = %s", js)
	}
	c, err := s.SetStatus(first, ka(3), "planning", "plan", claude)
	want(c, err, "planning", "", n+1)
	c, err = s.SetStatus(first, ka(3), "processing", "build", claude)
	want(c, err, "processing", "", n+2)
	c, err = s.SetStatus(first, ka(3), "verifying", "built", claude)
	want(c, err, "verifying", sha1, n+3)
	c, err = s.FailVerify(later, ka(3), "red", claude)
	want(c, err, "processing", sha1, n+4)
	c, err = s.SetStatus(later, ka(3), "verifying", "again", claude)
	want(c, err, "verifying", sha1, n+5)

	setStatus(t, s, ka(4), "blocked")
	n = len(getCard(t, s, ka(4)).Activity)
	c, err = s.Unblock(later, ka(4), "verifying", "go on", human)
	want(c, err, "verifying", sha2, n+1)
}

// TestMoveWithoutVerifyBase: a refused move stores no base, and a head read of another repository, or
// of one closed or replaced since, is dropped while the move goes through.
func TestMoveWithoutVerifyBase(t *testing.T) {
	sha := strings.Repeat("a1", 20)
	verify := func(ctx context.Context, s *SQL, by core.Actor) error {
		_, err := s.SetStatus(ctx, ka(3), "verifying", "built", by)
		return err
	}
	none := func(*testing.T, *SQL) {}
	for name, tc := range map[string]struct {
		read    string // the repository the head was read of
		since   func(t *testing.T, s *SQL)
		move    func(ctx context.Context, s *SQL, by core.Actor) error
		refused core.Code
	}{
		"unchanged":          {repoA, none, verify, ""},
		"another repository": {repoB, none, verify, ""},
		"closed":             {repoA, func(t *testing.T, s *SQL) { setReview(t, s, repoA, core.ReviewPending) }, verify, ""},
		"replaced":           {repoA, func(t *testing.T, s *SQL) { setURL(t, s, repoA, "https://example.invalid/other") }, verify, ""},
		"not the holder": {repoA, none, func(ctx context.Context, s *SQL, by core.Actor) error {
			by.Token = "nope"
			return verify(ctx, s, by)
		}, core.Forbidden},
		"no comment": {repoA, none, func(ctx context.Context, s *SQL, by core.Actor) error {
			_, err := s.SetStatus(ctx, ka(3), "verifying", "", by)
			return err
		}, core.Invalid},
		"no branch to hand over": {repoA, func(t *testing.T, s *SQL) {
			setSteps(t, s, ka(3), &core.Steps{Verify: &core.StepSetting{Agent: new("codex")}})
		}, verify, core.Invalid},
		"unblock of an unblocked card": {repoA, none, func(ctx context.Context, s *SQL, _ core.Actor) error {
			_, err := s.Unblock(ctx, ka(3), "verifying", "go", human)
			return err
		}, core.Forbidden},
	} {
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			giveAC(t, s, ka(3))
			queue(t, s, ka(3))
			by := hold(t, s, ka(3), agentA)
			setStatus(t, s, ka(3), "processing")
			repo, err := s.getRepo(context.Background(), s.db, tc.read)
			if err != nil {
				t.Fatal(err)
			}
			ctx := store.WithVerifyBase(context.Background(), repo, sha)
			tc.since(t, s)
			before := getCard(t, s, ka(3))
			if err := tc.move(ctx, s, by); core.CodeOf(err) != tc.refused {
				t.Fatalf("move = %v, want code %q", err, tc.refused)
			}
			after := getCard(t, s, ka(3))
			if tc.refused != "" {
				if !reflect.DeepEqual(before, after) {
					t.Fatalf("a refused move changed the card: %+v", after)
				}
				return
			}
			want := ""
			if name == "unchanged" {
				want = sha
			}
			if after.Status != "verifying" || core.Deref(after.VerifyBase) != want {
				t.Fatalf("card = %s, base %q; want verifying, %q", after.Status, core.Deref(after.VerifyBase), want)
			}
		})
	}
}
