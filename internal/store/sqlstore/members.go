// The members of a workspace and their roles.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) MultiWorkspace() bool { return !s.single }

func (s *SQL) MemberOf(ctx context.Context, user int64, _ string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE user_id = ? AND user_id > 0"), user).Scan(&n)
	return n, err
}

func (s *SQL) ListMembers(ctx context.Context, workspace int64) ([]core.Member, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT COALESCE(user_id, 0), login, role FROM members WHERE workspace_id = ? "+
		"ORDER BY CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, login, user_id"), workspace)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.Member{}
	for rows.Next() {
		var m core.Member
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
		return core.Errorf(core.NotFound, "workspace %d not found", workspace)
	}
	return nil
}

func (s *SQL) AddMember(ctx context.Context, workspace int64, by string, m core.Member) (core.Member, error) {
	if err := core.MayManage(by, m.Role); err != nil {
		return core.Member{}, err
	}
	if !core.ValidRole(m.Role) {
		return core.Member{}, core.Errorf(core.Invalid, "role must be owner, admin, member or viewer")
	}
	if m.UserID <= 0 {
		return core.Member{}, core.Errorf(core.Invalid, "a member needs a GitHub user id")
	}
	login, err := core.RequireText(m.Login, "login", core.MaxRepoName)
	if err != nil {
		return core.Member{}, err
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
			return core.Errorf(core.Conflict, "%s is already a member", m.Login)
		}
		if err := s.memberQuota(ctx, tx, workspace); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, ?)"),
			workspace, m.UserID, m.Login, m.Role); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditMemberAdd, m)
	})
	if err != nil {
		return core.Member{}, err
	}
	return m, nil
}

// memberRow reads user's row in workspace within tx; NotFound when there is none.
func (s *SQL) memberRow(ctx context.Context, tx *sql.Tx, workspace, user int64) (core.Member, error) {
	m := core.Member{UserID: user}
	err := tx.QueryRowContext(ctx, s.q("SELECT login, role FROM members WHERE workspace_id = ? AND user_id = ?"),
		workspace, user).Scan(&m.Login, &m.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Member{}, core.Errorf(core.NotFound, "member %d not found", user)
	}
	return m, err
}

// keepsOwner fails with Conflict when taking the owner role from m would leave workspace with none.
// An owner row without a user id is nobody's, so it does not count.
func (s *SQL) keepsOwner(ctx context.Context, tx *sql.Tx, workspace int64, m core.Member) error {
	if m.Role != core.RoleOwner {
		return nil
	}
	var owners int
	if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE workspace_id = ? AND role = ? AND user_id > 0"),
		workspace, core.RoleOwner).Scan(&owners); err != nil {
		return err
	}
	if owners <= 1 {
		return core.Errorf(core.Conflict, "%s is the last owner: make someone else an owner first", m.Login)
	}
	return nil
}

func (s *SQL) SetMemberRole(ctx context.Context, workspace int64, by string, user int64, role string) (core.Member, error) {
	if !core.ValidRole(role) {
		return core.Member{}, core.Errorf(core.Invalid, "role must be owner, admin, member or viewer")
	}
	var out core.Member
	err := s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		if err != nil {
			return err
		}
		if err := core.MayManage(by, m.Role, role); err != nil {
			return err
		}
		if role != core.RoleOwner {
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
		return s.audit(ctx, tx, workspace, core.AuditMemberRole, memberChange{Member: m, From: from})
	})
	return out, err
}

func (s *SQL) RemoveMember(ctx context.Context, workspace int64, by string, user int64) error {
	return s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		if err != nil {
			return err
		}
		if err := core.MayManage(by, m.Role); err != nil {
			return err
		}
		if err := s.keepsOwner(ctx, tx, workspace, m); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE workspace_id = ? AND user_id = ?"), workspace, user); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, workspace, core.AuditMemberRemove, m); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ?"),
			workspace, core.GrantMember, strconv.FormatInt(user, 10)); err != nil {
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
		return core.Errorf(core.Invalid, "an owner needs a GitHub user id and login")
	}
	return s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		m, err := s.memberRow(ctx, tx, workspace, user)
		switch {
		case err == nil:
			if _, err := tx.ExecContext(ctx, s.q("UPDATE members SET role = ?, login = ? WHERE workspace_id = ? AND user_id = ?"),
				core.RoleOwner, login, workspace, user); err != nil || m.Role == core.RoleOwner {
				return err
			}
			return s.audit(ctx, tx, workspace, core.AuditMemberRole, memberChange{Member: core.Member{UserID: user, Login: login, Role: core.RoleOwner}, From: m.Role})
		case core.CodeOf(err) != core.NotFound:
			return err
		}
		owner := core.Member{UserID: user, Login: login, Role: core.RoleOwner}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, ?)"),
			workspace, user, login, core.RoleOwner); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditMemberAdd, owner)
	})
}

// memberChange is the audit detail of a role change: the member as they are now, and the role
// they had.
type memberChange struct {
	core.Member
	From string `json:"from"`
}
