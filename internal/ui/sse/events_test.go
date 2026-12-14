package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
)

// setCaps makes the servers the test builds cap their event streams as given.
func setCaps(t *testing.T, total, perWorkspace, perMember, perRepo int) {
	t.Helper()
	old := streamCaps
	streamCaps = notify.Caps{Total: total, Workspace: perWorkspace, Member: perMember, Repo: perRepo}
	t.Cleanup(func() { streamCaps = old })
}

func TestAllEventsStream(t *testing.T) {
	st := apptest.OpenStore(t)
	ctx := context.Background()
	for _, u := range []string{"https://example.invalid/t/a", "https://example.invalid/t/b"} {
		if _, err := st.CreateRepo(ctx, core.NewRepo{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(newTestServer(zerolog.Nop(), st))
	t.Cleanup(srv.Close)
	s := openStream(t, srv.URL+"/api/v1/events")
	for _, repo := range []string{apptest.RepoA, apptest.RepoB} {
		resp, err := http.Post(srv.URL+"/api/v1/repos/"+repo+"/cards", "application/json",
			strings.NewReader(`{"type":"task","subject":"s"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create in %s = %d", repo, resp.StatusCode)
		}
		if b := s.next(t); !strings.Contains(b, `"repo":"`+repo+`"`) || !strings.Contains(b, `"kind":"cards"`) {
			t.Errorf("change for %s = %q", repo, b)
		}
	}
}

func TestEventsUnknownRepo(t *testing.T) {
	assertError(t, newAPI(t).do(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/events", ""), "not_found")
}

func TestEventsStreamCap(t *testing.T) {
	setCaps(t, 64, 64, 64, 1)
	var logs apptest.LogBuf
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newTestServer(zerolog.New(&logs).Level(zerolog.DebugLevel), st))
	t.Cleanup(srv.Close)
	url := srv.URL + "/api/v1/repos/" + apptest.RepoA + "/events"

	s := openEvents(t, srv.URL, apptest.RepoA)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable || body.Error.Code != "unavailable" || body.Error.Message != "too many live streams" {
		t.Fatalf("over the cap = %d %+v (%v), want 503 unavailable", resp.StatusCode, body, err)
	}

	s.resp.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot not freed after the stream closed: status %d", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"event stream started", "event stream ended", `"reason":"client gone"`, `"duration"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log missing %q: %s", want, logs.String())
		}
	}
}

type sseStream struct {
	resp   *http.Response
	blocks chan string
}

func openEvents(t *testing.T, url, repo string) *sseStream {
	t.Helper()
	return openStream(t, url+"/api/v1/repos/"+repo+"/events")
}

func openStream(t *testing.T, url string) *sseStream {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return openStreamOf(t, req)
}

func openStreamOf(t *testing.T, req *http.Request) *sseStream {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for k, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	s := &sseStream{resp: resp, blocks: make(chan string)}
	go func() {
		defer close(s.blocks)
		r := bufio.NewReader(resp.Body)
		var block strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\n" {
				s.blocks <- strings.TrimSuffix(block.String(), "\n")
				block.Reset()
				continue
			}
			block.WriteString(line)
		}
	}()
	if got := s.next(t); got != "retry: 3000" {
		t.Fatalf("first block = %q", got)
	}
	if got := s.next(t); got != "event: ready\ndata: {}" {
		t.Fatalf("second block = %q", got)
	}
	return s
}

func (s *sseStream) next(t *testing.T) string {
	t.Helper()
	select {
	case b, ok := <-s.blocks:
		if !ok {
			t.Fatal("stream ended")
		}
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5s")
	}
	return ""
}

func (s *sseStream) change(t *testing.T) notify.Change {
	t.Helper()
	b := s.next(t)
	data, ok := strings.CutPrefix(b, "event: change\ndata: ")
	if !ok {
		t.Fatalf("block = %q, want a change", b)
	}
	var c notify.Change
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatalf("decode %q: %v", data, err)
	}
	return c
}

func TestEventsRESTAndMCP(t *testing.T) {
	srv := mcpServer(t)
	post := func(path, body string) {
		t.Helper()
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("POST %s = %d", path, resp.StatusCode)
		}
	}
	post("/api/v1/repos", `{"url":"https://example.invalid/t/a"}`)
	post("/api/v1/repos", `{"url":"https://example.invalid/t/b"}`)
	s := openEvents(t, srv.URL, apptest.RepoA)

	post("/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"b"}`)
	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"a"}`)
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || len(c.Keys) != 1 || c.Keys[0] != apptest.KeyA(1) {
		t.Errorf("REST change = %+v, want cards %s only", c, apptest.KeyA(1))
	}

	sess := mcpSession(t, srv.URL)
	file := func(repo string) {
		t.Helper()
		call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": repo, "type": "task", "subject": "m"})
	}
	file(apptest.RepoB)
	file(apptest.RepoA)
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || c.Keys[0] != apptest.KeyA(2) {
		t.Errorf("MCP change = %+v, want cards %s only", c, apptest.KeyA(2))
	}

	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"c"}`)
	if c := s.change(t); c.Keys[0] != apptest.KeyA(3) {
		t.Errorf("change = %+v, want %s", c, apptest.KeyA(3))
	}

	call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "story",
		"children": []any{
			map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}},
			map[string]any{"type": "bug", "subject": "child 2", "ac": []string{"done"}},
		},
	}})
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Contains(c.Keys, apptest.KeyA(4)) || !slices.Contains(c.Keys, apptest.KeyA(5)) {
		t.Errorf("MCP tree change = %+v, want cards %s and %s", c, apptest.KeyA(4), apptest.KeyA(5))
	}

	perCard := func(via string) {
		t.Helper()
		for _, want := range []string{apptest.KeyA(5), apptest.KeyA(6)} {
			if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Equal(c.Keys, []string{want}) {
				t.Errorf("%s change = %+v, want cards %s", via, c, want)
			}
		}
	}
	post("/api/v1/cards/"+apptest.KeyA(4)+"/queue", `{}`)
	perCard("REST queue")
	post("/api/v1/cards/"+apptest.KeyA(4)+"/unqueue", `{"text":"later"}`)
	perCard("REST unqueue")
	call[cardsOut](t, sess, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP queue")
	call[cardsOut](t, sess, "card_unqueue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP unqueue")
}

