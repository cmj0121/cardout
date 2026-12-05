package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeEnv makes the test binary act as a cardout serve process, so run can start it with
// --cardout os.Args[0]. Its value picks the behaviour: ok, nocap (no card_wait cap), stuck
// (the waiters gauge always reads 0), wrong (card_wait returns another card), deaf (ignores
// SIGTERM) or exit (exits at once).
const fakeEnv = "STRESS_FAKE_CARDOUT"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fakeCardout(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeCardout serves a minimal cardout on serve's --listen until SIGTERM.
func fakeCardout(mode string, args []string) int {
	if mode == "exit" || len(args) == 0 || args[0] != "serve" {
		return 3
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "", "")
	fs.String("data-dir", "", "")
	if fs.Parse(args[1:]) != nil {
		return 3
	}
	srv := &http.Server{Addr: *listen, Handler: newFakeBoard(mode)}
	if mode == "deaf" {
		signal.Ignore(syscall.SIGTERM)
		return serveForever(srv)
	}
	go func() {
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGTERM)
		<-sigs
		_ = srv.Shutdown(context.Background())
	}()
	return serveForever(srv)
}

func serveForever(srv *http.Server) int {
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return 3
	}
	return 0
}

// fakeBoard is the slice of cardout the card_wait scenario uses.
type fakeBoard struct {
	mode    string
	waiters atomic.Int64
	mu      sync.Mutex
	next    int
	queued  string
	changed chan struct{}
}

func newFakeBoard(mode string) http.Handler {
	b := &fakeBoard{mode: mode, changed: make(chan struct{})}
	s := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "0"}, nil)
	type waitIn struct {
		Repo           string `json:"repo"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	type card struct {
		Key string `json:"key"`
	}
	type waitOut struct {
		Cards []card `json:"cards"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "card_wait"}, func(ctx context.Context, _ *mcp.CallToolRequest, in waitIn) (*mcp.CallToolResult, waitOut, error) {
		if n := b.waiters.Add(1); b.mode != "nocap" && n > int64(maxWaiters) {
			b.waiters.Add(-1)
			return nil, waitOut{}, errors.New("busy: too many waiters")
		}
		defer b.waiters.Add(-1)
		deadline := time.After(time.Duration(in.TimeoutSeconds) * time.Second)
		for {
			b.mu.Lock()
			key, changed := b.queued, b.changed
			b.mu.Unlock()
			if key != "" && b.mode == "wrong" {
				return nil, waitOut{Cards: []card{{Key: "CO-ABCD1234-999"}}}, nil
			}
			if key != "" {
				return nil, waitOut{Cards: []card{{Key: key}}}, nil
			}
			select {
			case <-changed:
			case <-deadline:
				return nil, waitOut{Cards: []card{}}, nil
			case <-ctx.Done():
				return nil, waitOut{}, ctx.Err()
			}
		}
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		n := b.waiters.Load()
		if b.mode == "stuck" {
			n = 0
		}
		fmt.Fprintf(w, "# TYPE %s gauge\n%s %d\n", waitersMetric, waitersMetric, n)
	})
	mux.HandleFunc("POST /api/v1/repos", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"hash":"ABCD1234"}`)
	})
	mux.HandleFunc("POST /api/v1/repos/{hash}/cards", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.next++
		key := fmt.Sprintf("CO-%s-%d", r.PathValue("hash"), b.next)
		b.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"key": key})
	})
	set := func(key string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.queued = key
		close(b.changed)
		b.changed = make(chan struct{})
	}
	mux.HandleFunc("POST /api/v1/cards/{key}/queue", func(w http.ResponseWriter, r *http.Request) {
		set(r.PathValue("key"))
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("POST /api/v1/cards/{key}/close", func(w http.ResponseWriter, r *http.Request) {
		set("")
		fmt.Fprint(w, `{}`)
	})
	return mux
}

// fakeCLI runs the scenarios against the fake cardout in mode.
func fakeCLI(t *testing.T, mode string) CLI {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	return CLI{DB: "sqlite", Out: t.TempDir(), Cardout: os.Args[0], Rounds: 2, Timeout: time.Minute, Scenario: []string{cardWaitName}}
}

func readReport(t *testing.T, dir string) Report {
	t.Helper()
	b, err := os.ReadFile(dir + "/report.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func runFake(t *testing.T, cli CLI) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut strings.Builder
	code = run(context.Background(), cli, &out, &errOut)
	return code, out.String(), errOut.String()
}
