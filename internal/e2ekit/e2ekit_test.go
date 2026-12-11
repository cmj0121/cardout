package e2ekit

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// fakeEnv makes the test binary act as cardout serve, so Start can run os.Args[0]. Its value
// picks the behaviour: ok, deaf (ignores SIGTERM) or exit (exits at once).
const fakeEnv = "E2EKIT_FAKE_CARDOUT"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fakeCardout(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeCardout answers /readyz, and on /args and /env its arguments and CARDOUT_* environment.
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
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /args", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, strings.Join(args[1:], " "))
	})
	mux.HandleFunc("GET /env", func(w http.ResponseWriter, _ *http.Request) {
		var out []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "CARDOUT_") {
				out = append(out, kv)
			}
		}
		fmt.Fprint(w, strings.Join(out, " "))
	})
	srv := &http.Server{Addr: *listen, Handler: mux}
	if mode == "deaf" {
		signal.Ignore(syscall.SIGTERM)
	} else {
		go func() {
			sigs := make(chan os.Signal, 1)
			signal.Notify(sigs, syscall.SIGTERM)
			<-sigs
			_ = srv.Shutdown(context.Background())
		}()
	}
	fmt.Println("fake cardout listening")
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return 3
	}
	return 0
}

func fakeOptions(t *testing.T, mode string, env ...string) Options {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	dir := t.TempDir()
	return Options{Bin: os.Args[0], Dir: dir, Env: env, LogPath: filepath.Join(dir, "cardout.log")}
}

func get(t *testing.T, s *Server, path string) string {
	t.Helper()
	resp, err := http.Get(s.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestStartAndStop(t *testing.T) {
	t.Setenv("CARDOUT_INHERITED", "x")
	o := fakeOptions(t, "ok", "CARDOUT_DB_DRIVER=sqlite")
	s, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") {
		t.Errorf("URL = %q", s.URL)
	}
	// The fake reads fakeEnv itself, so only it and o.Env may reach it.
	if got := get(t, s, "/env"); got != "CARDOUT_DB_DRIVER=sqlite" {
		t.Errorf("CARDOUT_* env = %q", got)
	}
	if got := get(t, s, "/args"); got != "--listen "+strings.TrimPrefix(s.URL, "http://")+" --data-dir "+filepath.Join(o.Dir, "data") {
		t.Errorf("args = %q", got)
	}
	s.Stop()
	if _, err := http.Get(s.URL + "/readyz"); err == nil {
		t.Error("cardout still answers after Stop")
	}
	if log, err := os.ReadFile(o.LogPath); err != nil || !strings.Contains(string(log), "fake cardout listening") {
		t.Errorf("log = %q, %v", log, err)
	}
}

func TestStartService(t *testing.T) {
	o := fakeOptions(t, "ok")
	o.Service = true
	s, err := Start(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	if got := get(t, s, "/args"); !strings.HasSuffix(got, " --mode service --public-url "+s.URL) {
		t.Errorf("args = %q", got)
	}
}

func TestStopKillsADeafCardout(t *testing.T) {
	old := StopTimeout
	StopTimeout = 100 * time.Millisecond
	t.Cleanup(func() { StopTimeout = old })
	s, err := Start(context.Background(), fakeOptions(t, "deaf"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop did not kill a cardout that ignores SIGTERM")
	}
}

func TestStartErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*testing.T, *Options)
		want string
	}{
		{"exits", func(t *testing.T, o *Options) { t.Setenv(fakeEnv, "exit") }, "cardout exited before it was ready"},
		{"missing binary", func(t *testing.T, o *Options) { o.Bin = filepath.Join(t.TempDir(), "none") }, "start cardout"},
		{"bad log", func(t *testing.T, o *Options) { o.LogPath = "/dev/null/x" }, "/dev/null/x"},
		{"not ready", func(t *testing.T, o *Options) {
			old := ReadyTimeout
			ReadyTimeout = 0
			t.Cleanup(func() { ReadyTimeout = old })
		}, "not ready in time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := fakeOptions(t, "ok")
			tc.edit(t, &o)
			if s, err := Start(context.Background(), o); err == nil || !strings.Contains(err.Error(), tc.want) {
				if s != nil {
					s.Stop()
				}
				t.Fatalf("Start = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cardout")
	}
	bin := filepath.Join(t.TempDir(), "cardout")
	if err := Build(context.Background(), bin, io.Discard); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(bin); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("built binary = %v, %v", fi, err)
	}
	t.Setenv("PATH", "")
	var out bytes.Buffer
	if err := Build(context.Background(), bin, &out); err == nil || !strings.Contains(err.Error(), "build cardout") {
		t.Fatalf("Build without go = %v", err)
	}
}

func TestAdminDSN(t *testing.T) {
	t.Setenv(PGEnv, "pg-test")
	t.Setenv("E2EKIT_OTHER", "")
	if got := AdminDSN(); got != "pg-test" {
		t.Errorf("AdminDSN() = %q", got)
	}
	if got := AdminDSN("E2EKIT_OTHER", PGEnv); got != "pg-test" {
		t.Errorf("AdminDSN(unset, PGEnv) = %q", got)
	}
	t.Setenv("E2EKIT_OTHER", "other")
	if got := AdminDSN("E2EKIT_OTHER", PGEnv); got != "other" {
		t.Errorf("AdminDSN(set, PGEnv) = %q", got)
	}
	t.Setenv(PGEnv, "")
	if got := AdminDSN(); got != "" {
		t.Errorf("AdminDSN() with nothing set = %q", got)
	}
}

func TestPrepareSQLite(t *testing.T) {
	dir := t.TempDir()
	db, drop, err := Prepare(context.Background(), "sqlite", dir, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "cardout.db")
	if db.Driver != "sqlite" || db.DSN != want {
		t.Fatalf("db = %+v", db)
	}
	if got := strings.Join(db.Env(), " "); got != "CARDOUT_DB_DRIVER=sqlite CARDOUT_DB_DSN="+want {
		t.Errorf("Env = %q", got)
	}
	for _, f := range []string{want, want + "-wal"} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := drop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(want); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cardout.db after drop: %v", err)
	}
	if err := os.Mkdir(want, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(want, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := drop(); err == nil {
		t.Error("drop of a cardout.db it cannot remove = nil error")
	}
}

func TestPrepareErrors(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		driver, admin, label, want string
	}{
		{"mysql", "", "x", `unknown database driver "mysql"`},
		{"postgres", "", "x", PGEnv},
		{"postgres", "mysql://x", "x", "must be a postgres:// URL"},
		{"postgres", "postgres://h/db", "Bad-Label", `database label "Bad-Label"`},
		{"postgres", "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable&connect_timeout=2", "x", "connect to PostgreSQL"},
	} {
		if _, _, err := Prepare(ctx, tc.driver, t.TempDir(), tc.admin, tc.label); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Prepare(%s, %s, %s) = %v, want %q", tc.driver, tc.admin, tc.label, err, tc.want)
		}
	}
}

