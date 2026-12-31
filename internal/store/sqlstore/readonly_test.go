package sqlstore

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// overDefault puts the fixture's default workspace, which holds 2 repositories and 1 member,
// on a plan of 1 repository, so it is over its plan.
func overDefault(t *testing.T, s *SQL) core.WorkspacePlan {
	t.Helper()
	ctx := context.Background()
	if _, err := s.SetPlan(ctx, core.Plan{Name: "solo", MaxRepos: intp(1)}); err != nil {
		t.Fatal(err)
	}
	wp, err := s.AssignPlan(ctx, "", "solo")
	if err != nil {
		t.Fatal(err)
	}
	return wp
}

func wantState(t *testing.T, s *SQL, workspace int64, state string) core.WorkspacePlan {
	t.Helper()
	wp, err := s.WorkspacePlan(context.Background(), workspace)
	if err != nil || wp.State != state {
		t.Fatalf("state = %+v, %v; want %s", wp, err, state)
	}
	return wp
}

func TestGraceThenReadOnly(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := store.InWorkspace(context.Background(), core.DefaultWorkspace)

	wp := overDefault(t, s)
	if wp.State != core.StateGrace || wp.GraceUntil == nil {
		t.Fatalf("after the downgrade = %+v", wp)
	}
	until, err := time.Parse(core.TimeLayout, *wp.GraceUntil)
	if err != nil {
		t.Fatal(err)
	}
	if d := until.Sub(clock.tick); d < core.DefaultGraceDays*24*time.Hour-time.Minute || d > core.DefaultGraceDays*24*time.Hour {
		t.Fatalf("grace ends %s after now", d)
	}
	// in grace everything still works
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "in grace"}, human); err != nil {
		t.Fatal(err)
	}
	if changed, err := s.SettleWorkspaces(context.Background()); err != nil || len(changed) != 0 {
		t.Fatalf("settle within grace = %+v, %v", changed, err)
	}

	clock.advance(core.DefaultGraceDays * 24 * time.Hour)
	changed, err := s.SettleWorkspaces(context.Background())
	if err != nil || len(changed) != 1 || changed[0].Workspace != "default" || changed[0].State != core.StateReadOnly {
		t.Fatalf("settle after grace = %+v, %v", changed, err)
	}
	if changed, err := s.SettleWorkspaces(context.Background()); err != nil || len(changed) != 0 {
		t.Fatalf("settle again = %+v, %v", changed, err)
	}
}

