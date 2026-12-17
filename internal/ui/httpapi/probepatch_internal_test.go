package httpapi

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
)

// TestProbePatchPending: a first URL that would leave the repository pending is checked but not
// probed, and one that would not is probed.
func TestProbePatchPending(t *testing.T) {
	rd := &apptest.CountingReader{Reader: apptest.NewReader()}
	a := &api{st: apptest.OpenStore(t), rd: rd}
	cur := core.Repo{Hash: apptest.RepoA, Review: core.ReviewApproved}
	patch := func(url string, token *string, pending bool) error {
		return a.probePatch(context.Background(), cur.Hash, cur, core.RepoPatch{SetURL: true, URL: url, SetToken: token != nil, Token: token, Pending: pending})
	}
	if err := patch("https://github.com/octo/new", nil, true); err != nil || rd.Reads.Load() != 0 {
		t.Errorf("pending = %v after %d reads, want none", err, rd.Reads.Load())
	}
	if err := patch("https://gitlab.com/octo/new", new("t"), true); core.CodeOf(err) != core.Invalid || rd.Reads.Load() != 0 {
		t.Errorf("token for another host = %v after %d reads", err, rd.Reads.Load())
	}
	if err := patch("https://github.com/octo/new", nil, false); err != nil || rd.Reads.Load() != 1 {
		t.Errorf("approved = %v after %d reads, want 1", err, rd.Reads.Load())
	}
}