func TestDropPostgresUnreachable(t *testing.T) {
	err := dropPostgres("postgres://postgres@127.0.0.1:1/postgres?sslmode=disable&connect_timeout=2", "cardout_x_00")
	if err == nil || !strings.Contains(err.Error(), "drop database cardout_x_00") {
		t.Fatalf("dropPostgres = %v", err)
	}
}

// TestPreparePostgres creates and drops a database on the server in CARDOUT_TEST_PG_DSN.
func TestPreparePostgres(t *testing.T) {
	admin := AdminDSN()
	if admin == "" {
		t.Skip(PGEnv + " is not set")
	}
	ctx := context.Background()
	db, drop, err := Prepare(ctx, "postgres", t.TempDir(), admin, "e2ekit")
	if err != nil {
		t.Fatal(err)
	}
	if db.Driver != "postgres" || !strings.Contains(db.DSN, "/cardout_e2ekit_") {
		t.Fatalf("db = %+v", db)
	}
	conn, err := pgx.Connect(ctx, db.DSN)
	if err != nil {
		t.Fatal(err)
	}
	// An open connection must not stop the drop: it is WITH (FORCE).
	defer conn.Close(ctx)
	if err := drop(); err != nil {
		t.Fatal(err)
	}
	if c, err := pgx.Connect(ctx, db.DSN); err == nil {
		c.Close(ctx)
		t.Fatal("the database is still there after drop")
	}
}

func TestWithoutCardout(t *testing.T) {
	got := WithoutCardout([]string{"PATH=/bin", "CARDOUT_TOKEN=x", "HOME=/h", "CARDOUT_DB_DSN=y"})
	if strings.Join(got, " ") != "PATH=/bin HOME=/h" {
		t.Fatalf("WithoutCardout = %v", got)
	}
}
