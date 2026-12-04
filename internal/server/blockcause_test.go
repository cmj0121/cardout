package server

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/store"
)

// blockMissingAC queues key, which has no acceptance criteria, and picks it, so the server
// blocks it with the missing_ac cause.
func blockMissingAC(t *testing.T, st store.Store, key string) {
	t.Helper()
	ctx := context.Background()
	human := store.Actor{Kind: "human", Name: "cmj"}
	if _, err := st.QueueCard(ctx, key, "", human); err != nil {
		t.Fatal(err)
	}
	c, err := st.PickCard(ctx, key, store.Actor{Kind: "agent", Name: "claude"})
	if err != nil || c.Status != "blocked" {
		t.Fatalf("pick = %s, %v", c.Status, err)
	}
}

func TestAPICardBlockCause(t *testing.T) {
	e := newAPI(t)
	e.seed(t)
	if got := ok[map[string]any](t, e, "GET", "/api/v1/cards/"+ka(3), "", 200); got["blockCause"] != nil {
		t.Fatalf("blockCause before = %v", got["blockCause"])
	}
	blockMissingAC(t, e.st, ka(3))
	if got := ok[map[string]any](t, e, "GET", "/api/v1/cards/"+ka(3), "", 200); got["blockCause"] != store.BlockMissingAC {
		t.Fatalf("blockCause blocked = %v", got["blockCause"])
	}
	got := ok[map[string]any](t, e, "POST", "/api/v1/cards/"+ka(3)+"/unblock", `{"to":"initial","text":"add AC first"}`, 200)
	if v, present := got["blockCause"]; !present || v != nil {
		t.Fatalf("blockCause after unblock = %v, present %v", v, present)
	}
}

func TestMCPCardBlockCause(t *testing.T) {
	st := openStore(t)
	sess := mcpSession(t, mcpServerOn(t, st, WithReader(newFakeReader())).URL)
	call[store.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "url": "https://example.invalid/t/a"})
	c := call[store.Card](t, sess, "card_file", map[string]any{"agent": "claude", "repo": repoA, "type": "task", "subject": "no AC"})
	blockMissingAC(t, st, c.Key)
	got := call[map[string]any](t, sess, "card_get", map[string]any{"key": c.Key})
	if got["blockCause"] != store.BlockMissingAC {
		t.Fatalf("card_get blockCause = %v", got["blockCause"])
	}
}
