package mcpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/ui/mcpapi"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

func TestMCPCardWait(t *testing.T) {
	mcpapi.FastWait(t)
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "bot"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	for _, typ := range []string{"task", "bug", "story", "task"} {
		uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", typ, "subject", typ, "ac", []string{"ok"}))
	}
	wait := func(kv ...any) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", m)
		var keys []string
		for _, c := range out.Cards {
			if c.Activity != nil {
				t.Errorf("card_wait %s includes activity", c.Key)
			}
			keys = append(keys, c.Key)
		}
		return keys
	}

	start := time.Now()
	if got := wait(); got != nil {
		t.Fatalf("card_wait with only initial cards = %v", got)
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("card_wait timed out after %v, want 1s", d)
	}

	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", apptest.KeyA(1)))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", apptest.KeyA(2)))
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", apptest.KeyA(4)))
	tok := uitest.Call[mcpapi.PickOut](t, sess, "card_pick", with("key", apptest.KeyA(4))).PickToken
	start = time.Now()
	if got := wait(); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2)}) {
		t.Fatalf("card_wait = %v, want %s,%s (unpicked tasks and bugs only)", got, apptest.KeyA(1), apptest.KeyA(2))
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("card_wait took %v with cards ready", d)
	}
	if got := wait("exclude", []string{apptest.KeyA(1)}); !slices.Equal(got, []string{apptest.KeyA(2)}) {
		t.Fatalf("card_wait exclude = %v", got)
	}
	if got := wait("exclude", []string{apptest.KeyA(1), apptest.KeyA(2)}); got != nil {
		t.Fatalf("card_wait all excluded = %v", got)
	}

	released := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_release", Arguments: with("key", apptest.KeyA(4), "pick_token", tok)})
		if err == nil && res.IsError {
			err = errors.New(uitest.ResultText(res))
		}
		released <- err
	}()
	if got := wait("exclude", []string{apptest.KeyA(1), apptest.KeyA(2)}, "timeout_seconds", 5); !slices.Equal(got, []string{apptest.KeyA(4)}) {
		t.Fatalf("card_wait mid-wait = %v, want %s", got, apptest.KeyA(4))
	}
	if err := <-released; err != nil {
		t.Fatalf("card_release: %v", err)
	}

	for _, s := range []int{-1, 121} {
		uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": s}, "invalid")
	}
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "exclude": make([]string, 501)}, "invalid")
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "queued_by": "agent"}, "invalid")
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoB}, "not_found")
}

func TestMCPCardWaitQueuedBy(t *testing.T) {
	mcpapi.FastWait(t)
	st := apptest.OpenStore(t)
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	for range 4 {
		uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}
	ctx := context.Background()
	human, bot := core.Actor{Kind: "human", Name: "local"}, core.Actor{Kind: "agent", Name: "bot"}
	steps := []struct {
		key string
		fn  func(context.Context, string, string, core.Actor) ([]core.Card, error)
		by  core.Actor
	}{
		{apptest.KeyA(1), st.QueueCard, human},
		{apptest.KeyA(2), st.QueueCard, bot},
		{apptest.KeyA(3), st.QueueCard, human}, {apptest.KeyA(3), st.UnqueueCard, human}, {apptest.KeyA(3), st.QueueCard, bot},
		{apptest.KeyA(4), st.QueueCard, bot}, {apptest.KeyA(4), st.UnqueueCard, bot}, {apptest.KeyA(4), st.QueueCard, human},
	}
	for _, s := range steps {
		if _, err := s.fn(ctx, s.key, "", s.by); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(queuedBy string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1}
		if queuedBy != "" {
			m["queued_by"] = queuedBy
		}
		var keys []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	for _, by := range []string{"", "human"} {
		if got := wait(by); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(4)}) {
			t.Fatalf("card_wait queued_by %q = %v, want %s,%s (last queued by a person)", by, got, apptest.KeyA(1), apptest.KeyA(4))
		}
	}
	if got := wait("any"); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3), apptest.KeyA(4)}) {
		t.Fatalf("card_wait queued_by any = %v", got)
	}
}