// runServer starts Run on a loopback port with one repo and returns its URL and stop function.
func runServer(t *testing.T) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), st), zerolog.New(addrs)) }()
	select {
	case addr := <-addrs:
		return "http://" + addr, cancel, done
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	return "", nil, nil
}

func TestEventsHeartbeatOutlivesReadTimeout(t *testing.T) {
	oldHB, oldRT := heartbeat, readTimeout
	heartbeat, readTimeout = 10*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { heartbeat, readTimeout = oldHB, oldRT })

	url, cancel, done := runServer(t)
	s := openEvents(t, url, apptest.RepoA)
	for i := range 20 {
		if b := s.next(t); b != ": ping" {
			t.Fatalf("block %d = %q, want ping", i, b)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEventsEndOnShutdown(t *testing.T) {
	url, cancel, done := runServer(t)
	s := openEvents(t, url, apptest.RepoA)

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
		t.Fatal("Run did not return with an open event stream")
	}
	select {
	case _, ok := <-s.blocks:
		if ok {
			t.Fatal("got a block after shutdown, want end of stream")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream still open after shutdown")
	}
}

// TestSignedOutSessionStreamEnds: signing out ends that session's open event stream at the next
// recheck, while it stays open as long as the session lives.
func TestSignedOutSessionStreamEnds(t *testing.T) {
	old := heartbeat
	heartbeat = 20 * time.Millisecond
	t.Cleanup(func() { heartbeat = old })
	e := newSvcEnv(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)

	s := streamAs(t, srv, "/api/v1/events", e.owner)
	for range 3 {
		if got := s.next(t); got != ": ping" {
			t.Fatalf("signed-in stream = %q, want a ping", got)
		}
	}
	if err := e.st.SignOut(context.Background(), e.owner.Value, false); err != nil {
		t.Fatal(err)
	}
	s.ends(t)
}
