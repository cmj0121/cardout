package server_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"time"

	"github.com/cmj0121/cardout/internal/ui/server"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
)

func TestMCPShutdownWithOpenSSE(t *testing.T) {
	addrs := make(uitest.AddrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, "127.0.0.1:0", uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), zerolog.New(addrs))
	}()

	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := uitest.OpenSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil (graceful shutdown)", err)
		}
		if d := time.Since(start); d >= *server.ShutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, *server.ShutdownTimeout)
		}
	case <-time.After(*server.ShutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
}

// TestMCPShutdownWithOpenQuestion: a card_edit waiting for its user's answer does not hold up the
// shutdown: it is refused, and Run returns nil at once.
func TestMCPShutdownWithOpenQuestion(t *testing.T) {
	st := apptest.OpenStore(t)
	repo, err := st.CreateRepo(t.Context(), core.NewRepo{URL: "https://example.invalid/t/a"})
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.CreateCard(t.Context(), core.NewCard{Repo: repo.Hash, Type: "task", Subject: "old"}, core.Actor{Kind: "human", Name: "local"})
	if err != nil {
		t.Fatal(err)
	}
	addrs := make(uitest.AddrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, "127.0.0.1:0", uitest.NewServer(zerolog.Nop(), st), zerolog.New(addrs))
	}()
	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}

	stopped := make(chan struct{})
	var start time.Time
	sess := uitest.MCPSessionOpts(t, "http://"+addr, nil, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			start = time.Now()
			cancel()
			<-stopped
			return uitest.Accepted(), nil
		},
	})
	defer close(stopped)
	uitest.ToolError(t, sess, "card_edit", map[string]any{"agent": "a", "key": card.Key, "subject": "new"}, "forbidden: the server is stopping")
	select {
	case err := <-done:
		if d := time.Since(start); err != nil || d >= *server.ShutdownTimeout {
			t.Fatalf("Run returned %v after %v, want nil before %v", err, d, *server.ShutdownTimeout)
		}
	case <-time.After(*server.ShutdownTimeout + time.Second):
		t.Fatal("Run did not return with a question open")
	}
	if c, err := st.GetCard(t.Context(), card.Key); err != nil || c.Subject != "old" {
		t.Fatalf("card = %+v, %v", c, err)
	}
}

// TestMCPSSEOutlivesReadTimeout is a guard, not a regression test that can go red:
// Go 1.27 net/http already clears the read deadline when it starts the background
// read, so the stream outlives ReadTimeout even without stopStreams lifting it.
func TestMCPSSEOutlivesReadTimeout(t *testing.T) {
	old := *server.ReadTimeout
	*server.ReadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { *server.ReadTimeout = old })

	addrs := make(uitest.AddrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, "127.0.0.1:0", uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t)), zerolog.New(addrs))
	}()
	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	tr := &http.Transport{}
	_, stream := uitest.OpenSSE(t, &http.Client{Transport: tr}, "http://"+addr)
	defer stream.Body.Close()

	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, stream.Body); close(closed) }()
	select {
	case <-closed:
		t.Fatal("SSE stream ended within the read timeout window")
	case <-time.After(4 * *server.ReadTimeout):
	}

	tr.CloseIdleConnections()
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
		if d := time.Since(start); d >= *server.ShutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, *server.ShutdownTimeout)
		}
	case <-time.After(*server.ShutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open SSE stream")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("SSE stream still open after shutdown")
	}
}

// runServer starts Run on a loopback port with one repo and returns its URL and stop function.
func runServer(t *testing.T) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	addrs := make(uitest.AddrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, "127.0.0.1:0", uitest.NewServer(zerolog.Nop(), st), zerolog.New(addrs))
	}()
	select {
	case addr := <-addrs:
		return "http://" + addr, cancel, done
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	return "", nil, nil
}

