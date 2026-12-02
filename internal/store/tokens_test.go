package store

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func newToken(t *testing.T, s *SQL, in NewAgentToken) (AgentToken, string) {
	t.Helper()
	tok, value, err := s.CreateAgentToken(context.Background(), DefaultWorkspace, in)
	if err != nil {
		t.Fatalf("CreateAgentToken(%+v) = %v", in, err)
	}
	return tok, value
}

func TestCreateAgentTokenValidates(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, RoleMember)
	grant(t, s, repoA, AccessWrite)
	ok := NewAgentToken{UserID: alice, Name: "ci", Access: AccessWrite, AllRepos: true}
	for _, tc := range []struct {
		edit func(*NewAgentToken)
		code Code
	}{
		{func(in *NewAgentToken) { in.Name = " " }, Invalid},
		{func(in *NewAgentToken) { in.Name = strings.Repeat("x", MaxTokenName+1) }, Invalid},
		{func(in *NewAgentToken) { in.Access = "admin" }, Invalid},
		{func(in *NewAgentToken) { in.TTL = -time.Hour }, Invalid},
		{func(in *NewAgentToken) { in.TTL = MaxTokenTTL + time.Hour }, Invalid},
		{func(in *NewAgentToken) { in.Repos = []string{repoA} }, Invalid},
		{func(in *NewAgentToken) { in.AllRepos = false }, Invalid},
		{func(in *NewAgentToken) {
			in.AllRepos = false
			for i := range MaxTokenRepos + 1 {
				in.Repos = append(in.Repos, strconv.Itoa(i))
			}
		}, Invalid},
		{func(in *NewAgentToken) { in.UserID = 999 }, NotFound},
		// alice has no grant of repo B, and no one has DEADBEEF
		{func(in *NewAgentToken) { in.AllRepos, in.Repos = false, []string{repoB} }, NotFound},
		{func(in *NewAgentToken) { in.AllRepos, in.Repos = false, []string{"DEADBEEF"} }, NotFound},
	} {
		in := ok
		tc.edit(&in)
		_, _, err := s.CreateAgentToken(ctx, DefaultWorkspace, in)
		wantCode(t, err, tc.code)
	}
	_, _, err := s.CreateAgentToken(ctx, 999, ok)
	wantCode(t, err, NotFound)
}

// TestAgentTokenKeepsOnlyItsHash: the value is shown once, the database keeps its SHA-256,
// and only the value itself authenticates, until it expires or is revoked.
func TestAgentTokenKeepsOnlyItsHash(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	addAlice(t, s, RoleMember)
	grant(t, s, repoA, AccessWrite)
	tok, value := newToken(t, s, NewAgentToken{UserID: alice, Name: " ci ", Access: AccessRead, Repos: []string{repoA, repoA}, TTL: 2 * time.Hour})
	if !strings.HasPrefix(value, AgentTokenPrefix) || len(value) < 40 || tok.Name != "ci" || tok.Login != "alice" ||
		tok.AllRepos || len(tok.Repos) != 1 || tok.Repos[0] != repoA || tok.LastUsedAt != nil {
		t.Fatalf("CreateAgentToken = %+v, %q", tok, value)
	}
	var stored string
	if err := s.db.QueryRow(s.q("SELECT token_hash FROM agent_tokens WHERE id = ?"), tok.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == value || stored != agentTokenHash(value) {
		t.Fatalf("stored %q for %q, want its hash only", stored, value)
	}
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM agent_tokens WHERE token_hash = ? OR name = ?"), value, value).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the raw token is stored: %d, %v", n, err)
	}
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_grants WHERE subject_kind = ? AND subject = ? AND access = ?"),
		GrantToken, strconv.FormatInt(tok.ID, 10), AccessRead).Scan(&n); err != nil || n != 1 {
		t.Fatalf("token grants = %d, %v", n, err)
	}

	got, err := s.AgentTokenAuth(ctx, value)
	if err != nil || got.ID != tok.ID || got.Role != RoleMember || got.Login != "alice" || got.Workspace != DefaultWorkspace ||
		len(got.Repos) != 1 || got.LastUsedAt != nil {
		t.Fatalf("AgentTokenAuth = %+v, %v", got, err)
	}
	for _, bad := range []string{"", value + "x", stored, "cot_" + strings.Repeat("A", 43), strings.TrimPrefix(value, AgentTokenPrefix)} {
		_, err := s.AgentTokenAuth(ctx, bad)
		wantCode(t, err, NotFound)
	}

	// last_used_at: written on use, again only after tokenTouchEvery
	again, _ := s.AgentTokenAuth(ctx, value)
	if again.LastUsedAt == nil {
		t.Fatal("last_used_at not recorded")
	}
	first := *again.LastUsedAt
	if again, _ = s.AgentTokenAuth(ctx, value); *again.LastUsedAt != first {
		t.Fatalf("last_used_at moved within a minute: %s, %s", first, *again.LastUsedAt)
	}
	clock.advance(2 * tokenTouchEvery)
	_, _ = s.AgentTokenAuth(ctx, value)
	if again, _ = s.AgentTokenAuth(ctx, value); *again.LastUsedAt == first {
		t.Fatal("last_used_at not moved after a minute")
	}

	clock.advance(3 * time.Hour)
	_, err = s.AgentTokenAuth(ctx, value)
	wantCode(t, err, NotFound)
	list, err := s.ListAgentTokens(ctx, DefaultWorkspace, alice)
	if err != nil || len(list) != 1 || list[0].Repos[0] != repoA {
		t.Fatalf("an expired token still lists until revoked: %+v, %v", list, err)
	}
}

