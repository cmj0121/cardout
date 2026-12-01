package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// WebhookReplayWindow is how long a webhook delivery id is remembered: within it, the same
// delivery is taken once.
const WebhookReplayWindow = 24 * time.Hour

// MaxDeliveryID bounds a webhook delivery id (GitHub sends a UUID).
const MaxDeliveryID = 100

// webhooksLock is the write lock of recording webhook deliveries.
const webhooksLock = "webhooks"

func (s *SQL) WebhookDelivery(ctx context.Context, id string) (bool, error) {
	if id == "" || len(id) > MaxDeliveryID {
		return false, fail(Invalid, "a delivery id has 1 to %d characters", MaxDeliveryID)
	}
	now := s.now().UTC()
	cutoff := now.Add(-WebhookReplayWindow).Format(timeLayout)
	ctx = context.WithValue(ctx, scopeKey{}, nil)
	fresh := false
	err := s.write(ctx, webhooksLock, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM webhook_deliveries WHERE received_at < ?"), cutoff); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.q("INSERT INTO webhook_deliveries (delivery_id, received_at) VALUES (?, ?) "+
			"ON CONFLICT (delivery_id) DO NOTHING"), id, now.Format(timeLayout))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		fresh = n == 1
		return err
	})
	return fresh, err
}

func (s *SQL) InstallationWorkspace(ctx context.Context, id int64) (int64, error) {
	ctx = context.WithValue(ctx, scopeKey{}, nil)
	var ws int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT workspace_id FROM installations WHERE installation_id = ?"), id).Scan(&ws)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fail(NotFound, "installation %d is not linked to a workspace", id)
	}
	return ws, err
}
