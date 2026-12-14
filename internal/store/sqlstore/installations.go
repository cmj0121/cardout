// The GitHub App installations linked to workspaces.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// installationsLock is the write lock of linking installations.
const installationsLock = "installations"

func (s *SQL) LinkInstallation(ctx context.Context, workspace int64, in core.Installation) (core.Installation, error) {
	if in.ID <= 0 {
		return core.Installation{}, core.Errorf(core.Invalid, "installationId must be a positive integer")
	}
	account, err := core.RequireText(in.Account, "account", core.MaxInstallationAccount)
	if err != nil {
		return core.Installation{}, err
	}
	out := core.Installation{ID: in.ID, Account: account, CreatedAt: s.stamp()}
	// The installation may be linked to another workspace, which a scoped transaction cannot
	// see; the caller has already been checked to manage workspace.
	ctx = store.Unscoped(ctx)
	err = s.writeIn(ctx, workspace, installationsLock, func(tx *sql.Tx) error {
		var linked int64
		var created string
		err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id, created_at FROM installations WHERE installation_id = ?"), in.ID).
			Scan(&linked, &created)
		switch {
		case err == nil && linked != workspace:
			return core.Errorf(core.Conflict, "installation %d is linked to another workspace", in.ID)
		case err == nil:
			out.CreatedAt = created
			_, err = tx.ExecContext(ctx, s.q("UPDATE installations SET account = ? WHERE installation_id = ?"), account, in.ID)
			return err
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		detail := installationAudit{ID: in.ID, Account: account}
		var old installationAudit
		err = tx.QueryRowContext(ctx, s.q("SELECT installation_id, account FROM installations WHERE workspace_id = ?"), workspace).Scan(&old.ID, &old.Account)
		switch {
		case err == nil:
			detail.Replaced = &old
			if _, err := tx.ExecContext(ctx, s.q("DELETE FROM installations WHERE workspace_id = ?"), workspace); err != nil {
				return err
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if _, err = tx.ExecContext(ctx, s.q("INSERT INTO installations (installation_id, workspace_id, account, created_at) VALUES (?, ?, ?, ?)"),
			in.ID, workspace, account, out.CreatedAt); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditInstallationLink, detail)
	})
	if err != nil {
		return core.Installation{}, err
	}
	return out, nil
}

func (s *SQL) WorkspaceInstallation(ctx context.Context, workspace int64) (core.Installation, error) {
	var in core.Installation
	err := s.db.QueryRowContext(ctx, s.q("SELECT installation_id, account, created_at FROM installations WHERE workspace_id = ?"), workspace).
		Scan(&in.ID, &in.Account, &in.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Installation{}, core.Errorf(core.NotFound, "no GitHub App installation is linked to this workspace")
	}
	return in, err
}

// installationAudit is the audit detail of linking an installation: it and the one it unlinked.
type installationAudit struct {
	ID       int64              `json:"installationId"`
	Account  string             `json:"account"`
	Replaced *installationAudit `json:"replaced,omitempty"`
}

func (s *SQL) InstallationWorkspace(ctx context.Context, id int64) (int64, error) {
	ctx = store.Unscoped(ctx)
	var ws int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT workspace_id FROM installations WHERE installation_id = ?"), id).Scan(&ws)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, core.Errorf(core.NotFound, "installation %d is not linked to a workspace", id)
	}
	return ws, err
}
