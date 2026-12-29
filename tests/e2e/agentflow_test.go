//go:build e2e

// The agent flow: a task worked over MCP from pick to pass, by one agent or by one per step, then
// marked merged by a push webhook.

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/tests/kit"
)

// mergeDeadline bounds how long the merge check may take to mark the card merged after the
// push webhook.
const mergeDeadline = 30 * time.Second

// TestAgentFlow walks a task the way an agent does, over /mcp, from its pick to verifying and
// a pass, then pushes a commit with its trailer and sends the push webhook, and waits for the
// merge check to mark it merged. It starts a cardout serve of its own on the fake GitHub, with
// the binary and database driver TestMain picked.
func TestAgentFlow(t *testing.T) {
	agentFlow(t, binPath, dbName, kit.AdminDSN())
}

func agentFlow(t *testing.T, bin, driver, admin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b := startBoard(t, ctx, bin, driver, admin)

	var repo struct {
		Hash string `json:"hash"`
	}
	b.api(ctx, http.MethodPost, "/repos", map[string]string{"url": b.gh.RepoURL()}, &repo)
	if err := kit.LinkInstallation(ctx, b.db, kit.FakeInstallation, b.gh.Owner); err != nil {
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

	b.land(ctx, task)
}

// stepsRules gives each step of a card an agent and skills of its own, and one of them a model.
const stepsRules = `version: 1
agents:
  steps:
    plan:
      agent: planner
      skills: [e2e:design]
    process:
      agent: builder
      model: sonnet
      skills: [e2e:code, e2e:commit]
    verify:
      agent: checker
      skills: [e2e:review]
`

// TestAgentFlowSteps hands a task from agent to agent, a different one for each step: the
// repository's rules name them, and the card replaces the one that verifies. In each step the
// others can neither see nor pick the card, it does not leave without the step's skills, and the
// move into the next step ends the pick. The last agent passes the card and lands it.
func TestAgentFlowSteps(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b := startBoard(t, ctx, binPath, dbName, kit.AdminDSN())

	if _, err := b.gh.Commit(ctx, "chore: name an agent per step", map[string]string{".cardout.yaml": stepsRules}); err != nil {
		t.Fatal(err)
	}
	var repo struct {
		Hash string `json:"hash"`
	}
	b.api(ctx, http.MethodPost, "/repos", map[string]string{"url": b.gh.RepoURL()}, &repo)
	if err := kit.LinkInstallation(ctx, b.db, kit.FakeInstallation, b.gh.Owner); err != nil {
		t.Fatal(err)
	}
	sess := b.session(ctx)
	var sync struct {
		Source    string `json:"source"`
		RulesFile string `json:"rulesFile"`
	}
	b.tool(ctx, sess, "repo_sync", map[string]any{"agent": "planner-1", "repo": repo.Hash}, &sync)
	if sync.Source != "remote" || sync.RulesFile != "present" {
		t.Fatalf("repo_sync = %+v; want the repository's own file", sync)
	}

	var filed card
	b.api(ctx, http.MethodPost, "/repos/"+repo.Hash+"/cards", map[string]any{
		"type": "task", "subject": "e2e handover", "ac": []string{"e2e"},
		"steps": map[string]any{"verify": map[string]any{"agent": "auditor", "skills": []string{"e2e:audit"}}},
	}, &filed)
	task := filed.Key
	b.api(ctx, http.MethodPost, "/cards/"+task+"/queue", map[string]string{}, nil)

	steps := []struct {
		name, agent, model, source string
		skills                     []string
		wrong                      string   // an agent the step is not for
		moves                      []string // the statuses the holder moves it to, the last out of the step
	}{
		{"plan", "planner", "", "rules", []string{"e2e:design"},
			"builder-1", []string{"planning", "processing"}},
		{"process", "builder", "sonnet", "rules", []string{"e2e:code", "e2e:commit"},
			"planner-1", []string{"verifying"}},
		{"verify", "auditor", "", "step", []string{"e2e:audit"},
			"checker-1", nil},
	}
	for _, s := range steps {
		var got struct {
			Step struct {
				Name     string   `json:"name"`
				Agent    string   `json:"agent"`
				Model    string   `json:"model"`
				Source   string   `json:"source"`
				Skills   []string `json:"skills"`
				Enforced bool     `json:"enforced"`
			} `json:"step"`
		}
		b.tool(ctx, sess, "card_get", map[string]any{"key": task}, &got)
		if st := got.Step; st.Name != s.name || st.Agent != s.agent || st.Model != s.model || st.Source != s.source ||
			!slices.Equal(st.Skills, s.skills) || !st.Enforced {
			t.Fatalf("step = %+v; want %+v", st, s)
		}

		b.refused(ctx, sess, "card_pick", map[string]any{"agent": s.wrong, "key": task, "model": s.model},
			"is for "+s.agent+" agents in its "+s.name+" step")
		if keys := b.ready(ctx, sess, repo.Hash, s.wrong, s.model, 1); len(keys) != 0 {
			t.Fatalf("card_wait offers %s %v in the %s step; want none", s.wrong, keys, s.name)
		}
		agent := s.agent + "-1"
		if s.model != "" {
			b.refused(ctx, sess, "card_pick", map[string]any{"agent": agent, "key": task, "model": "opus"},
				"is for model "+s.model+" in its "+s.name+" step")
		}
		if keys := b.ready(ctx, sess, repo.Hash, agent, s.model, 10); !slices.Equal(keys, []string{task}) {
			t.Fatalf("card_wait offers %s %v in the %s step; want %s", agent, keys, s.name, task)
		}
		var pick struct {
			PickToken string `json:"pick_token"`
		}
		b.tool(ctx, sess, "card_pick", map[string]any{"agent": agent, "key": task, "model": s.model}, &pick)
		// held is a holder's call by the step's agent.
		held := func(more map[string]any) map[string]any {
			args := map[string]any{"agent": agent, "key": task, "pick_token": pick.PickToken, "text": "e2e: " + s.name}
			maps.Copy(args, more)
			return args
		}
		unreported := "skills not reported: " + s.skills[len(s.skills)-1]
		short := s.skills[:len(s.skills)-1]

		if s.name == "verify" {
			b.refused(ctx, sess, "card_pass", held(map[string]any{"skills": short}), unreported)
			b.tool(ctx, sess, "card_pass", held(map[string]any{"skills": s.skills}), nil)
			continue
		}
		if s.name == "process" {
			b.tool(ctx, sess, "card_link", map[string]any{"agent": agent, "key": task, "pick_token": pick.PickToken, "branch": "e2e/handover"}, nil)
		}
		for i, to := range s.moves {
			last := i == len(s.moves)-1
			move := map[string]any{"to": to}
			if last {
				move["skills"] = short
				b.refused(ctx, sess, "card_status", held(move), unreported)
				move["skills"] = s.skills
			}
			var moved struct {
				Status     string `json:"status"`
				HandedOver bool   `json:"handedOver"`
			}
			b.tool(ctx, sess, "card_status", held(move), &moved)
			if moved.Status != to || moved.HandedOver != last {
				t.Fatalf("card_status to %s = %+v; want handed over %v", to, moved, last)
			}
		}
		b.refused(ctx, sess, "card_comment", held(nil), "forbidden")
	}
	b.land(ctx, task)
}

// board is a running cardout serve with its database and the fake GitHub it reads.
type board struct {
	t   *testing.T
	srv *kit.Server
	db  kit.Database
	gh  *kit.GitHub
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

	gh, err := kit.NewGitHub(ctx, dir, "e2e-owner", "e2e-repo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gh.Close)
	db, drop, err := kit.Prepare(ctx, driver, dir, admin, "e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Errorf("drop the database: %v", err)
		}
	})
	srv, err := kit.Start(ctx, kit.Options{Bin: bin, Dir: dir, Env: append(gh.Env(), db.Env()...), LogPath: logPath})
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

// land pushes a commit with the trailer of key, sends its push webhook and waits for the merge
// check to mark the card merged.
func (b *board) land(ctx context.Context, key string) {
	b.t.Helper()
	_, ans, err := b.gh.PushTrailer(ctx, b.srv.URL, "feat: e2e agent flow", "Cardout", key)
	if err != nil {
		b.t.Fatal(err)
	}
	if ans.Code != http.StatusAccepted {
		b.t.Fatalf("push webhook = %d %s", ans.Code, ans.Body)
	}

	deadline := time.Now().Add(mergeDeadline)
	var card struct {
		Status string `json:"status"`
	}
	for {
		b.api(ctx, http.MethodGet, "/cards/"+key, nil, &card)
		if card.Status == "merged" {
			return
		}
		if time.Now().After(deadline) {
			b.t.Fatalf("%s is %q %s after the push webhook; want merged", key, card.Status, mergeDeadline)
		}
		time.Sleep(200 * time.Millisecond)
	}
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

// call calls the MCP tool name and returns its answer's text and whether it is a tool error.
func (b *board) call(ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any) (string, bool) {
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
	return text.String(), res.IsError
}

// tool calls the MCP tool name and decodes its JSON answer into out; a tool error fails the
// test.
func (b *board) tool(ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any, out any) {
	b.t.Helper()
	text, failed := b.call(ctx, sess, name, args)
	if failed {
		b.t.Fatalf("%s: %s", name, text)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(text), out); err != nil {
			b.t.Fatalf("%s: decode %s: %v", name, text, err)
		}
	}
}

// refused calls the MCP tool name, which must answer a tool error that contains want.
func (b *board) refused(ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any, want string) {
	b.t.Helper()
	if text, failed := b.call(ctx, sess, name, args); !failed || !strings.Contains(text, want) {
		b.t.Fatalf("%s = %s (error %v); want an error with %q", name, text, failed, want)
	}
}

// ready returns the keys card_wait offers agent on model in repo, none after seconds without any.
func (b *board) ready(ctx context.Context, sess *mcp.ClientSession, repo, agent, model string, seconds int) []string {
	b.t.Helper()
	var out struct {
		Cards []card `json:"cards"`
	}
	b.tool(ctx, sess, "card_wait", map[string]any{"repo": repo, "agent": agent, "model": model, "timeout_seconds": seconds}, &out)
	keys := []string{}
	for _, c := range out.Cards {
		keys = append(keys, c.Key)
	}
	return keys
}
