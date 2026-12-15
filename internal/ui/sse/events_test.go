package sse_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/sse"
)

func TestAllEventsStream(t *testing.T) {
	st := apptest.OpenStore(t)
	ctx := context.Background()
	for _, u := range []string{"https://example.invalid/t/a", "https://example.invalid/t/b"} {
		if _, err := st.CreateRepo(ctx, core.NewRepo{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(uitest.NewServer(zerolog.Nop(), st))
	t.Cleanup(srv.Close)
	s := uitest.OpenStream(t, srv.URL+"/api/v1/events")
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
		if b := s.Next(t); !strings.Contains(b, `"repo":"`+repo+`"`) || !strings.Contains(b, `"kind":"cards"`) {
			t.Errorf("change for %s = %q", repo, b)
		}
	}
}

func TestEventsUnknownRepo(t *testing.T) {
	uitest.AssertError(t, uitest.NewAPI(t).Do(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/events", ""), "not_found")
}

// cards is what card_queue and card_unqueue answer.
type cards struct {
	Cards []core.Card `json:"cards"`
}

func TestEventsRESTAndMCP(t *testing.T) {
	srv := uitest.MCPServer(t)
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
	s := uitest.OpenEvents(t, srv.URL, apptest.RepoA)

	post("/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"b"}`)
	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"a"}`)
	if c := s.Change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || len(c.Keys) != 1 || c.Keys[0] != apptest.KeyA(1) {
		t.Errorf("REST change = %+v, want cards %s only", c, apptest.KeyA(1))
	}

	sess := uitest.MCPSession(t, srv.URL)
	file := func(repo string) {
		t.Helper()
		uitest.Call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": repo, "type": "task", "subject": "m"})
	}
	file(apptest.RepoB)
	file(apptest.RepoA)
	if c := s.Change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || c.Keys[0] != apptest.KeyA(2) {
		t.Errorf("MCP change = %+v, want cards %s only", c, apptest.KeyA(2))
	}

	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"c"}`)
	if c := s.Change(t); c.Keys[0] != apptest.KeyA(3) {
		t.Errorf("change = %+v, want %s", c, apptest.KeyA(3))
	}

	uitest.Call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "story",
		"children": []any{
			map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}},
			map[string]any{"type": "bug", "subject": "child 2", "ac": []string{"done"}},
		},
	}})
	if c := s.Change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Contains(c.Keys, apptest.KeyA(4)) || !slices.Contains(c.Keys, apptest.KeyA(5)) {
		t.Errorf("MCP tree change = %+v, want cards %s and %s", c, apptest.KeyA(4), apptest.KeyA(5))
	}

	perCard := func(via string) {
		t.Helper()
		for _, want := range []string{apptest.KeyA(5), apptest.KeyA(6)} {
			if c := s.Change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Equal(c.Keys, []string{want}) {
				t.Errorf("%s change = %+v, want cards %s", via, c, want)
			}
		}
	}
	post("/api/v1/cards/"+apptest.KeyA(4)+"/queue", `{}`)
	perCard("REST queue")
	post("/api/v1/cards/"+apptest.KeyA(4)+"/unqueue", `{"text":"later"}`)
	perCard("REST unqueue")
	uitest.Call[cards](t, sess, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP queue")
	uitest.Call[cards](t, sess, "card_unqueue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP unqueue")
}

// serveWithReadTimeout serves the handler of a server with one repo on a loopback port, with the
// read timeout a listener gives every request, and returns its URL.
func serveWithReadTimeout(t *testing.T, d time.Duration) string {
	t.Helper()
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(uitest.NewServer(zerolog.Nop(), st))
	srv.Config.ReadTimeout = d
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestEventsHeartbeatOutlivesReadTimeout(t *testing.T) {
	sse.SetHeartbeat(t, 10*time.Millisecond)
	url := serveWithReadTimeout(t, 50*time.Millisecond)
	s := uitest.OpenEvents(t, url, apptest.RepoA)
	for i := range 20 {
		if b := s.Next(t); b != ": ping" {
			t.Fatalf("block %d = %q, want ping", i, b)
		}
	}
}

// TestSignedOutSessionStreamEnds: signing out ends that session's open event stream at the next
// recheck, while it stays open as long as the session lives.
func TestSignedOutSessionStreamEnds(t *testing.T) {
	sse.SetHeartbeat(t, 20*time.Millisecond)
	e := uitest.NewSvc(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.Wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)

	s := uitest.StreamAs(t, srv.URL+"/api/v1/events", uitest.SecureCookie(e.Owner))
	for range 3 {
		if got := s.Next(t); got != ": ping" {
			t.Fatalf("signed-in stream = %q, want a ping", got)
		}
	}
	if err := e.St.SignOut(context.Background(), e.Owner.Value, false); err != nil {
		t.Fatal(err)
	}
	s.Ends(t)
}

// TestEventsCompleteOnTheWire: a change that names every card its write changed says so with
// "complete":true, and the field is absent from any other change.
func TestEventsCompleteOnTheWire(t *testing.T) {
	srv := uitest.MCPServer(t)
	send := func(method, path, body string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s = %d", method, path, resp.StatusCode)
		}
	}
	send("POST", "/api/v1/repos", `{"url":"https://example.invalid/t/a"}`)
	s := uitest.OpenEvents(t, srv.URL, apptest.RepoA)

	send("POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"story","subject":"s"}`)
	want := `event: change` + "\n" + `data: {"repo":"` + apptest.RepoA + `","kind":"cards","keys":["` + apptest.KeyA(1) + `"],"complete":true}`
	if b := s.Next(t); b != want {
		t.Errorf("a card filed = %q, want %q", b, want)
	}
	send("POST", "/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"t"}`)
	s.Next(t)
	send("PATCH", "/api/v1/cards/"+apptest.KeyA(2), `{"parent":"`+apptest.KeyA(1)+`"}`)
	want = `event: change` + "\n" + `data: {"repo":"` + apptest.RepoA + `","kind":"cards","keys":["` + apptest.KeyA(2) + `"]}`
	if b := s.Next(t); b != want {
		t.Errorf("a card moved beneath another = %q, want %q", b, want)
	}
	send("PATCH", "/api/v1/cards/"+apptest.KeyA(2), `{"subject":"renamed"}`)
	if c := s.Change(t); !c.Complete || !slices.Equal(c.Keys, []string{apptest.KeyA(2)}) {
		t.Errorf("a card renamed = %+v, want complete", c)
	}
}
