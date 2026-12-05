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
// (the waiters gauge always reads 0), wrong (card_wait returns another card), notoken (an
// agent token is answered without its value), deaf (ignores SIGTERM) or exit (exits at once).
const fakeEnv = "STRESS_FAKE_CARDOUT"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fakeCardout(mode, os.Args[1:]))
	}
	code := m.Run()
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

// fakeCardout serves a minimal cardout on serve's --listen until SIGTERM.
func fakeCardout(mode string, args []string) int {
	if mode == "exit" || len(args) == 0 || args[0] != "serve" {
		return 3
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "", "")
	fs.String("data-dir", "", "")
	fs.String("mode", "", "")
	fs.String("public-url", "", "")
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

// fakeBoard is the slice of cardout the card_wait, card_wait_caps and sse_caps scenarios use:
// card_wait and the event streams with cardout's caps (none in mode nocap), the card API in any
// workspace, sign-in and agent tokens. Each repository hash has its own queued card.
type fakeBoard struct {
	mode    string
	waiters atomic.Int64
	mu      sync.Mutex
	next    int
	queued  map[string]string // repo hash -> queued card key
	changed chan struct{}
	tokens  map[string]string // agent token -> workspace
	held    map[string]int    // agent token, and "ws:" workspace -> card_wait calls in progress
	streams map[string]int    // "", "ws:" workspace, "m:" workspace/member, "r:" workspace/repo -> open streams
}

func newFakeBoard(mode string) http.Handler {
	b := &fakeBoard{mode: mode, changed: make(chan struct{}), queued: map[string]string{}, tokens: map[string]string{}, held: map[string]int{}, streams: map[string]int{}}
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		_, tok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		return b.mcp(tok)
	}, nil))
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		n := b.waiters.Load()
		if b.mode == "stuck" {
			n = 0
		}
		fmt.Fprintf(w, "# TYPE %s gauge\n%s %d\n", waitersMetric, waitersMetric, n)
		b.mu.Lock()
		defer b.mu.Unlock()
		fmt.Fprintf(w, "%s %d\n", streamsMetric, b.streams[""])
	})
	mux.HandleFunc("GET /auth/github/login", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://github.invalid/login/oauth/authorize?state=s", http.StatusFound)
	})
	mux.HandleFunc("GET /auth/github/callback", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "cardout_session", Value: r.URL.Query().Get("code"), Path: "/"})
		http.Redirect(w, r, "/#/board", http.StatusFound)
	})
	mux.HandleFunc("POST /api/v1/workspaces", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{}`)
	})
	for _, ws := range []string{"", "/w/{slug}"} {
		b.routes(mux, "/api/v1"+ws)
	}
	return mux
}

// routes serves the card API under prefix, a workspace's.
func (b *fakeBoard) routes(mux *http.ServeMux, prefix string) {
	mux.HandleFunc("POST "+prefix+"/repos", func(w http.ResponseWriter, _ *http.Request) {
		b.mu.Lock()
		b.next++
		hash := fmt.Sprintf("%08X", b.next)
		b.mu.Unlock()
		fmt.Fprintf(w, `{"hash":%q}`, hash)
	})
	mux.HandleFunc("GET "+prefix+"/events", b.events)
	mux.HandleFunc("GET "+prefix+"/repos/{hash}/events", b.events)
	mux.HandleFunc("POST "+prefix+"/members", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("POST "+prefix+"/tokens", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.next++
		tok := fmt.Sprintf("tok-%d", b.next)
		b.tokens[tok] = r.PathValue("slug")
		b.mu.Unlock()
		if b.mode == "notoken" {
			tok = ""
		}
		fmt.Fprintf(w, `{"token":%q}`, tok)
	})
	mux.HandleFunc("POST "+prefix+"/repos/{hash}/cards", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.next++
		key := fmt.Sprintf("CO-%s-%d", r.PathValue("hash"), b.next)
		b.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"key": key})
	})
	set := func(key string, queued bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		hash := strings.Split(key, "-")[1]
		if queued {
			b.queued[hash] = key
		} else {
			delete(b.queued, hash)
		}
		close(b.changed)
		b.changed = make(chan struct{})
	}
	mux.HandleFunc("POST "+prefix+"/cards/{key}/queue", func(w http.ResponseWriter, r *http.Request) {
		set(r.PathValue("key"), true)
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("POST "+prefix+"/cards/{key}/close", func(w http.ResponseWriter, r *http.Request) {
		set(r.PathValue("key"), false)
		fmt.Fprint(w, `{}`)
	})
}

// events holds an event stream open, ready at once, until the client goes away; 503 once one of
// cardout's caps is reached. A stream counts against its session's login, else its bearer.
func (b *fakeBoard) events(w http.ResponseWriter, r *http.Request) {
	ws := r.PathValue("slug")
	who := r.Header.Get("Authorization")
	if ck, err := r.Cookie("cardout_session"); err == nil {
		who = ck.Value
	}
	keys := []string{"", "ws:" + ws, "m:" + ws + "/" + who, "r:" + ws + "/" + r.PathValue("hash")}
	caps := []int{serverStreams, workspaceStreams, memberStreams, repoStreams}
	b.mu.Lock()
	for i, k := range keys {
		if b.mode != "nocap" && b.streams[k] >= caps[i] {
			b.mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	for _, k := range keys {
		b.streams[k]++
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, k := range keys {
			b.streams[k]--
		}
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "event: ready\ndata: {}\n\n")
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// hold takes a card_wait slot for tok ("" for no agent token), false when a cap is reached.
func (b *fakeBoard) hold(tok string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	ws, isToken := b.tokens[tok]
	capped := b.mode != "nocap"
	if capped && (b.waiters.Load() >= int64(maxWaiters) ||
		isToken && (b.held[tok] >= tokenWaiters || b.held["ws:"+ws] >= workspaceWaiters)) {
		return false
	}
	b.waiters.Add(1)
	if isToken {
		b.held[tok]++
		b.held["ws:"+ws]++
	}
	return true
}

func (b *fakeBoard) release(tok string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.waiters.Add(-1)
	if ws, ok := b.tokens[tok]; ok {
		b.held[tok]--
		b.held["ws:"+ws]--
	}
}

// mcp is the MCP server of a session that authenticated with tok.
func (b *fakeBoard) mcp(tok string) *mcp.Server {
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
		if !b.hold(tok) {
			return nil, waitOut{}, errors.New("busy: too many waiters")
		}
		defer b.release(tok)
		deadline := time.After(time.Duration(in.TimeoutSeconds) * time.Second)
		for {
			b.mu.Lock()
			key, changed := b.queued[in.Repo], b.changed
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
	return s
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