func TestListAndRevokeAgentTokens(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, RoleAdmin)
	a, va := newToken(t, s, NewAgentToken{UserID: alice, Name: "a", Access: AccessWrite, AllRepos: true})
	b, _ := newToken(t, s, NewAgentToken{UserID: alice, Name: "b", Access: AccessRead, Repos: []string{repoB}})
	if a.ExpiresAt <= a.CreatedAt || a.ExpiresAt[:10] != "2027-03-01" {
		t.Fatalf("default lifetime: %s .. %s, want 90 days", a.CreatedAt, a.ExpiresAt)
	}
	list, err := s.ListAgentTokens(ctx, DefaultWorkspace, alice)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID || len(list[1].Repos) != 0 || list[0].Repos[0] != repoB {
		t.Fatalf("ListAgentTokens = %+v, %v", list, err)
	}
	if other, err := s.ListAgentTokens(ctx, DefaultWorkspace, 999); err != nil || len(other) != 0 {
		t.Fatalf("another member's list = %+v, %v", other, err)
	}

	wantCode(t, s.RevokeAgentToken(ctx, DefaultWorkspace, 999, a.ID), NotFound)
	if err := s.RevokeAgentToken(ctx, DefaultWorkspace, alice, a.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.RevokeAgentToken(ctx, DefaultWorkspace, alice, a.ID), NotFound)
	_, err = s.AgentTokenAuth(ctx, va)
	wantCode(t, err, NotFound)
	if err := s.RevokeAgentToken(ctx, DefaultWorkspace, alice, b.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_grants WHERE subject_kind = ?"), GrantToken).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a revoked token's grants remain: %d, %v", n, err)
	}
}

func TestAgentTokensPerMemberLimit(t *testing.T) {
	s := fixture(t)
	addAlice(t, s, RoleMember)
	in := NewAgentToken{UserID: alice, Name: "t", Access: AccessRead, AllRepos: true}
	for range MaxMemberTokens {
		newToken(t, s, in)
	}
	_, _, err := s.CreateAgentToken(context.Background(), DefaultWorkspace, in)
	wantCode(t, err, Quota)
}

// TestRemovingAMemberRevokesTheirTokens: their tokens, and the tokens' grants, go with the
// member's removal; a token whose member lost their role is refused at once.
func TestRemovingAMemberRevokesTheirTokens(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, RoleMember)
	grant(t, s, repoA, AccessWrite)
	_, value := newToken(t, s, NewAgentToken{UserID: alice, Name: "ci", Access: AccessWrite, Repos: []string{repoA}})
	if _, err := s.SetMemberRole(ctx, DefaultWorkspace, RoleOwner, alice, RoleViewer); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AgentTokenAuth(ctx, value); err != nil || got.Role != RoleViewer {
		t.Fatalf("AgentTokenAuth after a demotion = %+v, %v", got, err)
	}
	if err := s.RemoveMember(ctx, DefaultWorkspace, RoleOwner, alice); err != nil {
		t.Fatal(err)
	}
	_, err := s.AgentTokenAuth(ctx, value)
	wantCode(t, err, NotFound)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM agent_tokens").Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent tokens after the removal = %d, %v", n, err)
	}
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_grants WHERE subject_kind = ?"), GrantToken).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token grants after the removal = %d, %v", n, err)
	}
}

// TestTokenSeesWhatBothItAndItsMemberReach: the grantees stack, so a token limited to repo B
// of a member granted only repo A sees nothing.
func TestTokenSeesWhatBothItAndItsMemberReach(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, RoleMember)
	grant(t, s, repoA, AccessRead)
	grant(t, s, repoB, AccessRead)
	tok, _ := newToken(t, s, NewAgentToken{UserID: alice, Name: "b", Access: AccessRead, Repos: []string{repoB}})
	asToken := AsGrantee(asAlice(), GrantToken, strconv.FormatInt(tok.ID, 10))
	if got := repoHashes(t, s, asToken); len(got) != 1 || got[0] != repoB {
		t.Fatalf("token sees %v, want only B", got)
	}
	if g, ok := GranteeOf(asToken); !ok || g.Kind != GrantMember {
		t.Fatalf("GranteeOf = %+v, %v", g, ok)
	}
	if err := s.RemoveGrant(ctx, DefaultWorkspace, GrantMember, strconv.FormatInt(alice, 10), repoB); err != nil {
		t.Fatal(err)
	}
	if got := repoHashes(t, s, asToken); len(got) != 0 {
		t.Fatalf("token sees %v after its member lost B", got)
	}
	if got := repoHashes(t, s, AsGrantee(asToken, "team", "x")); len(got) != 0 {
		t.Fatalf("a malformed second grantee sees %v", got)
	}
}

