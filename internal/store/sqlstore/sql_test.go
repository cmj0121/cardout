package sqlstore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestSchemaVersion(t *testing.T) {
	s := open(t)
	v, err := s.SchemaVersion(context.Background())
	if err != nil || v < 1 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
}

func TestReady(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.Ready(ctx); err != nil {
		t.Fatalf("Ready = %v, want nil", err)
	}
	want, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, true)"); err != nil {
		t.Fatal(err)
	}
	err = s.Ready(ctx)
	if err == nil || !strings.Contains(err.Error(), "9999") || !strings.Contains(err.Error(), fmt.Sprint(want)) {
		t.Fatalf("Ready after schema drift = %v, want an error naming 9999 and %d", err, want)
	}
	s.Close()
	if err := s.Ready(ctx); err == nil {
		t.Fatal("Ready on a closed store = nil, want an error")
	}
}

// Every store method reports the failure of a database that went away, and none panics.
func TestClosedStoreFails(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	const ws = core.DefaultWorkspace
	calls := map[string]func() error{
		"ListRepos":    func() error { _, err := s.ListRepos(ctx); return err },
		"PublicRepos":  func() error { _, err := s.PublicRepos(ctx); return err },
		"PublicRepo":   func() error { _, err := s.PublicRepo(ctx, repoA); return err },
		"CreateRepo":   func() error { _, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/new"}); return err },
		"UpdateRepo":   func() error { _, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: "n"}); return err },
		"DeleteRepo":   func() error { return s.DeleteRepo(ctx, repoA, human) },
		"RepoToken":    func() error { _, err := s.RepoToken(ctx, repoA); return err },
		"SetRepoRead":  func() error { return s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}) },
		"ListReadable": func() error { _, err := s.ListReadable(ctx); return err },
		"ListCards":    func() error { _, err := s.ListCards(ctx, core.CardFilter{Repo: repoA}); return err },
		"ListCardsPage": func() error {
			_, err := s.ListCardsPage(ctx, core.CardFilter{Repo: repoA}, 2, "")
			return err
		},
		"Counts":     func() error { _, err := s.Counts(ctx, repoA); return err },
		"Overview":   func() error { _, err := s.Overview(ctx); return err },
		"GetCard":    func() error { _, err := s.GetCard(ctx, ka(3)); return err },
		"ResolveKey": func() error { _, err := s.ResolveKey(ctx, "CO-3", ""); return err },
		"Ancestors":  func() error { _, err := s.Ancestors(ctx, ka(3)); return err },
		"Tree":       func() error { _, err := s.Tree(ctx, ka(1)); return err },
		"CreateCard": func() error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "x"}, human)
			return err
		},
		"PreviewEdit": func() error {
			_, err := s.PreviewEdit(ctx, ka(3), core.TextPatch{Subject: new("y")})
			return err
		},
		"UpdateCard":    func() error { _, err := s.UpdateCard(ctx, ka(3), core.CardPatch{Subject: new("y")}, human); return err },
		"ConvertCard":   func() error { _, err := s.ConvertCard(ctx, ka(3), core.Convert{Type: "bug"}, human); return err },
		"MoveCard":      func() error { _, err := s.MoveCard(ctx, ka(3), core.Target{After: ka(4)}, human); return err },
		"EditCard":      func() error { _, err := s.EditCard(ctx, ka(3), core.CardEdit{}, agentA); return err },
		"Reply":         func() error { _, err := s.Reply(ctx, ka(3), "hi", agentA); return err },
		"Comment":       func() error { _, err := s.Comment(ctx, ka(3), "hi", human); return err },
		"CloseCard":     func() error { _, err := s.CloseCard(ctx, ka(3), "done", human); return err },
		"CloseLanded":   func() error { _, err := s.CloseLanded(ctx, ka(3), "done", human); return err },
		"CloseMerged":   func() error { _, err := s.CloseMerged(ctx, repoA, "done", human); return err },
		"Unblock":       func() error { _, err := s.Unblock(ctx, ka(3), "queued", "go", human); return err },
		"QueueCard":     func() error { _, err := s.QueueCard(ctx, ka(3), "", human); return err },
		"UnqueueCard":   func() error { _, err := s.UnqueueCard(ctx, ka(3), "", human); return err },
		"GetRules":      func() error { _, err := s.GetRules(ctx, repoA); return err },
		"SyncRules":     func() error { _, _, err := s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System); return err },
		"SyncDefaults":  func() error { _, _, err := s.SyncDefaults(ctx, repoA, nil, agentA); return err },
		"CheckDefaults": func() error { return s.CheckDefaults(ctx, repoA) },
		"RulesSources":  func() error { _, _, err := s.RulesSources(ctx, repoA); return err },
		"CreateTree": func() error {
			_, err := s.CreateTree(ctx, repoA, nil, core.NewTree{Type: "task", Subject: "x"}, human)
			return err
		},
		"FileTrees": func() error {
			_, err := s.FileTrees(ctx, repoA, nil, []core.NewTree{{Type: "task", Subject: "x"}}, true, human)
			return err
		},
		"ImportIssues": func() error {
			_, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(1, "task", "x")}, human)
			return err
		},
		"PickCard":       func() error { _, err := s.PickCard(ctx, ka(3), nil, agentA); return err },
		"ReleaseCard":    func() error { _, err := s.ReleaseCard(ctx, ka(3), "", agentA); return err },
		"RenewCard":      func() error { _, err := s.RenewCard(ctx, ka(3), agentA); return err },
		"SetStatus":      func() error { _, err := s.SetStatus(ctx, ka(3), "planning", "", agentA); return err },
		"FailVerify":     func() error { _, err := s.FailVerify(ctx, ka(3), "no", agentA); return err },
		"RequestChanges": func() error { _, err := s.RequestChanges(ctx, ka(3), "no", core.System); return err },
		"PassCard":       func() error { _, err := s.PassCard(ctx, ka(3), "ok", agentA); return err },
		"BlockCard":      func() error { _, err := s.BlockCard(ctx, ka(3), "why", core.BlockQuestion, agentA); return err },
		"LinkCard":       func() error { _, err := s.LinkCard(ctx, ka(3), new("b"), nil, agentA); return err },
		"StackCard":      func() error { _, err := s.StackCard(ctx, ka(3), new(ka(4)), human); return err },
		"DependCard":     func() error { _, err := s.DependCard(ctx, ka(3), []string{ka(4)}, human); return err },
		"MergeDue":       func() error { _, _, err := s.MergeDue(ctx, repoA); return err },
		"MergeReport":    func() error { _, err := s.MergeReport(ctx, repoA, nil, []string{ka(3)}, agentA); return err },
		"MergeCheck": func() error {
			_, err := s.MergeCheck(ctx, repoA, core.MergeScan{Checked: []string{ka(3)}}, core.System)
			return err
		},
		"IssueSyncDue":    func() error { _, err := s.IssueSyncDue(ctx, 10); return err },
		"IssueSynced":     func() error { _, err := s.IssueSynced(ctx, ka(3), 1); return err },
		"IssueSyncFailed": func() error { return s.IssueSyncFailed(ctx, ka(3), "boom", time.Now()) },
		"IssueCreateDue":  func() error { _, err := s.IssueCreateDue(ctx, "", 1, 10); return err },
		"IssuesWaiting":   func() error { _, err := s.IssuesWaiting(ctx); return err },
		"IssueCreating":   func() error { _, err := s.IssueCreating(ctx, ka(3)); return err },
		"IssueCreated":    func() error { return s.IssueCreated(ctx, ka(3), newIssue(1, "task", "x").Issue) },
		"IssueCreateFailed": func() error {
			return s.IssueCreateFailed(ctx, ka(3), "boom", time.Now(), true)
		},
		"IssueCreateHold": func() error { _, err := s.IssueCreateHold(ctx, repoA, time.Now(), ""); return err },
		"CreateRunReport": func() error {
			_, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: repoA, Reason: "done"}, agentA)
			return err
		},
		"ListRunReports":  func() error { _, err := s.ListRunReports(ctx, repoA, 10); return err },
		"Session":         func() error { _, err := s.Session(ctx, "cookie"); return err },
		"SessionToken":    func() error { _, err := s.SessionToken(ctx, "cookie"); return err },
		"AccountGrant":    func() error { _, err := s.AccountGrant(ctx, "alice"); return err },
		"OwnerLogin":      func() error { _, _, err := s.OwnerLogin(ctx, "a@example.com"); return err },
		"SignOut":         func() error { return s.SignOut(ctx, "cookie", true) },
		"ListWorkspaces":  func() error { _, err := s.ListWorkspaces(ctx, 1); return err },
		"DeleteWorkspace": func() error { return s.DeleteWorkspace(ctx, "team", "team", 1) },
		"MemberOf":        func() error { _, err := s.MemberOf(ctx, 1, "alice"); return err },
		"ListMembers":     func() error { _, err := s.ListMembers(ctx, ws); return err },
		"AddMember": func() error {
			_, err := s.AddMember(ctx, ws, core.RoleOwner, core.Member{UserID: 2, Login: "bob", Role: core.RoleMember})
			return err
		},
		"SetMemberRole": func() error { _, err := s.SetMemberRole(ctx, ws, core.RoleOwner, 2, core.RoleAdmin); return err },
		"RemoveMember":  func() error { return s.RemoveMember(ctx, ws, core.RoleOwner, 2) },
		"ListGrants":    func() error { _, err := s.ListGrants(ctx, ws); return err },
		"SetGrant": func() error {
			_, err := s.SetGrant(ctx, ws, core.Grant{SubjectKind: core.GrantMember, Subject: "2", Repo: repoA, Access: core.AccessRead})
			return err
		},
		"RemoveGrant":   func() error { return s.RemoveGrant(ctx, ws, core.GrantMember, "2", repoA) },
		"RepoAccess":    func() error { _, err := s.RepoAccess(ctx, ws, core.GrantMember, "2", repoA); return err },
		"RepoWorkspace": func() error { _, err := s.RepoWorkspace(ctx, repoA); return err },
		"CreateAgentToken": func() error {
			_, _, err := s.CreateAgentToken(ctx, ws, core.NewAgentToken{UserID: 2, Name: "t", Access: core.AccessRead, AllRepos: true})
			return err
		},
		"ListAgentTokens":  func() error { _, err := s.ListAgentTokens(ctx, ws, 2); return err },
		"RevokeAgentToken": func() error { return s.RevokeAgentToken(ctx, ws, 2, 1) },
		"AgentTokenAuth":   func() error { _, err := s.AgentTokenAuth(ctx, core.AgentTokenPrefix+"x"); return err },
		"EnsureOwner":      func() error { return s.EnsureOwner(ctx, ws, 1, "alice") },
		"CheckGitHost":     func() error { return s.CheckGitHost(ctx, "team", "github.com") },
		"WorkspaceID":      func() error { _, err := s.WorkspaceID(ctx, "team"); return err },
		"SetPlan":          func() error { _, err := s.SetPlan(ctx, core.Plan{Name: "small"}); return err },
		"AssignPlan":       func() error { _, err := s.AssignPlan(ctx, "", core.PlanFree); return err },
		"WorkspacePlan":    func() error { _, err := s.WorkspacePlan(ctx, ws); return err },
		"LinkInstallation": func() error {
			_, err := s.LinkInstallation(ctx, ws, core.Installation{ID: 1, Account: "o"})
			return err
		},
		"WorkspaceInstallation": func() error { _, err := s.WorkspaceInstallation(ctx, ws); return err },
		"InstallationWorkspace": func() error { _, err := s.InstallationWorkspace(ctx, 1); return err },
		"WebhookDeliverySeen":   func() error { _, err := s.WebhookDeliverySeen(ctx, "d1"); return err },
		"WebhookDelivery":       func() error { _, err := s.WebhookDelivery(ctx, "d1"); return err },
		"SettleWorkspaces":      func() error { _, err := s.SettleWorkspaces(ctx); return err },
		"ListAudit":             func() error { _, err := s.ListAudit(ctx, ws, 0, 10); return err },
		"ExportWorkspace":       func() error { _, err := s.ExportWorkspace(ctx, ws); return err },
		"ImportWorkspace": func() error {
			_, err := s.ImportWorkspace(ctx, ws, strings.NewReader(boardJSON(t, validBoard())), core.WorkspaceImport{})
			return err
		},
		"ExportBoard":   func() error { _, err := s.ExportBoard(ctx); return err },
		"ImportBoard":   func() error { _, err := s.ImportBoard(ctx, validBoard(), core.OnConflictRefuse); return err },
		"SeedDemo":      func() error { _, err := s.SeedDemo(ctx); return err },
		"Ready":         func() error { return s.Ready(ctx) },
		"SchemaVersion": func() error { _, err := s.SchemaVersion(ctx); return err },
	}
	for name, call := range calls {
		err := call()
		if err == nil {
			t.Errorf("%s: no error from a closed database", name)
		} else if code := core.CodeOf(err); code != "" {
			t.Errorf("%s: err = %v (%s), want the database's own failure", name, err, code)
		}
	}
}