func TestEventsEndOnShutdown(t *testing.T) {
	url, cancel, done := runServer(t)
	s := uitest.OpenEvents(t, url, apptest.RepoA)

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil (graceful shutdown)", err)
		}
		if d := time.Since(start); d >= *server.ShutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, *server.ShutdownTimeout)
		}
	case <-time.After(*server.ShutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open event stream")
	}
	select {
	case _, ok := <-s.Blocks():
		if ok {
			t.Fatal("got a block after shutdown, want end of stream")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream still open after shutdown")
	}
}

// bearerTransport adds the service token to every request.
type bearerTransport struct{}

func (bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+uitest.SvcToken)
	return http.DefaultTransport.RoundTrip(r)
}

func TestServiceStreamsOutliveGateDeadline(t *testing.T) {
	old := *server.GateWriteTimeout
	*server.GateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { *server.GateWriteTimeout = old })
	e := uitest.NewSvc(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.Wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)
	c := &http.Client{Transport: bearerTransport{}}

	resp, err := c.Get(srv.URL + "/api/v1/repos/" + e.Repo + "/events")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("events = %v %v", resp, err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		r := bufio.NewReader(resp.Body)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			lines <- line
		}
	}()
	_, mcpStream := uitest.OpenSSE(t, c, srv.URL)
	defer mcpStream.Body.Close()
	mcpDone := make(chan struct{})
	go func() {
		defer close(mcpDone)
		_, _ = bufio.NewReader(mcpStream.Body).ReadString(0)
	}()

	time.Sleep(4 * *server.GateWriteTimeout)
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/repos/"+e.Repo+"/cards", strings.NewReader(`{"type":"task","subject":"late"}`))
	req.Header.Set("Content-Type", "application/json")
	if r, err := c.Do(req); err != nil || r.StatusCode != 201 {
		t.Fatalf("create = %v %v", r, err)
	} else {
		r.Body.Close()
	}
	deadline := time.After(5 * time.Second)
	for got := false; !got; {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("event stream closed before the change arrived")
			}
			got = strings.HasPrefix(line, "event: ") && line != "event: ready\n"
		case <-deadline:
			t.Fatal("no change event past the gate deadline")
		}
	}
	select {
	case <-mcpDone:
		t.Fatal("MCP GET stream closed past the gate deadline")
	default:
	}
}

func TestServiceGateDeadlineOnSEO(t *testing.T) {
	old := *server.GateWriteTimeout
	*server.GateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { *server.GateWriteTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Write([]byte("late"))
	})
	srv := httptest.NewServer(server.ServiceGate(slow))
	t.Cleanup(srv.Close)
	get := func(path string) error {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		_, err = bufio.NewReader(res.Body).ReadString(0)
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if err := get("/robots.txt"); err == nil {
		t.Error("slow /robots.txt finished, want write deadline error")
	}
	if err := get("/api/v1/repos"); err != nil {
		t.Errorf("slow /api/v1/repos = %v, want no deadline", err)
	}
}

func TestRunServiceMode(t *testing.T) {
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	if err := server.Run(context.Background(), "0.0.0.0:0", h, zerolog.Nop(), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken})); err == nil {
		t.Error("Run in service mode without a public URL = nil, want error")
	}
	sink := logSink{make(chan string, 1), make(chan string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, "0.0.0.0:0", h, zerolog.New(sink), server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken}))
	}()
	select {
	case <-sink.addrs:
	case err := <-done:
		t.Fatalf("Run returned %v, want listening", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
}

// TestNewAppliesStreamCaps: the broker New builds enforces the server's stream caps.
func TestNewAppliesStreamCaps(t *testing.T) {
	old := *server.StreamCaps
	*server.StreamCaps = notify.Caps{Total: 64, Workspace: 64, Member: 64, Repo: 1}
	t.Cleanup(func() { *server.StreamCaps = old })
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(uitest.NewServer(zerolog.Nop(), st))
	t.Cleanup(srv.Close)
	uitest.OpenEvents(t, srv.URL, apptest.RepoA)
	resp, err := http.Get(srv.URL + "/api/v1/repos/" + apptest.RepoA + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "too many live streams") {
		t.Fatalf("over the cap = %d %s, want 503 too many live streams", resp.StatusCode, body)
	}
}
