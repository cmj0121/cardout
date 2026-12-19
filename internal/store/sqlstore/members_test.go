package sqlstore

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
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
		_, err := s.AddMember(ctx, core.DefaultWorkspace, by, core.Member{UserID: id, Login: login, Role: role})
		return err
	}
	wantCode(t, add(core.RoleMember, 1, "alice", core.RoleOwner), core.Forbidden)
	wantCode(t, add(core.RoleViewer, 1, "alice", core.RoleViewer), core.Forbidden)
	wantCode(t, add("", 1, "alice", core.RoleViewer), core.Forbidden)
	wantCode(t, add(core.RoleAdmin, 1, "alice", core.RoleOwner), core.Forbidden)
	wantCode(t, add(core.RoleOwner, 1, "alice", "king"), core.Invalid)
	wantCode(t, add(core.RoleOwner, 0, "alice", core.RoleOwner), core.Invalid)
	wantCode(t, add(core.RoleOwner, 1, " ", core.RoleOwner), core.Invalid)
	_, err := s.AddMember(ctx, 999, core.RoleOwner, core.Member{UserID: 1, Login: "alice", Role: core.RoleOwner})
	wantCode(t, err, core.NotFound)
	for _, m := range []core.Member{{UserID: 1, Login: "alice", Role: core.RoleOwner}, {UserID: 2, Login: "bob", Role: core.RoleAdmin}, {UserID: 3, Login: "carol", Role: core.RoleViewer}} {
		if err := add(core.RoleOwner, m.UserID, m.Login, m.Role); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, add(core.RoleOwner, 1, "alice-renamed", core.RoleMember), core.Conflict)
	if got := memberList(t, s, core.DefaultWorkspace); !slices.Equal(got, []string{"alice:owner", "bob:admin", "carol:viewer"}) {
		t.Fatalf("members = %v", got)
	}

	// admins manage everyone but owners
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleAdmin, 1, core.RoleMember)
	wantCode(t, err, core.Forbidden)
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleAdmin, 3, core.RoleOwner)
	wantCode(t, err, core.Forbidden)
	wantCode(t, s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleAdmin, 1), core.Forbidden)
	if m, err := s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleAdmin, 3, core.RoleMember); err != nil || m != (core.Member{UserID: 3, Login: "carol", Role: core.RoleMember}) {
		t.Fatalf("SetMemberRole = %+v, %v", m, err)
	}
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleMember, 3, core.RoleViewer)
	wantCode(t, err, core.Forbidden)
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 3, "king")
	wantCode(t, err, core.Invalid)
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 9, core.RoleViewer)
	wantCode(t, err, core.NotFound)
	wantCode(t, s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, 9), core.NotFound)

	// the last owner can be neither demoted nor removed
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 1, core.RoleAdmin)
	wantCode(t, err, core.Conflict)
	wantCode(t, s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, 1), core.Conflict)
	if _, err := s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 1, core.RoleOwner); err != nil {
		t.Fatalf("an owner stays owner: %v", err)
	}
	// an owner row without a user id is held by nobody: it does not make the last owner spare
	if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, login, role) VALUES (?, 'ghost', 'owner')"), core.DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 1, core.RoleAdmin)
	wantCode(t, err, core.Conflict)
	wantCode(t, s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, 1), core.Conflict)
	if _, err := s.db.Exec(s.q("DELETE FROM members WHERE workspace_id = ? AND user_id IS NULL"), core.DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, 2, core.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, 1); err != nil {
		t.Fatalf("remove one of two owners: %v", err)
	}
	if got := memberList(t, s, core.DefaultWorkspace); !slices.Equal(got, []string{"bob:owner", "carol:member"}) {
		t.Fatalf("members = %v", got)
	}

	// EnsureOwner adds or promotes, and keeps the login shown
	if err := s.EnsureOwner(ctx, core.DefaultWorkspace, 3, "carol"); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureOwner(ctx, core.DefaultWorkspace, 4, "dave"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.EnsureOwner(ctx, core.DefaultWorkspace, 0, "x"), core.Invalid)
	if got := memberList(t, s, core.DefaultWorkspace); !slices.Equal(got, []string{"bob:owner", "carol:owner", "dave:owner"}) {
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
	c, err := s.SignIn(context.Background(), core.GitHubAccount{UserID: id, Login: login, Name: login, Token: "tok_" + login}, time.Hour)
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
	if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 101, Login: "alice", Role: core.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	login := "alice"
	repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/a/b", TokenLogin: &login})
	if err != nil {
		t.Fatal(err)
	}

	// alice renames to alice2: same member, her repository link follows, her old session ends
	renamed := signInAs(t, s, 101, "alice2")
	if got := memberList(t, s, core.DefaultWorkspace); !slices.Equal(got, []string{"alice2:admin"}) {
		t.Fatalf("members after rename = %v", got)
	}
	if roleOf(t, s, 101) != core.RoleAdmin {
		t.Fatal("the renamed account lost its role")
	}
	if sess, err := s.Session(ctx, renamed); err != nil || sess.UserID != 101 || sess.Login != "alice2" {
		t.Fatalf("renamed session = %+v, %v", sess, err)
	}
	_, err = s.Session(ctx, old)
	wantCode(t, err, core.NotFound)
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
	if roleOf(t, s, 101) != core.RoleAdmin {
		t.Fatal("the renamed member lost their role")
	}

	// a login taken over before its former holder signs in again: their sessions end, their
	// repository link is cleared rather than handed over, and their membership stays theirs
	bobs := signInAs(t, s, 301, "bob")
	if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 301, Login: "bob", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	bob := "bob"
	bobRepo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/b/c", TokenLogin: &bob})
	if err != nil {
		t.Fatal(err)
	}
	thief := signInAs(t, s, 302, "bob")
	_, err = s.Session(ctx, bobs)
	wantCode(t, err, core.NotFound)
	if sess, err := s.Session(ctx, thief); err != nil || sess.UserID != 302 {
		t.Fatalf("new holder's session = %+v, %v", sess, err)
	}
	if roleOf(t, s, 302) != "" || roleOf(t, s, 301) != core.RoleMember {
		t.Fatal("membership moved with the login")
	}
	if got := dumpRows(t, s.db, "SELECT token_login FROM repos WHERE hash = '"+bobRepo.Hash+"'"); !slices.Equal(got, []string{"[<nil>]"}) {
		t.Fatalf("repo token_login after takeover = %v", got)
	}
}

