package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

func TestRunRejectsNonLoopback(t *testing.T) {
	if err := server.Run(context.Background(), "0.0.0.0:0", http.NotFoundHandler(), zerolog.Nop()); err == nil {
		t.Fatal("Run with 0.0.0.0 returned nil, want error")
	}
}

type logSink struct {
	addrs  chan string
	public chan string
}

func (w logSink) Write(p []byte) (int, error) {
	var l struct {
		Message   string `json:"message"`
		PublicURL string `json:"public_url"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w.addrs <- addr
		}
		if l.PublicURL != "" && strings.Contains(l.Message, "public mode") {
			w.public <- l.PublicURL
		}
	}
	return len(p), nil
}

func TestRunPublicMode(t *testing.T) {
	sink := logSink{make(chan string, 1), make(chan string, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	h := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t))
	go func() {
		done <- server.Run(ctx, "0.0.0.0:0", h, zerolog.New(sink), server.WithPublicURL("https://cards.example.com"))
	}()

	var addr string
	select {
	case addr = <-sink.addrs:
	case err := <-done:
		t.Fatalf("Run returned %v, want listening", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	if got := <-sink.public; got != "https://cards.example.com" {
		t.Errorf("public mode log url = %q", got)
	}
	_, port, _ := net.SplitHostPort(addr)

	tr := &http.Transport{}
	get := func(host, path string) int {
		req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get("cards.example.com", "/robots.txt"); code != http.StatusOK {
		t.Errorf("public host robots.txt = %d, want 200", code)
	}
	if code := get("cards.example.com", "/api/v1/repos"); code != http.StatusNotFound {
		t.Errorf("loopback client via public host = %d, want gate 404", code)
	}
	if code := get("127.0.0.1:"+port, "/api/v1/repos"); code != http.StatusOK {
		t.Errorf("loopback client via loopback host = %d, want 200", code)
	}
	if code := get("evil.com", "/robots.txt"); code != http.StatusForbidden {
		t.Errorf("foreign host = %d, want 403", code)
	}

	// A request can race a pooled conn and dial one it never uses; the server
	// counts that StateNew conn as active for 5s, stalling Shutdown.
	tr.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRunReturnsNilOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, "127.0.0.1:0", http.NotFoundHandler(), zerolog.Nop()) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := server.NewHTTPServer(http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 10*time.Second || srv.ReadTimeout != 30*time.Second ||
		srv.IdleTimeout != 120*time.Second || srv.WriteTimeout != 0 {
		t.Errorf("timeouts = header %v read %v idle %v write %v, want 10s/30s/120s/0",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout, srv.WriteTimeout)
	}
}

// TestHTTPServerWriteDeadline: every request gets *server.WriteTimeout to answer in; a stream that
// lifts its deadline outlives it.
func TestHTTPServerWriteDeadline(t *testing.T) {
	old := *server.WriteTimeout
	*server.WriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { *server.WriteTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			reqctx.LiftDeadlines(w)
		}
		time.Sleep(150 * time.Millisecond)
		io.WriteString(w, "late")
	})
	srv := httptest.NewServer(server.NewHTTPServer(slow).Handler)
	t.Cleanup(srv.Close)
	get := func(path string) (string, error) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return string(b), err
	}
	if body, err := get("/api/v1/cards"); err == nil {
		t.Errorf("slow response = %q, want write deadline error", body)
	}
	if body, err := get("/stream"); err != nil || body != "late" {
		t.Errorf("stream response = %q, %v, want no deadline", body, err)
	}
}

type addrWriter chan string

func (w addrWriter) Write(p []byte) (int, error) {
	var l struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(p, &l) == nil {
		if addr, ok := strings.CutPrefix(l.Message, "listening on http://"); ok {
			w <- addr
		}
	}
	return len(p), nil
}

func TestRunClosesOnShutdownTimeout(t *testing.T) {
	old := *server.ShutdownTimeout
	*server.ShutdownTimeout = 100 * time.Millisecond
	t.Cleanup(func() { *server.ShutdownTimeout = old })

	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
	})

	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, "127.0.0.1:0", h, zerolog.New(addrs)) }()

	var addr string
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}

	clientErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
		}
		clientErr <- err
	}()
	<-entered
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after shutdown timeout")
	}
	select {
	case err := <-clientErr:
		if err == nil {
			t.Error("in-flight request succeeded, want connection closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight connection was not closed")
	}
}
