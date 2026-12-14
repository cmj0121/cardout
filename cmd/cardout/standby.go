// The standby listener: answers probes before this process holds the leader lock.

package main

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/rs/zerolog"
)

// standbyServer answers probes on a port that is not the board. It exists so a
// new process can show it is alive before it holds the leader lock. The board
// port stays closed until then, and a proxy treats a refused connection as
// something to retry instead of a 503 from a process that is not the writer.
type standbyServer struct {
	srv   *http.Server
	ready atomic.Bool
	drain *reqctx.Drain
}

func listenStandby(addr string, drain *reqctx.Drain, logger zerolog.Logger) (*standbyServer, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &standbyServer{drain: drain}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeProbe(w, r, http.StatusOK, `{"status":"ok"}`)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		code, body := http.StatusServiceUnavailable, `{"status":"standby"}`
		switch {
		case s.drain != nil && s.drain.Draining():
			body = `{"status":"draining"}`
		case s.ready.Load():
			code, body = http.StatusOK, `{"status":"ready"}`
		}
		writeProbe(w, r, code, body)
	})
	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
	}
	go func() { _ = s.srv.Serve(ln) }()
	logger.Info().Msgf("standby listening on http://%s", ln.Addr())
	return s, nil
}

func writeProbe(w http.ResponseWriter, r *http.Request, code int, body string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(body)) // a probe that hung up has nothing to be told
	}
}

func (s *standbyServer) markReady() { s.ready.Store(true) }

func (s *standbyServer) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Shutdown closes the listener before it waits, so the port is free for the main
	// server even when an open probe outlives the timeout.
	_ = s.srv.Shutdown(ctx)
}
