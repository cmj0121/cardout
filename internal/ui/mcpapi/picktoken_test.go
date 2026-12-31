package mcpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// pickTokenServer serves MCP and the REST API over one store, logging at debug level into logs.
func pickTokenServer(t *testing.T) (*httptest.Server, *apptest.LogBuf) {
	t.Helper()
	logs := &apptest.LogBuf{}
	logger := zerolog.New(logs).Level(zerolog.DebugLevel)
	return uitest.Serve(t, logger, uitest.NewServer(logger, apptest.OpenStore(t))), logs
}

// rest sends a REST request as the board's person and returns the status and body.
func rest(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

var holderTools = []string{
	"card_block", "card_close", "card_comment", "card_fail", "card_link", "card_pass", "card_release", "card_renew", "card_status",
}

func TestMCPHolderToolsRequirePickToken(t *testing.T) {
	srv, _ := pickTokenServer(t)
	sess := uitest.MCPSession(t, srv.URL)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		in, _ := tool.InputSchema.(map[string]any)
		required, _ := in["required"].([]any)
		needs := slices.Contains(required, any("pick_token"))
		// card_comment without a token is a reply.
		if want := slices.Contains(holderTools, tool.Name) && tool.Name != "card_comment"; needs != want {
			t.Errorf("%s: pick_token required = %v, want %v", tool.Name, needs, want)
		}
		if tool.Name == "card_pick" {
			out, _ := tool.OutputSchema.(map[string]any)
			props, _ := out["properties"].(map[string]any)
			if _, ok := props["pick_token"]; !ok {
				t.Errorf("card_pick output schema has no pick_token: %v", props)
			}
		}
	}
}

func TestMCPPickTokenGuardsHolderTools(t *testing.T) {
	srv, logs := pickTokenServer(t)
	sess := uitest.MCPSession(t, srv.URL)
	const agent = "claude-1"
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", a("name", "A", "url", "https://example.invalid/t/a"))
	for range 2 {
		uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"}))
	}
	key := apptest.KeyA(1)
	if code, body := rest(t, srv, "POST", "/api/v1/cards/"+key+"/queue", `{}`); code != http.StatusOK {
		t.Fatalf("REST queue = %d %s", code, body)
	}
	events := uitest.OpenEvents(t, srv.URL, apptest.RepoA)

	picked := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", a("key", key))
	tok := picked.PickToken
	if tok == "" || picked.Pick == nil || picked.Pick.Agent != agent {
		t.Fatalf("card_pick = %+v", picked)
	}
	if b := events.Next(t); strings.Contains(b, tok) {
		t.Fatalf("SSE event after pick carries the token: %q", b)
	}

	// Every holder tool refuses a token that is not the pick's, without echoing either.
	h := func(token string, kv ...any) map[string]any {
		return a(append([]any{"key", key, "pick_token", token}, kv...)...)
	}
	args := map[string][]any{
		"card_status": {"to", "planning", "text", "x"}, "card_link": {"branch", "feat/x"},
		"card_comment": {"text", "x"}, "card_fail": {"text", "x"}, "card_pass": {"text", "x"},
		"card_block": {"text", "x"}, "card_close": {"text", "x"}, "card_release": {}, "card_renew": {},
	}
	const forged = "forged-token"
	for _, name := range holderTools {
		for _, bad := range []string{"", forged, tok[:len(tok)-1]} {
			res := uitest.CallTool(t, sess, name, h(bad, args[name]...))
			text := uitest.ResultText(res)
			if !res.IsError || !strings.HasPrefix(text, "forbidden: ") {
				t.Errorf("%s with token %q: isError = %v, text = %q, want forbidden", name, bad, res.IsError, text)
			}
			if strings.Contains(text, tok) || bad != "" && strings.Contains(text, bad) {
				t.Errorf("%s: error %q leaks a token", name, text)
			}
		}
		res := uitest.CallTool(t, sess, name, a(append([]any{"key", key}, args[name]...)...))
		if !res.IsError || !strings.Contains(uitest.ResultText(res), "pick_token") {
			t.Errorf("%s without pick_token: isError = %v, text = %q", name, res.IsError, uitest.ResultText(res))
		}
	}

	// Another session using the same agent name cannot act without the pick's token.
	other := uitest.MCPSession(t, srv.URL)
	for _, step := range []struct {
		tool string
		kv   []any
	}{
		{"card_status", []any{"to", "planning", "text", "move"}},
		{"card_comment", []any{"text", "hijack"}},
		{"card_pass", []any{"text", "green"}},
		{"card_fail", []any{"text", "red"}},
		{"card_release", nil},
	} {
		uitest.CallFail(t, other, step.tool, h(forged, step.kv...), "forbidden")
	}
	uitest.CallFail(t, other, "card_pick", a("key", key), "conflict")

	// The holder's token still works, from its own session or any other.
	for _, to := range []string{"planning", "processing"} {
		if c := uitest.Call[core.Card](t, sess, "card_status", h(tok, "to", to, "text", to)); c.Status != to {
			t.Fatalf("card_status %s = %s", to, c.Status)
		}
	}
	if b := events.Next(t); strings.Contains(b, tok) {
		t.Fatalf("SSE event after a holder action carries the token: %q", b)
	}
	uitest.Call[core.Card](t, other, "card_comment", h(tok, "text", "from a new session"))

	// The token appears nowhere after the pick: not in reads, the REST API or the log.
	reads := []string{uitest.ResultText(uitest.CallTool(t, sess, "card_get", map[string]any{"key": key})),
		uitest.ResultText(uitest.CallTool(t, sess, "card_list", map[string]any{"repo": apptest.RepoA}))}
	for _, path := range []string{"/api/v1/cards/" + key, "/api/v1/repos/" + apptest.RepoA + "/cards", "/api/v1/cards/" + key + "/tree"} {
		code, body := rest(t, srv, "GET", path, "")
		if code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, code, body)
		}
		reads = append(reads, body)
	}
	for i, r := range reads {
		if strings.Contains(r, tok) || strings.Contains(r, "pick_token") {
			t.Errorf("read %d carries the token: %s", i, r)
		}
	}
	if log := logs.String(); log == "" || strings.Contains(log, tok) {
		t.Errorf("server log is empty or carries the token")
	}
}