// TestMCPCardWaitRepos checks card_wait and card_list over several repositories: only ones the caller
// can access, every one of them when none is named, and card_wait interleaving them by queue time.
func TestMCPCardWaitRepos(t *testing.T) {
	mcpapi.FastWait(t)
	var tick atomic.Int64
	clock := func() time.Time {
		return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(tick.Add(1)) * time.Second)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path, sqlstore.WithClock(clock))
	sess := uitest.MCPSession(t, uitest.MCPServerOn(t, st).URL)
	for _, u := range []string{"a", "b", "c"} {
		uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/" + u})
	}
	kb := func(id int) string { return "CO-" + apptest.RepoB + "-" + strconv.Itoa(id) }
	kc := "CO-" + apptest.RepoC + "-1"
	for _, repo := range []string{apptest.RepoA, apptest.RepoA, apptest.RepoA, apptest.RepoB, apptest.RepoB, apptest.RepoC} {
		uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": repo, "type": "task", "subject": "t", "ac": []string{"ok"}})
	}
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	for _, k := range []string{apptest.KeyA(1), kb(1), apptest.KeyA(2), kb(2), apptest.KeyA(3), kc} {
		if _, err := st.QueueCard(ctx, k, "", human); err != nil {
			t.Fatal(err)
		}
	}
	// apptest.RepoC moves to another workspace, out of the agent token's reach
	uitest.AddWorkspace(t, path, "acme", nil)
	apptest.ExecAt(t, path, "UPDATE repos SET workspace_id = (SELECT id FROM workspaces WHERE slug = 'acme') WHERE hash = ?", apptest.RepoC)

	keys := func(tool string, args map[string]any) []string {
		t.Helper()
		var out []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, tool, args).Cards {
			if !strings.HasPrefix(c.Key, "CO-"+c.Repo+"-") {
				t.Errorf("%s: %s carries repo %q", tool, c.Key, c.Repo)
			}
			out = append(out, c.Key)
		}
		return out
	}
	wait := func(kv ...any) []string {
		t.Helper()
		m := map[string]any{"timeout_seconds": 1}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return keys("card_wait", m)
	}

	interleaved := []string{apptest.KeyA(1), kb(1), apptest.KeyA(2), kb(2), apptest.KeyA(3)}
	for _, args := range [][]any{
		{"repos", []string{apptest.RepoA, apptest.RepoB}},
		{"repos", []string{apptest.RepoB, apptest.RepoA}},
		{"repo", apptest.RepoA, "repos", []string{apptest.RepoB, apptest.RepoA}},
		{},
		{"repos", []string{}},
	} {
		if got := wait(args...); !slices.Equal(got, interleaved) {
			t.Fatalf("card_wait %v = %v, want %v (interleaved by queue time)", args, got, interleaved)
		}
	}
	if got := wait("repo", apptest.RepoA); !slices.Equal(got, []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3)}) {
		t.Fatalf("card_wait repo = %v", got)
	}
	if got := wait("repos", []string{apptest.RepoB}, "exclude", []string{kb(1)}); !slices.Equal(got, []string{kb(2)}) {
		t.Fatalf("card_wait repos exclude = %v", got)
	}
	added := make(chan string, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		var c core.Card
		r, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/t/d"})
		if err == nil {
			c, err = st.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "t", AC: []string{"ok"}}, human)
		}
		if err == nil {
			_, err = st.QueueCard(ctx, c.Key, "", human)
		}
		if err != nil {
			t.Error(err)
		}
		added <- c.Key
	}()
	kd := <-added
	if got := wait("exclude", interleaved, "timeout_seconds", 5); len(got) != 1 || got[0] != kd {
		t.Fatalf("card_wait over every repository missed one registered mid-wait: %v", got)
	}
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repos": []string{apptest.RepoC}, "timeout_seconds": 1}, "not_found")
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoC}, "timeout_seconds": 1}, "not_found")
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repos": make([]string, 101), "timeout_seconds": 1}, "invalid")

	concatenated := []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3), kb(1), kb(2)}
	if got := keys("card_list", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoB}}); !slices.Equal(got, concatenated) {
		t.Fatalf("card_list repos = %v, want %v", got, concatenated)
	}
	if got, want := keys("card_list", map[string]any{}), append(concatenated, kd); !slices.Equal(got, want) {
		t.Fatalf("card_list every repository = %v, want %v", got, want)
	}
	if got := keys("card_list", map[string]any{"repo": apptest.RepoB}); !slices.Equal(got, []string{kb(1), kb(2)}) {
		t.Fatalf("card_list repo = %v", got)
	}
	uitest.CallFail(t, sess, "card_list", map[string]any{"repos": []string{apptest.RepoA, apptest.RepoC}}, "invalid")
	uitest.CallFail(t, sess, "card_list", map[string]any{"repos": make([]string, 101)}, "invalid")

	// a page fills across the repositories in order; next_cursor continues it in the repository it stopped in
	walk := func(args map[string]any) [][]string {
		t.Helper()
		var pages [][]string
		for range 10 {
			out := uitest.Call[mcpapi.CardListOut](t, sess, "card_list", args)
			var page []string
			for _, c := range out.Cards {
				page = append(page, c.Key)
			}
			pages = append(pages, page)
			if out.NextCursor == "" {
				return pages
			}
			args["cursor"] = out.NextCursor
		}
		t.Fatal("card_list never ended")
		return nil
	}
	if got, want := walk(map[string]any{"limit": 2}), [][]string{{apptest.KeyA(1), apptest.KeyA(2)}, {apptest.KeyA(3), kb(1)}, {kb(2), kd}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("card_list pages of 2 = %v, want %v", got, want)
	}
	// a page that ends with a repository continues with the next one
	if got, want := walk(map[string]any{"repos": []string{apptest.RepoA, apptest.RepoB}, "limit": 3}), [][]string{{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3)}, {kb(1), kb(2)}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("card_list pages of 3 = %v, want %v", got, want)
	}
	if got := walk(map[string]any{"repos": []string{apptest.RepoB}, "type": []string{"task"}, "limit": 1}); len(got) != 2 {
		t.Fatalf("card_list filtered pages = %v", got)
	}
	// a cursor naming a repository out of reach is not found, as naming it is; one outside the list is invalid
	uitest.CallFail(t, sess, "card_list", map[string]any{"cursor": mcpapi.ListCursor(apptest.RepoC, "")}, "not_found")
	uitest.CallFail(t, sess, "card_list", map[string]any{"repos": []string{apptest.RepoB}, "cursor": mcpapi.ListCursor(apptest.RepoA, "")}, "invalid")
	uitest.CallFail(t, sess, "card_list", map[string]any{"repo": apptest.RepoA, "cursor": mcpapi.ListCursor(apptest.RepoA, "!")}, "invalid")
	for _, args := range []map[string]any{{"cursor": "nope"}, {"cursor": "AQ"}, {"limit": 1001}, {"limit": -1}} {
		uitest.CallFail(t, sess, "card_list", args, "invalid")
	}
}

