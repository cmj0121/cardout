package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

var d8Tools = []string{
	"card_block", "card_close", "card_comment", "card_fail", "card_file", "card_file_tree",
	"card_get", "card_link", "card_list", "card_pass", "card_pick", "card_release", "card_renew",
	"card_status", "card_tree", "merge_due", "merge_report", "repo_register", "repo_rules",
	"repo_sync",
}

// mcpServer serves the full handler stack (guard and headers included) on a loopback httptest server.
func mcpServer(t *testing.T) *httptest.Server {
	t.Helper()
	return mcpServerWith(t, newFakeReader())
}

// mcpServerWith is mcpServer reading repositories through rd.
func mcpServerWith(t *testing.T, rd *fakeReader) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	guard, err := hostGuard(newTestServer(zerolog.Nop(), openStore(t), WithReader(rd)), srv.Listener.Addr().String(), "", zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = securityHeaders(guard)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func mcpSession(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	sess, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url + "/mcp"}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func callTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func call[T any](t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res := callTool(t, sess, name, args)
	if res.IsError {
		t.Fatalf("%s: tool error %s", name, resultText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: decode %s: %v", name, b, err)
	}
	return out
}

func resultText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}

func callFail(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, code string) {
	t.Helper()
	res := callTool(t, sess, name, args)
	if !res.IsError || !strings.HasPrefix(resultText(res), code+": ") {
		t.Fatalf("%s: isError = %v, text = %q, want %s: ...", name, res.IsError, resultText(res), code)
	}
}

func TestMCPListTools(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || strings.Contains(tool.Description, "\n") {
			t.Errorf("%s: description %q is not one line", tool.Name, tool.Description)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, d8Tools) {
		t.Fatalf("tools = %v, want %v", names, d8Tools)
	}
}

func TestMCPRemovedMergeToolsSayWhere(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	for _, name := range []string{"merge_due", "merge_report"} {
		res := callTool(t, sess, name, map[string]any{"agent": "claude", "repo": repoA, "landed": []string{"x"}})
		if !res.IsError || resultText(res) != "invalid: the merge check now runs on the server; add this repository's URL on the board (Repo setup)" {
			t.Fatalf("%s: isError = %v, text = %q", name, res.IsError, resultText(res))
		}
	}
}

func TestMCPToolsEndToEnd(t *testing.T) {
	rd := newFakeReader()
	rd.setErr("https://example.invalid/cmj/cardout", &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	sess := mcpSession(t, mcpServerWith(t, rd).URL)
	const agent = "claude"
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": agent}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	repo := call[store.Repo](t, sess, "repo_register", a("name", "cardout", "url", "https://example.invalid/cmj/cardout"))
	if repo.Hash != repoA || repo.Name != "cardout" {
		t.Fatalf("repo = %+v", repo)
	}
	callFail(t, sess, "repo_register", a("name", "again", "url", "https://example.invalid/cmj/cardout.git"), "conflict")

	synced := call[repoSyncOut](t, sess, "repo_sync", a("repo", repoA, "rules_yaml",
		"version: 1\nrepo:\n  hash: "+repoA+"\nverify:\n  - make test\nblocked:\n  max_retries: 3\n"))
	if synced.Repo.Hash != repoA || synced.Source != "agent" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) {
		t.Fatalf("repo_sync = %+v", synced)
	}
	if synced.Rules.Parallel != 3 {
		t.Errorf("repo_sync parallel = %d, want 3", synced.Rules.Parallel)
	}
	rules := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": repoA})
	if rules.Parallel != 3 {
		t.Errorf("repo_rules parallel = %d, want 3", rules.Parallel)
	}
	if rules.MaxRetries != 3 || rules.Repo.Hash != repoA || rules.Repo.URL == nil || rules.Repo.ReadStatus != "unreadable" {
		t.Fatalf("repo_rules = %+v", rules)
	}

	task := call[store.Card](t, sess, "card_file", a("repo", repoA, "type", "task", "subject", "first", "ac", []string{"works"}))
	if task.Key != ka(1) || task.Status != "initial" {
		t.Fatalf("card_file = %+v", task)
	}
	tree := call[store.Node](t, sess, "card_file_tree", a("repo", repoA, "root", map[string]any{
		"type": "epic", "subject": "epic",
		"children": []any{map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}}},
	}))
	if tree.Card.Key != ka(2) || len(tree.Children) != 1 || tree.Children[0].Card.Key != ka(3) {
		t.Fatalf("card_file_tree = %+v", tree)
	}

	list := call[struct {
		Cards []map[string]any `json:"cards"`
	}](t, sess, "card_list", map[string]any{"repo": repoA, "parent": ka(2)})
	if len(list.Cards) != 1 || list.Cards[0]["key"] != ka(3) {
		t.Fatalf("card_list parent = %+v", list.Cards)
	}
	if _, ok := list.Cards[0]["activity"]; ok {
		t.Error("card_list includes activity")
	}
	all := call[cardListOut](t, sess, "card_list", map[string]any{"repo": repoA, "type": []string{"task"}})
	if len(all.Cards) != 2 {
		t.Fatalf("card_list type = %d cards", len(all.Cards))
	}
	found := call[cardListOut](t, sess, "card_list", map[string]any{"repo": repoA, "q": "CHIL"})
	if len(found.Cards) != 1 || found.Cards[0].Key != ka(3) {
		t.Fatalf("card_list q = %+v", found.Cards)
	}
	callFail(t, sess, "card_list", map[string]any{"repo": repoA, "q": strings.Repeat("x", 201)}, "invalid")
	if got := call[store.Node](t, sess, "card_tree", map[string]any{"key": ka(2)}); len(got.Children) != 1 {
		t.Fatalf("card_tree = %+v", got)
	}

	key := ka(1)
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	if c := call[store.Card](t, sess, "card_pick", k()); c.Pick == nil || c.Pick.Agent != agent {
		t.Fatalf("card_pick = %+v", c)
	}
	callFail(t, sess, "card_pick", map[string]any{"agent": "other", "key": key}, "conflict")
	callFail(t, sess, "card_status", map[string]any{"agent": "other", "key": key, "to": "planning", "text": "x"}, "forbidden")
	call[store.Card](t, sess, "card_renew", k())
	callFail(t, sess, "card_link", map[string]any{"agent": "other", "key": key, "branch": "feat/x"}, "forbidden")
	callFail(t, sess, "card_link", k(), "invalid")
	callFail(t, sess, "card_link", k("branch", "-x"), "invalid")
	callFail(t, sess, "card_link", k("pr", "not a url"), "invalid")
	if c := call[store.Card](t, sess, "card_link", k("branch", "feat/x")); c.Branch == nil || *c.Branch != "feat/x" || c.PR != nil {
		t.Fatalf("card_link branch = %+v", c)
	}
	pr := "https://github.com/cmj/cardout/pull/7"
	if c := call[store.Card](t, sess, "card_link", k("pr", pr)); *c.Branch != "feat/x" || c.PR == nil || *c.PR != pr ||
		c.Activity[len(c.Activity)-1].Kind != "link" {
		t.Fatalf("card_link pr = %+v", c)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		if c := call[store.Card](t, sess, "card_status", k("to", to, "text", "to "+to)); c.Status != to {
			t.Fatalf("card_status %s = %s", to, c.Status)
		}
	}
	callFail(t, sess, "card_status", k("to", "merged", "text", "no"), "invalid")
	call[store.Card](t, sess, "card_comment", k("text", "note"))
	if c := call[store.Card](t, sess, "card_fail", k("text", "red")); c.Status != "processing" || c.VerifyFailures != 1 {
		t.Fatalf("card_fail = %+v", c)
	}
	call[store.Card](t, sess, "card_status", k("to", "verifying", "text", "again"))
	if c := call[store.Card](t, sess, "card_pass", k("text", "green")); c.PassedAt == nil {
		t.Fatalf("card_pass = %+v", c)
	}
	got := call[store.Card](t, sess, "card_get", map[string]any{"key": key})
	if got.Status != "verifying" || got.PassedAt == nil || len(got.Activity) == 0 {
		t.Fatalf("card_get = %+v", got)
	}

	key = ka(3)
	call[store.Card](t, sess, "card_pick", k())
	if c := call[store.Card](t, sess, "card_release", k()); c.Pick != nil {
		t.Fatalf("card_release = %+v", c)
	}
	call[store.Card](t, sess, "card_pick", k())
	if c := call[store.Card](t, sess, "card_block", k("text", "stuck")); c.Status != "blocked" {
		t.Fatalf("card_block = %+v", c)
	}

	key = call[store.Card](t, sess, "card_file", a("repo", repoA, "type", "bug", "subject", "bug", "ac", []string{"fixed"})).Key
	call[store.Card](t, sess, "card_pick", k())
	if c := call[store.Card](t, sess, "card_close", k("text", "wontfix")); c.Status != "closed" {
		t.Fatalf("card_close = %+v", c)
	}
}

