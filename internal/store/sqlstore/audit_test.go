package sqlstore

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
)

// TestAuditRecordsEveryChange: each change to a workspace's members, roles, grants, agent tokens,
// installation, plan, data key, rules and repositories writes one row with its actor, action and
// time, and no row ever holds a token's value.
func TestAuditRecordsEveryChange(t *testing.T) {
	s := shared(t, WithSecret(testBox(t, masterNew)))
	alice := core.Actor{Kind: "human", Name: "alice"}
	ctx := store.AuditAs(context.Background(), alice)

	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, err := s.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	admin := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "octocat"})
	if _, err := s.SetPlan(admin, core.Plan{Name: "pro", MaxRepos: new(10)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignPlan(admin, "acme", "pro"); err != nil {
		t.Fatal(err)
	}
	repo, err := s.CreateRepo(store.InWorkspace(ctx, acme), core.NewRepo{URL: "https://github.com/acme/app", Token: new("ghp_repo_secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(ctx, acme, core.RoleOwner, core.Member{UserID: 102, Login: "bob", Role: core.RoleMember}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMemberRole(ctx, acme, core.RoleOwner, 102, core.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	g := core.Grant{SubjectKind: core.GrantMember, Subject: "102", Repo: repo.Hash, Access: core.AccessRead}
	if _, err := s.SetGrant(ctx, acme, g); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveGrant(ctx, acme, core.GrantMember, "102", repo.Hash); err != nil {
		t.Fatal(err)
	}
	first, v1, err := s.CreateAgentToken(ctx, acme, core.NewAgentToken{UserID: 102, Name: "ci", Access: core.AccessWrite, AllRepos: true, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	_, v2, err := s.CreateAgentToken(ctx, acme, core.NewAgentToken{UserID: 102, Name: "mcp", Access: core.AccessRead, Repos: []string{repo.Hash}, TTL: time.Hour, Via: "oauth"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAgentToken(ctx, acme, 102, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, acme, core.RoleOwner, 102); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureOwner(ctx, acme, 103, "carol"); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureOwner(ctx, acme, 103, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkInstallation(ctx, acme, core.Installation{ID: 7, Account: "acme"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkInstallation(ctx, acme, core.Installation{ID: 8, Account: "acme"}); err != nil {
		t.Fatal(err)
	}
	agent := core.Actor{Kind: "agent", Name: "claude-1"}
	scoped := store.ByTokenOf(store.InWorkspace(context.Background(), acme), "alice")
	public := []byte("version: 1\nseo:\n  visibility: public\n")
	for range 2 { // the second sync changes nothing and writes no row
		if _, _, err := s.SyncRules(scoped, repo.Hash, public, core.SourceRemote, agent); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteRepo(store.InWorkspace(ctx, acme), repo.Hash, alice); err != nil {
		t.Fatal(err)
	}

	got := auditOf(t, s, acme)
	want := []string{
		core.AuditDataKeyCreate, core.AuditWorkspaceCreate, core.AuditPlanAssign, core.AuditRepoCreate,
		core.AuditMemberAdd, core.AuditMemberRole, core.AuditGrantSet, core.AuditGrantRemove,
		core.AuditTokenCreate, core.AuditTokenCreate, core.AuditTokenRevoke, core.AuditMemberRemove, core.AuditTokenRevoke,
		core.AuditMemberAdd, core.AuditInstallationLink, core.AuditInstallationLink,
		core.AuditRulesChange, core.AuditRepoVisibility, core.AuditRepoDelete,
	}
	if !slices.Equal(actions(got), want) {
		t.Fatalf("actions = %q\nwant %q", actions(got), want)
	}
	for _, e := range got {
		raw := string(e.Detail)
		for _, secret := range []string{v1, v2, "ghp_repo_secret"} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s detail holds a token value: %s", e.Action, raw)
			}
		}
		if e.At == "" || e.Seq == 0 || e.Actor.Kind == "" || e.Actor.Name == "" {
			t.Fatalf("row without its seq, time or actor: %+v", e)
		}
	}
	byAction := func(action string, n int) core.AuditEntry {
		t.Helper()
		for _, e := range got {
			if e.Action == action {
				if n == 0 {
					return e
				}
				n--
			}
		}
		t.Fatalf("no %s #%d", action, n)
		return core.AuditEntry{}
	}
	if e := byAction(core.AuditDataKeyCreate, 0); e.Actor != alice {
		t.Errorf("data key actor = %+v", e.Actor)
	}
	if d := detail(t, byAction(core.AuditMemberRole, 0)); d["from"] != core.RoleMember || d["role"] != core.RoleAdmin || d["login"] != "bob" {
		t.Errorf("member.role = %v", d)
	}
	if d := detail(t, byAction(core.AuditTokenCreate, 1)); d["via"] != "oauth" || d["name"] != "mcp" || d["login"] != "bob" {
		t.Errorf("token.create = %v", d)
	}
	if d := detail(t, byAction(core.AuditTokenRevoke, 1)); d["reason"] != "member removed" || d["name"] != "mcp" {
		t.Errorf("token.revoke on removal = %v", d)
	}
	if d := detail(t, byAction(core.AuditMemberAdd, 1)); d["login"] != "carol" || d["role"] != core.RoleOwner {
		t.Errorf("EnsureOwner's member.add = %v", d)
	}
	if d := detail(t, byAction(core.AuditInstallationLink, 1)); d["installationId"] != float64(8) || d["replaced"].(map[string]any)["installationId"] != float64(7) {
		t.Errorf("installation.link = %v", d)
	}
	if e := byAction(core.AuditPlanAssign, 0); e.Actor.Name != "octocat" || detail(t, e)["from"] != core.PlanFree || detail(t, e)["to"] != "pro" {
		t.Errorf("plan.assign = %+v", e)
	}
	rules := byAction(core.AuditRulesChange, 0)
	if rules.Actor != (core.Actor{Kind: "agent", Name: "claude-1", Member: "alice"}) || detail(t, rules)["source"] != core.SourceRemote {
		t.Errorf("rules.change = %+v %s", rules.Actor, rules.Detail)
	}
	if d := detail(t, byAction(core.AuditRepoVisibility, 0)); d["from"] != "private" || d["to"] != "public" {
		t.Errorf("repo.visibility = %v", d)
	}

	server := auditOf(t, s, 0)
	if !slices.Equal(actions(server), []string{core.AuditPlanSet, core.AuditPlanAssign}) || server[0].Actor.Name != "octocat" ||
		string(server[1].Detail) != string(byAction(core.AuditPlanAssign, 0).Detail) || server[1].Actor.Name != "octocat" {
		t.Fatalf("server-wide rows = %+v", server)
	}
}

// TestAuditDataKeyRotation: rewrapping the data keys at start under a rotated secret is
// audited, as the server.
func TestAuditDataKeyRotation(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/private", Token: new("ghp_repo")}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	rotating, err := secret.New(masterNew, masterOld)
	if err != nil {
		t.Fatal(err)
	}
	s = openConfig(t, cfg, WithSecret(rotating))
	if _, err := s.UpgradeKeys(ctx); err != nil {
		t.Fatal(err)
	}
	got := auditOf(t, s, core.DefaultWorkspace)
	last := got[len(got)-1]
	if last.Action != core.AuditDataKeyRewrap || last.Actor != store.SystemActor {
		t.Fatalf("audit = %+v", got)
	}
}

// TestAuditAppendOnly: the store's own connection cannot change or remove an audit row; only
// deleting its workspace removes it, and the server-wide rows stay.
func TestAuditAppendOnly(t *testing.T) {
	s := shared(t)
	ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "alice"})
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, err := s.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPlan(ctx, core.Plan{Name: "pro"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: 104, Login: "dave", Role: core.RoleViewer}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE audit_log SET actor = 'mallory'",
		"UPDATE audit_log SET detail = '{}' WHERE workspace_id = " + strconv.FormatInt(acme, 10),
		"DELETE FROM audit_log WHERE workspace_id = " + strconv.FormatInt(acme, 10),
		"DELETE FROM audit_log WHERE workspace_id IS NULL",
		"DELETE FROM audit_log",
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("%s: went through", q)
		}
	}
	if backend == "postgres" {
		if _, err := s.db.Exec("TRUNCATE audit_log"); err == nil {
			t.Error("TRUNCATE went through")
		}
	}
	if len(auditOf(t, s, acme)) == 0 {
		t.Fatal("acme's rows are gone")
	}

	if err := s.DeleteWorkspace(ctx, "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow(s.q("SELECT COUNT(*) FROM audit_log WHERE workspace_id = ?"), acme).Scan(&left); err != nil || left != 0 {
		t.Fatalf("acme rows left = %d, %v", left, err)
	}
	server := auditOf(t, s, 0)
	if !slices.Equal(actions(server), []string{core.AuditPlanSet, core.AuditWorkspaceDelete}) {
		t.Fatalf("server-wide rows = %q", actions(server))
	}
	if d := detail(t, server[1]); d["slug"] != "acme" || server[1].Actor.Name != "alice" {
		t.Fatalf("workspace.delete = %+v", server[1])
	}
	if got := actions(auditOf(t, s, core.DefaultWorkspace)); !slices.Equal(got, []string{core.AuditMemberAdd}) {
		t.Fatalf("default workspace rows = %q", got)
	}
}

// TestListAuditPages: pages run newest first without overlap, limit is capped, and a ctx scoped
// to another workspace sees none of its rows.
func TestListAuditPages(t *testing.T) {
	s := shared(t)
	ctx := context.Background()
	for i := range 5 {
		if _, err := s.AddMember(ctx, core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: int64(200 + i), Login: "m" + strconv.Itoa(i), Role: core.RoleViewer}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.ListAudit(ctx, core.DefaultWorkspace, 0, 3)
	if err != nil || len(page.Entries) != 3 || page.Next == nil || page.Entries[0].Seq <= page.Entries[2].Seq {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if page.Entries[0].Actor != store.SystemActor {
		t.Fatalf("a change without AuditAs = %+v", page.Entries[0].Actor)
	}
	rest, err := s.ListAudit(ctx, core.DefaultWorkspace, *page.Next, 3)
	if err != nil || len(rest.Entries) != 2 || rest.Next != nil || rest.Entries[0].Seq >= page.Entries[2].Seq {
		t.Fatalf("second page = %+v, %v", rest, err)
	}
	if all, err := s.ListAudit(ctx, core.DefaultWorkspace, 0, core.MaxAuditPage+50); err != nil || len(all.Entries) != 5 {
		t.Fatalf("capped page = %+v, %v", all, err)
	}
	other := addWorkspace(t, s, "other")
	if page, err := s.ListAudit(store.InWorkspace(ctx, other), core.DefaultWorkspace, 0, 0); err != nil || len(page.Entries) != 0 {
		t.Fatalf("another workspace's scope = %+v, %v", page, err)
	}
}

// TestRecordAudit: a row RecordAudit writes is server-wide, under the ctx's actor, with its detail.
func TestRecordAudit(t *testing.T) {
	s := shared(t)
	ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "octocat"})
	if err := s.RecordAudit(ctx, core.AuditAlertsTest, map[string]any{"results": []map[string]any{{"channel": "slack", "ok": true}}}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListAudit(ctx, 0, 0, 0)
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("server rows = %+v, %v", page, err)
	}
	row := page.Entries[0]
	if row.Action != core.AuditAlertsTest || row.Actor.Name != "octocat" || string(row.Detail) != `{"results":[{"channel":"slack","ok":true}]}` {
		t.Fatalf("row = %+v %s", row, row.Detail)
	}
	if err := s.RecordAudit(ctx, "x", func() {}); err == nil {
		t.Fatal("a detail that is not JSON was written")
	}
}

// TestAuditWorkspaceState: a workspace moved over or back within its plan is audited with the
// change that moved it.
func TestAuditWorkspaceState(t *testing.T) {
	s := shared(t, WithGraceDays(0))
	alice := core.Actor{Kind: "human", Name: "alice"}
	ctx := store.AuditAs(context.Background(), alice)
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, err := s.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := s.CreateRepo(store.InWorkspace(ctx, acme), core.NewRepo{URL: "https://github.com/acme/app"})
	if err != nil {
		t.Fatal(err)
	}
	admin := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "octocat"})
	if _, err := s.SetPlan(admin, core.Plan{Name: "none", MaxRepos: new(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignPlan(admin, "acme", "none"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRepo(store.InWorkspace(ctx, acme), repo.Hash, alice); err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, e := range auditOf(t, s, acme) {
		if e.Action == core.AuditWorkspaceState {
			d := detail(t, e)
			states = append(states, e.Actor.Name+" "+d["from"].(string)+">"+d["to"].(string))
		}
	}
	if want := []string{"octocat ok>read_only", "alice read_only>ok"}; !slices.Equal(states, want) {
		t.Fatalf("state rows = %q, want %q", states, want)
	}
}

// TestAuditRepoUpdate: each change to a repository's settings writes a repo.update row naming
// the fields it changed, never their values; a change that changes nothing writes none.
func TestAuditRepoUpdate(t *testing.T) {
	s := openStore(t, WithSecret(testBox(t, masterNew)))
	alice := core.Actor{Kind: "human", Name: "alice"}
	ctx := store.AuditAs(context.Background(), alice)
	legacyRepo(t, s, repoA)
	const secretTok = "ghp_auditSecretValue"
	for _, p := range []core.RepoPatch{
		{SetURL: true, URL: "https://github.com/cmj/audited", SetName: true, Name: "Hidden Name"},
		{SetName: true, Name: "Hidden Name"},
		{SetToken: true, Token: new(secretTok)},
		{SetToken: true, Token: new(secretTok + "2")},
		{SetToken: true},
		{SetToken: true},
	} {
		if _, err := s.UpdateRepo(ctx, repoA, p); err != nil {
			t.Fatalf("UpdateRepo(%+v) = %v", p, err)
		}
	}
	var got []string
	for _, e := range auditOf(t, s, core.DefaultWorkspace) {
		if e.Action != core.AuditRepoUpdate {
			continue
		}
		if e.Actor != alice || strings.Contains(string(e.Detail), secretTok) || strings.Contains(string(e.Detail), "Hidden") ||
			strings.Contains(string(e.Detail), "github.com") {
			t.Fatalf("repo.update row = %+v, %s", e, e.Detail)
		}
		d := detail(t, e)
		if d["repo"] != repoA {
			t.Fatalf("repo.update detail = %s", e.Detail)
		}
		var fields []string
		for _, f := range d["changed"].([]any) {
			fields = append(fields, f.(string))
		}
		got = append(got, strings.Join(fields, ","))
	}
	if want := []string{"url,name", "token", "token", "token"}; !slices.Equal(got, want) {
		t.Fatalf("repo.update rows = %q, want %q", got, want)
	}
}
