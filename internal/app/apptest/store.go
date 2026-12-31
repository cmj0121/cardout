// The fake store: every call succeeds with cards of RepoA, or fails with one error.

package apptest

import (
	"context"
	"database/sql"
	"io"
	"reflect"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// FakeStore succeeds with cards of RepoA, or fails every call with Err.
type FakeStore struct{ Err error }

func (f FakeStore) card() (core.Card, error) {
	return core.Card{Key: KeyA(1), Repo: RepoA}, f.Err
}

func (f FakeStore) ListRepos(context.Context) ([]core.Repo, error) { return nil, f.Err }

func (f FakeStore) PublicRepos(context.Context) ([]core.Repo, error) { return nil, f.Err }

func (f FakeStore) PublicRepo(context.Context, string) (core.Repo, error) {
	return core.Repo{}, f.Err
}

func (f FakeStore) ListWorkspaces(context.Context, int64) ([]core.Workspace, error) {
	return nil, f.Err
}

func (f FakeStore) MultiWorkspace() bool { return false }

func (f FakeStore) MemberOf(context.Context, int64, string) (int, error) { return 0, f.Err }

func (f FakeStore) ListMembers(context.Context, int64) ([]core.Member, error) { return nil, f.Err }

func (f FakeStore) AddMember(context.Context, int64, string, core.Member) (core.Member, error) {
	return core.Member{}, f.Err
}

func (f FakeStore) SetMemberRole(context.Context, int64, string, int64, string) (core.Member, error) {
	return core.Member{}, f.Err
}

func (f FakeStore) RemoveMember(context.Context, int64, string, int64) error { return f.Err }

func (f FakeStore) EnsureOwner(context.Context, int64, int64, string) error { return f.Err }

func (f FakeStore) CreateWorkspace(context.Context, core.NewWorkspace) (core.Workspace, error) {
	return core.Workspace{}, f.Err
}

func (f FakeStore) DeleteWorkspace(context.Context, string, string, int64) error { return f.Err }

func (f FakeStore) CheckGitHost(context.Context, string, string) error { return f.Err }

func (f FakeStore) WorkspaceID(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, f.Err
}

func (f FakeStore) SetPlan(_ context.Context, p core.Plan) (core.Plan, error) { return p, f.Err }

func (f FakeStore) AssignPlan(context.Context, string, string) (core.WorkspacePlan, error) {
	return core.WorkspacePlan{}, f.Err
}

func (f FakeStore) WorkspacePlan(context.Context, int64) (core.WorkspacePlan, error) {
	return core.WorkspacePlan{}, f.Err
}

func (f FakeStore) LinkInstallation(_ context.Context, _ int64, in core.Installation) (core.Installation, error) {
	return in, f.Err
}

func (f FakeStore) WorkspaceInstallation(context.Context, int64) (core.Installation, error) {
	return core.Installation{}, f.Err
}

func (f FakeStore) InstallationWorkspace(context.Context, int64) (int64, error) {
	return core.DefaultWorkspace, f.Err
}

func (f FakeStore) WebhookDelivery(context.Context, string) (bool, error) { return true, f.Err }

func (f FakeStore) WebhookDeliverySeen(context.Context, string) (bool, error) {
	return false, f.Err
}

func (f FakeStore) SettleWorkspaces(context.Context) ([]core.WorkspacePlan, error) {
	return nil, f.Err
}

func (f FakeStore) ExportWorkspace(context.Context, int64) (core.BoardFile, error) {
	return core.BoardFile{}, f.Err
}

func (f FakeStore) ImportWorkspace(context.Context, int64, io.Reader, core.WorkspaceImport) (core.ImportPreview, error) {
	return core.ImportPreview{}, f.Err
}

func (f FakeStore) ListAudit(context.Context, int64, int64, int) (core.AuditPage, error) {
	return core.AuditPage{}, f.Err
}

func (f FakeStore) RecordAudit(context.Context, string, any) error { return f.Err }

func (f FakeStore) ListGrants(context.Context, int64) ([]core.Grant, error) { return nil, f.Err }

func (f FakeStore) SetGrant(context.Context, int64, core.Grant) (core.Grant, error) {
	return core.Grant{}, f.Err
}

func (f FakeStore) RemoveGrant(context.Context, int64, string, string, string) error { return f.Err }

func (f FakeStore) RepoAccess(context.Context, int64, string, string, string) (string, error) {
	return core.AccessWrite, f.Err
}

func (f FakeStore) RepoWorkspace(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, f.Err
}

func (f FakeStore) ListCards(context.Context, core.CardFilter) ([]core.Card, error) {
	return nil, f.Err
}

func (f FakeStore) ListCardsPage(context.Context, core.CardFilter, int, string) (core.CardPage, error) {
	return core.CardPage{}, f.Err
}

func (f FakeStore) Counts(context.Context, string) (map[string]int, error) { return nil, f.Err }

func (f FakeStore) Overview(context.Context) ([]core.RepoOverview, error) { return nil, f.Err }

func (f FakeStore) GetCard(context.Context, string) (core.Card, error) { return f.card() }

func (f FakeStore) ResolveKey(_ context.Context, key, _ string) (string, error) { return key, f.Err }

func (f FakeStore) Ancestors(context.Context, string) ([]core.Card, error) {
	return nil, f.Err
}

func (f FakeStore) Tree(context.Context, string) (core.Node, error) { return core.Node{}, f.Err }

func (f FakeStore) GetRules(context.Context, string) (core.Rules, error) {
	return core.Rules{}, f.Err
}

func (f FakeStore) MergeDue(context.Context, string) ([]core.Card, []string, error) {
	return nil, nil, f.Err
}

func (f FakeStore) SignIn(context.Context, core.GitHubAccount, time.Duration) (string, error) {
	return "", f.Err
}

func (f FakeStore) SignInNew(context.Context, core.GitHubAccount, time.Duration) (string, bool, error) {
	return "", false, f.Err
}

func (f FakeStore) Session(context.Context, string) (core.Session, error) {
	return core.Session{}, f.Err
}

func (f FakeStore) CreateAgentToken(context.Context, int64, core.NewAgentToken) (core.AgentToken, string, error) {
	return core.AgentToken{}, "", f.Err
}

func (f FakeStore) ListAgentTokens(context.Context, int64, int64) ([]core.AgentToken, error) {
	return nil, f.Err
}

func (f FakeStore) RevokeAgentToken(context.Context, int64, int64, int64) error { return f.Err }

func (f FakeStore) AgentTokenAuth(context.Context, string) (core.TokenAuth, error) {
	return core.TokenAuth{}, f.Err
}

func (f FakeStore) SessionToken(context.Context, string) (string, error) { return "", f.Err }

func (f FakeStore) AccountGrant(context.Context, string) (core.AccountGrant, error) {
	return core.AccountGrant{}, f.Err
}

func (f FakeStore) SetAccountGrant(context.Context, string, string, core.AccountGrant) (bool, error) {
	return false, f.Err
}

func (f FakeStore) OwnerLogin(context.Context, string) (string, int64, error) { return "", 0, f.Err }

func (f FakeStore) UserState(context.Context, int64, string) (core.UserState, error) {
	return core.UserState{}, f.Err
}

func (f FakeStore) OwnerUsers(context.Context, string) ([]int64, error) { return nil, f.Err }

func (f FakeStore) DeactivateUser(context.Context, int64) (core.User, error) {
	return core.User{}, f.Err
}

func (f FakeStore) ReactivateUser(context.Context, int64) (core.User, error) {
	return core.User{}, f.Err
}

func (f FakeStore) EndSessions(context.Context, int64) (int, error) { return 0, f.Err }

func (f FakeStore) AgentTokenLive(context.Context, int64) error { return f.Err }

func (f FakeStore) AccountUser(context.Context, string) (int64, error) { return 0, f.Err }

func (f FakeStore) AdminPins(context.Context) (map[string]int64, error) { return nil, f.Err }

func (f FakeStore) SetAdminPin(context.Context, string, int64) error { return f.Err }

func (f FakeStore) DropAdminPin(context.Context, string) error { return f.Err }

func (f FakeStore) AdminOverview(context.Context) (core.AdminOverview, error) {
	return core.AdminOverview{}, f.Err
}

func (f FakeStore) AdminUsers(context.Context, core.AdminQuery) ([]core.User, int, error) {
	return nil, 0, f.Err
}

func (f FakeStore) AdminUser(context.Context, int64) (core.UserDetail, error) {
	return core.UserDetail{}, f.Err
}

func (f FakeStore) AdminRepos(context.Context, core.AdminQuery) ([]core.AdminRepo, int, error) {
	return nil, 0, f.Err
}

func (f FakeStore) DecideRepo(context.Context, string, string, bool, core.Actor) (core.AdminRepo, bool, error) {
	return core.AdminRepo{Hash: RepoA}, f.Err == nil, f.Err
}

func (f FakeStore) AdminWorkspaces(context.Context, core.AdminQuery) ([]core.AdminWorkspace, int, error) {
	return nil, 0, f.Err
}

func (f FakeStore) ListPlans(context.Context) ([]core.AdminPlan, error) { return nil, f.Err }

func (f FakeStore) SignOut(context.Context, string, bool) error { return f.Err }

func (f FakeStore) Ready(context.Context) error { return f.Err }

func (f FakeStore) Close() error { return f.Err }

func (f FakeStore) Stats() sql.DBStats { return sql.DBStats{} }

func (f FakeStore) TableRows(context.Context) (map[string]int64, error) { return nil, f.Err }

func (f FakeStore) CreateRepo(context.Context, core.NewRepo) (core.Repo, error) {
	return core.Repo{Hash: RepoA}, f.Err
}

func (f FakeStore) CreateCard(context.Context, core.NewCard, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) UpdateCard(context.Context, string, core.CardPatch, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) PreviewEdit(context.Context, string, core.TextPatch) (core.CardEdit, error) {
	return core.CardEdit{}, f.Err
}

func (f FakeStore) EditCard(context.Context, string, core.CardEdit, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) ConvertCard(_ context.Context, _ string, in core.Convert, _ core.Actor) (core.Conversion, error) {
	c, err := f.card()
	return core.Conversion{Key: c.Key, Repo: c.Repo, DryRun: in.DryRun, Changes: []core.CardChange{{Key: c.Key}}}, err
}

func (f FakeStore) MoveCard(context.Context, string, core.Target, core.Actor) (core.Moved, error) {
	c, err := f.card()
	return core.Moved{Cards: []core.Card{c}}, err
}

func (f FakeStore) Comment(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) Reply(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) CloseCard(context.Context, string, string, core.Actor) (core.Closed, error) {
	c, err := f.card()
	return core.Closed{Card: c, StackedBlocked: []string{}}, err
}

func (f FakeStore) CloseLanded(context.Context, string, string, core.Actor) (core.Closed, error) {
	c, err := f.card()
	return core.Closed{Card: c, StackedBlocked: []string{}, StackedRestarted: []string{}}, err
}

func (f FakeStore) CloseMerged(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}

func (f FakeStore) Unblock(context.Context, string, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) QueueCard(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}

func (f FakeStore) UnqueueCard(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}

// moved returns two cards of RepoA, as an epic's queue fan-out does.
func (f FakeStore) moved() ([]core.Card, error) {
	return []core.Card{{Key: KeyA(2), Repo: RepoA}, {Key: KeyA(3), Repo: RepoA}}, f.Err
}

func (f FakeStore) UpdateRepo(context.Context, string, core.RepoPatch) (core.Repo, error) {
	return core.Repo{Hash: RepoA}, f.Err
}

func (f FakeStore) DeleteRepo(context.Context, string, core.Actor) error { return f.Err }

func (f FakeStore) RepoToken(context.Context, string) (string, error) { return "", f.Err }

func (f FakeStore) SetRepoRead(context.Context, string, core.RepoRead) error { return f.Err }

func (f FakeStore) ListReadable(context.Context) ([]core.Repo, error) { return nil, f.Err }

func (f FakeStore) SyncDefaults(context.Context, string, []byte, core.Actor) (core.Repo, core.Rules, error) {
	return core.Repo{Hash: RepoA}, core.Rules{}, f.Err
}

func (f FakeStore) CheckDefaults(context.Context, string) error { return f.Err }

func (f FakeStore) RulesSources(context.Context, string) (map[string]string, string, error) {
	return nil, "", f.Err
}

func (f FakeStore) SyncRules(context.Context, string, []byte, string, core.Actor) (core.Repo, core.Rules, error) {
	return core.Repo{Hash: RepoA}, core.Rules{}, f.Err
}

func (f FakeStore) CreateTree(context.Context, string, *string, core.NewTree, core.Actor) (core.Node, error) {
	c, err := f.card()
	return core.Node{Card: c}, err
}

func (f FakeStore) FileTrees(context.Context, string, *string, []core.NewTree, bool, core.Actor) ([]core.Node, error) {
	c, err := f.card()
	return []core.Node{{Card: c}}, err
}

func (f FakeStore) ImportIssues(context.Context, string, []core.NewIssue, core.Actor) (core.IssueImport, error) {
	c, err := f.card()
	return core.IssueImport{Imported: []core.Card{c}}, err
}

func (f FakeStore) PickCard(context.Context, string, *string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) ReleaseCard(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) RenewCard(context.Context, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) SetStatus(context.Context, string, string, string, core.Actor, ...string) (core.Card, error) {
	return f.card()
}

func (f FakeStore) FailVerify(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) RequestChanges(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) PassCard(context.Context, string, string, core.Actor, ...string) (core.Card, error) {
	return f.card()
}

func (f FakeStore) BlockCard(context.Context, string, string, string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) LinkCard(context.Context, string, *string, *string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) StackCard(context.Context, string, *string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) DependCard(context.Context, string, []string, core.Actor) (core.Card, error) {
	return f.card()
}

func (f FakeStore) MergeReport(context.Context, string, []string, []string, core.Actor) (core.MergeResult, error) {
	return core.MergeResult{Merged: []string{KeyA(1)}}, f.Err
}

func (f FakeStore) IssueSyncDue(context.Context, int) ([]core.IssueSync, error) { return nil, f.Err }

func (f FakeStore) IssueSynced(context.Context, string, int64) (bool, error) { return true, f.Err }

func (f FakeStore) IssueSyncFailed(context.Context, string, string, time.Time) error {
	return f.Err
}

func (f FakeStore) IssueCreateDue(context.Context, string, int, int) ([]core.IssueCreate, error) {
	return nil, f.Err
}

func (f FakeStore) IssuesWaiting(context.Context) (int, error) { return 0, f.Err }

func (f FakeStore) IssueCreating(context.Context, string) (bool, error) { return true, f.Err }

func (f FakeStore) IssueCreated(context.Context, string, core.Issue) error { return f.Err }

func (f FakeStore) IssueCreateFailed(context.Context, string, string, time.Time, bool) error {
	return f.Err
}

func (f FakeStore) IssueCreateHold(context.Context, string, time.Time, string) (int, error) {
	return 0, f.Err
}

func (f FakeStore) CreateRunReport(context.Context, core.NewRunReport, core.Actor) (core.RunReport, error) {
	return core.RunReport{Repo: RepoA}, f.Err
}

func (f FakeStore) ListRunReports(context.Context, string, int) ([]core.RunReport, error) {
	return nil, f.Err
}

func (f FakeStore) MergeCheck(context.Context, string, core.MergeScan, core.Actor) (core.MergeResult, error) {
	return core.MergeResult{Merged: []string{KeyA(1)}}, f.Err
}

// CallStore calls method m of st with a background context, RepoA for every string argument,
// the default workspace for every id and zero values otherwise; it returns what the call did.
func CallStore(st store.Store, m reflect.Method) []reflect.Value {
	args := make([]reflect.Value, m.Type.NumIn())
	for i := range args {
		in := m.Type.In(i)
		switch {
		case in == reflect.TypeFor[context.Context]():
			args[i] = reflect.ValueOf(context.Background())
		case in.Kind() == reflect.String:
			args[i] = reflect.ValueOf(RepoA)
		case in == reflect.TypeFor[int64]():
			args[i] = reflect.ValueOf(core.DefaultWorkspace)
		default:
			args[i] = reflect.Zero(in)
		}
	}
	fn := reflect.ValueOf(st).MethodByName(m.Name)
	if m.Type.IsVariadic() {
		return fn.CallSlice(args)
	}
	return fn.Call(args)
}
