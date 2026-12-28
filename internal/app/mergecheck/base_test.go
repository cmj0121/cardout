package mergecheck

import (
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

var human = core.Actor{Kind: "human", Name: "local"}

// verify moves key to verifying as card_status does: the head is read, then the card moved.
func (e *mcEnv) verify(t *testing.T, key string) core.Card {
	t.Helper()
	return e.toVerifying(t, e.mc.ReadBase(e.ctx, key, "processing"), key)
}

// pick has agent name pick key.
func (e *mcEnv) pick(t *testing.T, key, name string) {
	t.Helper()
	by := core.Actor{Kind: "agent", Name: name}
	c, err := e.st.PickCard(e.ctx, key, nil, by)
	if err != nil {
		t.Fatal(err)
	}
	by.Token = c.PickToken
	e.held[key] = by
}

// link records a branch on key.
func (e *mcEnv) link(t *testing.T, key string) {
	t.Helper()
	if _, err := e.st.LinkCard(e.ctx, key, new("feat/x"), nil, e.held[key]); err != nil {
		t.Fatal(err)
	}
}

// byCodex files a task, routine or not, whose verify step is codex's and takes it to processing with a branch.
func (e *mcEnv) byCodex(t *testing.T, routine bool) string {
	t.Helper()
	key := e.processing(t, core.NewCard{Routine: routine, Steps: &core.Steps{Verify: &core.StepSetting{Agent: new("codex")}}})
	e.link(t, key)
	return key
}

// passedByCodex moves key to verifying, where codex picks and passes it at once.
func (e *mcEnv) passedByCodex(t *testing.T, key string) core.Card {
	t.Helper()
	c := e.verify(t, key)
	e.pick(t, key, "codex")
	e.pass(t, key)
	return c
}

func wantBase(t *testing.T, c core.Card, n int) {
	t.Helper()
	if c.Status != "verifying" || c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(n) {
		t.Fatalf("card = %s, base %v; want verifying from %s", c.Status, c.VerifyBase, apptest.SHA(n))
	}
}

// TestReadBase: a card entering verifying takes the default-branch head as its verify base; when
// the head cannot be read it takes the scan cursor, and none when there is no cursor yet.
func TestReadBase(t *testing.T) {
	e := newMCEnv(t, "")
	down := &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}

	// no head to read and no cursor yet: no base
	e.rd.SetErr(apptest.RepoURL, down)
	if c := e.verify(t, e.processing(t, core.NewCard{})); c.Status != "verifying" || c.VerifyBase != nil {
		t.Fatalf("without a head or a cursor: %s, base %v", c.Status, c.VerifyBase)
	}
	e.rd.SetErr(apptest.RepoURL, nil)

	// the head of the default branch
	e.rd.Push(apptest.RepoURL, e.commit(1))
	first := e.processing(t, core.NewCard{})
	wantBase(t, e.verify(t, first), 1)
	wantBase(t, e.card(t, first), 1)

	// a scan leaves its cursor at commit 2; with the head unreadable the next card takes it
	e.passed(t, nil)
	e.rd.Push(apptest.RepoURL, e.commit(2))
	e.check(t)
	if r := e.repo(t); r.CursorSHA != apptest.SHA(2) {
		t.Fatalf("cursor = %q, want %s", r.CursorSHA, apptest.SHA(2))
	}
	e.rd.Push(apptest.RepoURL, e.commit(3))
	second := e.processing(t, core.NewCard{})
	e.rd.SetErr(apptest.RepoURL, down)
	wantBase(t, e.verify(t, second), 2)
}

// TestReadBaseMalformedHead: a remote head that is not a full SHA is no verify base; the move goes through.
func TestReadBaseMalformedHead(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1)[:12], At: e.now()})
	if c := e.verify(t, e.processing(t, core.NewCard{})); c.Status != "verifying" || c.VerifyBase != nil {
		t.Fatalf("card = %s, base %v; want verifying without one", c.Status, c.VerifyBase)
	}
}

