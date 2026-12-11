//go:build e2e

// Package e2e runs a real cardout serve end to end. Its tests carry the e2e build tag, so
// go test ./... leaves them out; make e2e runs them.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/e2ekit"
)

// mergeDeadline bounds how long the merge check may take to mark the card merged after the
// push webhook.
const mergeDeadline = 30 * time.Second

// TestAgentFlow walks a task the way an agent does, over /mcp, from its pick to verifying and
// a pass, then pushes a commit with its trailer and sends the push webhook, and waits for the
// merge check to mark it merged. It runs on SQLite, and on PostgreSQL when
// CARDOUT_TEST_PG_DSN is set.
func TestAgentFlow(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "cardout")
	if err := e2ekit.Build(context.Background(), bin, os.Stderr); err != nil {
		t.Fatal(err)
	}
	t.Run("sqlite", func(t *testing.T) { agentFlow(t, bin, "sqlite", "") })
	t.Run("postgres", func(t *testing.T) {
		admin := e2ekit.AdminDSN()
		if admin == "" {
			t.Skipf("skipping PostgreSQL: %s is not set", e2ekit.PGEnv)
		}
		agentFlow(t, bin, "postgres", admin)
	})
}

func agentFlow(t *testing.T, bin, driver, admin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b := startBoard(t, ctx, bin, driver, admin)

	var repo struct {
		Hash string `json:"hash"`
	}
	b.api(ctx, http.MethodPost, "/repos", map[string]string{"url": b.gh.RepoURL()}, &repo)
	if err := e2ekit.LinkInstallation(ctx, b.db, e2ekit.FakeInstallation, b.gh.Owner); err != nil {
		t.Fatal(err)
	}
	epic := b.file(ctx, repo.Hash, "epic", "e2e epic", nil)
	story := b.file(ctx, repo.Hash, "story", "e2e story", &epic)
	task := b.file(ctx, repo.Hash, "task", "e2e task", &story)
	b.api(ctx, http.MethodPost, "/cards/"+task+"/queue", map[string]string{}, nil)

	sess := b.session(ctx)
	var pick struct {
		Status    string `json:"status"`
		PickToken string `json:"pick_token"`
	}
	b.tool(ctx, sess, "card_pick", map[string]any{"agent": "e2e-agent-1", "key": task, "model": "e2e-model"}, &pick)
	if pick.PickToken == "" || pick.Status != "queued" {
		t.Fatalf("card_pick = status %q, token set %v; want queued with a token", pick.Status, pick.PickToken != "")
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		var card struct {
			Status string `json:"status"`
		}
		b.tool(ctx, sess, "card_status", map[string]any{"agent": "e2e-agent-1", "key": task, "pick_token": pick.PickToken, "to": to, "text": "e2e: " + to}, &card)
		if card.Status != to {
			t.Fatalf("card_status to %s = %q", to, card.Status)
		}
	}
	b.tool(ctx, sess, "card_pass", map[string]any{"agent": "e2e-agent-1", "key": task, "pick_token": pick.PickToken, "text": "e2e: passed"}, nil)

	_, ans, err := b.gh.PushTrailer(ctx, b.srv.URL, "feat: e2e agent flow", "Cardout", task)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Code != http.StatusAccepted {
		t.Fatalf("push webhook = %d %s", ans.Code, ans.Body)
	}

	deadline := time.Now().Add(mergeDeadline)
	var card struct {
		Status string `json:"status"`
	}
	for {
		b.api(ctx, http.MethodGet, "/cards/"+task, nil, &card)
		if card.Status == "merged" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is %q %s after the push webhook; want merged", task, card.Status, mergeDeadline)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// board is a running cardout serve with its database and the fake GitHub it reads.
type board struct {
	t   *testing.T
	srv *e2ekit.Server
	db  e2ekit.Database
	gh  *e2ekit.GitHub
	hc  *http.Client
}

// startBoard starts a fake GitHub and cardout serve on driver's database. Its log goes to a
// directory of its own that is removed when the test passes and kept, its path logged, when it
// fails.
func startBoard(t *testing.T, ctx context.Context, bin, driver, admin string) *board {
	t.Helper()
	dir := t.TempDir()
	logDir, err := os.MkdirTemp("", "cardout-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logDir, "cardout.log")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("cardout serve log: %s", logPath)
			return
		}
		_ = os.RemoveAll(logDir)
	})

	gh, err := e2ekit.NewGitHub(ctx, dir, "e2e-owner", "e2e-repo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gh.Close)
	db, drop, err := e2ekit.Prepare(ctx, driver, dir, admin, "e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Errorf("drop the database: %v", err)
		}
	})
	srv, err := e2ekit.Start(ctx, e2ekit.Options{Bin: bin, Dir: dir, Env: append(gh.Env(), db.Env()...), LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	return &board{t: t, srv: srv, db: db, gh: gh, hc: &http.Client{Timeout: 30 * time.Second}}
}

// api sends body as JSON to the card API path and decodes the answer into out; anything but
// a 2xx answer fails the test.
func (b *board) api(ctx context.Context, method, path string, body, out any) {
	b.t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			b.t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.srv.URL+"/api/v1"+path, r)
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.hc.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		b.t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			b.t.Fatalf("%s %s: decode %s: %v", method, path, raw, err)
		}
	}
}

// file files a card of type typ in repo beneath parent (nil for none) and returns its key.
func (b *board) file(ctx context.Context, repo, typ, subject string, parent *string) string {
	b.t.Helper()
	var card struct {
		Key string `json:"key"`
	}
	b.api(ctx, http.MethodPost, "/repos/"+repo+"/cards", map[string]any{
		"type": typ, "subject": subject, "summary": "cardout e2e", "ac": []string{"e2e"}, "parent": parent,
	}, &card)
	return card.Key
}

// session opens an MCP session on /mcp, closed when the test ends.
func (b *board) session(ctx context.Context) *mcp.ClientSession {
	b.t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "cardout-e2e", Version: "0"}, nil)
	sess, err := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: b.srv.URL + "/mcp", HTTPClient: b.hc}, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// tool calls the MCP tool name and decodes its JSON answer into out; a tool error fails the
// test.
func (b *board) tool(ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any, out any) {
	b.t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		b.t.Fatalf("%s: %v", name, err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if res.IsError {
		b.t.Fatalf("%s: %s", name, text.String())
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text.String()), out); err != nil {
			b.t.Fatalf("%s: decode %s: %v", name, text.String(), err)
		}
	}
}
