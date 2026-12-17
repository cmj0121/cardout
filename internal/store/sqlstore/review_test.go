// What a repository whose review is pending or rejected still lets its cards do.

package sqlstore

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// setReview records a decision on repo hash, as an admin's would.
func setReview(t *testing.T, s *SQL, hash, review string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE repos SET review = ? WHERE hash = ?"), review, hash); err != nil {
		t.Fatal(err)
	}
}

// closeRepo gives legacy repo hash, which has no URL, its first one, which leaves it pending,
// and then the review state asked for.
func closeRepo(t *testing.T, s *SQL, hash, review string) {
	t.Helper()
	r, err := s.UpdateRepo(context.Background(), hash, core.RepoPatch{SetURL: true, URL: testURL(hash), Pending: true})
	if err != nil || r.Review != core.ReviewPending {
		t.Fatalf("UpdateRepo = %+v, %v, want pending", r, err)
	}
	if review != core.ReviewPending {
		setReview(t, s, hash, review)
	}
}

// boardRows is every stored value a refused write could have changed.
func boardRows(t *testing.T, s *SQL) []string {
	t.Helper()
	out := dumpRows(t, s.db, "SELECT * FROM cards ORDER BY key")
	out = append(out, dumpRows(t, s.db, "SELECT * FROM activity ORDER BY seq")...)
	return append(out, dumpRows(t, s.db, "SELECT * FROM repos ORDER BY hash")...)
}

func TestClosedRepoRefusesNewWork(t *testing.T) {
	ctx := context.Background()
	messages := map[string]string{
		core.ReviewPending:  "repository " + repoA + " waits for a CardOut admin's approval",
		core.ReviewRejected: "repository " + repoA + " was rejected by a CardOut admin",
	}
	for review, message := range messages {
		t.Run(review, func(t *testing.T) {
			s := open(t)
			legacyRepo(t, s, repoA)
			addRepo(t, s, repoB, "open")
			for _, c := range []core.NewCard{
				{Type: "task", Subject: "initial"},
				{Type: "task", Subject: "queued"},
				{Type: "epic", Subject: "epic"},
				{Type: "story", Subject: "story", Parent: new(ka(3))},
				{Type: "task", Subject: "beneath", Parent: new(ka(4))},
				{Type: "task", Subject: "blocked"},
				{Type: "epic", Subject: "empty and blocked"},
				{Type: "story", Subject: "to convert"},
				{Type: "task", Subject: "to wrap", Parent: new(ka(8))},
				{Type: "task", Subject: "expired"},
				{Type: "task", Subject: "no criteria"},
			} {
				c.Repo = repoA
				if c.Type == "task" && c.Subject != "no criteria" {
					c.AC = []string{"works"}
				}
				mustCreate(t, s, c)
			}
			queue(t, s, ka(2))
			queue(t, s, ka(10))
			queue(t, s, ka(11))
			setStatus(t, s, ka(6), "blocked")
			setStatus(t, s, ka(7), "blocked")
			setPick(t, s, ka(10)) // its lease ran out long ago
			if _, err := s.db.Exec(s.q("UPDATE cards SET lease_at = '2020-01-01T00:00:00.000Z' WHERE key = ?"), ka(10)); err != nil {
				t.Fatal(err)
			}
			mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "b", AC: []string{"works"}})
			closeRepo(t, s, repoA, review)

			newCard := core.NewCard{Repo: repoA, Type: "task", Subject: "new", AC: []string{"works"}}
			tree := core.NewTree{Type: "epic", Subject: "new", Children: []core.NewTree{{Type: "task", Subject: "new"}}}
			convert := func(dry bool) func() error {
				return func() error {
					_, err := s.ConvertCard(ctx, ka(8), core.Convert{Type: "epic", Mode: "wrap", DryRun: dry}, human)
					return err
				}
			}
			queueOf := func(key string, by core.Actor) func() error {
				return func() error { _, err := s.QueueCard(ctx, key, "", by); return err }
			}
			unblock := func(key string) func() error {
				return func() error { _, err := s.Unblock(ctx, key, "queued", "go on", human); return err }
			}
			pick := func(key string) func() error {
				return func() error { _, err := s.PickCard(ctx, key, nil, agentA); return err }
			}
			writes := []struct {
				name string
				do   func() error
			}{
				{"create", func() error { _, err := s.CreateCard(ctx, newCard, human); return err }},
				{"create by an agent", func() error { _, err := s.CreateCard(ctx, newCard, agentA); return err }},
				{"tree", func() error { _, err := s.CreateTree(ctx, repoA, nil, tree, agentA); return err }},
				{"file trees", func() error {
					_, err := s.FileTrees(ctx, repoA, new(ka(3)), []core.NewTree{{Type: "story", Subject: "new"}}, false, human)
					return err
				}},
				{"file and queue trees", func() error {
					_, err := s.FileTrees(ctx, repoA, nil, []core.NewTree{tree}, true, human)
					return err
				}},
				{"import issues", func() error {
					_, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "new")}, human)
					return err
				}},
				{"convert with a wrap", convert(false)},
				{"convert with a wrap, dry run", convert(true)},
				{"queue a task", queueOf(ka(1), human)},
				{"queue by an agent", queueOf(ka(1), agentA)},
				{"queue beneath an epic", queueOf(ka(3), human)},
				{"unblock a task to queued", unblock(ka(6))},
				{"unblock an empty epic to queued", unblock(ka(7))},
				{"pick", pick(ka(2))},
				{"pick after an expired pick", pick(ka(10))},
				{"pick without criteria", pick(ka(11))},
			}
			before := boardRows(t, s)
			for _, w := range writes {
				err := w.do()
				if core.CodeOf(err) != core.NotApproved || err.Error() != message {
					t.Errorf("%s = %v, want not_approved %q", w.name, err, message)
				}
				if after := boardRows(t, s); !slices.Equal(before, after) {
					t.Fatalf("%s changed the board:\n%v\nwant\n%v", w.name, after, before)
				}
			}

			if _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA, Approved: true}); core.CodeOf(err) != core.NotApproved {
				t.Errorf("ListCards of approved repositories = %v, want not_approved", err)
			}
			if cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA}); err != nil || len(cards) != 11 {
				t.Errorf("ListCards = %d cards, %v, want 11", len(cards), err)
			}
			if _, err := s.CreateCard(ctx, core.NewCard{Repo: "00000000", Type: "task", Subject: "new"}, human); core.CodeOf(err) != core.Invalid {
				t.Errorf("CreateCard in an unknown repository = %v, want invalid", err)
			}
			queue(t, s, kb(1))
			mustPick(t, s, kb(1), agentA)

			// what neither files, queues nor picks a card goes on
			if _, err := s.UnqueueCard(ctx, ka(2), "", human); err != nil {
				t.Errorf("UnqueueCard: %v", err)
			}
			if _, err := s.Unblock(ctx, ka(6), "initial", "later", human); err != nil {
				t.Errorf("Unblock to initial: %v", err)
			}
			if _, err := s.Unblock(ctx, ka(7), "initial", "later", human); err != nil {
				t.Errorf("Unblock an empty epic to initial: %v", err)
			}
			if _, err := s.ConvertCard(ctx, ka(8), core.Convert{Type: "epic", Mode: "detach"}, human); err != nil {
				t.Errorf("ConvertCard without a new card: %v", err)
			}

			setReview(t, s, repoA, core.ReviewApproved)
			mustCreate(t, s, newCard)
			queue(t, s, ka(1))
			mustPick(t, s, ka(1), agentA)
		})
	}
}