func TestBoardActionsNeedNoPickToken(t *testing.T) {
	srv, _ := pickTokenServer(t)
	sess := uitest.MCPSession(t, srv.URL)
	const agent = "claude-1"
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", a("name", "A", "url", "https://example.invalid/t/a"))
	for range 3 {
		uitest.Call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"}))
	}
	post := func(key, op, body string) string {
		t.Helper()
		code, out := rest(t, srv, "POST", "/api/v1/cards/"+key+"/"+op, body)
		if code != http.StatusOK {
			t.Fatalf("REST %s %s = %d %s", op, key, code, out)
		}
		return out
	}
	for _, k := range []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3)} {
		post(k, "queue", `{}`)
	}
	post(apptest.KeyA(3), "unqueue", `{}`)

	// A person comments on and closes a card an agent holds.
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", a("key", apptest.KeyA(1))).PickToken
	post(apptest.KeyA(1), "comments", `{"text":"from the board"}`)
	if out := post(apptest.KeyA(1), "close", `{"text":"not needed"}`); !strings.Contains(out, `"status":"closed"`) || strings.Contains(out, tok) {
		t.Fatalf("REST close = %s", out)
	}

	// A person unblocks a card its holder blocked.
	tok = uitest.Call[mcpapi.PickOut](t, sess, "card_pick", a("key", apptest.KeyA(2))).PickToken
	uitest.Call[core.Card](t, sess, "card_block", a("key", apptest.KeyA(2), "pick_token", tok, "text", "need a decision"))
	if out := post(apptest.KeyA(2), "unblock", `{"to":"planning","text":"decided"}`); !strings.Contains(out, `"status":"planning"`) {
		t.Fatalf("REST unblock = %s", out)
	}
}
