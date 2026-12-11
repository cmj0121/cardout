// Command cardout-stress load-tests a real cardout process from the outside: it builds and
// starts cardout in a temporary directory, drives it over HTTP, SSE and MCP only, and writes a
// JSON report and a Markdown summary. It exits non-zero when any scenario misses its threshold.
// The one exception is the webhook scenario's GitHub App installation, linked by a row it writes
// into cardout's database, since linking one through cardout takes a sign-in on github.com.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/cmj0121/cardout/internal/e2ekit"
)

// CLI is the command line of cardout-stress.
type CLI struct {
	DB       string        `enum:"sqlite,postgres" default:"sqlite" help:"Database the cardout under test uses: sqlite (a file in the temporary directory) or postgres (a fresh database created on the server in CARDOUT_STRESS_PG_DSN, else CARDOUT_TEST_PG_DSN, and dropped afterwards)."`
	Out      string        `default:"bin/stress" help:"Directory for report.json, summary.md and cardout.log."`
	Cardout  string        `placeholder:"PATH" help:"A cardout binary to test; empty builds ./cmd/cardout into the temporary directory."`
	Set      []string      `placeholder:"SCENARIO.METRIC=MAX" help:"Override a threshold, e.g. card_wait.latency_p95_ms=8000; repeatable."`
	Rounds   int           `default:"5" help:"Rounds of each scenario."`
	Timeout  time.Duration `default:"10m" help:"Upper bound on the whole run."`
	Scenario []string      `placeholder:"NAME" help:"Run only this scenario: card_wait, sse_fanout, concurrent_writes, webhook, card_wait_caps or sse_caps; repeatable, default all."`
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
	var chosen []scenario
	if err == nil {
		chosen, err = selectScenarios(cli.Scenario)
	}
	if err != nil {
		fmt.Fprintln(stderr, "cardout-stress:", err)
		return 2
	}
	started := time.Now()
	rep, err := runAll(ctx, cli, chosen, limits, stderr)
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

// runAll starts cardout and runs each chosen scenario against it.
func runAll(ctx context.Context, cli CLI, chosen []scenario, limits map[string]float64, stderr io.Writer) (*Report, error) {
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
		if err := e2ekit.Build(ctx, bin, stderr); err != nil {
			return nil, err
		}
	}
	hub := fakeGitHub()
	gh := httptest.NewServer(hub)
	defer gh.Close()

	env := []string{"CARDOUT_GITHUB_API_URL=" + gh.URL}
	t := &target{gh: hub, db: cli.DB}
	hooks := slices.ContainsFunc(chosen, func(s scenario) bool { return s.name == webhookName })
	var mainEnv []string
	if hooks {
		app, err := newGitHubApp()
		if err != nil {
			return nil, err
		}
		mainEnv = app.env()
		t.secret = app.secret
	}
	srv, cfg, stop, err := boot(ctx, cli, bin, filepath.Join(tmp, "main"), slices.Concat(env, mainEnv), false, filepath.Join(cli.Out, "cardout.log"), stderr)
	if err != nil {
		return nil, err
	}
	defer stop()
	if hooks {
		if err := e2ekit.LinkInstallation(ctx, cfg, stressInstallation, webhookOwner); err != nil {
			return nil, err
		}
	}
	fmt.Fprintf(stderr, "cardout-stress: cardout (%s) ready at %s\n", cli.DB, srv.URL)
	if slices.ContainsFunc(chosen, func(s scenario) bool { return s.service }) {
		svcEnv, bearer := serviceSetup(gh.URL)
		svc, _, stop, err := boot(ctx, cli, bin, filepath.Join(tmp, "service"), slices.Concat(env, svcEnv), true, filepath.Join(cli.Out, "cardout-service.log"), stderr)
		if err != nil {
			return nil, err
		}
		defer stop()
		t.svc = newClient(svc.URL)
		t.owner = t.svc.bearer(bearer)
		fmt.Fprintf(stderr, "cardout-stress: service-mode cardout (%s) ready at %s\n", cli.DB, svc.URL)
	}

	t.c = newClient(srv.URL)
	rep := &Report{DB: cli.DB, Pass: true}
	for _, sc := range chosen {
		fmt.Fprintf(stderr, "cardout-stress: running %s\n", sc.name)
		res, err := sc.run(ctx, t, cli.Rounds)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sc.name, err)
		}
		res.judge(limits)
		rep.Pass = rep.Pass && res.Pass
		rep.Scenarios = append(rep.Scenarios, res)
	}
	return rep, nil
}

