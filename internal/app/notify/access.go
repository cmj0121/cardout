// The access mutations the decorator publishes: workspaces, members, grants, tokens and sign-ins.

package notify

import (
	"context"
	"io"
	"maps"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func (n *notifying) ListWorkspaces(ctx context.Context, user int64) ([]core.Workspace, error) {
	return n.st.ListWorkspaces(ctx, user)
}

func (n *notifying) MultiWorkspace() bool { return n.st.MultiWorkspace() }

func (n *notifying) MemberOf(ctx context.Context, user int64, login string) (int, error) {
	return n.st.MemberOf(ctx, user, login)
}

func (n *notifying) ListMembers(ctx context.Context, workspace int64) ([]core.Member, error) {
	return n.st.ListMembers(ctx, workspace)
}

// AddMember publishes a members change, so the workspace's open streams read their access
// again, and tells the new member's boards their workspaces changed.
func (n *notifying) AddMember(ctx context.Context, workspace int64, by string, m core.Member) (core.Member, error) {
	out, err := n.st.AddMember(ctx, workspace, by, m)
	if err == nil {
		n.access(workspace)
		n.switched(MemberKey(out.UserID, out.Login))
	}
	return out, err
}

// SetMemberRole publishes a members change, as AddMember.
func (n *notifying) SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (core.Member, error) {
	out, err := n.st.SetMemberRole(ctx, workspace, by, user, role)
	if err == nil {
		n.access(workspace)
	}
	return out, err
}

// RemoveMember publishes a members change: the removed member's open streams of the workspace end.
func (n *notifying) RemoveMember(ctx context.Context, workspace int64, by string, user int64) error {
	err := n.st.RemoveMember(ctx, workspace, by, user)
	if err == nil {
		n.access(workspace)
		n.switched(MemberKey(user, ""))
	}
	return err
}

func (n *notifying) EnsureOwner(ctx context.Context, workspace, user int64, login string) error {
	return n.st.EnsureOwner(ctx, workspace, user, login)
}

// CreateWorkspace tells its owner's open boards, so they offer the new workspace.
func (n *notifying) CreateWorkspace(ctx context.Context, in core.NewWorkspace) (core.Workspace, error) {
	w, err := n.st.CreateWorkspace(ctx, in)
	if err == nil {
		n.switched(MemberKey(in.OwnerID, in.Owner))
	}
	return w, err
}

// DeleteWorkspace ends the workspace's open streams, as its members are gone, and tells its
// members' boards elsewhere that their workspaces changed.
func (n *notifying) DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error {
	id, _ := n.st.WorkspaceID(ctx, slug)
	var members []core.Member
	if id != 0 {
		members, _ = n.st.ListMembers(ctx, id)
	}
	err := n.st.DeleteWorkspace(ctx, slug, confirm, user)
	if err == nil && id != 0 {
		n.access(id)
		for _, m := range members {
			n.switched(MemberKey(m.UserID, m.Login))
		}
		n.mu.Lock()
		maps.DeleteFunc(n.homes, func(_ string, ws int64) bool { return ws == id })
		n.mu.Unlock()
	}
	return err
}

func (n *notifying) CheckGitHost(ctx context.Context, workspace, host string) error {
	return n.st.CheckGitHost(ctx, workspace, host)
}

func (n *notifying) WorkspaceID(ctx context.Context, slug string) (int64, error) {
	return n.st.WorkspaceID(ctx, slug)
}

func (n *notifying) SetPlan(ctx context.Context, p core.Plan) (core.Plan, error) {
	return n.st.SetPlan(ctx, p)
}

func (n *notifying) AssignPlan(ctx context.Context, slug, plan string) (core.WorkspacePlan, error) {
	return n.st.AssignPlan(ctx, slug, plan)
}

func (n *notifying) WorkspacePlan(ctx context.Context, workspace int64) (core.WorkspacePlan, error) {
	return n.st.WorkspacePlan(ctx, workspace)
}

func (n *notifying) SettleWorkspaces(ctx context.Context) ([]core.WorkspacePlan, error) {
	return n.st.SettleWorkspaces(ctx)
}

func (n *notifying) SignIn(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, error) {
	return n.st.SignIn(ctx, a, ttl)
}

func (n *notifying) SignInNew(ctx context.Context, a core.GitHubAccount, ttl time.Duration) (string, bool, error) {
	return n.st.SignInNew(ctx, a, ttl)
}

func (n *notifying) Session(ctx context.Context, cookie string) (core.Session, error) {
	return n.st.Session(ctx, cookie)
}

func (n *notifying) SessionToken(ctx context.Context, cookie string) (string, error) {
	return n.st.SessionToken(ctx, cookie)
}

func (n *notifying) AccountGrant(ctx context.Context, login string) (core.AccountGrant, error) {
	return n.st.AccountGrant(ctx, login)
}

func (n *notifying) SetAccountGrant(ctx context.Context, login, prevRefresh string, g core.AccountGrant) (bool, error) {
	return n.st.SetAccountGrant(ctx, login, prevRefresh, g)
}

func (n *notifying) OwnerLogin(ctx context.Context, ownerEmail string) (string, int64, error) {
	return n.st.OwnerLogin(ctx, ownerEmail)
}

// SignOut publishes repos after every successful forgetToken call, as it may have unlinked repos
// of any workspace; the change names none.
func (n *notifying) SignOut(ctx context.Context, cookie string, forgetToken bool) error {
	err := n.st.SignOut(ctx, cookie, forgetToken)
	if err == nil && forgetToken {
		n.b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace})
	}
	return err
}

