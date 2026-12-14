package main

import (
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

func TestStandbyWriteTimeout(t *testing.T) {
	s, err := listenStandby("127.0.0.1:0", nil, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.shutdown)
	if s.srv.WriteTimeout <= 0 {
		t.Errorf("standby WriteTimeout = %v, want a deadline", s.srv.WriteTimeout)
	}
}

func TestStandbyListenInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if s, err := listenStandby(ln.Addr().String(), nil, zerolog.Nop()); err == nil {
		s.shutdown()
		t.Fatal("standby bound an address already in use")
	}
}

func TestStandbyProbes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	drain := &reqctx.Drain{}
	s, err := listenStandby(addr, drain, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer s.shutdown()
	base := "http://" + addr

	probe := func(method, path string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}

	if code, _ := probe(http.MethodPost, "/healthz"); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz = %d, want 405", code)
	}
	if code, body := probe(http.MethodHead, "/healthz"); code != http.StatusOK || body != "" {
		t.Fatalf("HEAD /healthz = %d %q, want 200 with no body", code, body)
	}
	s.markReady()
	if code, body := probe(http.MethodGet, "/readyz"); code != http.StatusOK || body != `{"status":"ready"}` {
		t.Fatalf("ready /readyz = %d %s", code, body)
	}
	drain.Start()
	if code, body := probe(http.MethodGet, "/readyz"); code != http.StatusServiceUnavailable || body != `{"status":"draining"}` {
		t.Fatalf("draining /readyz = %d %s", code, body)
	}
}
