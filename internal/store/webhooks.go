package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// WebhookReplayWindow is how long a webhook delivery id is remembered: within it, the same
// delivery is taken once.
const WebhookReplayWindow = 24 * time.Hour

// MaxDeliveryID bounds a webhook delivery id (GitHub sends a UUID).
const MaxDeliveryID = 100

// webhooksLock is the write lock of recording webhook deliveries.
const webhooksLock = "webhooks"

func validDeliveryID(id string) error {
	if id == "" || len(id) > MaxDeliveryID {
		return core.Errorf(core.Invalid, "a delivery id has 1 to %d characters", MaxDeliveryID)
	}
	return nil
}

func (s *SQL) WebhookDeliverySeen(ctx context.Context, id string) (bool, error) {
	if err := validDeliveryID(id); err != nil {
		return false, err
	}
	cutoff := s.now().UTC().Add(-WebhookReplayWindow).Format(core.TimeLayout)
	ctx = context.WithValue(ctx, scopeKey{}, nil)
	var n int
	err := s.db.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM webhook_deliveries WHERE delivery_id = ? AND received_at >= ?"),
		id, cutoff).Scan(&n)
	return n > 0, err
}

func (s *SQL) WebhookDelivery(ctx context.Context, id string) (bool, error) {
	if err := validDeliveryID(id); err != nil {
		return false, err
	}
	now := s.now().UTC()
	cutoff := now.Add(-WebhookReplayWindow).Format(core.TimeLayout)
	ctx = context.WithValue(ctx, scopeKey{}, nil)
	fresh := false
	err := s.write(ctx, webhooksLock, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM webhook_deliveries WHERE received_at < ?"), cutoff); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, s.q("INSERT INTO webhook_deliveries (delivery_id, received_at) VALUES (?, ?) "+
			"ON CONFLICT (delivery_id) DO NOTHING"), id, now.Format(core.TimeLayout))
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
		return 0, core.Errorf(core.NotFound, "installation %d is not linked to a workspace", id)
	}
	return ws, err
}
