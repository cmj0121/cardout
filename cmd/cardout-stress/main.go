// Command cardout-stress load-tests a real cardout process from the outside: it builds and
// starts cardout in a temporary directory, drives it over HTTP and MCP only, and writes a JSON
// report and a Markdown summary. It exits non-zero when any scenario misses its threshold.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
)

// CLI is the command line of cardout-stress.
type CLI struct {
	DB      string        `enum:"sqlite,postgres" default:"sqlite" help:"Database the cardout under test uses: sqlite (a file in the temporary directory) or postgres (a fresh database created on the server in CARDOUT_STRESS_PG_DSN, else CARDOUT_TEST_PG_DSN, and dropped afterwards)."`
	Out     string        `default:"bin/stress" help:"Directory for report.json, summary.md and cardout.log."`
	Cardout string        `placeholder:"PATH" help:"A cardout binary to test; empty builds ./cmd/cardout into the temporary directory."`
	Set     []string      `placeholder:"SCENARIO.METRIC=MAX" help:"Override a threshold, e.g. card_wait.latency_p95_ms=8000; repeatable."`
	Rounds  int           `default:"5" help:"Rounds of each scenario."`
	Timeout time.Duration `default:"10m" help:"Upper bound on the whole run."`
}

// pgEnvs name the PostgreSQL server a postgres run creates its database on, first set wins.
var pgEnvs = []string{"CARDOUT_STRESS_PG_DSN", "CARDOUT_TEST_PG_DSN"}

func main() {
	var cli CLI
	kong.Parse(&cli,
		kong.Name("cardout-stress"),
		kong.Description("Load-test a real cardout process and report each scenario against its thresholds."),
		kong.UsageOnError(),
	)
	// An interrupt cancels the run, so cardout is stopped and the temporary files removed.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, cli, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run executes every scenario and returns the exit code: 0 when all pass, 1 when one fails,
// 2 when the run could not be set up.
func run(ctx context.Context, cli CLI, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(ctx, cli.Timeout)
	defer cancel()
	limits, err := thresholds(cli.Set)
	if err == nil && cli.Rounds < 1 {
		err = errors.New("--rounds must be at least 1")
	}
	if err != nil {
		fmt.Fprintln(stderr, "cardout-stress:", err)
		return 2
	}
	started := time.Now()
	rep, err := runAll(ctx, cli, limits, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "cardout-stress:", err)
		return 2
	}
	rep.Started = started.UTC()
	rep.DurationSeconds = time.Since(started).Seconds()
	if err := rep.write(cli.Out, stdout); err != nil {
		fmt.Fprintln(stderr, "cardout-stress:", err)
		return 2
	}
	if !rep.Pass {
		return 1
	}
	return 0
}

// runAll starts cardout and runs each scenario against it.
func runAll(ctx context.Context, cli CLI, limits map[string]float64, stderr io.Writer) (*Report, error) {
	tmp, err := os.MkdirTemp("", "cardout-stress-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(cli.Out, 0o755); err != nil {
		return nil, err
	}
	bin := cli.Cardout
	if bin == "" {
		bin = filepath.Join(tmp, "cardout")
		fmt.Fprintln(stderr, "cardout-stress: building ./cmd/cardout")
		build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/cardout")
		build.Stdout, build.Stderr = stderr, stderr
		if err := build.Run(); err != nil {
			return nil, fmt.Errorf("build cardout: %w", err)
		}
	}
	gh := httptest.NewServer(fakeGitHub())
	defer gh.Close()

	env := []string{"CARDOUT_GITHUB_API_URL=" + gh.URL}
	switch cli.DB {
	case "postgres":
		admin := firstEnv(pgEnvs)
		if admin == "" {
			return nil, fmt.Errorf("--db postgres needs %s, e.g. postgres://postgres@localhost:5432/postgres?sslmode=disable", strings.Join(pgEnvs, " or "))
		}
		dsn, drop, err := createDatabase(ctx, admin)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := drop(); err != nil {
				fmt.Fprintln(stderr, "cardout-stress:", err)
			}
		}()
		env = append(env, "CARDOUT_DB_DRIVER=postgres", "CARDOUT_DB_DSN="+dsn)
	default:
		env = append(env, "CARDOUT_DB_DRIVER=sqlite", "CARDOUT_DB_DSN="+filepath.Join(tmp, "cardout.db"))
	}

	srv, err := start(ctx, bin, tmp, env, filepath.Join(cli.Out, "cardout.log"))
	if err != nil {
		return nil, err
	}
	defer srv.stop()
	fmt.Fprintf(stderr, "cardout-stress: cardout (%s) ready at %s\n", cli.DB, srv.url)

	rep := &Report{DB: cli.DB, Pass: true}
	for _, sc := range scenarios {
		fmt.Fprintf(stderr, "cardout-stress: running %s\n", sc.name)
		res, err := sc.run(ctx, srv.client(), cli.Rounds)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sc.name, err)
		}
		res.judge(limits)
		rep.Pass = rep.Pass && res.Pass
		rep.Scenarios = append(rep.Scenarios, res)
	}
	return rep, nil
}

// scenario is one load pattern, run for the given number of rounds.
type scenario struct {
	name string
	run  func(ctx context.Context, c *client, rounds int) (*Scenario, error)
}

var scenarios = []scenario{{name: cardWaitName, run: runCardWait}}

func firstEnv(names []string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// server is the cardout process under test.
type server struct {
	cmd  *exec.Cmd
	url  string
	done chan error
	log  *os.File
}

// readyTimeout bounds how long cardout may take to answer /readyz.
var readyTimeout = 60 * time.Second

// start runs bin serve in dir on a free loopback port with env added to the environment, its
// output in logPath, and waits until it is ready. Inherited CARDOUT_* variables are dropped and
// dir holds no .env, so only env configures it.
func start(ctx context.Context, bin, dir string, env []string, logPath string) (*server, error) {
	addr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	log, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "serve", "--listen", addr, "--data-dir", filepath.Join(dir, "data"))
	cmd.Dir = dir
	cmd.Env = append(withoutCardout(os.Environ()), env...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		log.Close()
		return nil, fmt.Errorf("start cardout: %w", err)
	}
	s := &server{cmd: cmd, url: "http://" + addr, done: make(chan error, 1), log: log}
	go func() { s.done <- cmd.Wait() }()
	if err := s.waitReady(ctx); err != nil {
		s.stop()
		return nil, fmt.Errorf("%w (see %s)", err, logPath)
	}
	return s, nil
}

func (s *server) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/readyz", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case err := <-s.done:
			s.done <- err
			return fmt.Errorf("cardout exited before it was ready: %v", err)
		case <-ctx.Done():
			return errors.New("cardout was not ready in time")
		case <-tick.C:
		}
	}
}

// stopTimeout is how long cardout may take to drain and exit after SIGTERM before it is killed.
var stopTimeout = 20 * time.Second

// stop ends cardout gracefully, killing it when it does not exit in stopTimeout.
func (s *server) stop() {
	defer s.log.Close()
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(stopTimeout):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

func (s *server) client() *client {
	return &client{base: s.url, hc: &http.Client{Timeout: 3 * time.Minute}}
}

func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

func withoutCardout(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "CARDOUT_") {
			out = append(out, kv)
		}
	}
	return out
}