// TestTokenEventsRecordTheMember: an event written under ByTokenOf names the member beside
// the agent, and reads back with it.
func TestTokenEventsRecordTheMember(t *testing.T) {
	s := fixture(t)
	ctx := ByTokenOf(context.Background(), "cmj0121")
	card, err := s.Comment(ctx, ka(3), "hello", Actor{Kind: "human", Name: "claude-b7r2-1"})
	if err != nil {
		t.Fatal(err)
	}
	last := card.Activity[len(card.Activity)-1]
	if last.Actor.Member != "cmj0121" || last.Actor.Name != "claude-b7r2-1" {
		t.Fatalf("event actor = %+v", last.Actor)
	}
	plain, err := s.Comment(context.Background(), ka(3), "again", human)
	if err != nil || plain.Activity[len(plain.Activity)-1].Actor.Member != "" {
		t.Fatalf("an event without a token names a member: %+v, %v", plain.Activity, err)
	}
	board, err := s.ExportBoard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range board.Repositories {
		for _, c := range r.Cards {
			if c.Key == ka(3) {
				found = c.Activity[len(c.Activity)-2].Actor.Member == "cmj0121"
			}
		}
	}
	if !found {
		t.Fatal("the export lost the member")
	}
}

// TestCreateAgentTokenWaitsForMemberRemoval: a token asked for while the member's removal is
// under way waits for it, and then finds no member, so no token outlives its member.
func TestCreateAgentTokenWaitsForMemberRemoval(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, RoleMember)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	if err := s.d.lock(ctx, tx, workspacesLock); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE workspace_id = ? AND user_id = ?"), DefaultWorkspace, alice); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := s.CreateAgentToken(ctx, DefaultWorkspace, NewAgentToken{UserID: alice, Name: "ci", Access: AccessRead, AllRepos: true})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("CreateAgentToken finished while the removal held the lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantCode(t, <-done, NotFound)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM agent_tokens").Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent tokens of a removed member = %d, %v", n, err)
	}
}

// TestAgentTokenAuthInReadOnlyWorkspace: a read-only workspace's tokens still sign in, and
// their use is still noted.
func TestAgentTokenAuthInReadOnlyWorkspace(t *testing.T) {
	s := fixture(t)
	addAlice(t, s, RoleMember)
	tok, value := newToken(t, s, NewAgentToken{UserID: alice, Name: "ci", Access: AccessRead, AllRepos: true})
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE id = ?"), StateReadOnly, DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	ctx := InWorkspace(context.Background(), DefaultWorkspace)
	if got, err := s.AgentTokenAuth(ctx, value); err != nil || got.ID != tok.ID {
		t.Fatalf("AgentTokenAuth in a read-only workspace = %+v, %v", got, err)
	}
	var used *string
	if err := s.db.QueryRow(s.q("SELECT last_used_at FROM agent_tokens WHERE id = ?"), tok.ID).Scan(&used); err != nil || used == nil {
		t.Fatalf("last_used_at in a read-only workspace = %v, %v", used, err)
	}
}

// TestAgentTokenAuthSurvivesAFailedTouch: a token whose last use cannot be written still
// signs in.
func TestAgentTokenAuthSurvivesAFailedTouch(t *testing.T) {
	var logs bytes.Buffer
	s := fixture(t)
	s.logger = zerolog.New(&logs)
	addAlice(t, s, RoleMember)
	tok, value := newToken(t, s, NewAgentToken{UserID: alice, Name: "ci", Access: AccessRead, AllRepos: true})
	stmts := []string{"CREATE TRIGGER no_touch BEFORE UPDATE ON agent_tokens BEGIN SELECT RAISE(ABORT, 'no touch'); END"}
	if backend == "postgres" {
		stmts = []string{
			"CREATE FUNCTION no_touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no touch'; END $$",
			"CREATE TRIGGER no_touch BEFORE UPDATE ON agent_tokens FOR EACH ROW EXECUTE FUNCTION no_touch()",
		}
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.AgentTokenAuth(context.Background(), value); err != nil || got.ID != tok.ID {
		t.Fatalf("AgentTokenAuth with a failing touch = %+v, %v", got, err)
	}
	if !strings.Contains(logs.String(), `"level":"warn"`) || !strings.Contains(logs.String(), "no touch") {
		t.Fatalf("failed touch log = %q", logs.String())
	}
}
