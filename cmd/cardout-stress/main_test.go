package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestRunPasses(t *testing.T) {
	cli := fakeCLI(t, "ok")
	code, stdout, stderr := runFake(t, cli)
	if code != 0 {
		t.Fatalf("run = %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
	}
	rep := readReport(t, cli.Out)
	if !rep.Pass || rep.DB != "sqlite" || len(rep.Scenarios) != 1 {
		t.Fatalf("report = %+v", rep)
	}
	s := rep.Scenarios[0]
	if s.Name != cardWaitName || s.Requests != 2*(maxWaiters+overflowWaiters) || s.Errors != 0 ||
		s.Metrics["busy_rejected"] != float64(2*overflowWaiters) || s.Metrics["overflow_accepted"] != 0 || len(s.Checks) != 5 {
		t.Fatalf("card_wait = %+v", s)
	}
	md, err := os.ReadFile(filepath.Join(cli.Out, "summary.md"))
	if err != nil || string(md) != stdout || !strings.Contains(stdout, "# CardOut stress: PASS") {
		t.Fatalf("summary.md = %q, %v; stdout = %q", md, err, stdout)
	}
	if _, err := os.Stat(filepath.Join(cli.Out, "cardout.log")); err != nil {
		t.Fatal(err)
	}
}

func TestRunFailsAThreshold(t *testing.T) {
	cli := fakeCLI(t, "ok")
	cli.Rounds = 1
	cli.Set = []string{"card_wait.latency_p95_ms=-1"}
	if code, _, stderr := runFake(t, cli); code != 1 {
		t.Fatalf("run = %d, want 1; stderr:\n%s", code, stderr)
	}
	rep := readReport(t, cli.Out)
	if rep.Pass || rep.Scenarios[0].Pass {
		t.Fatalf("report passed: %+v", rep)
	}
}

func TestRunFailsWithoutTheCap(t *testing.T) {
	cli := fakeCLI(t, "nocap")
	cli.Rounds = 1
	code, stdout, _ := runFake(t, cli)
	if code != 1 || !strings.Contains(stdout, "| `overflow_accepted` | 8 | 0 | FAIL |") {
		t.Fatalf("run = %d, stdout:\n%s", code, stdout)
	}
}

func TestRunFailsWhenWaitersDoNotSettle(t *testing.T) {
	old := settleTimeout
	settleTimeout = 200 * time.Millisecond
	t.Cleanup(func() { settleTimeout = old })
	cli := fakeCLI(t, "stuck")
	cli.Rounds = 1
	code, stdout, _ := runFake(t, cli)
	if code != 1 || !strings.Contains(stdout, "- FAIL: round 1: the 16 waiters did not all hold a slot") {
		t.Fatalf("run = %d, stdout:\n%s", code, stdout)
	}
}

func TestRunFailsOnAWrongCard(t *testing.T) {
	cli := fakeCLI(t, "wrong")
	cli.Rounds = 1
	code, stdout, _ := runFake(t, cli)
	if code != 1 || !strings.Contains(stdout, "waiter returned [CO-ABCD1234-999], want [CO-ABCD1234-1]") {
		t.Fatalf("run = %d, stdout:\n%s", code, stdout)
	}
	if s := readReport(t, cli.Out).Scenarios[0]; s.Errors != maxWaiters || s.ErrorRate == 0 {
		t.Fatalf("card_wait = %+v", s)
	}
}

func TestRunKillsADeafCardout(t *testing.T) {
	old := stopTimeout
	stopTimeout = 100 * time.Millisecond
	t.Cleanup(func() { stopTimeout = old })
	cli := fakeCLI(t, "deaf")
	cli.Rounds = 1
	if code, _, stderr := runFake(t, cli); code != 0 {
		t.Fatalf("run = %d, stderr:\n%s", code, stderr)
	}
}

func TestRunSetupErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*testing.T, *CLI)
		want string
	}{
		{"bad set", func(t *testing.T, c *CLI) { c.Set = []string{"nope"} }, "want SCENARIO.METRIC=MAX"},
		{"no rounds", func(t *testing.T, c *CLI) { c.Rounds = 0 }, "--rounds must be at least 1"},
		{"bad scenario", func(t *testing.T, c *CLI) { c.Scenario = []string{"nope"} }, `--scenario "nope": want one of card_wait, sse_fanout`},
		{"no pg", func(t *testing.T, c *CLI) { c.DB = "postgres" }, "--db postgres needs CARDOUT_STRESS_PG_DSN or CARDOUT_TEST_PG_DSN"},
		{"exits", func(t *testing.T, c *CLI) { t.Setenv(fakeEnv, "exit") }, "cardout exited before it was ready"},
		{"missing binary", func(t *testing.T, c *CLI) { c.Cardout = filepath.Join(t.TempDir(), "none") }, "start cardout"},
		{"bad out", func(t *testing.T, c *CLI) { c.Out = "/dev/null/x" }, "mkdir /dev/null"},
		{"unwritable report", func(t *testing.T, c *CLI) { _ = os.Mkdir(filepath.Join(c.Out, "report.json"), 0o755) }, "report.json"},
		{"no go", func(t *testing.T, c *CLI) { c.Cardout = ""; t.Setenv("PATH", "") }, "build cardout"},
		{"pg down", func(t *testing.T, c *CLI) {
			c.DB = "postgres"
			t.Setenv("CARDOUT_TEST_PG_DSN", "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable&connect_timeout=2")
		}, "connect to PostgreSQL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, e := range pgEnvs {
				t.Setenv(e, "")
			}
			cli := fakeCLI(t, "ok")
			tc.edit(t, &cli)
			if code, _, stderr := runFake(t, cli); code != 2 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("run = %d, stderr %q, want 2 and %q", code, stderr, tc.want)
			}
		})
	}
}

