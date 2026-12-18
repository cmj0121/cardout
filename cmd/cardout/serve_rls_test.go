package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// rlsRefusal is what service mode says when it will not start on a role that skips row-level security.
const rlsRefusal = rlsBypassWarning + "; refusing to start in service mode (" + allowRLSBypassEnv + "=1 overrides)"

// fakeProbe answers checkRLS in place of the database and counts how often it was asked.
func fakeProbe(bypasses bool, err error) (func(context.Context, sqlstore.Config) (bool, error), *int) {
	calls := 0
	return func(context.Context, sqlstore.Config) (bool, error) {
		calls++
		return bypasses, err
	}, &calls
}

// unreachablePG points the database settings at a PostgreSQL that is not there, so anything
// that connects to it fails.
func unreachablePG(t *testing.T) {
	t.Helper()
	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, "postgres://cardout:hunter2-serve@127.0.0.1:1/cardout?sslmode=disable&connect_timeout=2")
}

func TestAllowRLSBypassEnv(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
		err   bool
	}{
		{"", false, false},
		{"0", false, false},
		{"1", true, false},
		{"true", false, true},
		{"yes", false, true},
		{" 1", false, true},
	} {
		t.Setenv(allowRLSBypassEnv, tc.value)
		got, err := allowRLSBypass()
		if got != tc.want || tc.err != (err != nil) || err != nil && !strings.Contains(err.Error(), allowRLSBypassEnv) {
			t.Errorf("%q: allowRLSBypass() = %v, %v; want %v, error %v", tc.value, got, err, tc.want, tc.err)
		}
	}
}

// TestCheckRLS: only service mode on PostgreSQL asks the database, and it refuses a role that
// skips row-level security unless the override is set, when it warns instead.
func TestCheckRLS(t *testing.T) {
	pg := sqlstore.Config{Driver: "postgres", DSN: "postgres://cardout:hunter2-check@db/cardout"}
	sqlite := sqlstore.Config{Driver: "sqlite", DSN: "cardout.db"}
	failed := errors.New("connection refused")
	for _, tc := range []struct {
		name     string
		cfg      sqlstore.Config
		service  bool
		env      string
		bypasses bool
		probeErr error
		asked    int
		want     string // "" starts
		warns    bool
	}{
		{"service, bound role", pg, true, "", false, nil, 1, "", false},
		{"service, bypassing role", pg, true, "", true, nil, 1, rlsRefusal, false},
		{"service, bypassing role, 0", pg, true, "0", true, nil, 1, rlsRefusal, false},
		{"service, bypassing role, forced", pg, true, "1", true, nil, 1, "", true},
		{"service, bound role, forced", pg, true, "1", false, nil, 1, "", false},
		{"service, probe fails", pg, true, "", false, failed, 1, "cannot tell whether the database role skips row-level security", false},
		{"service, probe fails, forced", pg, true, "1", false, failed, 1, "cannot tell whether the database role skips row-level security", false},
		{"service, SQLite", sqlite, true, "", true, nil, 0, "", false},
		{"standalone, bypassing role", pg, false, "", true, nil, 0, "", false},
		{"standalone, probe would fail", pg, false, "", false, failed, 0, "", false},
		{"service, invalid value", pg, true, "yes", false, nil, 0, allowRLSBypassEnv + " must be 1 or 0", false},
		{"standalone, invalid value", sqlite, false, "yes", false, nil, 0, allowRLSBypassEnv + " must be 1 or 0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(allowRLSBypassEnv, tc.env)
			probe, calls := fakeProbe(tc.bypasses, tc.probeErr)
			var logs bytes.Buffer
			err := checkRLS(context.Background(), tc.cfg, tc.service, probe, zerolog.New(&logs))
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("checkRLS = %v, want a start", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("checkRLS = %v, want %q", err, tc.want)
			}
			if tc.probeErr != nil && err != nil && !errors.Is(err, tc.probeErr) {
				t.Errorf("checkRLS = %v, which does not wrap the probe's error", err)
			}
			if *calls != tc.asked {
				t.Errorf("the probe ran %d times, want %d", *calls, tc.asked)
			}
			if warned := strings.Contains(logs.String(), `"level":"warn"`) && strings.Contains(logs.String(), allowRLSBypassEnv+"=1"); warned != tc.warns {
				t.Errorf("warned = %v, want %v; logs: %s", warned, tc.warns, logs.String())
			}
			if err != nil && strings.Contains(err.Error(), "hunter2") || strings.Contains(logs.String(), "hunter2") {
				t.Errorf("the DSN password shows: %v; logs: %s", err, logs.String())
			}
		})
	}
}

