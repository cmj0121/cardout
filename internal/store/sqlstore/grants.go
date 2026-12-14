// The repositories of a workspace granted to a member or an agent token.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) ListGrants(ctx context.Context, workspace int64) ([]core.Grant, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT subject_kind, subject, repo, access FROM repo_grants WHERE workspace_id = ? "+
		"ORDER BY subject_kind, subject, repo"), workspace)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.Grant{}
	for rows.Next() {
		var g core.Grant
		if err := rows.Scan(&g.SubjectKind, &g.Subject, &g.Repo, &g.Access); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// granteeIn fails with NotFound unless kind subject belongs to workspace. An agent token's
// repositories are chosen by its member when creating it, so a token grant here is Invalid.
func (s *SQL) granteeIn(ctx context.Context, tx *sql.Tx, workspace int64, kind, subject string) error {
	if kind == core.GrantToken {
		return core.Errorf(core.Invalid, "an agent token's repositories are chosen when its member creates it")
	}
	user, err := strconv.ParseInt(subject, 10, 64)
	if err != nil || user <= 0 {
		return core.Errorf(core.Invalid, "a member is named by their GitHub user id")
	}
	_, err = s.memberRow(ctx, tx, workspace, user)
	return err
}

func (s *SQL) SetGrant(ctx context.Context, workspace int64, g core.Grant) (core.Grant, error) {
	if err := core.CheckGrantee(g.SubjectKind, g.Subject); err != nil {
		return core.Grant{}, err
	}
	if g.Access != core.AccessRead && g.Access != core.AccessWrite {
		return core.Grant{}, core.Errorf(core.Invalid, "access must be read or write")
	}
	err := s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		if err := s.granteeIn(ctx, tx, workspace, g.SubjectKind, g.Subject); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM repos WHERE hash = ? AND workspace_id = ?"), g.Repo, workspace).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return core.Errorf(core.NotFound, "repository %s not found", g.Repo)
		}
		res, err := tx.ExecContext(ctx, s.q("UPDATE repo_grants SET access = ? WHERE workspace_id = ? AND subject_kind = ? AND subject = ? AND repo = ?"),
			g.Access, workspace, g.SubjectKind, g.Subject, g.Repo)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			if _, err = tx.ExecContext(ctx, s.q("INSERT INTO repo_grants (workspace_id, subject_kind, subject, repo, access) VALUES (?, ?, ?, ?, ?)"),
				workspace, g.SubjectKind, g.Subject, g.Repo, g.Access); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, workspace, core.AuditGrantSet, g)
	})
	if err != nil {
		return core.Grant{}, err
	}
	return g, nil
}

func (s *SQL) RemoveGrant(ctx context.Context, workspace int64, kind, subject, repo string) error {
	if err := core.CheckGrantee(kind, subject); err != nil {
		return err
	}
	return s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ? AND repo = ?"),
			workspace, kind, subject, repo)
		if err := mustAffect(res, err, "no grant of %s to %s %s", repo, kind, subject); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditGrantRemove, core.Grant{SubjectKind: kind, Subject: subject, Repo: repo})
	})
}

func (s *SQL) RepoAccess(ctx context.Context, workspace int64, kind, subject, repo string) (string, error) {
	var access string
	err := s.db.QueryRowContext(ctx, s.q("SELECT access FROM repo_grants WHERE workspace_id = ? AND subject_kind = ? AND subject = ? AND repo = ?"),
		workspace, kind, subject, repo).Scan(&access)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return access, err
}

func (s *SQL) RepoWorkspace(ctx context.Context, hash string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return id, err
}
