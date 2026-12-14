package sqlstore

import (
	"context"
	"fmt"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func intp(n int) *int { return &n }

// newFreeWorkspace creates workspace slug as CreateWorkspace does, owned by user 101.
func newFreeWorkspace(t *testing.T, s *SQL, slug string) int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: slug, OwnerID: 101, Owner: "owner", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	id, err := s.WorkspaceID(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNewWorkspaceIsFree(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	id := newFreeWorkspace(t, s, "acme")
	wp, err := s.WorkspacePlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if wp.Workspace != "acme" || wp.Plan.Name != core.PlanFree || *wp.Plan.MaxRepos != 3 || *wp.Plan.MaxMembers != 1 ||
		*wp.Plan.MaxCards != 1000 || wp.Usage != (core.Usage{Members: 1}) || wp.State != "ok" || wp.GraceUntil != nil {
		t.Fatalf("plan = %+v", wp)
	}

	// the fourth repository and the second member pass the free plan
	for i := range 3 {
		if _, err := s.CreateRepo(ctx, core.NewRepo{URL: fmt.Sprintf("https://github.com/o/r%d", i), Workspace: id}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/r3", Workspace: id})
	wantCode(t, err, core.Quota)
	_, err = s.AddMember(ctx, id, core.RoleOwner, core.Member{UserID: 102, Login: "bob", Role: core.RoleMember})
	wantCode(t, err, core.Quota)

	if wp, err = s.WorkspacePlan(ctx, id); err != nil || wp.Usage != (core.Usage{Repos: 3, Members: 1}) {
		t.Fatalf("usage = %+v, %v", wp.Usage, err)
	}
}

func TestDefaultWorkspaceIsUnlimited(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	for i := range 5 {
		if _, err := s.CreateRepo(ctx, core.NewRepo{URL: fmt.Sprintf("https://github.com/o/r%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: int64(200 + i), Login: fmt.Sprintf("u%d", i), Role: core.RoleMember}); err != nil {
			t.Fatal(err)
		}
	}
	wp, err := s.WorkspacePlan(ctx, core.DefaultWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	if wp.Workspace != "default" || wp.Plan != (core.Plan{Name: core.PlanUnlimited}) || wp.Usage != (core.Usage{Repos: 5, Members: 3}) {
		t.Fatalf("plan = %+v", wp)
	}
}

func TestCardQuota(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	id := newFreeWorkspace(t, s, "acme")
	if _, err := s.SetPlan(ctx, core.Plan{Name: "tiny", MaxCards: intp(3)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignPlan(ctx, "acme", "tiny"); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/a", Workspace: id})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/b", Workspace: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: a.Hash, Type: "epic", Subject: "e"}, human); err != nil {
		t.Fatal(err)
	}
	// a tree of two passes the one left; nothing of it is kept
	_, err = s.CreateTree(ctx, b.Hash, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}, {Type: "task", Subject: "u"}}}, human)
	wantCode(t, err, core.Quota)
	if _, err := s.CreateTree(ctx, b.Hash, nil, core.NewTree{Type: "story", Subject: "s", Children: []core.NewTree{{Type: "task", Subject: "t"}}}, human); err != nil {
		t.Fatal(err)
	}
	// every type counts, in every repository of the workspace
	_, err = s.CreateCard(ctx, core.NewCard{Repo: a.Hash, Type: "bug", Subject: "b"}, human)
	wantCode(t, err, core.Quota)
	_, err = s.ImportIssues(ctx, a.Hash, []core.NewIssue{{Issue: core.Issue{Number: 1, URL: "https://github.com/o/a/issues/1"}, Type: "task", Subject: "i"}}, human)
	wantCode(t, err, core.Quota)
	if wp, err := s.WorkspacePlan(ctx, id); err != nil || wp.Usage.Cards != 3 {
		t.Fatalf("usage = %+v, %v", wp.Usage, err)
	}

	// the default workspace has no card limit, whatever the others do
	c, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/c"})
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if _, err := s.CreateCard(ctx, core.NewCard{Repo: c.Hash, Type: "task", Subject: "x"}, human); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSetPlan(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	for _, p := range []core.Plan{
		{Name: "P"}, {Name: "x"}, {Name: "-pro"}, {Name: "pro", MaxRepos: intp(-1)},
		{Name: "pro", MaxMembers: intp(0)}, {Name: "pro", MaxCards: intp(-5)},
	} {
		_, err := s.SetPlan(ctx, p)
		wantCode(t, err, core.Invalid)
	}
	for _, name := range []string{core.PlanFree, core.PlanUnlimited} {
		_, err := s.SetPlan(ctx, core.Plan{Name: name, MaxRepos: intp(9)})
		wantCode(t, err, core.Conflict)
	}
	if _, err := s.SetPlan(ctx, core.Plan{Name: "pro", MaxRepos: intp(10), MaxMembers: intp(5)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlan(ctx, core.Plan{Name: "pro", MaxRepos: intp(20), MaxMembers: intp(5), MaxCards: intp(0)}); err != nil {
		t.Fatal(err)
	}
	wp, err := s.AssignPlan(ctx, "default", "pro")
	if err != nil {
		t.Fatal(err)
	}
	if wp.Plan.Name != "pro" || *wp.Plan.MaxRepos != 20 || *wp.Plan.MaxMembers != 5 || *wp.Plan.MaxCards != 0 {
		t.Fatalf("plan = %+v", wp.Plan)
	}
	_, err = s.AssignPlan(ctx, "", "gold")
	wantCode(t, err, core.NotFound)
	_, err = s.AssignPlan(ctx, "nowhere", "pro")
	wantCode(t, err, core.NotFound)
	_, err = s.WorkspacePlan(ctx, 999)
	wantCode(t, err, core.NotFound)
}

// TestUndefinedPlanIsFree: a workspace naming a plan nobody defined is held to the free limits.
func TestUndefinedPlanIsFree(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	id := newFreeWorkspace(t, s, "acme")
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET plan = 'gone', state = 'grace', grace_until = '2027-01-01T00:00:00.000Z' WHERE id = ?"), id); err != nil {
		t.Fatal(err)
	}
	wp, err := s.WorkspacePlan(ctx, id)
	if err != nil || wp.Plan.Name != "gone" || *wp.Plan.MaxRepos != 3 || *wp.Plan.MaxMembers != 1 ||
		wp.State != "grace" || wp.GraceUntil == nil || *wp.GraceUntil != "2027-01-01T00:00:00.000Z" {
		t.Fatalf("plan = %+v, %v", wp.Plan, err)
	}
	_, err = s.AddMember(ctx, id, core.RoleOwner, core.Member{UserID: 102, Login: "bob", Role: core.RoleMember})
	wantCode(t, err, core.Quota)
}
