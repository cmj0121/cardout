package sqlstore

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func newToken(t *testing.T, s *SQL, in core.NewAgentToken) (core.AgentToken, string) {
	t.Helper()
	tok, value, err := s.CreateAgentToken(context.Background(), core.DefaultWorkspace, in)
	if err != nil {
		t.Fatalf("CreateAgentToken(%+v) = %v", in, err)
	}
	return tok, value
}

func TestCreateAgentTokenValidates(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	grant(t, s, repoA, core.AccessWrite)
	ok := core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessWrite, AllRepos: true}
	for _, tc := range []struct {
		edit func(*core.NewAgentToken)
		code core.Code
	}{
		{func(in *core.NewAgentToken) { in.Name = " " }, core.Invalid},
		{func(in *core.NewAgentToken) { in.Name = strings.Repeat("x", core.MaxTokenName+1) }, core.Invalid},
		{func(in *core.NewAgentToken) { in.Access = "admin" }, core.Invalid},
		{func(in *core.NewAgentToken) { in.TTL = -time.Hour }, core.Invalid},
		{func(in *core.NewAgentToken) { in.TTL = core.MaxTokenTTL + time.Hour }, core.Invalid},
		{func(in *core.NewAgentToken) { in.Repos = []string{repoA} }, core.Invalid},
		{func(in *core.NewAgentToken) { in.AllRepos = false }, core.Invalid},
		{func(in *core.NewAgentToken) {
			in.AllRepos = false
			for i := range core.MaxTokenRepos + 1 {
				in.Repos = append(in.Repos, strconv.Itoa(i))
			}
		}, core.Invalid},
		{func(in *core.NewAgentToken) { in.UserID = 999 }, core.NotFound},
		// alice has no grant of repo B, and no one has DEADBEEF
		{func(in *core.NewAgentToken) { in.AllRepos, in.Repos = false, []string{repoB} }, core.NotFound},
		{func(in *core.NewAgentToken) { in.AllRepos, in.Repos = false, []string{"DEADBEEF"} }, core.NotFound},
	} {
		in := ok
		tc.edit(&in)
		_, _, err := s.CreateAgentToken(ctx, core.DefaultWorkspace, in)
		wantCode(t, err, tc.code)
	}
	_, _, err := s.CreateAgentToken(ctx, 999, ok)
	wantCode(t, err, core.NotFound)
}

// TestAgentTokenKeepsOnlyItsHash: the value is shown once, the database keeps its SHA-256,
// and only the value itself authenticates, until it expires or is revoked.
func TestAgentTokenKeepsOnlyItsHash(t *testing.T) {
	s, clock := fixtureClock(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	grant(t, s, repoA, core.AccessWrite)
	tok, value := newToken(t, s, core.NewAgentToken{UserID: alice, Name: " ci ", Access: core.AccessRead, Repos: []string{repoA, repoA}, TTL: 2 * time.Hour})
	if !strings.HasPrefix(value, core.AgentTokenPrefix) || len(value) < 40 || tok.Name != "ci" || tok.Login != "alice" ||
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
		core.GrantToken, strconv.FormatInt(tok.ID, 10), core.AccessRead).Scan(&n); err != nil || n != 1 {
		t.Fatalf("token grants = %d, %v", n, err)
	}

	got, err := s.AgentTokenAuth(ctx, value)
	if err != nil || got.ID != tok.ID || got.Role != core.RoleMember || got.Login != "alice" || got.Workspace != core.DefaultWorkspace ||
		len(got.Repos) != 1 || got.LastUsedAt != nil {
		t.Fatalf("AgentTokenAuth = %+v, %v", got, err)
	}
	for _, bad := range []string{"", value + "x", stored, "cot_" + strings.Repeat("A", 43), strings.TrimPrefix(value, core.AgentTokenPrefix)} {
		_, err := s.AgentTokenAuth(ctx, bad)
		wantCode(t, err, core.NotFound)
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
	wantCode(t, err, core.NotFound)
	list, err := s.ListAgentTokens(ctx, core.DefaultWorkspace, alice)
	if err != nil || len(list) != 1 || list[0].Repos[0] != repoA {
		t.Fatalf("an expired token still lists until revoked: %+v, %v", list, err)
	}
}

func TestListAndRevokeAgentTokens(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleAdmin)
	a, va := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "a", Access: core.AccessWrite, AllRepos: true})
	b, _ := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "b", Access: core.AccessRead, Repos: []string{repoB}})
	if a.ExpiresAt <= a.CreatedAt || a.ExpiresAt[:10] != "2027-03-01" {
		t.Fatalf("default lifetime: %s .. %s, want 90 days", a.CreatedAt, a.ExpiresAt)
	}
	list, err := s.ListAgentTokens(ctx, core.DefaultWorkspace, alice)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID || len(list[1].Repos) != 0 || list[0].Repos[0] != repoB {
		t.Fatalf("ListAgentTokens = %+v, %v", list, err)
	}
	if other, err := s.ListAgentTokens(ctx, core.DefaultWorkspace, 999); err != nil || len(other) != 0 {
		t.Fatalf("another member's list = %+v, %v", other, err)
	}

	wantCode(t, s.RevokeAgentToken(ctx, core.DefaultWorkspace, 999, a.ID), core.NotFound)
	if err := s.RevokeAgentToken(ctx, core.DefaultWorkspace, alice, a.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.RevokeAgentToken(ctx, core.DefaultWorkspace, alice, a.ID), core.NotFound)
	_, err = s.AgentTokenAuth(ctx, va)
	wantCode(t, err, core.NotFound)
	if err := s.RevokeAgentToken(ctx, core.DefaultWorkspace, alice, b.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_grants WHERE subject_kind = ?"), core.GrantToken).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a revoked token's grants remain: %d, %v", n, err)
	}
}

