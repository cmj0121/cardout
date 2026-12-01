package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func memberList(t *testing.T, s *SQL, ws int64) []string {
	t.Helper()
	list, err := s.ListMembers(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range list {
		out = append(out, m.Login+":"+m.Role)
	}
	return out
}

func TestMemberRoles(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	add := func(by string, id int64, login, role string) error {
		_, err := s.AddMember(ctx, DefaultWorkspace, by, Member{UserID: id, Login: login, Role: role})
		return err
	}
	wantCode(t, add(RoleMember, 1, "alice", RoleOwner), Forbidden)
	wantCode(t, add(RoleViewer, 1, "alice", RoleViewer), Forbidden)
	wantCode(t, add("", 1, "alice", RoleViewer), Forbidden)
	wantCode(t, add(RoleAdmin, 1, "alice", RoleOwner), Forbidden)
	wantCode(t, add(RoleOwner, 1, "alice", "king"), Invalid)
	wantCode(t, add(RoleOwner, 0, "alice", RoleOwner), Invalid)
	wantCode(t, add(RoleOwner, 1, " ", RoleOwner), Invalid)
	_, err := s.AddMember(ctx, 999, RoleOwner, Member{UserID: 1, Login: "alice", Role: RoleOwner})
	wantCode(t, err, NotFound)
	for _, m := range []Member{{1, "alice", RoleOwner}, {2, "bob", RoleAdmin}, {3, "carol", RoleViewer}} {
		if err := add(RoleOwner, m.UserID, m.Login, m.Role); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, add(RoleOwner, 1, "alice-renamed", RoleMember), Conflict)
	if got := memberList(t, s, DefaultWorkspace); !slices.Equal(got, []string{"alice:owner", "bob:admin", "carol:viewer"}) {
		t.Fatalf("members = %v", got)
	}

	// admins manage everyone but owners
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleAdmin, 1, RoleMember)
	wantCode(t, err, Forbidden)
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleAdmin, 3, RoleOwner)
	wantCode(t, err, Forbidden)
	wantCode(t, s.RemoveMember(ctx, DefaultWorkspace, RoleAdmin, 1), Forbidden)
	if m, err := s.SetMemberRole(ctx, DefaultWorkspace, RoleAdmin, 3, RoleMember); err != nil || m != (Member{3, "carol", RoleMember}) {
		t.Fatalf("SetMemberRole = %+v, %v", m, err)
	}
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleMember, 3, RoleViewer)
	wantCode(t, err, Forbidden)
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, 3, "king")
	wantCode(t, err, Invalid)
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, 9, RoleViewer)
	wantCode(t, err, NotFound)
	wantCode(t, s.RemoveMember(ctx, DefaultWorkspace, RoleOwner, 9), NotFound)

	// the last owner can be neither demoted nor removed
	_, err = s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, 1, RoleAdmin)
	wantCode(t, err, Conflict)
	wantCode(t, s.RemoveMember(ctx, DefaultWorkspace, RoleOwner, 1), Conflict)
	if _, err := s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, 1, RoleOwner); err != nil {
		t.Fatalf("an owner stays owner: %v", err)
	}
	if _, err := s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, 2, RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, DefaultWorkspace, RoleOwner, 1); err != nil {
		t.Fatalf("remove one of two owners: %v", err)
	}
	if got := memberList(t, s, DefaultWorkspace); !slices.Equal(got, []string{"bob:owner", "carol:member"}) {
		t.Fatalf("members = %v", got)
	}

	// EnsureOwner adds or promotes, and keeps the login shown
	if err := s.EnsureOwner(ctx, DefaultWorkspace, 3, "carol"); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureOwner(ctx, DefaultWorkspace, 4, "dave"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.EnsureOwner(ctx, DefaultWorkspace, 0, "x"), Invalid)
	if got := memberList(t, s, DefaultWorkspace); !slices.Equal(got, []string{"bob:owner", "carol:owner", "dave:owner"}) {
		t.Fatalf("members = %v", got)
	}
	for _, tc := range []struct {
		id    int64
		login string
		want  int
	}{{3, "", 1}, {1, "alice", 0}, {0, "", 0}, {0, "carol", 0}} {
		if n, err := s.MemberOf(ctx, tc.id, tc.login); err != nil || n != tc.want {
			t.Errorf("MemberOf(%d, %q) = %d, %v; want %d", tc.id, tc.login, n, err, tc.want)
		}
	}
	if s.MultiWorkspace() != (backend == "postgres") {
		t.Errorf("MultiWorkspace = %v on %s", s.MultiWorkspace(), backend)
	}
}

func signInAs(t *testing.T, s *SQL, id int64, login string) string {
	t.Helper()
	c, err := s.SignIn(context.Background(), GitHubAccount{UserID: id, Login: login, Name: login, Token: "tok_" + login}, time.Hour)
	if err != nil {
		t.Fatalf("SignIn %d %s: %v", id, login, err)
	}
	return c
}