func TestMCPErrorCodes(t *testing.T) {
	sess := mcpSession(t, mcpServer(t).URL)
	callFail(t, sess, "card_get", map[string]any{"key": ka(9)}, "not_found")
	callFail(t, sess, "card_pick", map[string]any{"agent": "  ", "key": ka(1)}, "invalid")
	callFail(t, sess, "card_pick", map[string]any{"agent": strings.Repeat("a", store.MaxAgentName+1), "key": ka(1)}, "invalid")
	call[store.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "A", "url": "https://example.invalid/t/a"})
	call[store.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "name": "B", "url": "https://example.invalid/t/b"})
	call[store.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": repoB, "type": "story", "subject": "s"})
	callFail(t, sess, "card_file", map[string]any{"agent": "a", "repo": repoA, "type": "task", "subject": "t",
		"parent": "CO-" + repoB + "-1"}, "cross_repo")
	callFail(t, sess, "card_pick", map[string]any{"agent": "a", "key": "CO-" + repoB + "-1"}, "forbidden")
}

func TestMCPRepoRegisterReadsRemote(t *testing.T) {
	rd := newFakeReader()
	const url = "https://github.com/cmj/cardout"
	rd.setFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\nverify:\n  - go test ./...\n")
	sess := mcpSession(t, mcpServerWith(t, rd).URL)

	repo := call[store.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "git@github.com:CMJ/cardout.git"})
	if repo.Hash != repoA || repo.Name != "cmj/cardout" || repo.URL == nil || *repo.URL != url || repo.ReadStatus != "ok" ||
		repo.RulesHash == nil || *repo.RulesHash != "1234ABCD" || repo.LastReadAt == nil {
		t.Fatalf("repo_register = %+v", repo)
	}
	rd.setErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	probes := len(rd.probed())
	res := callTool(t, sess, "repo_register", map[string]any{"agent": "a", "url": url + ".git"})
	if !res.IsError || resultText(res) != "conflict: repository "+url+" already exists as "+repoA {
		t.Fatalf("duplicate = %v %q", res.IsError, resultText(res))
	}
	if n := len(rd.probed()); n != probes {
		t.Errorf("duplicate probed %d times", n-probes)
	}
	rd.setErr(url, nil)
	if res := callTool(t, sess, "repo_register", map[string]any{"agent": "a", "hash": repoB, "url": "https://github.com/x/y"}); !res.IsError {
		t.Fatal("repo_register accepted a hash")
	}

	rd.setFile(url, "version: 1\nverify:\n  - make test\n")
	synced := call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": repoA, "rules_yaml": "version: 1\nverify:\n  - ignored\n"})
	if synced.Source != "remote" || !slices.Equal(synced.Rules.Verify, []string{"make test"}) || synced.Repo.RulesHash != nil {
		t.Fatalf("repo_sync remote = %+v", synced)
	}

	rd.setErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	callFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": repoA}, "invalid")
	synced = call[repoSyncOut](t, sess, "repo_sync", map[string]any{"agent": "a", "repo": repoA, "rules_yaml": "version: 1\nverify:\n  - from agent\n"})
	if synced.Source != "agent" || !slices.Equal(synced.Rules.Verify, []string{"from agent"}) ||
		synced.Repo.ReadStatus != "unreadable" || synced.Repo.LastReadError == nil || !strings.Contains(*synced.Repo.LastReadError, "auth") {
		t.Fatalf("repo_sync agent = %+v", synced)
	}
	callFail(t, sess, "repo_sync", map[string]any{"agent": "a", "repo": repoC, "rules_yaml": "version: 1\n"}, "not_found")

	// repo_rules reads what the board stored: it neither reads the repository nor shows the token.
	rd.setErr(url, nil)
	rd.setFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\n")
	res = callTool(t, sess, "repo_rules", map[string]any{"repo": repoA})
	if res.IsError || strings.Contains(resultText(res), `"token"`) {
		t.Fatalf("repo_rules = %v %q", res.IsError, resultText(res))
	}
	got := call[repoRulesOut](t, sess, "repo_rules", map[string]any{"repo": repoA})
	if !slices.Equal(got.Verify, []string{"from agent"}) || got.Repo.URL == nil || *got.Repo.URL != url ||
		got.Repo.ReadStatus != "unreadable" || got.Repo.RulesHash != nil || *got.Repo.LastReadAt != *synced.Repo.LastReadAt {
		t.Fatalf("repo_rules = %+v", got)
	}
	callFail(t, sess, "repo_rules", map[string]any{"repo": repoC}, "not_found")
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"0"}}}`

func mcpRequest(t *testing.T, method, url, host, session, body string) *http.Response {
	t.Helper()
	return mcpDo(t, http.DefaultClient, method, url, host, session, body)
}

func mcpDo(t *testing.T, c *http.Client, method, url, host, session, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s /mcp: %v", method, err)
	}
	return resp
}

// openSSE initializes a session over raw HTTP and opens its standalone SSE GET stream.
func openSSE(t *testing.T, c *http.Client, url string) (session string, stream *http.Response) {
	t.Helper()
	resp := mcpDo(t, c, http.MethodPost, url, "", "", initBody)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	session = resp.Header.Get("Mcp-Session-Id")
	if resp.StatusCode != http.StatusOK || session == "" {
		t.Fatalf("initialize: status %d, session %q", resp.StatusCode, session)
	}
	resp = mcpDo(t, c, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("initialized: status %d", resp.StatusCode)
	}
	stream = mcpDo(t, c, http.MethodGet, url, "", session, "")
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET: status %d, content type %q", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	return session, stream
}

func TestMCPPostGetDelete(t *testing.T) {
	url := mcpServer(t).URL
	session, stream := openSSE(t, http.DefaultClient, url)

	resp := mcpRequest(t, http.MethodDelete, url, "", session, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: status %d", resp.StatusCode)
	}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, stream.Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("SSE stream still open after DELETE")
	}
	stream.Body.Close()

	resp = mcpRequest(t, http.MethodPost, url, "", session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST after DELETE: status %d, want 404", resp.StatusCode)
	}
}

func TestMCPIsExplicitRoute(t *testing.T) {
	url := mcpServer(t).URL
	resp := mcpRequest(t, http.MethodGet, url, "", "", "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || strings.Contains(string(body), "<html") {
		t.Fatalf("GET /mcp without session: status %d, body %q (served by NoRoute?)", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("security headers missing on /mcp")
	}
}

func TestMCPHostGuard(t *testing.T) {
	url := mcpServer(t).URL
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(url, "http://"))

	for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
		resp := mcpRequest(t, http.MethodPost, url, host+":"+port, "", initBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Host %s: status %d, want 200 (SDK and hostGuard must agree)", host, resp.StatusCode)
		}
	}
	for _, host := range []string{"evil.example:" + port, "127.0.0.1:1", "127.0.0.2:" + port} {
		resp := mcpRequest(t, http.MethodPost, url, host, "", initBody)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("Host %s: status %d, want 403", host, resp.StatusCode)
		}
	}

	req, _ := http.NewRequest(http.MethodPost, url+"/mcp", strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Origin", "http://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign Origin: status %d, want 403", resp.StatusCode)
	}
}

func TestMCPShutdownWithOpenSSE(t *testing.T) {
	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), openStore(t)), zerolog.New(addrs))
	}()

	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := openSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil (graceful shutdown)", err)
		}
		if d := time.Since(start); d >= shutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, shutdownTimeout)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
}

func TestMCPBodyCap(t *testing.T) {
	url := mcpServer(t).URL
	pad := strings.Repeat("x", mcpMaxBody)
	body := strings.Replace(initBody, `"capabilities":{}`, `"capabilities":{},"pad":"`+pad+`"`, 1)
	resp := mcpRequest(t, http.MethodPost, url, "", "", body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST: status %d, want 413", resp.StatusCode)
	}
}

// TestMCPSSEOutlivesReadTimeout is a guard, not a regression test that can go red:
// Go 1.27 net/http already clears the read deadline when it starts the background
// read, so the stream outlives ReadTimeout even without stopStreams lifting it.
func TestMCPSSEOutlivesReadTimeout(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })

	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), openStore(t)), zerolog.New(addrs))
	}()
	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := openSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, stream.Body); close(closed) }()
	select {
	case <-closed:
		t.Fatal("SSE stream ended within the read timeout window")
	case <-time.After(4 * readTimeout):
	}

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
		if d := time.Since(start); d >= shutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, shutdownTimeout)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("SSE stream still open after shutdown")
	}
}