func TestRunNotReadyInTime(t *testing.T) {
	old := readyTimeout
	readyTimeout = 0
	t.Cleanup(func() { readyTimeout = old })
	cli := fakeCLI(t, "ok")
	if code, _, stderr := runFake(t, cli); code != 2 || !strings.Contains(stderr, "not ready in time") {
		t.Fatalf("run = %d, stderr %q", code, stderr)
	}
}

func TestThresholds(t *testing.T) {
	got, err := thresholds([]string{"card_wait.busy_p95_ms=900", "card_wait.error_rate=0.5"})
	if err != nil || got["card_wait.busy_p95_ms"] != 900 || got["card_wait.error_rate"] != 0.5 ||
		got["card_wait.latency_p95_ms"] != defaultThresholds["card_wait.latency_p95_ms"] {
		t.Fatalf("thresholds = %v, %v", got, err)
	}
	if defaultThresholds["card_wait.busy_p95_ms"] != 500 {
		t.Fatal("thresholds changed the defaults")
	}
	for _, bad := range []string{"x", "card_wait.nope=1", "card_wait.error_rate=abc", "card_wait.error_rate=NaN", "card_wait.error_rate=+Inf"} {
		if _, err := thresholds([]string{bad}); err == nil {
			t.Errorf("thresholds(%q) = nil error", bad)
		}
	}
}

func TestPercentiles(t *testing.T) {
	if p := percentiles(nil); p != (Percentiles{}) {
		t.Fatalf("empty = %+v", p)
	}
	ds := make([]time.Duration, 100)
	for i := range ds {
		ds[99-i] = time.Duration(i+1) * time.Millisecond
	}
	if p := percentiles(ds); p != (Percentiles{P50: 50, P95: 95, P99: 99, Max: 100}) {
		t.Fatalf("1..100 ms = %+v", p)
	}
	if ds[0] != 100*time.Millisecond {
		t.Fatal("percentiles sorted its input")
	}
	if p := percentiles([]time.Duration{1500 * time.Microsecond}); p.P50 != 1.5 || p.P99 != 1.5 {
		t.Fatalf("one = %+v", p)
	}
}

func TestJudge(t *testing.T) {
	s := &Scenario{Name: "x", Metrics: map[string]float64{"a": 1, "b": 3, "free": 9}}
	s.judge(map[string]float64{"x.a": 1, "x.b": 2, "y.free": 0})
	if s.Pass || len(s.Checks) != 2 || !s.Checks[0].Pass || s.Checks[1].Pass {
		t.Fatalf("judge = %+v", s)
	}
	s = &Scenario{Name: "x", Metrics: map[string]float64{"a": 1}, Failures: []string{"broken"}}
	s.judge(map[string]float64{"x.a": 1})
	if s.Pass {
		t.Fatal("a scenario with failures passed")
	}
}