func (n *notifying) UserState(ctx context.Context, user int64, login string) (core.UserState, error) {
	return n.st.UserState(ctx, user, login)
}

func (n *notifying) OwnerUsers(ctx context.Context, ownerEmail string) ([]int64, error) {
	return n.st.OwnerUsers(ctx, ownerEmail)
}

// DeactivateUser publishes an access change to every workspace: the user's open streams end, and
// so do the card_wait calls of their agent tokens.
func (n *notifying) DeactivateUser(ctx context.Context, user int64) (core.User, error) {
	u, err := n.st.DeactivateUser(ctx, user)
	if err == nil {
		n.access(EveryWorkspace)
	}
	return u, err
}

// ReactivateUser publishes an access change, as DeactivateUser.
func (n *notifying) ReactivateUser(ctx context.Context, user int64) (core.User, error) {
	u, err := n.st.ReactivateUser(ctx, user)
	if err == nil {
		n.access(EveryWorkspace)
	}
	return u, err
}

// EndSessions publishes an access change to every workspace: the streams of the ended sessions end.
func (n *notifying) EndSessions(ctx context.Context, user int64) (int, error) {
	ended, err := n.st.EndSessions(ctx, user)
	if err == nil {
		n.access(EveryWorkspace)
	}
	return ended, err
}

func (n *notifying) AgentTokenLive(ctx context.Context, id int64) error {
	return n.st.AgentTokenLive(ctx, id)
}

func (n *notifying) AccountUser(ctx context.Context, login string) (int64, error) {
	return n.st.AccountUser(ctx, login)
}

func (n *notifying) AdminPins(ctx context.Context) (map[string]int64, error) {
	return n.st.AdminPins(ctx)
}

// SetAdminPin changes no one's access to a workspace, so it publishes nothing.
func (n *notifying) SetAdminPin(ctx context.Context, login string, user int64) error {
	return n.st.SetAdminPin(ctx, login, user)
}

// DropAdminPin publishes nothing, as SetAdminPin.
func (n *notifying) DropAdminPin(ctx context.Context, login string) error {
	return n.st.DropAdminPin(ctx, login)
}

func (n *notifying) AdminOverview(ctx context.Context) (core.AdminOverview, error) {
	return n.st.AdminOverview(ctx)
}

func (n *notifying) AdminUsers(ctx context.Context, q core.AdminQuery) ([]core.User, int, error) {
	return n.st.AdminUsers(ctx, q)
}

func (n *notifying) AdminUser(ctx context.Context, user int64) (core.UserDetail, error) {
	return n.st.AdminUser(ctx, user)
}

func (n *notifying) AdminRepos(ctx context.Context, q core.AdminQuery) ([]core.AdminRepo, int, error) {
	return n.st.AdminRepos(ctx, q)
}

func (n *notifying) AdminWorkspaces(ctx context.Context, q core.AdminQuery) ([]core.AdminWorkspace, int, error) {
	return n.st.AdminWorkspaces(ctx, q)
}