// waitersGauge reads cardout_mcp_waiters from srv's metrics.
func waitersGauge(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	res, err := http.Get(srv.URL + surface.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "cardout_mcp_waiters "); ok {
			return v
		}
	}
	t.Fatalf("no cardout_mcp_waiters in %s", b)
	return ""
}

// untilGauge waits for the waiters gauge to read want.
func untilGauge(t *testing.T, srv *httptest.Server, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if waitersGauge(t, srv) == want {
			return
		}
	}
	t.Fatalf("cardout_mcp_waiters = %s, want %s", waitersGauge(t, srv), want)
}

func TestMCPCardWaitCapAndDrain(t *testing.T) {
	mcpapi.FastWait(t)
	mcpapi.SetMaxWaiters(t, 1)
	d := &reqctx.Drain{}
	srv := uitest.MCPServerOn(t, apptest.OpenStore(t), server.WithDrain(d))
	sess := uitest.MCPSession(t, srv.URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	args := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 30}

	type result struct {
		out mcpapi.CardListOut
		d   time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_wait", Arguments: args})
		var out mcpapi.CardListOut
		if err == nil && !res.IsError {
			b, _ := json.Marshal(res.StructuredContent)
			err = json.Unmarshal(b, &out)
		}
		if err != nil || res.IsError {
			out.Cards = nil
		}
		done <- result{out, time.Since(start)}
	}()
	untilGauge(t, srv, "1")
	uitest.CallFail(t, sess, "card_wait", args, "busy")

	d.Start()
	select {
	case r := <-done:
		if r.out.Cards == nil || len(r.out.Cards) != 0 {
			t.Fatalf("card_wait on drain = %+v, want an empty list", r.out)
		}
		if r.d > 10*time.Second {
			t.Fatalf("card_wait on drain took %v", r.d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("card_wait did not return on drain")
	}
	untilGauge(t, srv, "0")

	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}})
	uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(1)})
	start := time.Now()
	out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "queued_by": "any", "timeout_seconds": 30})
	if len(out.Cards) != 0 || time.Since(start) > time.Second {
		t.Fatalf("card_wait while draining = %+v after %v, want an empty list at once", out, time.Since(start))
	}
}