func TestClosedRepoFinishesHeldCards(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	legacyRepo(t, s, repoA)
	steps := []struct {
		name, from, want string
		do               func(key string, by core.Actor) error
	}{
		{"status", "processing", "verifying", func(key string, by core.Actor) error {
			_, err := s.SetStatus(ctx, key, "verifying", "built", by)
			return err
		}},
		{"pass", "verifying", "verifying", func(key string, by core.Actor) error {
			c, err := s.PassCard(ctx, key, "ok", by)
			if err == nil && c.PassedAt == nil {
				t.Error("pass recorded no pass")
			}
			return err
		}},
		{"fail", "verifying", "processing", func(key string, by core.Actor) error {
			_, err := s.FailVerify(ctx, key, "broken", by)
			return err
		}},
		{"changes requested", "verifying", "processing", func(key string, by core.Actor) error {
			_, err := s.RequestChanges(ctx, key, "rename it", by)
			return err
		}},
		{"block", "processing", "blocked", func(key string, by core.Actor) error {
			_, err := s.BlockCard(ctx, key, "stuck", "", by)
			return err
		}},
		{"comment", "processing", "processing", func(key string, by core.Actor) error {
			_, err := s.Comment(ctx, key, "half way", by)
			return err
		}},
		{"link", "processing", "processing", func(key string, by core.Actor) error {
			_, err := s.LinkCard(ctx, key, new("feat/x"), nil, by)
			return err
		}},
		{"renew", "processing", "processing", func(key string, by core.Actor) error {
			_, err := s.RenewCard(ctx, key, by)
			return err
		}},
		{"release", "processing", "processing", func(key string, by core.Actor) error {
			_, err := s.ReleaseCard(ctx, key, "", by)
			return err
		}},
		{"close", "processing", "closed", func(key string, by core.Actor) error {
			_, err := s.CloseCard(ctx, key, "not needed", by)
			return err
		}},
	}
	holders := make([]core.Actor, len(steps))
	for i, st := range steps {
		c := mustCreate(t, s, core.NewCard{Repo: repoA, Type: "task", Subject: st.name, AC: []string{"works"}})
		queue(t, s, c.Key)
		holders[i] = hold(t, s, c.Key, agentA)
		setStatus(t, s, c.Key, st.from)
	}
	closeRepo(t, s, repoA, core.ReviewRejected)
	for i, st := range steps {
		if err := st.do(ka(i+1), holders[i]); err != nil {
			t.Errorf("%s: %v", st.name, err)
		}
		if c := getCard(t, s, ka(i+1)); c.Status != st.want {
			t.Errorf("%s left %s, want %s", st.name, c.Status, st.want)
		}
	}
	// the released card goes to no one else
	if _, err := s.PickCard(ctx, ka(9), nil, agentB); core.CodeOf(err) != core.NotApproved {
		t.Errorf("PickCard of the released card = %v, want not_approved", err)
	}
}
