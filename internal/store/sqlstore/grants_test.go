package sqlstore

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// alice is a member of the default workspace in the grant tests.
const alice int64 = 501

func addAlice(t *testing.T, s *SQL, role string) {
	t.Helper()
	if _, err := s.AddMember(context.Background(), core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: alice, Login: "alice", Role: role}); err != nil {
		t.Fatal(err)
	}
}

func grant(t *testing.T, s *SQL, repo, access string) {
	t.Helper()
	g := core.Grant{SubjectKind: core.GrantMember, Subject: strconv.FormatInt(alice, 10), Repo: repo, Access: access}
	if got, err := s.SetGrant(context.Background(), core.DefaultWorkspace, g); err != nil || got != g {
		t.Fatalf("SetGrant = %+v, %v", got, err)
	}
}

// asAlice is a request context of alice's, limited to her grants.
func asAlice() context.Context {
	return store.AsGrantee(store.InWorkspace(context.Background(), core.DefaultWorkspace), core.GrantMember, strconv.FormatInt(alice, 10))
}

func repoHashes(t *testing.T, s *SQL, ctx context.Context) []string {
	t.Helper()
	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range repos {
		out = append(out, r.Hash)
	}
	return out
}

func TestSetGrantValidates(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	sub := strconv.FormatInt(alice, 10)
	for _, tc := range []struct {
		g    core.Grant
		code core.Code
	}{
		{core.Grant{SubjectKind: "team", Subject: sub, Repo: repoA, Access: core.AccessRead}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantMember, Subject: "a'b", Repo: repoA, Access: core.AccessRead}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantMember, Subject: "", Repo: repoA, Access: core.AccessRead}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantMember, Subject: "bob", Repo: repoA, Access: core.AccessRead}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantMember, Subject: sub, Repo: repoA, Access: "admin"}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantToken, Subject: "7", Repo: repoA, Access: core.AccessRead}, core.Invalid},
		{core.Grant{SubjectKind: core.GrantMember, Subject: "999", Repo: repoA, Access: core.AccessRead}, core.NotFound},
		{core.Grant{SubjectKind: core.GrantMember, Subject: sub, Repo: "DEADBEEF", Access: core.AccessRead}, core.NotFound},
	} {
		_, err := s.SetGrant(ctx, core.DefaultWorkspace, tc.g)
		wantCode(t, err, tc.code)
	}
	wantCode(t, s.RemoveGrant(ctx, core.DefaultWorkspace, "team", sub, repoA), core.Invalid)
	wantCode(t, s.RemoveGrant(ctx, core.DefaultWorkspace, core.GrantMember, sub, repoA), core.NotFound)
}

// TestGrantLimitsWhatAMemberSees: a grantee's context lists, counts, finds, searches and
// exports only its granted repositories; the others answer as missing.
func TestGrantLimitsWhatAMemberSees(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	in := asAlice()

	if got := repoHashes(t, s, in); len(got) != 0 {
		t.Fatalf("repos without a grant = %v", got)
	}
	grant(t, s, repoB, core.AccessRead)
	if got := repoHashes(t, s, in); !slices.Equal(got, []string{repoB}) {
		t.Fatalf("repos with a grant of B = %v", got)
	}
	if got := repoHashes(t, s, store.InWorkspace(ctx, core.DefaultWorkspace)); len(got) != 2 {
		t.Fatalf("repos without a grantee = %v", got)
	}
	ov, err := s.Overview(in)
	if err != nil || len(ov) != 1 || ov[0].Hash != repoB {
		t.Fatalf("Overview = %+v, %v", ov, err)
	}
	_, err = s.ListCards(in, core.CardFilter{Repo: repoA, Query: "task"})
	wantCode(t, err, core.NotFound)
	_, err = s.Counts(in, repoA)
	wantCode(t, err, core.NotFound)
	_, err = s.GetRules(in, repoA)
	wantCode(t, err, core.NotFound)
	_, err = s.GetCard(in, ka(3))
	wantCode(t, err, core.NotFound)
	_, err = s.CreateCard(in, core.NewCard{Repo: repoA, Type: "task", Subject: "x"}, human)
	wantCode(t, err, core.NotFound)
	if c, err := s.GetCard(in, kb(1)); err != nil || c.Key != kb(1) {
		t.Fatalf("granted card = %+v, %v", c, err)
	}
	// CO-1 is in both repos: the grantee's search finds only B's, without naming A's
	if key, err := s.ResolveKey(in, "CO-1", ""); err != nil || key != kb(1) {
		t.Fatalf("ResolveKey = %s, %v", key, err)
	}
	board, err := s.ExportBoard(in)
	if err != nil || len(board.Repositories) != 1 || board.Repositories[0].Hash != repoB {
		t.Fatalf("ExportBoard = %+v, %v", board.Repositories, err)
	}

	// a malformed grantee sees nothing
	if got := repoHashes(t, s, store.AsGrantee(store.InWorkspace(ctx, core.DefaultWorkspace), core.GrantMember, "1' OR '1'='1")); len(got) != 0 {
		t.Fatalf("repos of a malformed grantee = %v", got)
	}
	if got := repoHashes(t, s, store.AsGrantee(store.InWorkspace(ctx, core.DefaultWorkspace), "team", "1")); len(got) != 0 {
		t.Fatalf("repos of an unknown kind = %v", got)
	}
}

