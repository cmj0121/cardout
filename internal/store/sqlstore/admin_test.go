package sqlstore

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// names returns what each item of an admin list is called, in order.
func names[T any](items []T, name func(T) string) []string {
	out := []string{}
	for _, v := range items {
		out = append(out, name(v))
	}
	return out
}

func loginOf(u core.User) string { return u.Login }

// TestAdminUsers: the list holds everyone who signed in, also once their account is forgotten, and
// the accounts from before user ids with id 0; it counts live sessions and tokens, and is
// searched, filtered and paged with the total of what the filters keep.
func TestAdminUsers(t *testing.T) {
	s, clock := openAuth(t)
	ctx := context.Background()
	signIn(t, s, "stale", "tok")
	clock.advance(2 * time.Hour) // stale's session has ended
	signIn(t, s, "octo_cat", "tok")
	signIn(t, s, "octo_cat", "tok")
	signIn(t, s, "OctoXcat", "tok")
	signIn(t, s, "blocked", "tok")
	if err := s.SignOut(ctx, signIn(t, s, "forgot", "tok"), true); err != nil {
		t.Fatal(err)
	}
	signIn(t, s, "ancient", "tok")
	for _, q := range []string{"UPDATE github_accounts SET user_id = NULL WHERE login = 'ancient'", "DELETE FROM users WHERE login = 'ancient'"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EnsureOwner(ctx, core.DefaultWorkspace, userID("blocked"), "blocked"); err != nil {
		t.Fatal(err)
	}
	newToken(t, s, core.NewAgentToken{UserID: userID("blocked"), Name: "ci", Access: core.AccessRead, AllRepos: true})
	if _, err := s.DeactivateUser(ctx, userID("blocked")); err != nil {
		t.Fatal(err)
	}

	everyone := []string{"ancient", "blocked", "forgot", "octo_cat", "OctoXcat", "stale"}
	for _, tc := range []struct {
		name  string
		q     core.AdminQuery
		want  []string
		total int
	}{
		{"everyone", core.AdminQuery{}, everyone, 6},
		{"a page", core.AdminQuery{Limit: 2, Offset: 1}, everyone[1:3], 6},
		{"past the end", core.AdminQuery{Offset: 9}, []string{}, 6},
		{"deactivated", core.AdminQuery{State: core.UserDeactivated}, []string{"blocked"}, 1},
		{"active", core.AdminQuery{State: core.UserActive, Limit: 1}, []string{"ancient"}, 5},
		{"any case", core.AdminQuery{Search: "OCTO"}, []string{"octo_cat", "OctoXcat"}, 2},
		{"_ is itself", core.AdminQuery{Search: "octo_"}, []string{"octo_cat"}, 1},
		{"% is itself", core.AdminQuery{Search: "%"}, []string{}, 0},
		{`\ is itself`, core.AdminQuery{Search: `\`}, []string{}, 0},
		{"by name", core.AdminQuery{Search: "name stale"}, []string{"stale"}, 1},
		{"search and state", core.AdminQuery{Search: "c", State: core.UserDeactivated}, []string{"blocked"}, 1},
	} {
		users, total, err := s.AdminUsers(ctx, tc.q)
		if got := names(users, loginOf); err != nil || total != tc.total || !slices.Equal(got, tc.want) {
			t.Errorf("%s: users = %v of %d, %v; want %v of %d", tc.name, got, total, err, tc.want, tc.total)
		}
	}

	users, _, err := s.AdminUsers(ctx, core.AdminQuery{})
	if err != nil {
		t.Fatal(err)
	}
	at := map[string]core.User{}
	for _, u := range users {
		at[u.Login] = u
	}
	if u := at["ancient"]; u.UserID != 0 || u.Name != "Name ancient" || u.FirstSignInAt != nil || u.Sessions != 1 {
		t.Errorf("account without an id = %+v", u)
	}
	if u := at["octo_cat"]; u.UserID != userID("octo_cat") || u.Sessions != 2 || u.AgentTokens != 0 || u.LastSignInAt == nil {
		t.Errorf("octo_cat = %+v", u)
	}
	if u := at["blocked"]; u.DeactivatedAt == nil || u.Sessions != 0 || u.AgentTokens != 1 {
		t.Errorf("deactivated user = %+v", u)
	}
	if u := at["forgot"]; u.UserID != userID("forgot") || u.Name != "" {
		t.Errorf("forgotten account = %+v", u)
	}
	if u := at["stale"]; u.Sessions != 0 {
		t.Errorf("user with an ended session = %+v", u)
	}
	// no id of 0 reaches an account without one
	_, err = s.AdminUser(ctx, 0)
	wantCode(t, err, core.NotFound)
	_, err = s.DeactivateUser(ctx, 0)
	wantCode(t, err, core.NotFound)
}

// TestAdminUser: the detail names the repositories that read with the user's sign-in, before and
// after it is deactivated, and the workspaces, telling the ones no other active owner has.
func TestAdminUser(t *testing.T) {
	s, _ := openAuth(t)
	s.single = false
	ctx := context.Background()
	octo, hub := userID("octo"), userID("hub")
	signIn(t, s, "octo", "tok")
	signIn(t, s, "hub", "tok")
	acme, beta := addWorkspace(t, s, "acme"), addWorkspace(t, s, "beta")
	for _, m := range []struct {
		workspace int64
		core.Member
	}{
		{core.DefaultWorkspace, core.Member{UserID: hub, Login: "hub", Role: core.RoleOwner}},
		{core.DefaultWorkspace, core.Member{UserID: octo, Login: "octo", Role: core.RoleViewer}},
		{acme, core.Member{UserID: octo, Login: "octo", Role: core.RoleOwner}},
		{beta, core.Member{UserID: octo, Login: "octo", Role: core.RoleOwner}},
		{beta, core.Member{UserID: hub, Login: "hub", Role: core.RoleOwner}},
	} {
		if _, err := s.AddMember(ctx, m.workspace, core.RoleOwner, m.Member); err != nil {
			t.Fatal(err)
		}
	}
	add := func(workspace int64, name string, token, login *string) core.Repo {
		t.Helper()
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/" + name, Workspace: workspace, Token: token, TokenLogin: login})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	inDefault, inAcme := add(0, "a", nil, new("octo")), add(acme, "b", nil, new("octo"))
	add(0, "own", new("ghp_own"), nil)
	add(0, "hubs", nil, new("hub"))
	add(0, "none", nil, nil)

	read := func(user int64) core.UserDetail {
		t.Helper()
		u, err := s.AdminUser(store.InWorkspace(ctx, beta), user)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	borrowing := []core.BorrowingRepo{{Hash: inDefault.Hash, Name: inDefault.Name, Workspace: "default"}, {Hash: inAcme.Hash, Name: inAcme.Name, Workspace: "acme"}}
	// an owner row without a user id is held by nobody: octo is still acme's sole owner
	if _, err := s.db.Exec(s.q("INSERT INTO members (workspace_id, login, role) VALUES (?, 'ghost', 'owner')"), acme); err != nil {
		t.Fatal(err)
	}
	u := read(octo)
	if u.UserID != octo || u.Sessions != 1 || !slices.Equal(u.Borrowing, borrowing) {
		t.Fatalf("octo = %+v", u)
	}
	if want := []core.UserWorkspace{
		{Slug: "acme", Name: "acme", Role: core.RoleOwner, SoleOwner: true},
		{Slug: "beta", Name: "beta", Role: core.RoleOwner},
		{Slug: "default", Name: "default", Role: core.RoleViewer},
	}; !slices.EqualFunc(u.Workspaces, want, func(a, b core.UserWorkspace) bool {
		return a.Slug == b.Slug && a.Role == b.Role && a.SoleOwner == b.SoleOwner && a.Name != ""
	}) {
		t.Fatalf("octo's workspaces = %+v, want %+v", u.Workspaces, want)
	}
	if _, err := s.db.Exec(s.q("DELETE FROM members WHERE workspace_id = ? AND user_id IS NULL"), acme); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DeactivateUser(ctx, octo); err != nil {
		t.Fatal(err)
	}
	if u := read(octo); !slices.Equal(u.Borrowing, borrowing) {
		t.Fatalf("borrowing once deactivated = %+v, want the same", u.Borrowing)
	}
	// with octo deactivated hub is the last active owner of beta too
	for _, w := range read(hub).Workspaces {
		if !w.SoleOwner {
			t.Errorf("hub is not the sole owner of %s", w.Slug)
		}
	}
	// a repository of a workspace the account left no longer reads with its sign-in
	if _, err := s.db.Exec(s.q("DELETE FROM members WHERE workspace_id = ? AND user_id = ?"), acme, octo); err != nil {
		t.Fatal(err)
	}
	if u := read(octo); !slices.Equal(u.Borrowing, borrowing[:1]) || len(u.Workspaces) != 2 {
		t.Fatalf("octo out of acme = %+v", u)
	}
	_, err := s.AdminUser(ctx, 999)
	wantCode(t, err, core.NotFound)
}

// TestAdminRepos: the list holds every workspace's repositories, whatever ctx is scoped to, and
// tells where each one's token comes from; nothing of its token, its login or its rules is in it.
func TestAdminRepos(t *testing.T) {
	s, _ := openAuth(t)
	s.single = false
	ctx := context.Background()
	signIn(t, s, "octo", "gho_secret")
	acme := addWorkspace(t, s, "acme")
	own, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/alpha_one", Token: new("ghp_secret")})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/beta", TokenLogin: new("octo")})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/gamma", Workspace: acme})
	if err != nil {
		t.Fatal(err)
	}
	legacyRepo(t, s, repoA)
	if _, _, err := s.SyncRules(ctx, own.Hash, []byte("version: 1\nverify:\n  - the rules text\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, own.Hash, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, linked.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "not found"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeactivateUser(ctx, userID("octo")); err != nil {
		t.Fatal(err)
	}
	// rules the store cannot parse any more keep no repository out of the list
	if _, err := s.db.Exec(s.q("UPDATE repo_rules SET rules = '{not json' WHERE repo = ?"), own.Hash); err != nil {
		t.Fatal(err)
	}

	hashes := func(r core.AdminRepo) string { return r.Hash }
	for _, tc := range []struct {
		name  string
		q     core.AdminQuery
		want  []string
		total int
	}{
		{"every workspace", core.AdminQuery{}, []string{repoA, own.Hash, linked.Hash, other.Hash}, 4},
		{"a page", core.AdminQuery{Limit: 1, Offset: 1}, []string{own.Hash}, 4},
		{"by URL", core.AdminQuery{Search: "GITHUB.com/o/B"}, []string{linked.Hash}, 1},
		{"_ is itself", core.AdminQuery{Search: "a_o"}, []string{own.Hash}, 1},
		{"default", core.AdminQuery{Workspace: "default", Search: "o/"}, []string{own.Hash, linked.Hash}, 2},
		{"acme", core.AdminQuery{Workspace: "acme"}, []string{other.Hash}, 1},
		{"no such workspace", core.AdminQuery{Workspace: "nowhere"}, []string{}, 0},
		{"unreadable", core.AdminQuery{Status: core.ReadUnreadable}, []string{linked.Hash}, 1},
		{"unread", core.AdminQuery{Status: core.ReadUnknown}, []string{other.Hash}, 1},
		{"by hash", core.AdminQuery{Repo: linked.Hash}, []string{linked.Hash}, 1},
		{"by hash, elsewhere", core.AdminQuery{Repo: linked.Hash, Workspace: "acme"}, []string{}, 0},
		{"without a URL", core.AdminQuery{Status: core.ReadNoURL}, []string{repoA}, 1},
	} {
		repos, total, err := s.AdminRepos(store.InWorkspace(ctx, acme), tc.q)
		if got := names(repos, hashes); err != nil || total != tc.total || !slices.Equal(got, tc.want) {
			t.Errorf("%s: repos = %v of %d, %v; want %v of %d", tc.name, got, total, err, tc.want, tc.total)
		}
	}

	repos, _, err := s.AdminRepos(ctx, core.AdminQuery{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(repos)
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"secret", "the rules text", "octo"} {
		if strings.Contains(string(raw), kept) {
			t.Errorf("the list holds %q: %s", kept, raw)
		}
	}
	if r := repos[1]; r.Workspace != "default" || r.TokenSource != core.TokenFromRepo || r.ReadStatus != core.ReadOK || r.LastCheckAt == nil {
		t.Errorf("repository with its own token = %+v", r)
	}
	if r := repos[2]; r.TokenSource != core.TokenNone || !r.LinkDeactivated || core.Deref(r.LastReadError) != "not found" {
		t.Errorf("repository linked to a deactivated account = %+v", r)
	}
	if r := repos[3]; r.Workspace != "acme" || r.TokenSource != core.TokenNone || r.LinkDeactivated {
		t.Errorf("acme's repository = %+v", r)
	}
}

// TestAdminWorkspaces: each workspace comes with the plan, usage and state WorkspacePlan answers,
// and its owners.
func TestAdminWorkspaces(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	acme, def, _ := twoWorkspaces(t, s)
	newFreeWorkspace(t, s, "beta")
	for _, m := range []core.Member{{UserID: 7, Login: "zed", Role: core.RoleOwner}, {UserID: 8, Login: "amy", Role: core.RoleOwner}, {UserID: 9, Login: "bob", Role: core.RoleAdmin}} {
		if _, err := s.AddMember(ctx, acme, core.RoleOwner, m); err != nil {
			t.Fatal(err)
		}
	}
	mustCreate(t, s, core.NewCard{Repo: def, Type: "task", Subject: "more"})
	// a plan that is not defined, and a workspace in its grace period
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET name = 'Acme 100%', plan = 'gone', state = 'grace', grace_until = '2027-01-01T00:00:00.000Z' WHERE id = ?"), acme); err != nil {
		t.Fatal(err)
	}

	list, total, err := s.AdminWorkspaces(store.InWorkspace(ctx, acme), core.AdminQuery{})
	slug := func(w core.AdminWorkspace) string { return w.Workspace }
	if err != nil || total != 3 || !slices.Equal(names(list, slug), []string{"acme", "beta", "default"}) {
		t.Fatalf("workspaces = %+v of %d, %v", list, total, err)
	}
	for _, w := range list {
		id, err := s.WorkspaceID(ctx, w.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		want, err := s.WorkspacePlan(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(w.WorkspacePlan)
		if raw, _ := json.Marshal(want); string(got) != string(raw) {
			t.Errorf("%s = %s, want %s", w.Workspace, got, raw)
		}
	}
	if w := list[0]; w.Name != "Acme 100%" || w.CreatedAt == "" || !slices.Equal(w.Owners, []string{"amy", "zed"}) {
		t.Errorf("acme = %+v", w)
	}
	if w := list[2]; w.Owners == nil || len(w.Owners) != 0 {
		t.Errorf("default's owners = %v, want an empty list", w.Owners)
	}
	for search, want := range map[string][]string{"ACME": {"acme"}, "100%": {"acme"}, "e%a": {}, "a": {"acme", "beta", "default"}} {
		list, total, err := s.AdminWorkspaces(ctx, core.AdminQuery{Search: search})
		if got := names(list, slug); err != nil || total != len(want) || !slices.Equal(got, want) {
			t.Errorf("search %q = %v of %d, %v; want %v", search, got, total, err, want)
		}
	}
	if list, total, err := s.AdminWorkspaces(ctx, core.AdminQuery{Limit: 1, Offset: 1}); err != nil || total != 3 || len(list) != 1 || !slices.Equal(list[0].Owners, []string{"owner"}) {
		t.Errorf("second page = %+v of %d, %v", list, total, err)
	}
}

func TestListPlans(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	newFreeWorkspace(t, s, "acme")
	if _, err := s.SetPlan(ctx, core.Plan{Name: "pro", MaxRepos: intp(10)}); err != nil {
		t.Fatal(err)
	}
	plans, err := s.ListPlans(store.InWorkspace(ctx, core.DefaultWorkspace))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(plans)
	if want := `[{"name":"free","maxRepos":3,"maxMembers":1,"maxCards":1000,"builtin":true,"workspaces":1},` +
		`{"name":"pro","maxRepos":10,"maxMembers":null,"maxCards":null,"builtin":false,"workspaces":0},` +
		`{"name":"unlimited","maxRepos":null,"maxMembers":null,"maxCards":null,"builtin":true,"workspaces":1}]`; err != nil || string(raw) != want {
		t.Fatalf("plans = %s, %v\nwant %s", raw, err, want)
	}
}

func TestAdminOverview(t *testing.T) {
	s, clock := openAuth(t)
	s.single = false
	ctx := context.Background()
	acme, def, _ := twoWorkspaces(t, s)
	signIn(t, s, "stale", "tok")
	clock.advance(2 * time.Hour)
	signIn(t, s, "octo", "tok")
	signIn(t, s, "blocked", "tok")
	if err := s.EnsureOwner(ctx, core.DefaultWorkspace, userID("octo"), "octo"); err != nil {
		t.Fatal(err)
	}
	newToken(t, s, core.NewAgentToken{UserID: userID("octo"), Name: "ci", Access: core.AccessRead, AllRepos: true})
	if _, err := s.DeactivateUser(ctx, userID("blocked")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, def, core.RepoRead{Status: core.ReadUnreadable}); err != nil {
		t.Fatal(err)
	}
	addWorkspace(t, s, "late")
	for slug, state := range map[string]string{"acme": core.StateGrace, "late": core.StateReadOnly} {
		if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE slug = ?"), state, slug); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.AdminOverview(store.InWorkspace(ctx, acme))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(out)
	if want := `{"users":{"total":3,"deactivated":1},"workspaces":{"total":3,"grace":1,"readOnly":1},"repos":{"total":2,"unreadable":1},` +
		`"pendingRepos":0,"cards":2,"sessions":1,"agentTokens":1}`; err != nil || string(raw) != want {
		t.Fatalf("overview = %s, %v\nwant %s", raw, err, want)
	}
}
