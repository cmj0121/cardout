package store

import (
	"context"
	"database/sql"
	"errors"
)

// Installation is the GitHub App installation linked to a workspace. It holds no secret: the
// server trades the App's key for a short-lived installation token each time it needs one.
type Installation struct {
	ID        int64  `json:"installationId"`
	Account   string `json:"account"` // the GitHub user or organization it is installed on
	CreatedAt string `json:"createdAt"`
}

// MaxInstallationAccount bounds an installation's account login.
const MaxInstallationAccount = 100

// installationsLock is the write lock of linking installations.
const installationsLock = "installations"

func (s *SQL) LinkInstallation(ctx context.Context, workspace int64, in Installation) (Installation, error) {
	if in.ID <= 0 {
		return Installation{}, fail(Invalid, "installationId must be a positive integer")
	}
	account, err := requireText(in.Account, "account", MaxInstallationAccount)
	if err != nil {
		return Installation{}, err
	}
	out := Installation{ID: in.ID, Account: account, CreatedAt: s.stamp()}
	// The installation may be linked to another workspace, which a scoped transaction cannot
	// see; the caller has already been checked to manage workspace.
	ctx = context.WithValue(ctx, scopeKey{}, nil)
	err = s.writeIn(ctx, workspace, installationsLock, func(tx *sql.Tx) error {
		var linked int64
		var created string
		err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id, created_at FROM installations WHERE installation_id = ?"), in.ID).
			Scan(&linked, &created)
		switch {
		case err == nil && linked != workspace:
			return fail(Conflict, "installation %d is linked to another workspace", in.ID)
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
		return s.audit(ctx, tx, workspace, AuditInstallationLink, detail)
	})
	if err != nil {
		return Installation{}, err
	}
	return out, nil
}

func (s *SQL) WorkspaceInstallation(ctx context.Context, workspace int64) (Installation, error) {
	var in Installation
	err := s.db.QueryRowContext(ctx, s.q("SELECT installation_id, account, created_at FROM installations WHERE workspace_id = ?"), workspace).
		Scan(&in.ID, &in.Account, &in.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Installation{}, fail(NotFound, "no GitHub App installation is linked to this workspace")
	}
	return in, err
}

// installationAudit is the audit detail of linking an installation: it and the one it unlinked.
type installationAudit struct {
	ID       int64              `json:"installationId"`
	Account  string             `json:"account"`
	Replaced *installationAudit `json:"replaced,omitempty"`
}
