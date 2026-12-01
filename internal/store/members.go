package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

// Member is one person in a workspace, identified by their GitHub user id: a login can be
// renamed and then taken by someone else, so Login is only for display and follows sign-ins.
type Member struct {
	UserID int64  `json:"userId"`
	Login  string `json:"login"`
	Role   string `json:"role"`
}

// validRole reports whether role is one of the four member roles.
func validRole(role string) bool {
	switch role {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	}
	return false
}

// mayManage fails with Forbidden unless by may give or take role (and a member's current one):
// owners manage everyone, admins everyone but owners.
func mayManage(by string, roles ...string) error {
	switch by {
	case RoleOwner:
		return nil
	case RoleAdmin:
		for _, r := range roles {
			if r == RoleOwner {
				return fail(Forbidden, "only an owner can make or change an owner")
			}
		}
		return nil
	}
	return fail(Forbidden, "only an owner or admin can manage members")
}

func (s *SQL) MultiWorkspace() bool { return !s.single }

func (s *SQL) MemberOf(ctx context.Context, user int64, login string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE (user_id = ? AND user_id > 0) OR (user_id IS NULL AND login = ? AND login <> '')"),
		user, login).Scan(&n)
	return n, err
}

func (s *SQL) ListMembers(ctx context.Context, workspace int64) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT COALESCE(user_id, 0), login, role FROM members WHERE workspace_id = ? "+
		"ORDER BY CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, login, user_id"), workspace)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Login, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// mustWorkspace fails with NotFound unless workspace exists.
func (s *SQL) mustWorkspace(ctx context.Context, tx *sql.Tx, workspace int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM workspaces WHERE id = ?"), workspace).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fail(NotFound, "workspace %d not found", workspace)
	}
	return nil
}

func (s *SQL) AddMember(ctx context.Context, workspace int64, by string, m Member) (Member, error) {
	if err := mayManage(by, m.Role); err != nil {
		return Member{}, err
	}
	if !validRole(m.Role) {
		return Member{}, fail(Invalid, "role must be owner, admin, member or viewer")
	}
	if m.UserID <= 0 {
		return Member{}, fail(Invalid, "a member needs a GitHub user id")
	}
	login, err := requireText(m.Login, "login", MaxRepoName)
	if err != nil {
		return Member{}, err
	}
	m.Login = login
	err = s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		if err := s.mustWorkspace(ctx, tx, workspace); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE workspace_id = ? AND user_id = ?"),
			workspace, m.UserID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fail(Conflict, "%s is already a member", m.Login)
		}
		if err := s.memberQuota(ctx, tx, workspace); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, ?)"),
			workspace, m.UserID, m.Login, m.Role); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, AuditMemberAdd, m)
	})
	if err != nil {
		return Member{}, err
	}
	return m, nil
}

// memberRow reads user's row in workspace within tx; NotFound when there is none.
func (s *SQL) memberRow(ctx context.Context, tx *sql.Tx, workspace, user int64) (Member, error) {
	m := Member{UserID: user}
	err := tx.QueryRowContext(ctx, s.q("SELECT login, role FROM members WHERE workspace_id = ? AND user_id = ?"),
		workspace, user).Scan(&m.Login, &m.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return Member{}, fail(NotFound, "member %d not found", user)
	}
	return m, err
}

// keepsOwner fails with Conflict when taking the owner role from m would leave workspace with none.
func (s *SQL) keepsOwner(ctx context.Context, tx *sql.Tx, workspace int64, m Member) error {
	if m.Role != RoleOwner {
		return nil
	}
	var owners int
	if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE workspace_id = ? AND role = ?"),
		workspace, RoleOwner).Scan(&owners); err != nil {
		return err
	}
	if owners <= 1 {
		return fail(Conflict, "%s is the last owner: make someone else an owner first", m.Login)
	}
	return nil
}

func (s *SQL) SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (Member, error) {
	if !validRole(role) {
		return Member{}, fail(Invalid, "role must be owner, admin, member or viewer")
	}
	var out Member
	err := s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		if err != nil {
			return err
		}
		if err := mayManage(by, m.Role, role); err != nil {
			return err
		}
		if role != RoleOwner {
			if err := s.keepsOwner(ctx, tx, workspace, m); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE members SET role = ? WHERE workspace_id = ? AND user_id = ?"),
			role, workspace, user); err != nil {
			return err
		}
		from := m.Role
		m.Role = role
		out = m
		return s.audit(ctx, tx, workspace, AuditMemberRole, memberChange{Member: m, From: from})
	})
	return out, err
}

func (s *SQL) RemoveMember(ctx context.Context, workspace int64, by string, user int64) error {
	return s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		if err != nil {
			return err
		}
		if err := mayManage(by, m.Role); err != nil {
			return err
		}
		if err := s.keepsOwner(ctx, tx, workspace, m); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE workspace_id = ? AND user_id = ?"), workspace, user); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, workspace, AuditMemberRemove, m); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ?"),
			workspace, GrantMember, strconv.FormatInt(user, 10)); err != nil {
			return err
		}
		if err := s.revokeMemberTokens(ctx, tx, workspace, user); err != nil {
			return err
		}
		_, err = s.settle(ctx, tx, workspace)
		return err
	})
}

func (s *SQL) EnsureOwner(ctx context.Context, workspace, user int64, login string) error {
	if user <= 0 || login == "" {
		return fail(Invalid, "an owner needs a GitHub user id and login")
	}
	return s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		switch {
		case err == nil:
			if _, err := tx.ExecContext(ctx, s.q("UPDATE members SET role = ?, login = ? WHERE workspace_id = ? AND user_id = ?"),
				RoleOwner, login, workspace, user); err != nil || m.Role == RoleOwner {
				return err
			}
			return s.audit(ctx, tx, workspace, AuditMemberRole, memberChange{Member: Member{UserID: user, Login: login, Role: RoleOwner}, From: m.Role})
		case CodeOf(err) != NotFound:
			return err
		}
		owner := Member{UserID: user, Login: login, Role: RoleOwner}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, ?)"),
			workspace, user, login, RoleOwner); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, AuditMemberAdd, owner)
	})
}

// memberChange is the audit detail of a role change: the member as they are now, and the role
// they had.
type memberChange struct {
	Member
	From string `json:"from"`
}
