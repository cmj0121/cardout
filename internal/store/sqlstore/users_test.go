package sqlstore

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// TestDeactivateUser: a deactivated user's session, agent token, new sign-in and borrowed token all
// stop working, also once the account's token is forgotten, and all but the session work again after
// reactivation.
func TestDeactivateUser(t *testing.T) {
	for _, forget := range []bool{false, true} {
		name := map[bool]string{false: "account kept", true: "account forgotten"}[forget]
		t.Run(name, func(t *testing.T) {
			s, _ := openAuth(t)
			ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "boss"})
			octo := userID("octo")
			cookie := signIn(t, s, "octo", "tok")
			if err := s.EnsureOwner(ctx, core.DefaultWorkspace, octo, "octo"); err != nil {
				t.Fatal(err)
			}
			tok, value := newToken(t, s, core.NewAgentToken{UserID: octo, Name: "ci", Access: core.AccessRead, AllRepos: true})
			link := func() core.Repo {
				t.Helper()
				r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			var r core.Repo
			if forget {
				if err := s.SignOut(ctx, cookie, true); err != nil {
					t.Fatal(err)
				}
			} else {
				r = link()
			}

			u, err := s.DeactivateUser(ctx, octo)
			if err != nil || u.UserID != octo || u.Login != "octo" || u.DeactivatedAt == nil || u.DeactivatedBy == nil || *u.DeactivatedBy != "boss" ||
				u.Sessions != 0 || u.AgentTokens != 1 || (u.Name == "") != forget {
				t.Fatalf("DeactivateUser = %+v, %v", u, err)
			}
			if again, err := s.DeactivateUser(ctx, octo); err != nil || *again.DeactivatedAt != *u.DeactivatedAt {
				t.Fatalf("DeactivateUser again = %+v, %v; want no change", again, err)
			}
			if st, err := s.UserState(ctx, octo, "octo"); err != nil || st != (core.UserState{Known: true, Deactivated: true}) {
				t.Fatalf("UserState = %+v, %v", st, err)
			}
			_, err = s.Session(ctx, cookie)
			wantCode(t, err, core.NotFound)
			_, err = s.AgentTokenAuth(ctx, value)
			wantCode(t, err, core.NotFound)
			wantCode(t, s.AgentTokenLive(ctx, tok.ID), core.NotFound)
			// a rename is no way around it
			for _, login := range []string{"octo", "renamed"} {
				cookie, err := s.SignIn(ctx, core.GitHubAccount{UserID: octo, Login: login, Token: "tok_new"}, time.Hour)
				wantCode(t, err, core.Forbidden)
				if cookie != "" {
					t.Fatal("a refused sign-in answered a session")
				}
			}
			_, err = s.AccountGrant(ctx, "octo")
			wantCode(t, err, core.NotFound)
			if !forget {
				if got, err := s.RepoToken(ctx, r.Hash); err != nil || got != "" {
					t.Fatalf("RepoToken = %q, %v; want none", got, err)
				}
				if got, err := s.getRepo(ctx, s.db, r.Hash); err != nil || !got.LinkDeactivated || got.HasToken || got.TokenSource != core.TokenNone || got.TokenLogin != "octo" {
					t.Fatalf("linked repo = %+v, %v", got, err)
				}
			}

			if u, err = s.ReactivateUser(ctx, octo); err != nil || u.DeactivatedAt != nil || u.DeactivatedBy != nil {
				t.Fatalf("ReactivateUser = %+v, %v", u, err)
			}
			if _, err = s.ReactivateUser(ctx, octo); err != nil {
				t.Fatal(err)
			}
			_, err = s.Session(ctx, cookie)
			wantCode(t, err, core.NotFound)
			if _, err := s.AgentTokenAuth(ctx, value); err != nil {
				t.Fatalf("AgentTokenAuth reactivated = %v", err)
			}
			if err := s.AgentTokenLive(ctx, tok.ID); err != nil {
				t.Fatalf("AgentTokenLive reactivated = %v", err)
			}
			if !forget {
				if got, err := s.RepoToken(ctx, r.Hash); err != nil || got != "tok" {
					t.Fatalf("RepoToken reactivated = %q, %v", got, err)
				}
			}
			cookie = signIn(t, s, "octo", "tok_two")
			if _, err := s.Session(ctx, cookie); err != nil {
				t.Fatalf("session after a new sign-in = %v", err)
			}
			if forget {
				r = link()
			}
			if got, err := s.getRepo(ctx, s.db, r.Hash); err != nil || got.LinkDeactivated || got.TokenSource != core.TokenFromLogin {
				t.Fatalf("linked repo reactivated = %+v, %v", got, err)
			}
			if got, err := s.RepoToken(ctx, r.Hash); err != nil || got != "tok_two" {
				t.Fatalf("RepoToken after a new sign-in = %q, %v", got, err)
			}

			log := auditOf(t, s, 0)
			if got := actions(log); !slices.Equal(got, []string{core.AuditUserDeactivate, core.AuditUserReactivate}) {
				t.Fatalf("server-wide audit = %v", got)
			}
			for _, e := range log {
				if d := detail(t, e); e.Actor.Name != "boss" || d["login"] != "octo" || d["userId"] != float64(octo) || len(d) != 2 {
					t.Fatalf("audit row = %+v, detail %v", e, d)
				}
			}
		})
	}
}