func TestGrantAccessAndRevoke(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	sub := strconv.FormatInt(alice, 10)
	access := func(repo string) string {
		t.Helper()
		a, err := s.RepoAccess(ctx, core.DefaultWorkspace, core.GrantMember, sub, repo)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := access(repoA); a != "" {
		t.Fatalf("access without a grant = %q", a)
	}
	grant(t, s, repoA, core.AccessRead)
	grant(t, s, repoB, core.AccessRead)
	grant(t, s, repoA, core.AccessWrite)
	if a := access(repoA); a != core.AccessWrite {
		t.Fatalf("access after an upgrade = %q", a)
	}
	list, err := s.ListGrants(ctx, core.DefaultWorkspace)
	want := []core.Grant{{SubjectKind: core.GrantMember, Subject: sub, Repo: repoA, Access: core.AccessWrite}, {SubjectKind: core.GrantMember, Subject: sub, Repo: repoB, Access: core.AccessRead}}
	if err != nil || !slices.Equal(list, want) {
		t.Fatalf("ListGrants = %+v, %v", list, err)
	}

	// taken back, the next read no longer sees it
	if err := s.RemoveGrant(ctx, core.DefaultWorkspace, core.GrantMember, sub, repoA); err != nil {
		t.Fatal(err)
	}
	if got := repoHashes(t, s, asAlice()); !slices.Equal(got, []string{repoB}) {
		t.Fatalf("repos after revoking A = %v", got)
	}

	// deleting a repo takes its grants with it; removing a member, theirs
	if err := s.DeleteRepo(ctx, repoB, human); err != nil {
		t.Fatal(err)
	}
	grant(t, s, repoA, core.AccessRead)
	if err := s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, alice); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListGrants(ctx, core.DefaultWorkspace); err != nil || len(list) != 0 {
		t.Fatalf("grants after removals = %+v, %v", list, err)
	}
}

func TestRepoWorkspaceAndKeyRepo(t *testing.T) {
	s := fixture(t)
	if id, err := s.RepoWorkspace(store.InWorkspace(context.Background(), 99), repoA); err != nil || id != core.DefaultWorkspace {
		t.Fatalf("RepoWorkspace = %d, %v", id, err)
	}
	_, err := s.RepoWorkspace(context.Background(), "DEADBEEF")
	wantCode(t, err, core.NotFound)
	if h, ok := core.KeyRepo(ka(12)); !ok || h != repoA {
		t.Fatalf("KeyRepo = %s, %v", h, ok)
	}
	for _, k := range []string{"CO-12", "CO-3f9a1b2c-1", "x"} {
		if _, ok := core.KeyRepo(k); ok {
			t.Errorf("KeyRepo(%q) ok", k)
		}
	}
}

// TestGrantsGoWithTheirWorkspace: a workspace's grants are its own, and go when it is deleted.
func TestGrantsGoWithTheirWorkspace(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	acme, _, other := twoWorkspaces(t, s)
	if _, err := s.AddMember(ctx, acme, core.RoleOwner, core.Member{UserID: 101, Login: "owner", Role: core.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(ctx, acme, core.RoleOwner, core.Member{UserID: alice, Login: "alice", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	sub := strconv.FormatInt(alice, 10)
	// a repo of another workspace cannot be granted
	addAlice(t, s, core.RoleMember)
	_, err := s.SetGrant(ctx, core.DefaultWorkspace, core.Grant{SubjectKind: core.GrantMember, Subject: sub, Repo: other, Access: core.AccessRead})
	wantCode(t, err, core.NotFound)
	if _, err := s.SetGrant(ctx, acme, core.Grant{SubjectKind: core.GrantMember, Subject: sub, Repo: other, Access: core.AccessRead}); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListGrants(ctx, core.DefaultWorkspace); err != nil || len(list) != 0 {
		t.Fatalf("default's grants = %+v, %v", list, err)
	}
	if a, err := s.RepoAccess(ctx, core.DefaultWorkspace, core.GrantMember, sub, other); err != nil || a != "" {
		t.Fatalf("access through another workspace = %q, %v", a, err)
	}
	if err := s.DeleteWorkspace(ctx, "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM repo_grants").Scan(&n); err != nil || n != 0 {
		t.Fatalf("grants left = %d, %v", n, err)
	}
}
