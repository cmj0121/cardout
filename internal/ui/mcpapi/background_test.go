package mcpapi_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestStatusRecordsVerifyBase: the move to verifying records the default-branch head, and a card
// that comes back to verifying, by its holder or an unblock, keeps the base it first recorded.
func TestStatusRecordsVerifyBase(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1)})
	srv := uitest.MCPServerWith(t, rd)
	sess := uitest.MCPSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", a("url", apptest.RepoURL))
	key := uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", k())
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", k()).PickToken
	h := func(kv ...any) map[string]any { return k(append([]any{"pick_token", tok}, kv...)...) }
	var c core.Card
	for _, to := range []string{"planning", "processing", "verifying"} {
		c = uitest.Call[core.Card](t, sess, "card_status", h("to", to, "text", "to "+to))
		if to != "verifying" && c.VerifyBase != nil {
			t.Fatalf("%s: verify base %v", to, *c.VerifyBase)
		}
	}
	if c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("verify base = %v", c.VerifyBase)
	}

	uitest.Call[core.Card](t, sess, "card_fail", h("text", "red"))
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(2)})
	if c = uitest.Call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "again")); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("re-entered verify base = %v", c.VerifyBase)
	}

	uitest.Call[core.Card](t, sess, "card_block", h("text", "stuck"))
	rd.SetErr(apptest.RepoURL, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(`{"to":"verifying","text":"retry"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("unblock = %d", res.StatusCode)
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": key}); got.Status != "verifying" || got.VerifyBase == nil || *got.VerifyBase != apptest.SHA(1) {
		t.Fatalf("unblocked card = %s, base %v", got.Status, got.VerifyBase)
	}
}

// TestUnblockLandedBaseToClosed: a blocked base unblocked to closed through the API once its
// trailer landed leaves the cards stacked on it as they are.
func TestUnblockLandedBaseToClosed(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now()})
	srv := uitest.MCPServerWith(t, rd)
	sess := uitest.MCPSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", a("url", apptest.RepoURL))
	toks := map[string]string{}
	var keys []string
	for range 2 {
		key := uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
		uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", a("key", key))
		toks[key] = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", a("key", key)).PickToken
		keys = append(keys, key)
	}
	base, top := keys[0], keys[1]
	h := func(key string, kv ...any) map[string]any {
		return a(append([]any{"key", key, "pick_token", toks[key]}, kv...)...)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		uitest.Call[core.Card](t, sess, "card_status", h(top, "to", to, "text", "to "+to))
	}
	uitest.Call[core.Card](t, sess, "card_pass", h(top, "text", "green"))
	uitest.Call[core.Card](t, sess, "card_link", h(top, "stacked_on", base))
	uitest.Call[core.Card](t, sess, "card_block", h(base, "text", "stuck"))
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{base}, At: time.Now()})

	post := func(key, body string) {
		req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("unblock %s = %d", key, res.StatusCode)
		}
	}
	post(base, `{"to":"closed","text":"PR merged"}`)
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": base}); got.Status != "closed" {
		t.Fatalf("base = %s", got.Status)
	}
	if got := uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": top}); got.Status != "verifying" || got.PassedAt == nil {
		t.Fatalf("stacked card = %s, passed %v", got.Status, got.PassedAt)
	}
}

// headReader calls onHead at each read of the default-branch head.
type headReader struct {
	*apptest.Reader
	onHead func()
}

func (r *headReader) Head(ctx context.Context, src gitsrc.Source, branch string) (string, error) {
	r.onHead()
	return r.Reader.Head(ctx, src, branch)
}

// TestHeadReadBeforeMove: card_status reads the head while the card is still processing, so the
// next agent cannot hold it yet; a move from another status reads none.
func TestHeadReadBeforeMove(t *testing.T) {
	st := apptest.OpenStore(t)
	rd := &headReader{Reader: apptest.NewReader()}
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1)})
	srv := uitest.MCPServerOn(t, st, server.WithReader(rd))
	sess := uitest.MCPSession(t, srv.URL)
	key := apptest.KeyA(1)
	var at []string // the card's status at each head read
	rd.onHead = func() {
		c, err := st.GetCard(context.Background(), key)
		if err != nil {
			t.Error(err)
		}
		at = append(at, c.Status)
	}
	in := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", in("url", apptest.RepoURL))
	uitest.Call[core.Card](t, sess, "card_file", in("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"},
		"steps", map[string]any{"verify": map[string]any{"agent": "codex"}}))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", in("key", key))
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", in("key", key)).PickToken
	to := func(status string) map[string]any {
		return in("key", key, "pick_token", tok, "to", status, "text", "to "+status)
	}
	uitest.CallFail(t, sess, "card_status", to("verifying"), "invalid")
	uitest.Call[core.Card](t, sess, "card_status", to("planning"))
	uitest.Call[core.Card](t, sess, "card_status", to("processing"))
	uitest.Call[core.Card](t, sess, "card_link", in("key", key, "pick_token", tok, "branch", "feat/x"))
	if len(at) != 0 {
		t.Fatalf("the head was read %d times before the move to verifying", len(at))
	}
	c := uitest.Call[core.Card](t, sess, "card_status", to("verifying"))
	if !slices.Equal(at, []string{"processing"}) || !c.HandedOver || core.Deref(c.VerifyBase) != apptest.SHA(1) {
		t.Fatalf("head read at %v, handedOver %v, base %v", at, c.HandedOver, c.VerifyBase)
	}

	// an unblock to verifying does the same
	at, key = nil, apptest.KeyA(2)
	uitest.Call[core.Card](t, sess, "card_file", in("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"}))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", in("key", key))
	tok = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", in("key", key)).PickToken
	uitest.Call[core.Card](t, sess, "card_block", in("key", key, "pick_token", tok, "text", "stuck"))
	res, err := srv.Client().Post(srv.URL+"/api/v1/cards/"+key+"/unblock", "application/json", strings.NewReader(`{"to":"verifying","text":"built by hand"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	c = uitest.Call[core.Card](t, sess, "card_get", map[string]any{"key": key})
	if res.StatusCode != 200 || !slices.Equal(at, []string{"blocked"}) || core.Deref(c.VerifyBase) != apptest.SHA(1) {
		t.Fatalf("unblock = %d, head read at %v, base %v", res.StatusCode, at, c.VerifyBase)
	}
}