// TestMCPCardWaitWokenByTheServer: on a served board a waiting card_wait answers as soon as a
// card is queued, woken by the store's own change with the fallback tick an hour away.
func TestMCPCardWaitWokenByTheServer(t *testing.T) {
	mcpapi.WaitEvery(t, time.Millisecond, time.Hour)
	srv := uitest.MCPServer(t)
	sess, queuer := uitest.MCPSession(t, srv.URL), uitest.MCPSession(t, srv.URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": apptest.RepoA, "type": "task", "subject": "t", "ac": []string{"ok"}})
	type result struct {
		keys []string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "card_wait", Arguments: map[string]any{"repo": apptest.RepoA, "queued_by": "any", "timeout_seconds": 30}})
		var out mcpapi.CardListOut
		if err == nil && res.IsError {
			err = errors.New(uitest.ResultText(res))
		}
		if err == nil {
			b, _ := json.Marshal(res.StructuredContent)
			err = json.Unmarshal(b, &out)
		}
		var r result
		for _, c := range out.Cards {
			r.keys = append(r.keys, c.Key)
		}
		r.err = err
		done <- r
	}()
	untilGauge(t, srv, "1")
	uitest.Call[mcpapi.CardsOut](t, queuer, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(1)})
	select {
	case r := <-done:
		if r.err != nil || !slices.Equal(r.keys, []string{apptest.KeyA(1)}) {
			t.Fatalf("card_wait = %v, %v; want %s once queued", r.keys, r.err, apptest.KeyA(1))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("card_wait was not woken by the queued card")
	}
}

// TestMCPCardWaitClosedRepo: card_wait offers no card of a repository that waits for a review,
// named or not, and a call already waiting on it answers once it is approved.
func TestMCPCardWaitClosedRepo(t *testing.T) {
	mcpapi.FastWait(t)
	ctx := context.Background()
	human := core.Actor{Kind: "human", Name: "local"}
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path)
	apptest.ExecAt(t, path, "INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)", apptest.RepoA)
	open, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://example.invalid/t/open"})
	if err != nil {
		t.Fatal(err)
	}
	file := func(repo, typ string, parent *string) string {
		t.Helper()
		c, err := st.CreateCard(ctx, core.NewCard{Repo: repo, Type: typ, Subject: typ, AC: []string{"ok"}, Parent: parent}, human)
		if err != nil {
			t.Fatal(err)
		}
		return c.Key
	}
	task, empty, story := file(apptest.RepoA, "task", nil), file(apptest.RepoA, "epic", nil), file(apptest.RepoA, "story", nil)
	beneath, other := file(apptest.RepoA, "task", &story), file(open.Hash, "task", nil)
	for _, key := range []string{task, empty, beneath, other} {
		if _, err := st.QueueCard(ctx, key, "", human); err != nil {
			t.Fatal(err)
		}
	}
	apptest.ExecAt(t, path, "UPDATE cards SET status = 'merged' WHERE key = ?", beneath) // its story waits for a goal verification
	url := "https://example.invalid/t/a"
	if r, err := st.UpdateRepo(ctx, apptest.RepoA, core.RepoPatch{SetURL: true, URL: url, Pending: true}); err != nil || r.Review != core.ReviewPending {
		t.Fatalf("UpdateRepo = %+v, %v, want pending", r, err)
	}

	srv := uitest.MCPServerOn(t, st)
	wait := func(sess *mcp.ClientSession, seconds int, repos ...string) []string {
		keys := []string{}
		args := map[string]any{"repos": repos, "timeout_seconds": seconds, "goals": true, "plan": true}
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", args).Cards {
			keys = append(keys, c.Key)
		}
		slices.Sort(keys)
		return keys
	}
	sess := uitest.MCPSession(t, srv.URL)
	for _, repos := range [][]string{{apptest.RepoA, open.Hash}, {}} {
		if got := wait(sess, 1, repos...); !slices.Equal(got, []string{other}) {
			t.Errorf("card_wait on %v = %v, want only %s", repos, got, other)
		}
	}
	if got := wait(sess, 1, apptest.RepoA); len(got) != 0 {
		t.Errorf("card_wait on a closed repository = %v, want none", got)
	}
	uitest.CallFail(t, sess, "card_pick", map[string]any{"agent": "bot", "key": task}, "not_approved")

	approved := make(chan struct{})
	go func() {
		defer close(approved)
		time.Sleep(100 * time.Millisecond)
		apptest.ExecAt(t, path, "UPDATE repos SET review = 'approved' WHERE hash = ?", apptest.RepoA)
	}()
	want := []string{task, empty, story}
	slices.Sort(want)
	if got := wait(sess, 10, apptest.RepoA); !slices.Equal(got, want) {
		t.Errorf("card_wait once approved = %v, want %v", got, want)
	}
	<-approved
}