// TestServeChecksRLSBeforeDatabase: serve asks before it connects for the leader lock or
// migrates, so on a database that is not there service mode still answers with the refusal,
// and the connection is only tried once the check lets it through.
func TestServeChecksRLSBeforeDatabase(t *testing.T) {
	old := rlsProbe
	t.Cleanup(func() { rlsProbe = old })
	service := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	run := func(t *testing.T, c ServeCmd) error {
		t.Helper()
		c.DataDir = t.TempDir()
		return c.run(watchSignals(signals(t), zerolog.Nop()), zerolog.Nop())
	}

	t.Run("refused", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		unreachablePG(t)
		t.Setenv(allowRLSBypassEnv, "")
		probe, calls := fakeProbe(true, nil)
		rlsProbe = probe
		err := run(t, service)
		if err == nil || err.Error() != rlsRefusal || *calls != 1 {
			t.Fatalf("run = %v after %d probes, want %q", err, *calls, rlsRefusal)
		}
	})
	t.Run("standby answers first", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		unreachablePG(t)
		t.Setenv(allowRLSBypassEnv, "")
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		health := "not asked"
		rlsProbe = func(context.Context, sqlstore.Config) (bool, error) {
			resp, err := http.Get("http://" + addr + "/healthz")
			if err != nil {
				health = err.Error()
				return true, nil
			}
			resp.Body.Close()
			health = resp.Status
			return true, nil
		}
		c := service
		c.StandbyListen = addr
		if err := run(t, c); err == nil || err.Error() != rlsRefusal {
			t.Fatalf("run = %v, want %q", err, rlsRefusal)
		}
		if health != "200 OK" {
			t.Fatalf("standby /healthz during the check = %s, want 200 OK", health)
		}
	})
	t.Run("probe fails", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		unreachablePG(t)
		t.Setenv(allowRLSBypassEnv, "")
		rlsProbe = old // the real probe, on a server that is not there
		err := run(t, service)
		if err == nil || !strings.Contains(err.Error(), "cannot tell whether the database role skips row-level security") ||
			strings.Contains(err.Error(), "leader lock") || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("run = %v, want the probe's failure", err)
		}
	})
	t.Run("forced", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		unreachablePG(t)
		t.Setenv(allowRLSBypassEnv, "1")
		probe, calls := fakeProbe(true, nil)
		rlsProbe = probe
		err := run(t, service)
		if err == nil || !strings.Contains(err.Error(), "leader lock") || *calls != 1 {
			t.Fatalf("run = %v after %d probes, want the leader lock's connection failure", err, *calls)
		}
	})
	t.Run("standalone", func(t *testing.T) {
		serviceEnv(t, "", "", "", "")
		unreachablePG(t)
		t.Setenv(allowRLSBypassEnv, "")
		probe, calls := fakeProbe(true, nil)
		rlsProbe = probe
		err := run(t, ServeCmd{Listen: "127.0.0.1:0"})
		if err == nil || !strings.Contains(err.Error(), "leader lock") || *calls != 0 {
			t.Fatalf("run = %v after %d probes, want the leader lock's connection failure and no probe", err, *calls)
		}
	})
	t.Run("invalid value", func(t *testing.T) {
		for _, c := range []ServeCmd{service, {Listen: "127.0.0.1:0"}} {
			serviceEnv(t, testToken, "", "", "")
			t.Setenv(allowRLSBypassEnv, "yes")
			probe, calls := fakeProbe(false, nil)
			rlsProbe = probe
			err := run(t, c)
			if err == nil || !strings.Contains(err.Error(), allowRLSBypassEnv) || *calls != 0 {
				t.Fatalf("mode %q: run = %v after %d probes, want an error naming %s", c.Mode, err, *calls, allowRLSBypassEnv)
			}
		}
	})
}

// TestServeRLSBypassPostgres: on a real PostgreSQL whose role skips row-level security, service
// mode stops before a table exists; with the override it migrates, warns and serves.
func TestServeRLSBypassPostgres(t *testing.T) {
	dsn, admin := pgServeDSN(t)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := u.Query().Get("search_path")
	bypasses, err := sqlstore.BypassesRLS(context.Background(), sqlstore.Config{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	if !bypasses {
		t.Skip("the test role does not skip row-level security")
	}
	tables := func() int {
		t.Helper()
		var n int
		if err := admin.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema = $1", schema).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	c := ServeCmd{Listen: "127.0.0.1:0", PublicURL: "http://localhost:8080", Mode: "service", DataDir: t.TempDir()}

	serviceEnv(t, testToken, "", "", "")
	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, dsn)
	t.Setenv(allowRLSBypassEnv, "")
	if err := c.run(watchSignals(signals(t), zerolog.Nop()), zerolog.Nop()); err == nil || err.Error() != rlsRefusal {
		t.Fatalf("run = %v, want %q", err, rlsRefusal)
	}
	if n := tables(); n != 0 {
		t.Fatalf("the refused start left %d tables behind", n)
	}

	serviceEnv(t, testToken, "", "", "")
	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, dsn)
	t.Setenv(allowRLSBypassEnv, "1")
	pr, pw := io.Pipe()
	lines := make(chan string, 64)
	warned := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		told := false
		for sc.Scan() {
			var row struct {
				Level   string `json:"level"`
				Message string `json:"message"`
			}
			if json.Unmarshal(sc.Bytes(), &row) != nil || row.Message == "" {
				continue
			}
			if !told && row.Level == "warn" && row.Message == rlsBypassWarning {
				told = true
				close(warned)
			}
			select {
			case lines <- row.Message:
			default:
			}
		}
	}()
	sigs := signals(t)
	done := make(chan error, 1)
	go func() { done <- c.run(watchSignals(sigs, zerolog.Nop()), zerolog.New(pw)) }()
	waitLog(t, lines, "listening on http://", "")
	select {
	case <-warned:
	case <-time.After(5 * time.Second):
		t.Fatal("the forced start did not log the row-level security warning")
	}
	if n := tables(); n == 0 {
		t.Fatal("the forced start migrated nothing")
	}
	send(t, sigs, syscall.SIGTERM)
	send(t, sigs, syscall.SIGTERM)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the forced start stopped with %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve kept running after the signals")
	}
	pw.Close()
}