func roleOf(t *testing.T, s *SQL, id int64) string {
	t.Helper()
	list, err := s.ListWorkspaces(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return list[0].Role
}

// CWE-639: a GitHub login can be renamed and then registered by someone else. Members are kept
// by user id, so a rename keeps the membership and the new holder of the old login gets none.
func TestMembersFollowUserIDNotLogin(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	old := signInAs(t, s, 101, "alice")
	if _, err := s.AddMember(ctx, DefaultWorkspace, RoleOwner, Member{UserID: 101, Login: "alice", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	login := "alice"
	repo, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/a/b", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}

	// alice renames to alice2: same member, her repository link follows, her old session ends
	renamed := signInAs(t, s, 101, "alice2")
	if got := memberList(t, s, DefaultWorkspace); !slices.Equal(got, []string{"alice2:admin"}) {
		t.Fatalf("members after rename = %v", got)
	}
	if roleOf(t, s, 101) != RoleAdmin {
		t.Fatal("the renamed account lost its role")
	}
	if sess, err := s.Session(ctx, renamed); err != nil || sess.UserID != 101 || sess.Login != "alice2" {
		t.Fatalf("renamed session = %+v, %v", sess, err)
	}
	_, err = s.Session(ctx, old)
	wantCode(t, err, NotFound)
	if got := dumpRows(t, s.db, "SELECT token_login FROM repos WHERE hash = '"+repo.Hash+"'"); !slices.Equal(got, []string{"[alice2]"}) {
		t.Fatalf("repo token_login after rename = %v", got)
	}
	if got := dumpRows(t, s.db, "SELECT login, user_id FROM github_accounts ORDER BY login"); !slices.Equal(got, []string{"[alice2 101]"}) {
		t.Fatalf("accounts after rename = %v", got)
	}

	// someone else registers the freed login "alice": no membership passes to them
	signInAs(t, s, 202, "alice")
	if roleOf(t, s, 202) != "" {
		t.Fatal("the new holder of a renamed login became a member")
	}
	if n, err := s.MemberOf(ctx, 202, "alice"); err != nil || n != 0 {
		t.Fatalf("MemberOf the new holder = %d, %v", n, err)
	}
	if roleOf(t, s, 101) != RoleAdmin {
		t.Fatal("the renamed member lost their role")
	}

	// a login taken over before its former holder signs in again: their sessions end, their
	// repository link is cleared rather than handed over, and their membership stays theirs
	bobs := signInAs(t, s, 301, "bob")
	if _, err := s.AddMember(ctx, DefaultWorkspace, RoleOwner, Member{UserID: 301, Login: "bob", Role: RoleMember}); err != nil {
		t.Fatal(err)
	}
	bob := "bob"
	bobRepo, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/b/c", TokenLogin: &bob})
	if err != nil {
		t.Fatal(err)
	}
	thief := signInAs(t, s, 302, "bob")
	_, err = s.Session(ctx, bobs)
	wantCode(t, err, NotFound)
	if sess, err := s.Session(ctx, thief); err != nil || sess.UserID != 302 {
		t.Fatalf("new holder's session = %+v, %v", sess, err)
	}
	if roleOf(t, s, 302) != "" || roleOf(t, s, 301) != RoleMember {
		t.Fatal("membership moved with the login")
	}
	if got := dumpRows(t, s.db, "SELECT token_login FROM repos WHERE hash = '"+bobRepo.Hash+"'"); !slices.Equal(got, []string{"[<nil>]"}) {
		t.Fatalf("repo token_login after takeover = %v", got)
	}
}

// Member rows from before user ids get one when their login next signs in, unless the login's
// account already has another id.
func TestLegacyMembersGetUserIDAtSignIn(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	legacy := func(login string) {
		t.Helper()
		if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, login, role) VALUES (?, ?, 'member')"), DefaultWorkspace, login); err != nil {
			t.Fatal(err)
		}
	}
	// carol signed in before user ids: her account row has none
	signInAs(t, s, 401, "carol")
	if _, err := s.db.Exec("UPDATE github_accounts SET user_id = NULL"); err != nil {
		t.Fatal(err)
	}
	legacy("carol")
	// dave never signed in; erin's login already belongs to an account with an id
	legacy("dave")
	signInAs(t, s, 601, "erin")
	legacy("erin")
	for _, login := range []string{"carol", "dave", "erin"} {
		if n, err := s.MemberOf(ctx, 0, login); err != nil || n != 1 {
			t.Fatalf("MemberOf legacy %s = %d, %v", login, n, err)
		}
	}

	signInAs(t, s, 401, "carol")
	signInAs(t, s, 501, "dave")
	signInAs(t, s, 602, "erin")
	if roleOf(t, s, 401) != RoleMember || roleOf(t, s, 501) != RoleMember {
		t.Fatal("a legacy member did not get their user id at sign-in")
	}
	if roleOf(t, s, 602) != "" || roleOf(t, s, 601) != "" {
		t.Fatal("a legacy row went to an account other than the login's known one")
	}
	if got := dumpRows(t, s.db, "SELECT login, user_id FROM members ORDER BY login"); !slices.Equal(got, []string{"[carol 401]", "[dave 501]", "[erin <nil>]"}) {
		t.Fatalf("members = %v", got)
	}
}

// TestMigrationMemberIDs runs migration 18 down and up again, with members kept.
func TestMigrationMemberIDs(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t)
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO members (workspace_id, login, role) VALUES (1, 'alice', 'owner')"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 18); err != nil {
		t.Fatalf("up: %v", err)
	}
	if got := dumpRows(t, db, "SELECT login, role, user_id FROM members"); !slices.Equal(got, []string{"[alice owner <nil>]"}) {
		t.Fatalf("members after up = %v", got)
	}
	if _, err := db.Exec("INSERT INTO members (workspace_id, login, role) VALUES (1, 'alice', 'admin')"); err == nil {
		t.Fatal("two id-less rows of one login were accepted")
	}
	if _, err := db.Exec("INSERT INTO members (workspace_id, user_id, login, role) VALUES (1, 7, 'alice', 'admin')"); err != nil {
		t.Fatalf("a renamed member's row beside a new holder's: %v", err)
	}
	if _, err := db.Exec("DELETE FROM members WHERE user_id = 7"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 17); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := dumpRows(t, db, "SELECT login, role FROM members"); !slices.Equal(got, []string{"[alice owner]"}) {
		t.Fatalf("members after down = %v", got)
	}
	if _, err := p.UpTo(ctx, 18); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
