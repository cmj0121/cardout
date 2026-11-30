package store

import (
	"context"
	"testing"
	"time"
)

func TestPostgresLeaderLock(t *testing.T) {
	if backend != "postgres" {
		t.Skip("postgres only")
	}
	cfg := testDB(t)
	ctx := context.Background()
	release, err := TryLeader(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := TryLeader(ctx, cfg); CodeOf(err) != Busy {
		t.Fatalf("second lock = %v, want busy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := AcquireLeader(ctx, cfg)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("AcquireLeader succeeded after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AcquireLeader did not return on cancel")
	}
}
