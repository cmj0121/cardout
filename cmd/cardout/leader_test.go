package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/rs/zerolog"
)

func TestLeaderBeforeListen(t *testing.T) {
	for _, k := range []string{secretEnv, secretPreviousEnv, githubClientIDEnv, githubClientSecretEnv, githubCallbackEnv, tokenEnv, ownerEnv, trustedProxyEnv} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	dsn := filepath.Join(dir, "cardout.db")
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, dsn)
	release, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			var row struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(sc.Bytes(), &row) == nil && row.Message != "" {
				lines <- row.Message
			}
		}
	}()
	logger := zerolog.New(pw)
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	done := make(chan error, 1)
	go func() {
		done <- (&ServeCmd{
			Listen:        "127.0.0.1:0",
			StandbyListen: "127.0.0.1:0",
			DataDir:       filepath.Join(dir, "data"),
		}).run(lc, logger)
	}()

	standby := waitLog(t, lines, "standby listening on http://", "listening on http://")
	resp, err := http.Get(standby + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("standby /healthz = %d", resp.StatusCode)
	}
	resp, err = http.Get(standby + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("standby /readyz before the lock = %d, want 503", resp.StatusCode)
	}
	quiet := time.After(200 * time.Millisecond)
	for {
		select {
		case msg := <-lines:
			if strings.HasPrefix(msg, "listening on http://") {
				t.Fatalf("main listener started before the lock: %s", msg)
			}
		case <-quiet:
			goto locked
		}
	}
locked:
	release()
	mainURL := waitLog(t, lines, "listening on http://", "")
	waitStatus(t, mainURL+"/readyz", http.StatusOK)
	send(t, sigs, syscall.SIGTERM)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after SIGTERM")
	}
	again, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("lock after shutdown: %v", err)
	}
	again()
}

func waitLog(t *testing.T, lines <-chan string, prefix, failPrefix string) string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case msg := <-lines:
			if failPrefix != "" && strings.HasPrefix(msg, failPrefix) && !strings.HasPrefix(msg, prefix) {
				t.Fatalf("log %q, waiting for %s", msg, prefix)
			}
			if addr, ok := strings.CutPrefix(msg, prefix); ok {
				return "http://" + addr
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", prefix)
		}
	}
}

func waitStatus(t *testing.T, url string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == want {
				return
			}
			last = resp.Status
		} else {
			last = err.Error()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("GET %s = %s, want %d", url, last, want)
}
