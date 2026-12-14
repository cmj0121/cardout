//go:build unix

package sqlstore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func TestSQLiteLeaderLock(t *testing.T) {
	cfg := Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
	ctx := context.Background()
	release, err := TryLeader(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLeader(ctx, cfg); core.CodeOf(err) != core.Busy {
		t.Fatalf("second lock = %v, want busy", err)
	}
	var secondRelease func()
	held := make(chan error, 1)
	go func() {
		rel, _, err := AcquireLeader(ctx, cfg)
		secondRelease = rel
		held <- err
	}()
	select {
	case err := <-held:
		t.Fatalf("AcquireLeader returned while the lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	release()
	select {
	case err := <-held:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AcquireLeader did not take the lock after release")
	}
	if secondRelease == nil {
		t.Fatal("AcquireLeader returned no release")
	}
	secondRelease()
	again, err := TryLeader(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestSQLiteLeaderCancel(t *testing.T) {
	cfg := Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
	release, err := TryLeader(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := AcquireLeader(ctx, cfg)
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
	if _, err := TryLeader(context.Background(), cfg); core.CodeOf(err) != core.Busy {
		t.Fatalf("lock after cancel = %v, want still busy", err)
	}
}