func (n *notifying) ListPlans(ctx context.Context) ([]core.AdminPlan, error) {
	return n.st.ListPlans(ctx)
}

func (n *notifying) ListGrants(ctx context.Context, workspace int64) ([]core.Grant, error) {
	return n.st.ListGrants(ctx, workspace)
}

// SetGrant publishes an access change, so the workspace's open streams read what they see again.
func (n *notifying) SetGrant(ctx context.Context, workspace int64, g core.Grant) (core.Grant, error) {
	out, err := n.st.SetGrant(ctx, workspace, g)
	if err == nil {
		n.access(workspace)
	}
	return out, err
}

// RemoveGrant publishes an access change: a stream of the repo it took back ends.
func (n *notifying) RemoveGrant(ctx context.Context, workspace int64, kind, subject, repo string) error {
	err := n.st.RemoveGrant(ctx, workspace, kind, subject, repo)
	if err == nil {
		n.access(workspace)
	}
	return err
}

func (n *notifying) RepoAccess(ctx context.Context, workspace int64, kind, subject, repo string) (string, error) {
	return n.st.RepoAccess(ctx, workspace, kind, subject, repo)
}

func (n *notifying) CreateAgentToken(ctx context.Context, workspace int64, in core.NewAgentToken) (core.AgentToken, string, error) {
	return n.st.CreateAgentToken(ctx, workspace, in)
}

func (n *notifying) ListAgentTokens(ctx context.Context, workspace, user int64) ([]core.AgentToken, error) {
	return n.st.ListAgentTokens(ctx, workspace, user)
}

// RevokeAgentToken publishes an access change: the token's open streams end.
func (n *notifying) RevokeAgentToken(ctx context.Context, workspace, user, id int64) error {
	err := n.st.RevokeAgentToken(ctx, workspace, user, id)
	if err == nil {
		n.access(workspace)
	}
	return err
}

func (n *notifying) AgentTokenAuth(ctx context.Context, value string) (core.TokenAuth, error) {
	return n.st.AgentTokenAuth(ctx, value)
}

// LinkInstallation changes no repo or card, so it publishes nothing.
func (n *notifying) LinkInstallation(ctx context.Context, workspace int64, in core.Installation) (core.Installation, error) {
	return n.st.LinkInstallation(ctx, workspace, in)
}

func (n *notifying) WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error) {
	return n.st.WorkspaceInstallation(ctx, workspace)
}

func (n *notifying) InstallationWorkspace(ctx context.Context, id int64) (int64, error) {
	return n.st.InstallationWorkspace(ctx, id)
}

func (n *notifying) WebhookDeliverySeen(ctx context.Context, id string) (bool, error) {
	return n.st.WebhookDeliverySeen(ctx, id)
}

// WebhookDelivery changes no repo or card, so it publishes nothing.
func (n *notifying) WebhookDelivery(ctx context.Context, id string) (bool, error) {
	return n.st.WebhookDelivery(ctx, id)
}

// ExportWorkspace changes no repo or card, so it publishes nothing.
func (n *notifying) ExportWorkspace(ctx context.Context, workspace int64) (core.BoardFile, error) {
	return n.st.ExportWorkspace(ctx, workspace)
}

// ImportWorkspace publishes one repos change to workspace once an import is written: its boards
// read their repositories and cards again. A dry run or a refused import changes nothing.
func (n *notifying) ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt core.WorkspaceImport) (core.ImportPreview, error) {
	p, err := n.st.ImportWorkspace(ctx, workspace, r, opt)
	if err == nil && !opt.DryRun {
		for _, repo := range p.Replaced {
			n.forget(repo.Hash)
		}
		n.b.Publish(Change{Kind: "repos", Workspace: workspace})
	}
	return p, err
}

// RecordAudit changes no repo or card, so it publishes nothing.
func (n *notifying) RecordAudit(ctx context.Context, action string, detail any) error {
	return n.st.RecordAudit(ctx, action, detail)
}

func (n *notifying) ListAudit(ctx context.Context, workspace, before int64, limit int) (core.AuditPage, error) {
	return n.st.ListAudit(ctx, workspace, before, limit)
}