// CWE-287: a member row without a user id is matched by nothing. Whoever signs in under its
// login gains no membership, role, member count or token loan, and the row stays as it was.
func TestLoginOnlyMemberRowIsNeverAdopted(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	loginOnly := func(login string) {
		t.Helper()
		if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, login, role) VALUES (?, ?, 'owner')"), core.DefaultWorkspace, login); err != nil {
			t.Fatal(err)
		}
	}
	// carol's account has no user id, dave never signed in, erin's login is held by another id
	signInAs(t, s, 401, "carol")
	if _, err := s.db.Exec("UPDATE github_accounts SET user_id = NULL"); err != nil {
		t.Fatal(err)
	}
	signInAs(t, s, 601, "erin")
	for _, login := range []string{"carol", "dave", "erin"} {
		loginOnly(login)
	}
	signInAs(t, s, 701, "alice")
	if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 701, Login: "alice", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}

	signInAs(t, s, 401, "carol")
	signInAs(t, s, 501, "dave")
	signInAs(t, s, 602, "erin")
	for id, login := range map[int64]string{401: "carol", 501: "dave", 601: "erin", 602: "erin", 0: "dave"} {
		if n, err := s.MemberOf(ctx, id, login); err != nil || n != 0 {
			t.Errorf("MemberOf(%d, %q) = %d, %v; want 0", id, login, n, err)
		}
		if role := roleOf(t, s, id); role != "" {
			t.Errorf("user %d (%s) has role %q by a row without a user id", id, login, role)
		}
	}
	want := []string{"[alice 701]", "[carol <nil>]", "[dave <nil>]", "[erin <nil>]"}
	if got := dumpRows(t, s.db, "SELECT login, user_id FROM members ORDER BY login"); !slices.Equal(got, want) {
		t.Fatalf("members = %v", got)
	}

	// a repository linked to such a login reads with no token of theirs; a member by id lends
	for login, want := range map[string]string{"carol": "", "dave": "", "alice": "tok_alice"} {
		repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/" + login, TokenLogin: &login})
		if err != nil {
			t.Fatal(err)
		}
		if tok, err := s.RepoToken(ctx, repo.Hash); err != nil || tok != want {
			t.Errorf("RepoToken linked to %s = %q, %v; want %q", login, tok, err, want)
		}
	}
	if n, err := s.MemberOf(ctx, 701, "alice"); err != nil || n != 1 {
		t.Errorf("MemberOf a member by id = %d, %v", n, err)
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