// boot starts bin serve in dir, on a database of its own: a SQLite file in dir, or a fresh
// PostgreSQL database. service runs it in service mode. stop ends it and drops the database.
func boot(ctx context.Context, cli CLI, bin, dir string, env []string, service bool, logPath string, stderr io.Writer) (_ *e2ekit.Server, _ e2ekit.Database, stop func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, e2ekit.Database{}, nil, err
	}
	admin := ""
	if cli.DB == "postgres" {
		if admin = e2ekit.AdminDSN(pgEnvs...); admin == "" {
			return nil, e2ekit.Database{}, nil, fmt.Errorf("--db postgres needs %s, e.g. postgres://postgres@localhost:5432/postgres?sslmode=disable", strings.Join(pgEnvs, " or "))
		}
	}
	db, drop, err := e2ekit.Prepare(ctx, cli.DB, dir, admin, "stress")
	if err != nil {
		return nil, db, nil, err
	}
	dropDB := func() {
		if err := drop(); err != nil {
			fmt.Fprintln(stderr, "cardout-stress:", err)
		}
	}
	srv, err := e2ekit.Start(ctx, e2ekit.Options{Bin: bin, Dir: dir, Env: slices.Concat(env, db.Env()), LogPath: logPath, Service: service})
	if err != nil {
		dropDB()
		return nil, db, nil, err
	}
	return srv, db, func() {
		srv.Stop()
		dropDB()
	}, nil
}

// target is what a scenario drives: the cardout under test, the fake GitHub it reads, the
// GitHub App's webhook secret ("" when the webhook scenario is not chosen) and the database
// kind. A scenario that needs service mode also gets svc, a second cardout in service mode
// whose sign-in runs on the fake GitHub, and owner, svc with its owner's static bearer.
type target struct {
	c      *client
	gh     *fakeHub
	secret string
	db     string
	svc    *client
	owner  *client
}

// scenario is one load pattern, run for the given number of rounds; service ones run on the
// service-mode cardout.
type scenario struct {
	name    string
	service bool
	run     func(ctx context.Context, t *target, rounds int) (*Scenario, error)
}

var scenarios = []scenario{
	{name: cardWaitName, run: func(ctx context.Context, t *target, rounds int) (*Scenario, error) {
		return runCardWait(ctx, t.c, rounds)
	}},
	{name: sseName, run: runSSE},
	{name: writesName, run: runWrites},
	{name: webhookName, run: runWebhook},
	{name: capsName, service: true, run: runCardWaitCaps},
	{name: sseCapsName, service: true, run: runSSECaps},
}

// selectScenarios returns the scenarios named, in their usual order; every one when none is.
func selectScenarios(names []string) ([]scenario, error) {
	if len(names) == 0 {
		return scenarios, nil
	}
	known := make([]string, len(scenarios))
	for i, s := range scenarios {
		known[i] = s.name
	}
	for _, n := range names {
		if !slices.Contains(known, n) {
			return nil, fmt.Errorf("--scenario %q: want one of %s", n, strings.Join(known, ", "))
		}
	}
	var out []scenario
	for _, s := range scenarios {
		if slices.Contains(names, s.name) {
			out = append(out, s)
		}
	}
	return out, nil
}
