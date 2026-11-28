//go:build unix

package gitsrc

import (
	"context"
	"testing"
	"time"
)

// A timed-out git is killed with its whole process group, so a child holding its output pipe
// (git-remote-https) neither outlives it nor holds run up until WaitDelay.
func TestGitCLITimeoutKillsProcessGroup(t *testing.T) {
	g := testCLI(t)
	g.bin = fakeGit(t, "sleep 30 &\nwait")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := g.run(ctx, "", "fetch")
	wantReason(t, err, ReasonNetwork)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("run returned after %v", d)
	}
}