func TestFakeGitHub(t *testing.T) {
	hub := fakeGitHub()
	gh := httptest.NewServer(hub)
	defer gh.Close()
	alice := `{"id":` + strconv.FormatInt(userID("alice"), 10) + `,"login":"alice"}`
	for _, tc := range []struct {
		method, path string
		status       int
		body         string
		auth         string
	}{
		{"GET", "/repos/o/r", 200, `{"full_name":"o/r","default_branch":"main"}`, ""},
		{"GET", "/repos/o/r/commits/main", 200, fakeSHA, ""},
		{"GET", "/repos/o/r/commits?sha=main", 200, `[]`, ""},
		{"GET", "/repos/o/r/contents/.cardout.yaml", 404, "", ""},
		{"GET", "/user", 401, "", ""},
		{"GET", "/user", 401, "", "Bearer gho_other"},
		{"GET", "/user", 200, alice, "Bearer " + tokenPrefix + "alice"},
		{"GET", "/user/emails", 200, `[{"email":"alice@cardout-stress.invalid","verified":true,"primary":true}]`, "token " + tokenPrefix + "alice"},
		{"GET", "/users/alice", 200, alice, ""},
		{"GET", "/users/-bad-", 404, "", ""},
		{"POST", "/login/oauth/access_token?code=alice", 200, `{"access_token":"` + tokenPrefix + `alice","token_type":"bearer","scope":"repo,read:user,user:email"}`, ""},
		{"POST", "/login/oauth/access_token?code=a%20b", 400, `{"error":"bad_verification_code"}`, ""},
		{"DELETE", "/user", 404, "", ""},
		{"POST", "/repos/o/r", 404, "", ""},
		{"GET", "/repos/o/r/pulls/7", 200, `{"changed_files":1,"head":{"sha":"` + fakeSHA + `"}}`, ""},
		{"GET", "/repos/o/r/pulls/7/files", 200, `[{"filename":"README.md"}]`, ""},
		{"POST", "/repos/o/r/statuses/" + fakeSHA, 201, `{}`, ""},
		{"POST", "/app/installations/4242/access_tokens", 201, "", ""},
		{"POST", "/app/installations/1/access_tokens", 404, "", ""},
		{"GET", "/installation/repositories", 200, `{"repositories":[{"full_name":"cardout-stress/webhook"}]}`, ""},
	} {
		req, _ := http.NewRequest(tc.method, gh.URL+tc.path, nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status || tc.body != "" && string(b) != tc.body {
			t.Errorf("%s %s = %d %q", tc.method, tc.path, resp.StatusCode, b)
		}
	}
	if calls, statuses := hub.counts("o/r"); calls != 10 || statuses != 1 {
		t.Fatalf("counts = %d calls, %d statuses; want 10 and 1", calls, statuses)
	}
}

func TestWithoutCardout(t *testing.T) {
	got := withoutCardout([]string{"PATH=/bin", "CARDOUT_TOKEN=x", "HOME=/h", "CARDOUT_DB_DSN=y"})
	if strings.Join(got, " ") != "PATH=/bin HOME=/h" {
		t.Fatalf("withoutCardout = %v", got)
	}
}

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metrics":
			if r.URL.Query().Get("x") == "" {
				_, _ = io.WriteString(w, "other 1\n")
			}
		default:
			http.Error(w, `{"error":{"code":"invalid"}}`, http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	c := &client{base: srv.URL, hc: srv.Client()}
	ctx := context.Background()
	if _, err := c.registerRepo(ctx, "o", "r"); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("registerRepo = %v", err)
	}
	if _, err := c.gauge(ctx, waitersMetric); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("gauge = %v", err)
	}
	srv.Close()
	if _, err := c.gauge(ctx, waitersMetric); err == nil {
		t.Fatal("gauge on a closed server = nil")
	}
	if err := c.queue(ctx, "CO-1"); err == nil {
		t.Fatal("queue on a closed server = nil")
	}
}

// TestRunPostgres runs the scenarios with a database on the server in CARDOUT_TEST_PG_DSN.
func TestRunPostgres(t *testing.T) {
	if os.Getenv("CARDOUT_TEST_PG_DSN") == "" {
		t.Skip("CARDOUT_TEST_PG_DSN is not set")
	}
	t.Setenv("CARDOUT_STRESS_PG_DSN", "")
	cli := fakeCLI(t, "ok")
	cli.DB, cli.Rounds = "postgres", 1
	if code, _, stderr := runFake(t, cli); code != 0 || readReport(t, cli.Out).DB != "postgres" {
		t.Fatalf("run = %d, stderr:\n%s", code, stderr)
	}
}

// TestCreateDatabase creates and drops a database on the server in CARDOUT_TEST_PG_DSN.
func TestCreateDatabase(t *testing.T) {
	if _, _, err := createDatabase(context.Background(), "mysql://x"); err == nil {
		t.Fatal("createDatabase(mysql://) = nil error")
	}
	admin := os.Getenv("CARDOUT_TEST_PG_DSN")
	if admin == "" {
		t.Skip("CARDOUT_TEST_PG_DSN is not set")
	}
	ctx := context.Background()
	dsn, drop, err := createDatabase(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := drop(); err != nil {
		t.Fatal(err)
	}
	if _, err := pgx.Connect(ctx, dsn); err == nil {
		t.Fatal("the database is still there after drop")
	}
}
