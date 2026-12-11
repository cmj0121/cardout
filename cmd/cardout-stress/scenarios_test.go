package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/e2ekit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// realEnv makes TestRunRealCardout build cardout and run the scenarios against it with their
// real thresholds; without it plain go test, and so make test and make test-pg, skip them.
const realEnv = "CARDOUT_STRESS_REAL"

var (
	buildOnce sync.Once
	buildDir  string
	builtBin  string
	buildErr  error
)

// realCardout builds ./cmd/cardout once for the package's tests, into buildDir, which TestMain
// removes after them.
func realCardout(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cardout-stress-test-")
		if err != nil {
			buildErr = err
			return
		}
		buildDir, builtBin = dir, filepath.Join(dir, "cardout")
		var out bytes.Buffer
		if err := e2ekit.Build(context.Background(), builtBin, &out); err != nil {
			buildErr = fmt.Errorf("%v: %s", err, out.Bytes())
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return builtBin
}

// TestRunRealCardout runs the sse_fanout, concurrent_writes and webhook scenarios against a real
// cardout, on SQLite and, with CARDOUT_TEST_PG_DSN, on PostgreSQL. It runs only with
// CARDOUT_STRESS_REAL=1: it is a stress run, which plain CI leaves to make stress.
func TestRunRealCardout(t *testing.T) {
	if os.Getenv(realEnv) != "1" {
		t.Skip(realEnv + "=1 is not set")
	}
	dbs := []string{"sqlite"}
	if os.Getenv("CARDOUT_TEST_PG_DSN") != "" {
		dbs = append(dbs, "postgres")
	}
	t.Setenv("CARDOUT_STRESS_PG_DSN", "")
	for _, db := range dbs {
		t.Run(db, func(t *testing.T) {
			cli := CLI{DB: db, Out: t.TempDir(), Cardout: realCardout(t), Rounds: 1, Timeout: 5 * time.Minute,
				Scenario: []string{sseName, writesName, webhookName}}
			code, stdout, stderr := runFake(t, cli)
			if code != 0 {
				t.Fatalf("run = %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
			}
			rep := readReport(t, cli.Out)
			if len(rep.Scenarios) != 3 {
				t.Fatalf("report = %+v", rep)
			}
			for _, s := range rep.Scenarios {
				if !s.Pass || len(s.Checks) == 0 || s.Requests == 0 {
					t.Errorf("%s = %+v", s.Name, s)
				}
			}
			if w := rep.Scenarios[2].Metrics; w["github_calls"] == 0 {
				t.Errorf("webhook made no GitHub calls: %v", w)
			}
		})
	}
}

func TestSelectScenarios(t *testing.T) {
	got, err := selectScenarios([]string{webhookName, cardWaitName})
	if err != nil || len(got) != 2 || got[0].name != cardWaitName || got[1].name != webhookName {
		t.Fatalf("selectScenarios = %v, %v", got, err)
	}
	if all, _ := selectScenarios(nil); len(all) != len(scenarios) {
		t.Fatalf("selectScenarios(nil) = %d scenarios", len(all))
	}
}

func TestInconsistency(t *testing.T) {
	passed := "2026-12-05T00:00:00.000Z"
	good := cardState{Status: "verifying", PassedAt: &passed}
	good.Pick = &struct {
		Agent string `json:"agent"`
	}{Agent: "a"}
	for _, k := range []string{"queue", "pick", "status", "status", "comment", "status", "pass"} {
		ev := good.Activity
		ev = append(ev, struct {
			Kind  string `json:"kind"`
			Actor struct {
				Name string `json:"name"`
			} `json:"actor"`
		}{Kind: k})
		ev[len(ev)-1].Actor.Name = "a"
		if k == "queue" {
			ev[len(ev)-1].Actor.Name = "someone"
		}
		good.Activity = ev
	}
	if why := good.inconsistency("a"); why != "" {
		t.Fatalf("a good card: %s", why)
	}
	bad := good
	bad.Status, bad.PassedAt, bad.Pick = "processing", nil, nil
	bad.Activity = append(bad.Activity[:len(bad.Activity):len(bad.Activity)], bad.Activity[1])
	bad.Activity[len(bad.Activity)-1].Actor.Name = "b"
	want := "status processing, passed false; not held by a; a pick by b; 2 pick events, want 1"
	if why := bad.inconsistency("a"); why != want {
		t.Fatalf("inconsistency = %q, want %q", why, want)
	}
}

func TestStreamChange(t *testing.T) {
	st := &stream{seen: map[string]time.Time{}}
	at := time.Now()
	st.change(`{"kind":"cards","keys":["K1"]}`, at)
	st.change(`{"kind":"cards","keys":["K1","K2"]}`, at.Add(time.Second))
	st.change(`{"kind":"resync"}`, at)
	st.change(`not json`, at)
	if got, ok := st.got("K1"); !ok || !got.Equal(at) {
		t.Fatalf("K1 = %v, %t", got, ok)
	}
	if _, ok := st.got("K3"); ok || st.resyncs != 1 || len(st.seen) != 2 {
		t.Fatalf("stream = %+v", st)
	}
}

func TestParallel(t *testing.T) {
	var mu sync.Mutex
	seen := map[int]bool{}
	parallel(10, 3, func(i int) { mu.Lock(); seen[i] = true; mu.Unlock() })
	if len(seen) != 10 {
		t.Fatalf("parallel ran %d", len(seen))
	}
	parallel(0, 3, func(int) { t.Fatal("ran with n 0") })
}

// stubBoard is a cardout that gets every check wrong: it accepts every event stream and every
// webhook, never streams a change, and lets every agent pick every card but never pass one.
func stubBoard(t *testing.T) *target {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "stub", Version: "0"}, nil)
	type in = map[string]any
	type out struct {
		Status    string `json:"status"`
		PickToken string `json:"pick_token"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "card_pick"}, func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, out, error) {
		return nil, out{Status: "queued", PickToken: "t"}, nil
	})
	for _, name := range []string{"card_status", "card_comment"} {
		mcp.AddTool(s, &mcp.Tool{Name: name}, func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, out, error) {
			return nil, out{}, nil
		})
	}
	mcp.AddTool(s, &mcp.Tool{Name: "card_pass"}, func(context.Context, *mcp.CallToolRequest, in) (*mcp.CallToolResult, out, error) {
		return nil, out{}, errors.New("invalid: only a verifying card can pass")
	})
	var mu sync.Mutex
	next := 0
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%s 0\n", streamsMetric)
	})
	mux.HandleFunc("POST /api/v1/repos", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"hash":"ABCD1234"}`)
	})
	mux.HandleFunc("POST /api/v1/repos/{hash}/cards", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		next++
		n := next
		mu.Unlock()
		fmt.Fprintf(w, `{"key":"CO-ABCD1234-%d"}`, n)
	})
	mux.HandleFunc("POST /api/v1/cards/{key}/queue", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /api/v1/cards/{key}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"key":%q,"status":"processing"}`, r.PathValue("key"))
	})
	mux.HandleFunc("GET /api/v1/repos/{hash}/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "retry: 3000\n\nevent: ready\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /webhooks/github", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"status":"accepted","checks":1}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &target{c: &client{base: srv.URL, hc: srv.Client()}, gh: fakeGitHub(), secret: "s"}
}

func TestSSEFailsAgainstAStub(t *testing.T) {
	old, oldCards := settleTimeout, sseCards
	settleTimeout, sseCards = 100*time.Millisecond, 3
	t.Cleanup(func() { settleTimeout, sseCards = old, oldCards })
	s, err := runSSE(context.Background(), stubBoard(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.Metrics["over_cap_accepted"] != 2 || s.Metrics["missed_events"] == 0 ||
		!strings.Contains(strings.Join(s.Failures, "\n"), "a stream past the repo cap was accepted") {
		t.Fatalf("sse_fanout = %+v", s)
	}
}

func TestWritesFailAgainstAStub(t *testing.T) {
	oldAgents, oldCards := writeAgents, writeCards
	writeAgents, writeCards = 2, 2
	t.Cleanup(func() { writeAgents, writeCards = oldAgents, oldCards })
	s, err := runWrites(context.Background(), stubBoard(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(s.Failures, "\n")
	if s.Errors == 0 || s.Metrics["inconsistent_cards"] != 2 || !strings.Contains(all, "that cardout-stress-") ||
		!strings.Contains(all, "card_pass CO-ABCD1234-1: invalid: only a verifying card can pass") {
		t.Fatalf("concurrent_writes = %+v", s)
	}
}

func TestWebhookFailsAgainstAStub(t *testing.T) {
	oldN, oldBad := webhookDeliveries, badSignatures
	webhookDeliveries, badSignatures = 4, 2
	t.Cleanup(func() { webhookDeliveries, badSignatures = oldN, oldBad })
	s, err := runWebhook(context.Background(), stubBoard(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.Metrics["duplicates_processed"] != 4 || s.Metrics["bad_signature_accepted"] != 2 ||
		!strings.Contains(strings.Join(s.Failures, "\n"), "2 pull request guards set only 0 commit statuses") {
		t.Fatalf("webhook = %+v", s)
	}
}

func TestScenariosSurfaceSetupErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	tg := &target{c: &client{base: srv.URL, hc: http.DefaultClient}, gh: fakeGitHub()}
	ctx := context.Background()
	for name, run := range map[string]func(context.Context, *target, int) (*Scenario, error){
		sseName: runSSE, writesName: runWrites, webhookName: runWebhook,
	} {
		if _, err := run(ctx, tg, 1); err == nil {
			t.Errorf("%s on a closed server = nil error", name)
		}
	}
	if _, _, _, err := tg.c.openStream(ctx, "X"); err == nil {
		t.Error("openStream on a closed server = nil error")
	}
	if _, err := tg.c.sendWebhook(ctx, "", "push", "d", nil); err == nil {
		t.Error("sendWebhook on a closed server = nil error")
	}
	if err := linkInstallation(ctx, e2ekit.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "none.db")}); err == nil {
		t.Error("linkInstallation on a database without the schema = nil error")
	}
}