func TestUserNotFound(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	_, err := s.DeactivateUser(ctx, 999)
	wantCode(t, err, core.NotFound)
	_, err = s.ReactivateUser(ctx, 999)
	wantCode(t, err, core.NotFound)
	_, err = s.EndSessions(ctx, 999)
	wantCode(t, err, core.NotFound)
	wantCode(t, s.AgentTokenLive(ctx, 999), core.NotFound)
	if st, err := s.UserState(ctx, 999, "nobody"); err != nil || st != (core.UserState{}) {
		t.Fatalf("UserState of no one = %+v, %v", st, err)
	}
}

// TestSignInRecordsUser: the row keeps the first sign-in, follows the last one, its login and the
// owner email it was admitted under, and outlives the account.
func TestSignInRecordsUser(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	if st, err := s.UserState(ctx, 7, "octo"); err != nil || st.Known {
		t.Fatalf("UserState before any sign-in = %+v, %v", st, err)
	}
	in := func(login, owner string) string {
		t.Helper()
		c, err := s.SignIn(ctx, core.GitHubAccount{UserID: 7, Login: login, Name: "Octo", Token: "tok", OwnerEmail: owner}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	read := func() core.User {
		t.Helper()
		u, err := s.user(ctx, s.db, 7)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	in("octo", "Owner@Example.com")
	first := read()
	if first.Login != "octo" || first.Name != "Octo" || first.FirstSignInAt == nil || *first.FirstSignInAt != *first.LastSignInAt || first.Sessions != 1 {
		t.Fatalf("user after the first sign-in = %+v", first)
	}
	if got, err := s.OwnerUsers(ctx, " owner@example.COM"); err != nil || !slices.Equal(got, []int64{7}) {
		t.Fatalf("OwnerUsers = %v, %v", got, err)
	}

	cookie := in("renamed", "")
	again := read()
	if again.Login != "renamed" || *again.FirstSignInAt != *first.FirstSignInAt || *again.LastSignInAt <= *first.LastSignInAt {
		t.Fatalf("user after a rename = %+v, was %+v", again, first)
	}
	for _, email := range []string{"owner@example.com", ""} {
		if got, err := s.OwnerUsers(ctx, email); err != nil || len(got) != 0 {
			t.Fatalf("OwnerUsers(%q) after a sign-in as no owner = %v, %v", email, got, err)
		}
	}

	if err := s.SignOut(ctx, cookie, true); err != nil {
		t.Fatal(err)
	}
	if u := read(); u.Login != "renamed" || u.Name != "" || u.Sessions != 0 {
		t.Fatalf("user once forgotten = %+v", u)
	}
	if st, err := s.UserState(ctx, 7, "renamed"); err != nil || !st.Known || st.Deactivated {
		t.Fatalf("UserState once forgotten = %+v, %v", st, err)
	}

	// an account from before user ids is no new user, whoever's id it turns out to be
	signIn(t, s, "old", "tok")
	if _, err := s.db.Exec("UPDATE github_accounts SET user_id = NULL"); err != nil {
		t.Fatal(err)
	}
	if st, err := s.UserState(ctx, 8, "old"); err != nil || !st.Known || st.Deactivated {
		t.Fatalf("UserState of an account without an id = %+v, %v", st, err)
	}
}

// TestSignInNewFirst: only the first sign-in of a user is their first, the one that follows another
// it raced included; an account from before user ids makes no new user, and a deactivated one's
// sign-in fails.
func TestSignInNewFirst(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	first := func(id int64, login string) bool {
		t.Helper()
		_, ok, err := s.SignInNew(ctx, core.GitHubAccount{UserID: id, Login: login, Token: "tok"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	// both read the user as unknown before signing in; only one is the first
	if st, err := s.UserState(ctx, 7, "octo"); err != nil || st.Known {
		t.Fatalf("UserState = %+v, %v", st, err)
	}
	if !first(7, "octo") || first(7, "octo") || first(7, "renamed") {
		t.Fatal("not exactly one first sign-in")
	}

	signIn(t, s, "old", "tok")
	if _, err := s.db.Exec("UPDATE github_accounts SET user_id = NULL WHERE login = 'old'"); err != nil {
		t.Fatal(err)
	}
	if first(8, "old") {
		t.Fatal("an account from before user ids made a new user")
	}

	if _, err := s.DeactivateUser(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.SignInNew(ctx, core.GitHubAccount{UserID: 7, Login: "octo", Token: "tok"}, time.Hour); core.CodeOf(err) != core.Forbidden || ok {
		t.Fatalf("a deactivated user's sign-in = %v, %v", ok, err)
	}
}

// TestEndSessions: every session of the user ends, no one else's, and it is audited only when one
// was live.
func TestEndSessions(t *testing.T) {
	ctx := context.Background()
	s, clock := openAuth(t)
	signIn(t, s, "octo", "tok")
	clock.advance(2 * time.Hour) // the first one has expired
	a, b := signIn(t, s, "octo", "tok"), signIn(t, s, "octo", "tok")
	other := signIn(t, s, "other", "tok")
	if n, err := s.EndSessions(ctx, userID("octo")); err != nil || n != 2 {
		t.Fatalf("EndSessions = %d, %v; want 2", n, err)
	}
	for _, c := range []string{a, b} {
		_, err := s.Session(ctx, c)
		wantCode(t, err, core.NotFound)
	}
	if _, err := s.Session(ctx, other); err != nil {
		t.Fatalf("another user's session = %v", err)
	}
	if n, err := s.EndSessions(ctx, userID("octo")); err != nil || n != 0 {
		t.Fatalf("EndSessions again = %d, %v; want 0", n, err)
	}
	log := auditOf(t, s, 0)
	if len(log) != 1 || log[0].Action != core.AuditUserSignOut || detail(t, log[0])["sessions"] != float64(2) {
		t.Fatalf("server-wide audit = %+v", log)
	}
	signIn(t, s, "octo", "tok") // signing out everywhere refuses nothing
}

// TestAgentTokenLiveEndings: a token that expired, was revoked or whose member is gone is not live.
func TestAgentTokenLiveEndings(t *testing.T) {
	ctx := context.Background()
	s, clock := fixtureClock(t)
	addAlice(t, s, core.RoleMember)
	mint := func(ttl time.Duration) int64 {
		t.Helper()
		tok, _ := newToken(t, s, core.NewAgentToken{UserID: alice, Name: "ci", Access: core.AccessRead, AllRepos: true, TTL: ttl})
		if err := s.AgentTokenLive(ctx, tok.ID); err != nil {
			t.Fatalf("a new token = %v", err)
		}
		return tok.ID
	}
	short := mint(time.Hour)
	clock.advance(2 * time.Hour)
	wantCode(t, s.AgentTokenLive(ctx, short), core.NotFound)
	revoked := mint(time.Hour)
	if err := s.RevokeAgentToken(ctx, core.DefaultWorkspace, alice, revoked); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.AgentTokenLive(ctx, revoked), core.NotFound)
	left := mint(time.Hour)
	if err := s.RemoveMember(ctx, core.DefaultWorkspace, core.RoleOwner, alice); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.AgentTokenLive(ctx, left), core.NotFound)
}

// TestCreateAgentTokenDeactivated: a deactivated user gets no new token, not even from a call that
// started before the deactivation committed.
func TestCreateAgentTokenDeactivated(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	octo := userID("octo")
	signIn(t, s, "octo", "tok")
	if err := s.EnsureOwner(ctx, core.DefaultWorkspace, octo, "octo"); err != nil {
		t.Fatal(err)
	}
	create := func() error {
		_, _, err := s.CreateAgentToken(ctx, core.DefaultWorkspace, core.NewAgentToken{UserID: octo, Name: "ci", Access: core.AccessRead, AllRepos: true})
		return err
	}
	done := make(chan error, 1)
	if _, err := s.writeUser(ctx, octo, func(ctx context.Context, tx *sql.Tx, _ core.User) error {
		_, err := tx.ExecContext(ctx, s.q("UPDATE users SET deactivated_at = 'now' WHERE user_id = ?"), octo)
		go func() { done <- create() }()
		select {
		case err := <-done:
			t.Errorf("CreateAgentToken did not wait for the deactivation: %v", err)
			done <- err
		case <-time.After(200 * time.Millisecond):
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, <-done, core.NotFound)
	wantCode(t, create(), core.NotFound)
	if u, err := s.ReactivateUser(ctx, octo); err != nil || u.AgentTokens != 0 {
		t.Fatalf("ReactivateUser = %+v, %v; want no token", u, err)
	}
	if err := create(); err != nil {
		t.Fatalf("CreateAgentToken reactivated = %v", err)
	}
}

// TestReplaceDeactivatedLink: another account may take over the link of a deactivated one, which
// its reactivation does not take back.
func TestReplaceDeactivatedLink(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signIn(t, s, "octo", "tok")
	signIn(t, s, "other", "tok_other")
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/linked", TokenLogin: new("octo")})
	if err != nil {
		t.Fatal(err)
	}
	take := core.RepoPatch{SetTokenLogin: true, TokenLogin: "other"}
	_, err = s.UpdateRepo(ctx, r.Hash, take)
	wantCode(t, err, core.Conflict)
	if _, err := s.DeactivateUser(ctx, userID("octo")); err != nil {
		t.Fatal(err)
	}
	if r, err = s.UpdateRepo(ctx, r.Hash, take); err != nil || r.LinkDeactivated || r.TokenSource != core.TokenFromLogin || r.TokenLogin != "other" || r.ReadStatus != core.ReadUnknown {
		t.Fatalf("UpdateRepo = %+v, %v", r, err)
	}
	if _, err := s.ReactivateUser(ctx, userID("octo")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RepoToken(ctx, r.Hash); err != nil || got != "tok_other" {
		t.Fatalf("RepoToken = %q, %v; want the new link's", got, err)
	}
}

// TestDeactivatedGrantStillStored: a renewal in flight stores what it got for a deactivated
// account, and only a reactivation lets it be read.
func TestDeactivatedGrantStillStored(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	if _, err := s.DeactivateUser(ctx, userID("octo")); err != nil {
		t.Fatal(err)
	}
	next := core.AccountGrant{Token: "ghu_b", RefreshToken: "ghr_b"}
	if ok, err := s.SetAccountGrant(ctx, "octo", "ghr_a", next); err != nil || !ok {
		t.Fatalf("SetAccountGrant = %v, %v; want it stored", ok, err)
	}
	_, err := s.AccountGrant(ctx, "octo")
	wantCode(t, err, core.NotFound)
	if _, err := s.ReactivateUser(ctx, userID("octo")); err != nil {
		t.Fatal(err)
	}
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g != next {
		t.Fatalf("AccountGrant reactivated = %+v, %v", g, err)
	}
}

// TestAccountUser: the id of the account kept under a login in any case, 0 without one.
func TestAccountUser(t *testing.T) {
	ctx := context.Background()
	s, _ := openAuth(t)
	cookie := signIn(t, s, "Octo", "tok")
	want := func(login string, id int64) {
		t.Helper()
		if got, err := s.AccountUser(ctx, login); err != nil || got != id {
			t.Fatalf("AccountUser(%q) = %d, %v; want %d", login, got, err, id)
		}
	}
	want("octo", userID("Octo"))
	want("nobody", 0)
	if _, err := s.db.Exec("UPDATE github_accounts SET user_id = NULL"); err != nil {
		t.Fatal(err)
	}
	want("octo", 0)
	if err := s.SignOut(ctx, cookie, true); err != nil {
		t.Fatal(err)
	}
	want("octo", 0)
}

func TestAdminPins(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	want := func(pins map[string]int64) {
		t.Helper()
		if got, err := s.AdminPins(ctx); err != nil || !maps.Equal(got, pins) {
			t.Fatalf("AdminPins = %v, %v; want %v", got, err, pins)
		}
	}
	want(map[string]int64{})
	for login, id := range map[string]int64{"Octo": 7, "other": 8} {
		if err := s.SetAdminPin(ctx, login, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetAdminPin(ctx, "octo", 9); err != nil {
		t.Fatal(err)
	}
	want(map[string]int64{"octo": 9, "other": 8})
	for range 2 {
		if err := s.DropAdminPin(ctx, "OTHER"); err != nil {
			t.Fatal(err)
		}
	}
	want(map[string]int64{"octo": 9})
	wantCode(t, s.SetAdminPin(ctx, " ", 7), core.Invalid)
	wantCode(t, s.SetAdminPin(ctx, "octo", 0), core.Invalid)
}

// TestMigrationUsers runs migration 40 up, down and up again: the users come from the accounts with
// an id and from the agent tokens of forgotten ones, with no sign-in times.
func TestMigrationUsers(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t, goalsMigration(postgresDialect{}))
	if _, err := p.UpTo(ctx, 39); err != nil {
		t.Fatal(err)
	}
	blob := map[string]string{"sqlite": "x'00'", "postgres": `'\x00'`}[backend]
	account := func(login, id string) string {
		return "INSERT INTO github_accounts (login, user_id, name, avatar_url, token_ct, token_salt, token_nonce, updated_at) VALUES ('" +
			login + "', " + id + ", '', '', " + blob + ", " + blob + ", " + blob + ", 'x')"
	}
	token := func(id, login, hash string) string {
		return "INSERT INTO agent_tokens (workspace_id, user_id, login, name, token_hash, access, all_repos, created_at, expires_at) VALUES (1, " +
			id + ", '" + login + "', 'ci', '" + hash + "', 'read', TRUE, 'a', 'b')"
	}
	for _, q := range []string{
		account("owner", "1"), account("plain", "2"), account("legacy", "NULL"),
		"INSERT INTO sessions (id_hash, login, created_at, expires_at, owner_email) VALUES ('a', 'owner', '1', 'x', 'old@example.com'), " +
			"('b', 'owner', '2', 'x', 'new@example.com'), ('c', 'plain', '3', 'x', ''), ('d', 'owner', '4', 'x', '')",
		token("2", "stale", "h1"), token("3", "before", "h2"), token("3", "forgotten", "h3"),
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	want := []string{"[1 owner <nil> <nil> new@example.com <nil> <nil>]", "[2 plain <nil> <nil>  <nil> <nil>]", "[3 forgotten <nil> <nil>  <nil> <nil>]"}
	for range 2 {
		if _, err := p.UpTo(ctx, 40); err != nil {
			t.Fatalf("up: %v", err)
		}
		got := dumpRows(t, db, "SELECT user_id, login, first_sign_in_at, last_sign_in_at, owner_email, deactivated_at, deactivated_by FROM users ORDER BY user_id")
		if !slices.Equal(got, want) {
			t.Fatalf("users = %q, want %q", got, want)
		}
		if _, err := p.DownTo(ctx, 39); err != nil {
			t.Fatalf("down: %v", err)
		}
		for _, table := range []string{"users", "admin_pins"} {
			if _, err := db.Exec("SELECT * FROM " + table); err == nil {
				t.Fatalf("%s survived the down migration", table)
			}
		}
	}
}
