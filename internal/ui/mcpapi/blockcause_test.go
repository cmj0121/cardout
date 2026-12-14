package mcpapi_test

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// blockMissingAC queues key, which has no acceptance criteria, and picks it, so the server
// blocks it with the missing_ac cause.
func blockMissingAC(t *testing.T, st store.Store, key string) {
	t.Helper()
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "cmj"}
	if _, err := st.QueueCard(ctx, key, "", human); err != nil {
		t.Fatal(err)
	}
	c, err := st.PickCard(ctx, key, nil, core.Actor{Kind: "agent", Name: "claude"})
	if err != nil || c.Status != "blocked" {
		t.Fatalf("pick = %s, %v", c.Status, err)
	}
}

func TestAPICardBlockCause(t *testing.T) {
	e := uitest.NewAPI(t)
	e.Seed(t)
	if got := uitest.OK[map[string]any](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(3), "", 200); got["blockCause"] != nil {
		t.Fatalf("blockCause before = %v", got["blockCause"])
	}
	blockMissingAC(t, e.St, apptest.KeyA(3))
	if got := uitest.OK[map[string]any](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(3), "", 200); got["blockCause"] != core.BlockMissingAC {
		t.Fatalf("blockCause blocked = %v", got["blockCause"])
	}
	got := uitest.OK[map[string]any](t, e, "POST", "/api/v1/cards/"+apptest.KeyA(3)+"/unblock", `{"to":"initial","text":"add AC first"}`, 200)
	if v, present := got["blockCause"]; !present || v != nil {
		t.Fatalf("blockCause after unblock = %v, present %v", v, present)
	}
}

func TestMCPCardBlockCause(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(apptest.NewReader())).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "url": "https://example.invalid/t/a"})
	c := uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "claude", "repo": apptest.RepoA, "type": "task", "subject": "no AC"})
	blockMissingAC(t, st, c.Key)
	got := uitest.Call[map[string]any](t, sess, "card_get", map[string]any{"key": c.Key})
	if got["blockCause"] != core.BlockMissingAC {
		t.Fatalf("card_get blockCause = %v", got["blockCause"])
	}
}

// TestMCPCardBlockAgentCause: card_block records an agent cause, unknown without one, and
// refuses the server's own causes and any other value without blocking the card.
func TestMCPCardBlockAgentCause(t *testing.T) {
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st, server.WithReader(apptest.NewReader())).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "url": "https://example.invalid/t/a"})
	held := func() map[string]any {
		c := uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "claude", "repo": apptest.RepoA, "type": "task", "subject": "s", "ac": []string{"done"}})
		uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", map[string]any{"agent": "claude", "key": c.Key})
		p := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", map[string]any{"agent": "claude", "key": c.Key})
		return map[string]any{"agent": "claude", "key": c.Key, "pick_token": p.PickToken, "text": "stuck"}
	}
	causeOf := func(key string) any {
		return uitest.Call[map[string]any](t, sess, "card_get", map[string]any{"key": key})["blockCause"]
	}

	for _, cause := range append(slices.Clone(core.AgentBlockCauses), "") {
		in := held()
		if cause != "" {
			in["cause"] = cause
		}
		want := cmp.Or(cause, core.BlockUnknown)
		if c := uitest.Call[core.Card](t, sess, "card_block", in); c.Status != "blocked" || c.BlockCause == nil || *c.BlockCause != want {
			t.Fatalf("card_block cause %q = %s, %v", cause, c.Status, c.BlockCause)
		}
		if got := causeOf(in["key"].(string)); got != want {
			t.Fatalf("card_get blockCause after %q = %v", cause, got)
		}
	}

	in := held()
	for _, cause := range []string{core.BlockRetryLimit, core.BlockMergeLimit, core.BlockReviewLimit, core.BlockMissingAC,
		core.BlockBaseClosed, core.BlockUnknown, "Question", "other"} {
		in["cause"] = cause
		uitest.CallFail(t, sess, "card_block", in, "invalid")
	}
	got := uitest.Call[map[string]any](t, sess, "card_get", map[string]any{"key": in["key"]})
	if got["status"] != "queued" || got["blockCause"] != nil {
		t.Fatalf("after refused causes: status %v, blockCause %v", got["status"], got["blockCause"])
	}
}

// TestMCPCardBlockDescribesCauses: the tool and its cause parameter name every agent cause.
func TestMCPCardBlockDescribesCauses(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Tools, func(tool *mcp.Tool) bool { return tool.Name == "card_block" })
	if i < 0 {
		t.Fatal("no card_block tool")
	}
	schema, err := json.Marshal(res.Tools[i].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &in); err != nil {
		t.Fatal(err)
	}
	for _, cause := range core.AgentBlockCauses {
		if !strings.Contains(res.Tools[i].Description, cause) {
			t.Errorf("card_block description %q lacks %s", res.Tools[i].Description, cause)
		}
		if !strings.Contains(in.Properties["cause"].Description, cause) {
			t.Errorf("cause description %q lacks %s", in.Properties["cause"].Description, cause)
		}
	}
}