func TestReadOnlyRefusesWrites(t *testing.T) {
	s, clock := fixtureClock(t)
	bg := context.Background()
	ctx := store.InWorkspace(bg, core.DefaultWorkspace)
	// set up, before it turns read only: a passed card for the merge check, a held one, a token
	passed(t, s, ka(3))
	giveAC(t, s, ka(4))
	queue(t, s, ka(4))
	claude := hold(t, s, ka(4), agentA)
	giveAC(t, s, ka(5))
	queue(t, s, ka(5))
	if _, err := s.AddMember(bg, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 7, Login: "ann", Role: core.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	tok, _, err := s.CreateAgentToken(bg, core.DefaultWorkspace, core.NewAgentToken{UserID: 7, Name: "ci", Access: core.AccessWrite, AllRepos: true, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	overDefault(t, s)
	clock.advance(core.DefaultGraceDays*24*time.Hour + time.Minute)
	if _, err := s.SettleWorkspaces(bg); err != nil {
		t.Fatal(err)
	}
	wantState(t, s, core.DefaultWorkspace, core.StateReadOnly)

	writes := map[string]func(context.Context) error{
		"CreateRepo": func(c context.Context) error {
			_, err := s.CreateRepo(c, core.NewRepo{URL: "https://github.com/o/new"})
			return err
		},
		"UpdateRepo": func(c context.Context) error {
			_, err := s.UpdateRepo(c, repoA, core.RepoPatch{SetName: true, Name: "x"})
			return err
		},
		"CreateCard": func(c context.Context) error {
			_, err := s.CreateCard(c, core.NewCard{Repo: repoA, Type: "task", Subject: "x"}, human)
			return err
		},
		"CreateTree": func(c context.Context) error {
			_, err := s.CreateTree(c, repoA, nil, core.NewTree{Type: "task", Subject: "x"}, human)
			return err
		},
		"ImportIssues": func(c context.Context) error {
			_, err := s.ImportIssues(c, repoA, []core.NewIssue{{Issue: core.Issue{Number: 1, URL: "https://github.com/o/a/issues/1"}, Type: "task", Subject: "i"}}, human)
			return err
		},
		"UpdateCard": func(c context.Context) error {
			_, err := s.UpdateCard(c, ka(7), core.CardPatch{Subject: new("x")}, human)
			return err
		},
		"PreviewEdit": func(c context.Context) error {
			_, err := s.PreviewEdit(c, ka(7), core.TextPatch{Subject: new("x")})
			return err
		},
		"EditCard": func(c context.Context) error {
			_, err := s.EditCard(c, ka(7), core.CardEdit{Before: core.CardText{Subject: "task 7"}, After: core.CardText{Subject: "x"}}, agentB)
			return err
		},
		"Reply": func(c context.Context) error {
			_, err := s.Reply(c, ka(7), "hi", agentB)
			return err
		},
		"MoveCard": func(c context.Context) error {
			_, err := s.MoveCard(c, ka(7), core.Target{Before: ka(8)}, human)
			return err
		},
		"Comment": func(c context.Context) error {
			_, err := s.Comment(c, ka(7), "hi", human)
			return err
		},
		"CloseCard": func(c context.Context) error {
			_, err := s.CloseCard(c, ka(7), "x", human)
			return err
		},
		"QueueCard": func(c context.Context) error {
			_, err := s.QueueCard(c, ka(7), "", human)
			return err
		},
		"UnqueueCard": func(c context.Context) error {
			_, err := s.UnqueueCard(c, ka(5), "", human)
			return err
		},
		"PickCard": func(c context.Context) error {
			_, err := s.PickCard(c, ka(5), nil, agentB)
			return err
		},
		"RenewCard": func(c context.Context) error {
			_, err := s.RenewCard(c, ka(4), claude)
			return err
		},
		"SetStatus": func(c context.Context) error {
			_, err := s.SetStatus(c, ka(4), "planning", "go", claude)
			return err
		},
		"ReleaseCard": func(c context.Context) error {
			_, err := s.ReleaseCard(c, ka(4), "", claude)
			return err
		},
		"SyncRules": func(c context.Context) error {
			_, _, err := s.SyncRules(c, repoA, []byte("version: 1\n"), core.SourceAgent, agentA)
			return err
		},
		"CreateRunReport": func(c context.Context) error {
			_, err := s.CreateRunReport(c, core.NewRunReport{Repo: repoA, Run: "r", Reason: "done", Text: "t"}, agentA)
			return err
		},
		"AddMember": func(c context.Context) error {
			_, err := s.AddMember(c, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 8, Login: "bob", Role: core.RoleMember})
			return err
		},
		"SetMemberRole": func(c context.Context) error {
			_, err := s.SetMemberRole(c, core.DefaultWorkspace, core.RoleOwner, 7, core.RoleMember)
			return err
		},
		"SetGrant": func(c context.Context) error {
			_, err := s.SetGrant(c, core.DefaultWorkspace, core.Grant{SubjectKind: core.GrantMember, Subject: "7", Repo: repoA, Access: core.AccessRead})
			return err
		},
		"LinkInstallation": func(c context.Context) error {
			_, err := s.LinkInstallation(c, core.DefaultWorkspace, core.Installation{ID: 42, Account: "acme"})
			return err
		},
		"CreateAgentToken": func(c context.Context) error {
			_, _, err := s.CreateAgentToken(c, core.DefaultWorkspace, core.NewAgentToken{UserID: 7, Name: "x", Access: core.AccessRead, AllRepos: true, TTL: time.Hour})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			wantCode(t, write(ctx), core.ReadOnly)
		})
	}
	// the methods naming their workspace check it unscoped too, as OAuth's token grant calls them
	for _, name := range []string{"AddMember", "SetMemberRole", "SetGrant", "CreateAgentToken", "LinkInstallation"} {
		wantCode(t, writes[name](bg), core.ReadOnly)
	}

	// reads still work
	if _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetCard(ctx, ka(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExportBoard(ctx); err != nil {
		t.Fatal(err)
	}
	// the merge check still marks cards merged, and records its read
	res, err := s.MergeCheck(store.AllowReadOnly(ctx), repoA, core.MergeScan{Landed: []core.Landing{{Key: ka(3)}}, Checked: []string{ka(3)}}, core.System)
	if err != nil || !slices.Equal(res.Merged, []string{ka(3)}) {
		t.Fatalf("merge check = %+v, %v", res, err)
	}
	if err := s.SetRepoRead(store.AllowReadOnly(ctx), repoA, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	// an unscoped ctx (the CLI, the background jobs) is not refused
	if _, err := s.Comment(bg, ka(7), "from the CLI", human); err != nil {
		t.Fatal(err)
	}
	// a token can always be revoked
	if err := s.RevokeAgentToken(ctx, core.DefaultWorkspace, 7, tok.ID); err != nil {
		t.Fatal(err)
	}
	// removing a member still over the plan keeps it read only
	if err := s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, 7); err != nil {
		t.Fatal(err)
	}
	wantState(t, s, core.DefaultWorkspace, core.StateReadOnly)
	// deleting a repository brings it back within the plan: ok at once
	if err := s.DeleteRepo(ctx, repoB, human); err != nil {
		t.Fatal(err)
	}
	if wp := wantState(t, s, core.DefaultWorkspace, core.StateOK); wp.GraceUntil != nil {
		t.Fatalf("grace kept = %+v", wp)
	}
	if _, err := s.Comment(ctx, ka(7), "writable again", human); err != nil {
		t.Fatal(err)
	}
}

func TestBackWithinPlan(t *testing.T) {
	s, clock := fixtureClock(t)
	bg := context.Background()
	readOnly := func() {
		t.Helper()
		overDefault(t, s)
		clock.advance(core.DefaultGraceDays*24*time.Hour + time.Minute)
		if _, err := s.SettleWorkspaces(bg); err != nil {
			t.Fatal(err)
		}
		wantState(t, s, core.DefaultWorkspace, core.StateReadOnly)
	}

	// an admin puts it on a larger plan
	readOnly()
	if wp, err := s.AssignPlan(bg, "", core.PlanUnlimited); err != nil || wp.State != core.StateOK || wp.GraceUntil != nil {
		t.Fatalf("upgrade = %+v, %v", wp, err)
	}
	// an admin raises the limit of its plan
	readOnly()
	if _, err := s.SetPlan(bg, core.Plan{Name: "solo", MaxRepos: intp(2)}); err != nil {
		t.Fatal(err)
	}
	wantState(t, s, core.DefaultWorkspace, core.StateOK)
	// a member over the plan: removing them brings it back
	if _, err := s.SetPlan(bg, core.Plan{Name: "team", MaxMembers: intp(1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(bg, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 7, Login: "ann", Role: core.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(bg, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 8, Login: "bob", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	if wp, err := s.AssignPlan(bg, "", "team"); err != nil || wp.State != core.StateGrace {
		t.Fatalf("over its members = %+v, %v", wp, err)
	}
	if err := s.RemoveMember(store.InWorkspace(bg, core.DefaultWorkspace), core.DefaultWorkspace, core.RoleOwner, 8); err != nil {
		t.Fatal(err)
	}
	wantState(t, s, core.DefaultWorkspace, core.StateOK)
}

func TestGraceDays(t *testing.T) {
	clock := &testClock{tick: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := openStore(t, WithClock(clock.now), WithGraceDays(3))
	addRepo(t, s, repoA, "a")
	addRepo(t, s, repoB, "b")
	wp := overDefault(t, s)
	if wp.GraceUntil == nil || !strings.HasPrefix(*wp.GraceUntil, "2026-01-04T00:00:") {
		t.Fatalf("grace = %+v", wp)
	}
	clock.advance(3*24*time.Hour - time.Minute)
	if changed, err := s.SettleWorkspaces(context.Background()); err != nil || len(changed) != 0 {
		t.Fatalf("before the end = %+v, %v", changed, err)
	}
	clock.advance(time.Minute)
	if changed, err := s.SettleWorkspaces(context.Background()); err != nil || len(changed) != 1 || changed[0].State != core.StateReadOnly {
		t.Fatalf("at the end = %+v, %v", changed, err)
	}

	// no grace at all: read only at once
	z := openStore(t, WithGraceDays(0))
	addRepo(t, z, repoA, "a")
	addRepo(t, z, repoB, "b")
	if wp := overDefault(t, z); wp.State != core.StateReadOnly || wp.GraceUntil != nil {
		t.Fatalf("no grace = %+v", wp)
	}
}

// TestReadOnlyHook: the hook hears each move into read only, once and after the commit, from
// the settling job and from a write that settles, and nothing of a move into grace or back.
func TestReadOnlyHook(t *testing.T) {
	clock := &testClock{tick: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var s *SQL
	var heard []string
	s = openStore(t, WithClock(clock.now), WithGraceDays(3), WithReadOnlyHook(func(slug string) {
		// a read in the hook sees the committed state; on SQLite's one connection it would
		// wait forever inside the transaction
		wantState(t, s, core.DefaultWorkspace, core.StateReadOnly)
		heard = append(heard, slug)
	}))
	addRepo(t, s, repoA, "a")
	addRepo(t, s, repoB, "b")
	overDefault(t, s) // into grace
	if len(heard) != 0 {
		t.Fatalf("heard %q on a move into grace", heard)
	}
	clock.advance(3 * 24 * time.Hour)
	if _, err := s.SettleWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleWorkspaces(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(heard, []string{"default"}) {
		t.Fatalf("heard %q after the grace ended", heard)
	}

	// a write that settles: a plan change with no grace at all
	heard = nil
	z := openStore(t, WithGraceDays(0), WithReadOnlyHook(func(slug string) { heard = append(heard, slug) }))
	addRepo(t, z, repoA, "a")
	addRepo(t, z, repoB, "b")
	overDefault(t, z)
	if !slices.Equal(heard, []string{"default"}) {
		t.Fatalf("heard %q after the plan change", heard)
	}
	// back within the plan, and a refused write, say nothing
	if _, err := z.AssignPlan(context.Background(), "", "free"); err != nil {
		t.Fatal(err)
	}
	if _, err := z.AssignPlan(context.Background(), "", "no-such-plan"); err == nil {
		t.Fatal("an unknown plan was assigned")
	}
	if len(heard) != 1 || len(z.moves) != 0 {
		t.Fatalf("heard %q, %d moves left", heard, len(z.moves))
	}
}

// TestReadOnlyHookNotOnPanic: a write that moved a workspace into read only and then panicked
// never committed, so the hook hears nothing of it.
func TestReadOnlyHookNotOnPanic(t *testing.T) {
	var heard []string
	s := openStore(t, WithGraceDays(0), WithReadOnlyHook(func(slug string) { heard = append(heard, slug) }))
	addRepo(t, s, repoA, "a")
	addRepo(t, s, repoB, "b")
	ctx := context.Background()
	if _, err := s.SetPlan(ctx, core.Plan{Name: "solo", MaxRepos: intp(1)}); err != nil {
		t.Fatal(err)
	}
	var open *sql.Tx
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the write did not panic")
			}
		}()
		_ = s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
			open = tx
			if _, err := tx.ExecContext(ctx, s.q("UPDATE workspaces SET plan = 'solo' WHERE id = ?"), core.DefaultWorkspace); err != nil {
				return err
			}
			if moved, err := s.settle(ctx, tx, core.DefaultWorkspace); err != nil || !moved {
				t.Fatalf("settle = %v, %v", moved, err)
			}
			panic("after the move")
		})
	}()
	rollback(open)
	if len(heard) != 0 || len(s.moves) != 0 {
		t.Fatalf("heard %q, %d moves left", heard, len(s.moves))
	}
	wantState(t, s, core.DefaultWorkspace, core.StateOK)
}