func TestAgentTokensPerMemberLimit(t *testing.T) {
	s := fixture(t)
	addAlice(t, s, core.RoleMember)
	in := core.NewAgentToken{UserID: alice, Name: "t", Access: core.AccessRead, AllRepos: true}
	for range core.MaxMemberTokens {
		newToken(t, s, in)
	}
	_, _, err := s.CreateAgentToken(context.Background(), core.DefaultWorkspace, in)
	wantCode(t, err, core.Quota)
}

// TestRemovingAMemberRevokesTheirTokens: their tokens, and the tokens' grants, go with the
// member's removal; a token whose member lost their role is refused at once.
func TestRemovingAMemberRevokesTheirTokens(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	grant(t, s, repoA, core.AccessWrite)
	_, value := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessWrite, Repos: []string{repoA}})
	if _, err := s.SetMemberRole(ctx, core.DefaultWorkspace, core.RoleOwner, alice, core.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AgentTokenAuth(ctx, value); err != nil || got.Role != core.RoleViewer {
		t.Fatalf("AgentTokenAuth after a demotion = %+v, %v", got, err)
	}
	if err := s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, alice); err != nil {
		t.Fatal(err)
	}
	_, err := s.AgentTokenAuth(ctx, value)
	wantCode(t, err, core.NotFound)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM agent_tokens").Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent tokens after the removal = %d, %v", n, err)
	}
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_grants WHERE subject_kind = ?"), core.GrantToken).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token grants after the removal = %d, %v", n, err)
	}
}

// TestTokenSeesWhatBothItAndItsMemberReach: the grantees stack, so a token limited to repo B
// of a member granted only repo A sees nothing.
func TestTokenSeesWhatBothItAndItsMemberReach(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addAlice(t, s, core.RoleMember)
	grant(t, s, repoA, core.AccessRead)
	grant(t, s, repoB, core.AccessRead)
	tok, _ := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "b", Access: core.AccessRead, Repos: []string{repoB}})
	asToken := store.AsGrantee(asAlice(), core.GrantToken, strconv.FormatInt(tok.ID, 10))
	if got := repoHashes(t, s, asToken); len(got) != 1 || got[0] != repoB {
		t.Fatalf("token sees %v, want only B", got)
	}
	if g, ok := store.GranteeOf(asToken); !ok || g.Kind != core.GrantMember {
		t.Fatalf("GranteeOf = %+v, %v", g, ok)
	}
	if err := s.RemoveGrant(ctx, core.DefaultWorkspace, core.GrantMember, strconv.FormatInt(alice, 10), repoB); err != nil {
		t.Fatal(err)
	}
	if got := repoHashes(t, s, asToken); len(got) != 0 {
		t.Fatalf("token sees %v after its member lost B", got)
	}
	if got := repoHashes(t, s, store.AsGrantee(asToken, "team", "x")); len(got) != 0 {
		t.Fatalf("a malformed second grantee sees %v", got)
	}
}

// TestTokenEventsRecordTheMember: an event written under ByTokenOf names the member beside
// the agent, and reads back with it.
func TestTokenEventsRecordTheMember(t *testing.T) {
	s := fixture(t)
	ctx := store.ByTokenOf(context.Background(), "cmj0121")
	card, err := s.Comment(ctx, ka(3), "hello", core.Actor{Kind: "human", Name: "claude-b7r2-1"})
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
	addAlice(t, s, core.RoleMember)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	if err := s.d.lock(ctx, tx, workspacesLock); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE workspace_id = ? AND user_id = ?"), core.DefaultWorkspace, alice); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := s.CreateAgentToken(ctx, core.DefaultWorkspace, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessRead, AllRepos: true})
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
	wantCode(t, <-done, core.NotFound)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM agent_tokens").Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent tokens of a removed member = %d, %v", n, err)
	}
}

// TestAgentTokenAuthInReadOnlyWorkspace: a read-only workspace's tokens still sign in, and
// their use is still noted.
func TestAgentTokenAuthInReadOnlyWorkspace(t *testing.T) {
	s := fixture(t)
	addAlice(t, s, core.RoleMember)
	tok, value := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessRead, AllRepos: true})
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE id = ?"), core.StateReadOnly, core.DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	ctx := store.InWorkspace(context.Background(), core.DefaultWorkspace)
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
	addAlice(t, s, core.RoleMember)
	tok, value := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessRead, AllRepos: true})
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