func TestMCPCardWaitStop(t *testing.T) {
	mcpapi.FastWait(t)
	stop, stopNow := context.WithCancel(context.Background())
	defer stopNow()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = uitest.Guard(t, zerolog.Nop(), uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), srv.Listener.Addr().String())
	srv.Config.BaseContext = func(net.Listener) context.Context { return reqctx.WithStop(context.Background(), stop) }
	srv.Start()
	t.Cleanup(srv.Close)
	sess := uitest.MCPSession(t, srv.URL)
	uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "bot", "url": "https://example.invalid/t/a"})
	time.AfterFunc(100*time.Millisecond, stopNow)
	start := time.Now()
	out := uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "timeout_seconds": 30})
	if out.Cards == nil || len(out.Cards) != 0 || time.Since(start) > 10*time.Second {
		t.Fatalf("card_wait on stop = %+v after %v, want an empty list at once", out, time.Since(start))
	}
}

// TestMCPCardWaitModel checks card_wait's model filter: with model, only cards whose model it
// matches or with no model; without it, every card as before.
func TestMCPCardWaitModel(t *testing.T) {
	mcpapi.FastWait(t)
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	with := func(kv ...any) map[string]any {
		m := map[string]any{"agent": "claude-run-1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	uitest.Call[core.Repo](t, sess, "repo_register", with("url", "https://example.invalid/t/a"))
	opus := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "opus", "ac", []string{"ok"}, "model", "opus"))
	codex := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "codex", "ac", []string{"ok"}, "model", "gpt-5.1-codex"))
	plain := uitest.Call[core.Card](t, sess, "card_file", with("repo", apptest.RepoA, "type", "task", "subject", "anyone", "ac", []string{"ok"}))
	for _, k := range []string{opus.Key, codex.Key, plain.Key} {
		uitest.Call[mcpapi.CardsOut](t, sess, "card_queue", with("key", k))
	}
	wait := func(model string) []string {
		t.Helper()
		m := map[string]any{"repo": apptest.RepoA, "timeout_seconds": 1, "queued_by": "any"}
		if model != "" {
			m["model"] = model
		}
		var keys []string
		for _, c := range uitest.Call[mcpapi.CardListOut](t, sess, "card_wait", m).Cards {
			keys = append(keys, c.Key)
		}
		return keys
	}
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"", []string{opus.Key, codex.Key, plain.Key}},
		{"claude-opus-5-5", []string{opus.Key, plain.Key}},
		{" Claude-Opus-5-5 ", []string{opus.Key, plain.Key}},
		{"openai/gpt-5.1-codex", []string{codex.Key, plain.Key}},
		{"gpt-5.1", []string{plain.Key}},
		{"claude-sonnet-4-5", []string{plain.Key}},
	} {
		if got := wait(tc.model); !slices.Equal(got, tc.want) {
			t.Errorf("card_wait model %q = %v, want %v", tc.model, got, tc.want)
		}
	}
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "model": "bad model"}, "invalid")
	uitest.CallFail(t, sess, "card_wait", map[string]any{"repo": apptest.RepoA, "model": strings.Repeat("a", core.MaxModel+1)}, "invalid")
}
