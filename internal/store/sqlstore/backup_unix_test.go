//go:build unix

package sqlstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

// TestRestoreReadsTheBackupOnce: the backup is read once, into the copy that is checked and
// put in place, so a file swapped after the check is never restored unchecked. A FIFO serves
// the backup's bytes a single time, as such a swap would leave a second read with other bytes.
func TestRestoreReadsTheBackupOnce(t *testing.T) {
	b := newBackupBoard(t)
	ctx := context.Background()
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(ctx, b.cfg, backup); err != nil {
		t.Fatal(err)
	}
	if err := b.s.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "backup.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	served := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err != nil {
			served <- err
			return
		}
		_, err = f.Write(data)
		served <- errors.Join(err, f.Close())
	}()
	t.Cleanup(func() {
		// a writer still waiting for a reader is let go
		if f, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
	if _, err := Restore(ctx, b.cfg, fifo, time.Now()); err != nil {
		t.Fatalf("Restore from a backup readable once = %v", err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	s := openConfig(t, b.cfg, WithSecret(testBox(t, strings.Repeat("k", 32))))
	if cards, err := s.ListCards(ctx, core.CardFilter{Repo: repoA}); err != nil || len(cards) != 1 {
		t.Fatalf("cards = %+v, %v", cards, err)
	}
}