// TestReadBaseOnlyForMove: the head is not read for a move that is plainly refused or a card that has a base.
func TestReadBaseOnlyForMove(t *testing.T) {
	e := newMCEnv(t, "")
	reads := &apptest.CountingReader{Reader: e.rd}
	e.mc.rd = reads
	e.rd.Push(apptest.RepoURL, e.commit(1))
	goal, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "story", Subject: "goal"}, human)
	if err != nil {
		t.Fatal(err)
	}
	building, based := e.processing(t, core.NewCard{}), e.verifying(t, new(apptest.SHA(1)))
	if _, err := e.st.FailVerify(e.ctx, based, "red", e.held[based]); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, key, from string }{
		{"a goal", goal.Key, goal.Status},
		{"unblocking a card that is not blocked", building, "blocked"},
		{"a card that has a base", based, "processing"},
		{"an unknown card", apptest.KeyA(99), "processing"},
	} {
		if ctx := e.mc.ReadBase(e.ctx, tc.key, tc.from); ctx != e.ctx || reads.Reads.Load() != 0 {
			t.Errorf("%s: %d reads, context changed %v", tc.name, reads.Reads.Load(), ctx != e.ctx)
		}
	}
	if ctx := e.mc.ReadBase(e.ctx, building, "processing"); ctx == e.ctx || reads.Reads.Load() != 1 {
		t.Errorf("a building card: %d reads, want the head", reads.Reads.Load())
	}
}

// TestBaseOfHandedOverCard: the move that hands a card over answers with the head from before it; the
// next agent may pass the card at once and its work land, and the card merges.
func TestBaseOfHandedOverCard(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(apptest.RepoURL, e.commit(1))
	key := e.byCodex(t, false)
	c := e.passedByCodex(t, key)
	e.rd.Push(apptest.RepoURL, e.commit(2, key))
	wantBase(t, c, 1)
	if !c.HandedOver {
		t.Fatal("the move does not say it handed the card over")
	}
	wantBase(t, e.card(t, key), 1)
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("landed card = %s, want merged", c.Status)
	}
}

// TestEarlierCommitDoesNotMerge: a card passed at once by the next agent is not merged by a commit
// of an earlier pull request, nor a routine's second round by its first one's.
func TestEarlierCommitDoesNotMerge(t *testing.T) {
	notMerged := func(t *testing.T, e *mcEnv, key string, base, round int) {
		t.Helper()
		e.check(t)
		c := e.card(t, key)
		wantBase(t, c, base)
		if c.PassedAt == nil || c.MergeChecks != 1 || c.Round != round {
			t.Fatalf("passed %v, %d checks, round %d; want passed, 1 check, round %d", c.PassedAt, c.MergeChecks, c.Round, round)
		}
	}
	t.Run("pull request", func(t *testing.T) {
		e := newMCEnv(t, "")
		key := e.byCodex(t, false)
		e.rd.Push(apptest.RepoURL, e.commit(1, key))
		e.passedByCodex(t, key)
		notMerged(t, e, key, 1, 0)
	})
	t.Run("routine round", func(t *testing.T) {
		e := newMCEnv(t, "")
		e.rd.Push(apptest.RepoURL, e.commit(1))
		key := e.byCodex(t, true)
		e.passedByCodex(t, key)
		e.rd.Push(apptest.RepoURL, e.commit(2, key))
		e.check(t)
		if c := e.card(t, key); c.Status != "initial" || c.Round != 1 || c.VerifyBase != nil {
			t.Fatalf("after round 1: %s, round %d, base %v", c.Status, c.Round, c.VerifyBase)
		}
		if _, err := e.st.QueueCard(e.ctx, key, "", human); err != nil {
			t.Fatal(err)
		}
		e.pickToProcessing(t, key)
		e.link(t, key)
		e.passedByCodex(t, key)
		notMerged(t, e, key, 2, 1)
	})
}

// TestLandedThenBlockedMerges: a card that landed, was blocked before the check saw it, unblocked to
// verifying and passed again keeps its first base, so the landing still merges it.
func TestLandedThenBlockedMerges(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(apptest.RepoURL, e.commit(1))
	key := e.byCodex(t, false)
	e.passedByCodex(t, key)
	e.rd.Push(apptest.RepoURL, e.commit(2, key))
	if _, err := e.st.BlockCard(e.ctx, key, "why?", core.BlockQuestion, e.held[key]); err != nil {
		t.Fatal(err)
	}
	e.advance(time.Minute)
	c, err := e.st.Unblock(e.mc.ReadBase(e.ctx, key, "blocked"), key, "verifying", "go on", human)
	if err != nil {
		t.Fatal(err)
	}
	wantBase(t, c, 1)
	e.pick(t, key, "codex")
	e.pass(t, key)
	e.check(t)
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("landed card = %s, want merged", c.Status)
	}
}
