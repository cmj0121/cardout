package sqlstore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func TestWebhookDelivery(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	s := openStore(t, WithClock(func() time.Time { return now }))

	for _, bad := range []string{"", strings.Repeat("d", MaxDeliveryID+1)} {
		_, err := s.WebhookDelivery(ctx, bad)
		wantCode(t, err, core.Invalid)
	}
	if fresh, err := s.WebhookDelivery(ctx, "d-1"); err != nil || !fresh {
		t.Fatalf("first delivery = %v, %v", fresh, err)
	}
	// a replay is not fresh, even one scoped to a workspace
	for _, c := range []context.Context{ctx, store.InWorkspace(ctx, core.DefaultWorkspace)} {
		if fresh, err := s.WebhookDelivery(c, "d-1"); err != nil || fresh {
			t.Fatalf("replayed delivery = %v, %v", fresh, err)
		}
	}
	if fresh, err := s.WebhookDelivery(ctx, "d-2"); err != nil || !fresh {
		t.Fatalf("another delivery = %v, %v", fresh, err)
	}
	now = now.Add(WebhookReplayWindow - time.Second)
	if fresh, _ := s.WebhookDelivery(ctx, "d-1"); fresh {
		t.Fatal("a replay within the window is fresh")
	}
	// past the window the id is forgotten and taken once more
	now = now.Add(2 * time.Second)
	if fresh, err := s.WebhookDelivery(ctx, "d-1"); err != nil || !fresh {
		t.Fatalf("delivery after the window = %v, %v", fresh, err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM webhook_deliveries").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows kept = %d, %v; want only the fresh d-1", n, err)
	}
}

// TestWebhookDeliverySeen: looking a delivery up records nothing; it is seen once recorded, and
// no longer past the window.
func TestWebhookDeliverySeen(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	s := openStore(t, WithClock(func() time.Time { return now }))

	for _, bad := range []string{"", strings.Repeat("d", MaxDeliveryID+1)} {
		_, err := s.WebhookDeliverySeen(ctx, bad)
		wantCode(t, err, core.Invalid)
	}
	for range 2 {
		if seen, err := s.WebhookDeliverySeen(ctx, "d-1"); err != nil || seen {
			t.Fatalf("unrecorded delivery seen = %v, %v", seen, err)
		}
	}
	if fresh, err := s.WebhookDelivery(ctx, "d-1"); err != nil || !fresh {
		t.Fatalf("recording after the look-ups = %v, %v; want fresh", fresh, err)
	}
	for _, c := range []context.Context{ctx, store.InWorkspace(ctx, core.DefaultWorkspace)} {
		if seen, err := s.WebhookDeliverySeen(c, "d-1"); err != nil || !seen {
			t.Fatalf("recorded delivery seen = %v, %v", seen, err)
		}
	}
	now = now.Add(WebhookReplayWindow + time.Second)
	if seen, err := s.WebhookDeliverySeen(ctx, "d-1"); err != nil || seen {
		t.Fatalf("delivery past the window seen = %v, %v", seen, err)
	}
}

func TestInstallationWorkspace(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	acme := addWorkspace(t, s, "acme")
	_, err := s.InstallationWorkspace(ctx, 7)
	wantCode(t, err, core.NotFound)
	if _, err := s.LinkInstallation(store.InWorkspace(ctx, acme), acme, core.Installation{ID: 7, Account: "acme"}); err != nil {
		t.Fatal(err)
	}
	// found whatever the context is scoped to
	for _, c := range []context.Context{ctx, store.InWorkspace(ctx, core.DefaultWorkspace)} {
		if ws, err := s.InstallationWorkspace(c, 7); err != nil || ws != acme {
			t.Fatalf("InstallationWorkspace = %d, %v; want %d", ws, err, acme)
		}
	}
}
