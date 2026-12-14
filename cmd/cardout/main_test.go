package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/server"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func TestServeStartupErrorStopsMergeCheck(t *testing.T) {
	st, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	done := make(chan error, 1)
	go func() {
		done <- serve(watchSignals(signals(t), zerolog.Nop()), "not-an-address", st, zerolog.Nop())
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("serve with a bad listen address returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after a startup error")
	}
}

func TestFollowLeaderLost(t *testing.T) {
	base := watchSignals(signals(t), zerolog.Nop())
	lost := make(chan error, 1)
	lc, done := followLeader(base, lost, zerolog.Nop())
	gone := errors.New("connection reset")
	lost <- gone
	waitDone(t, lc.drain, "drain after loss")
	waitDone(t, lc.stop, "stop after loss")
	if !lc.flag.Draining() {
		t.Fatal("readiness still up after the leader lock was lost")
	}
	if base.stop.Err() != nil {
		t.Fatal("the signal lifecycle was stopped too")
	}
	if err := done(); !errors.Is(err, gone) {
		t.Fatalf("done() = %v, want the loss", err)
	}
}

func TestFollowLeaderHeld(t *testing.T) {
	lc, done := followLeader(watchSignals(signals(t), zerolog.Nop()), make(chan error), zerolog.Nop())
	if lc.drain.Err() != nil || lc.stop.Err() != nil || lc.flag.Draining() {
		t.Fatal("lifecycle ended while the lock is held")
	}
	if err := done(); err != nil {
		t.Fatalf("done() = %v", err)
	}
}

// pgServeDSN creates a schema of its own on CARDOUT_TEST_PG_DSN and returns a DSN that
// uses it, with an admin connection to the same database.
func pgServeDSN(t *testing.T) (string, *sql.DB) {
	t.Helper()
	base := os.Getenv("CARDOUT_TEST_PG_DSN")
	if base == "" {
		t.Skip("CARDOUT_TEST_PG_DSN not set")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String(), admin
}

func TestServeStopsWhenPostgresLeaderLost(t *testing.T) {
	dsn, admin := pgServeDSN(t)
	for _, k := range []string{secretEnv, secretPreviousEnv, githubClientIDEnv, githubClientSecretEnv, githubCallbackEnv, tokenEnv, ownerEnv, trustedProxyEnv} {
		t.Setenv(k, "")
	}
	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, dsn)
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
	done := make(chan error, 1)
	go func() {
		done <- (&ServeCmd{Listen: "127.0.0.1:0", DataDir: filepath.Join(t.TempDir(), "data")}).
			run(watchSignals(signals(t), zerolog.Nop()), zerolog.New(pw))
	}()
	mainURL := waitLog(t, lines, "listening on http://", "")
	waitStatus(t, mainURL+"/readyz", http.StatusOK)

	// 0x636172646F7574 is store.leaderLockID, split into the two halves pg_locks shows.
	var ended bool
	if err := admin.QueryRow(`SELECT pg_terminate_backend(pid) FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND objsubid = 1
		AND classid = x'00636172'::int::oid AND objid = x'646F7574'::int::oid`).Scan(&ended); err != nil || !ended {
		t.Fatalf("terminate the leader session: %v, %v", ended, err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "leader lock lost") {
			t.Fatalf("serve after losing the lock = %v, want the loss", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve kept running after the leader lock was lost")
	}
	if resp, err := http.Get(mainURL + "/readyz"); err == nil {
		resp.Body.Close()
		t.Fatalf("main listener still answers after the loss: %s", resp.Status)
	}
}

// upgradeStore serves ListRepos and MergeDue from fixed data.
type upgradeStore struct {
	store.Store
	repos []core.Repo
	open  map[string][]string
}

func (s upgradeStore) ListRepos(context.Context) ([]core.Repo, error) { return s.repos, nil }
func (s upgradeStore) MergeDue(_ context.Context, hash string) ([]core.Card, []string, error) {
	return nil, s.open[hash], nil
}

func TestUpgradeWarnings(t *testing.T) {
	url := "https://github.com/a/b"
	st := upgradeStore{
		repos: []core.Repo{{Hash: "AAAAAAAA"}, {Hash: "BBBBBBBB"}, {Hash: "CCCCCCCC"}, {Hash: "DDDDDDDD", URL: &url, HasToken: true}},
		open:  map[string][]string{"AAAAAAAA": {"CO-AAAAAAAA-1"}, "BBBBBBBB": {"CO-BBBBBBBB-1"}, "DDDDDDDD": {"CO-DDDDDDDD-1"}},
	}
	var logs bytes.Buffer
	if err := upgradeWarnings(context.Background(), st, zerolog.New(&logs), false); err != nil {
		t.Fatal(err)
	}
	s := logs.String()
	if !strings.Contains(s, `"repos":2,"message":"repositories without a URL`) || !strings.Contains(s, `"repos":1,"message":"CARDOUT_SECRET is not set`) {
		t.Fatalf("log = %s", s)
	}

	logs.Reset()
	st.repos = st.repos[2:]
	if err := upgradeWarnings(context.Background(), st, zerolog.New(&logs), true); err != nil || logs.Len() != 0 {
		t.Fatalf("log = %s, %v", logs.String(), err)
	}
}

func TestSecretIsNotAFlag(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"serve", "--secret", "x"}); err == nil {
		t.Fatal("serve --secret was accepted")
	}
	var help bytes.Buffer
	p.Stdout = &help
	_, _ = p.Parse([]string{"serve", "--help"})
	if strings.Contains(help.String(), "--secret") || !strings.Contains(help.String(), "CARDOUT_SECRET") {
		t.Fatalf("help = %s", help.String())
	}
}

func TestDBConfigDefaultsToSQLite(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(dbDriverEnv, "")
	t.Setenv(dbDSNEnv, "")
	cfg, err := dbConfig()
	if err != nil || cfg != (sqlstore.Config{Driver: "sqlite", DSN: "cardout.db"}) {
		t.Fatalf("dbConfig() = %+v, %v", cfg, err)
	}
	var logs bytes.Buffer
	st, err := openDB(context.Background(), cfg, nil, zerolog.New(&logs))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wd, _ := os.Getwd()
	if _, err := os.Stat(filepath.Join(wd, "cardout.db")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), `"driver":"sqlite","db":"`+filepath.Join(wd, "cardout.db")+`"`) {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestDBConfigUnsetsDSN(t *testing.T) {
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, "x.db")
	cfg, err := dbConfig()
	if err != nil || cfg.DSN != "x.db" {
		t.Fatalf("dbConfig() = %+v, %v", cfg, err)
	}
	if _, ok := os.LookupEnv(dbDSNEnv); ok {
		t.Fatal(dbDSNEnv + " is still set")
	}
}

func TestDBConfigErrors(t *testing.T) {
	for _, tc := range []struct{ driver, dsn, want string }{
		{"postgres", "", dbDSNEnv},
		{"mysql", "postgres://u:hunter2@h/db", dbDriverEnv},
		{"postgres", "host=h password = hunter2 port=x", dbDSNEnv},
		{"postgres", "host=h password='abc hunter2", dbDSNEnv},
		{"postgres", "postgres://a:hunt@er2@h:x/c", dbDSNEnv},
	} {
		t.Setenv(dbDriverEnv, tc.driver)
		t.Setenv(dbDSNEnv, tc.dsn)
		_, err := dbConfig()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s %q: err = %v", tc.driver, tc.dsn, err)
		}
		for _, secret := range []string{"hunter2", "hunt", "er2", "abc"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%s %q: err %q leaks %q", tc.driver, tc.dsn, err, secret)
			}
		}
	}
}

func TestRedactDSN(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://alice:hunter2@db.example:5433/cards?sslmode=disable":     "postgres://alice:xxxxx@db.example:5433/cards",
		"host=db.example port=5433 user=alice password=hunter2 dbname=cards": "postgres://alice:xxxxx@db.example:5433/cards",
		"postgres://alice@db.example/cards":                                  "postgres://alice@db.example:5432/cards",
		"postgres://alice:hunter2@[::1:5432/cards":                           "(unparseable DSN)",
	} {
		got := redactDSN(dsn)
		if got != want || strings.Contains(got, "hunter2") {
			t.Errorf("redactDSN(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestDBFlagRemoved(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Parse([]string{"serve", "--db", "x.db"})
	if err = dbFlagHint(err); err == nil || !strings.Contains(err.Error(), dbDSNEnv) {
		t.Fatalf("serve --db: err = %v", err)
	}
	var help bytes.Buffer
	p.Stdout = &help
	_, _ = p.Parse([]string{"serve", "--help"})
	if strings.Contains(help.String(), "--db") || !strings.Contains(help.String(), dbDriverEnv) || !strings.Contains(help.String(), dbDSNEnv) {
		t.Fatalf("help = %s", help.String())
	}
}

func TestOpenDBPostgres(t *testing.T) {
	base := os.Getenv("CARDOUT_TEST_PG_DSN")
	if base == "" {
		t.Skip("CARDOUT_TEST_PG_DSN not set")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	password, ok := u.User.Password()
	if !ok || password == "" {
		password = "hunter2" // ignored under trust auth, still exercises the redaction
		u.User = url.UserPassword(u.User.Username(), password)
	}
	q := u.Query()
	q.Set("options", "-c search_path="+schema)
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20") // libpq-style DSNs do not read + as a space
	dsn := u.String()

	t.Setenv(dbDriverEnv, "postgres")
	t.Setenv(dbDSNEnv, dsn)
	cfg, err := dbConfig()
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	st, err := openDB(context.Background(), cfg, nil, zerolog.New(&logs))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !strings.Contains(logs.String(), `"driver":"postgres","db":"`+redactDSN(dsn)+`"`) || strings.Contains(logs.String(), password) {
		t.Fatalf("log = %s", logs.String())
	}
	var tables int
	if err := admin.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name = 'goose_db_version'", schema).Scan(&tables); err != nil || tables != 1 {
		t.Fatalf("migrated outside %s: %d, %v", schema, tables, err)
	}
}

func setAuthEnv(t *testing.T, id, secret, callback string) {
	t.Helper()
	t.Setenv(githubClientIDEnv, id)
	t.Setenv(githubClientSecretEnv, secret)
	t.Setenv(githubCallbackEnv, callback)
}

func TestAuthConfigDisabled(t *testing.T) {
	setAuthEnv(t, "", "", "")
	if cfg, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", false, ""); cfg != nil || err != nil {
		t.Fatalf("authConfig() = %+v, %v", cfg, err)
	}
}

func TestAuthConfigDefaultCallback(t *testing.T) {
	for listen, want := range map[string]string{
		"127.0.0.1:8080": "http://127.0.0.1:8080/auth/github/callback",
		"localhost:9000": "http://127.0.0.1:9000/auth/github/callback",
		"[::1]:8080":     "http://[::1]:8080/auth/github/callback",
		"127.0.0.1:80":   "http://127.0.0.1/auth/github/callback",
	} {
		setAuthEnv(t, "id", "client-secret-xyz", "")
		cfg, err := authConfig(zerolog.Nop(), listen, true, "")
		if err != nil || cfg.ClientID != "id" || cfg.ClientSecret != "client-secret-xyz" || cfg.CallbackURL != want {
			t.Errorf("authConfig(%q) = %+v, %v; want callback %s", listen, cfg, err, want)
		}
		if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
			t.Fatal(githubClientSecretEnv + " is still set")
		}
	}
}

func TestAuthConfigCallbackURL(t *testing.T) {
	for _, cb := range []string{"http://localhost:8080/auth/github/callback", "http://[::1]:8080/auth/github/callback"} {
		setAuthEnv(t, "id", "s", cb)
		if cfg, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", true, ""); err != nil || cfg.CallbackURL != cb {
			t.Errorf("callback %s: %+v, %v", cb, cfg, err)
		}
	}
}

func TestAuthConfigErrors(t *testing.T) {
	for _, tc := range []struct{ id, secret, callback, listen, want string }{
		{"id", "", "", "127.0.0.1:8080", "must be set together"},
		{"", "client-secret-xyz", "", "127.0.0.1:8080", "must be set together"},
		{"id", "client-secret-xyz", "", "127.0.0.1:0", "fixed --listen port"},
		{"id", "client-secret-xyz", "127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "ftp://127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "http://127.0.0.1:8080/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "http://127.0.0.1:9090/auth/github/callback", "127.0.0.1:8080", "local-only"},
		{"id", "client-secret-xyz", "http://cards.example.com:8080/auth/github/callback", "127.0.0.1:8080", "local-only"},
		{"id", "client-secret-xyz", "https://127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", "http://"},
		{"id", "client-secret-xyz", "https://127.0.0.1/auth/github/callback", "127.0.0.1:443", "http://"},
	} {
		setAuthEnv(t, tc.id, tc.secret, tc.callback)
		_, err := authConfig(zerolog.Nop(), tc.listen, true, "")
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "client-secret-xyz") {
			t.Errorf("%+v: err = %v", tc, err)
		}
	}
	setAuthEnv(t, "id", "client-secret-xyz", "")
	if _, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", false, ""); err == nil || err.Error() != "GitHub sign-in needs CARDOUT_SECRET" {
		t.Fatalf("no secret: err = %v", err)
	}
	if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
		t.Fatal(githubClientSecretEnv + " is still set after an error")
	}
}

func TestAuthConfigSkippedOnNonLoopbackListen(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:8080", "[::]:8080", "192.0.2.1:8080"} {
		setAuthEnv(t, "id", "client-secret-xyz", "http://127.0.0.1:8081/auth/github/callback")
		var logs bytes.Buffer
		cfg, err := authConfig(zerolog.New(&logs), listen, true, "")
		if cfg != nil || err != nil {
			t.Fatalf("authConfig(%q) = %+v, %v; want sign-in skipped", listen, cfg, err)
		}
		if s := logs.String(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, "GitHub sign-in skipped") || strings.Contains(s, "client-secret-xyz") {
			t.Fatalf("log = %s", s)
		}
		if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
			t.Fatal(githubClientSecretEnv + " is still set")
		}
	}
}

func TestPublicModeContainerSkipsSignIn(t *testing.T) {
	serviceEnv(t, "", "", "id", "http://127.0.0.1:8081/auth/github/callback")
	var logs bytes.Buffer
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080"}
	if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	if s := logs.String(); !strings.Contains(s, "GitHub sign-in skipped") || strings.Contains(s, "GitHub sign-in enabled") {
		t.Fatalf("log = %s", s)
	}
}

var testToken = strings.Repeat("t", minTokenLen)

// serviceEnv sets the environment run reads, with sign-in on when id is not empty.
func serviceEnv(t *testing.T, token, owner, id, callback string) {
	t.Helper()
	t.Setenv(secretEnv, "")
	if id != "" {
		t.Setenv(secretEnv, strings.Repeat("k", 32))
		setAuthEnv(t, id, "client-secret-xyz", callback)
	} else {
		setAuthEnv(t, "", "", "")
	}
	t.Setenv(tokenEnv, token)
	t.Setenv(ownerEnv, owner)
	t.Setenv(trustedProxyEnv, "")
	t.Setenv(dbDriverEnv, "")
	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "cardout.db"))
}

// startAborted runs c with a drain begun, so a valid configuration returns context.Canceled before serving.
func startAborted(t *testing.T, c ServeCmd, logger zerolog.Logger) error {
	t.Helper()
	sigs := signals(t)
	lc := watchSignals(sigs, zerolog.Nop())
	send(t, sigs, syscall.SIGTERM)
	waitDone(t, lc.drain, "drain")
	c.DataDir = t.TempDir()
	return c.run(lc, logger)
}

func TestServiceModeValidation(t *testing.T) {
	const pub = "https://cards.example.com"
	for _, tc := range []struct {
		name                       string
		mode, publicURL            string
		proxies                    []string
		token, owner, id, callback string
		want                       string
	}{
		{"neither token nor sign-in", "service", pub, nil, "", "", "", "", tokenEnv},
		{"short token with sign-in", "service", pub, []string{"10.0.0.0/8"}, "short-token", "alice@example.com", "id", "", "at least 32 bytes"},
		{"short token", "service", pub, nil, "short-token", "", "", "", "at least 32 bytes"},
		{"missing public URL", "service", "", nil, testToken, "", "", "", "--public-url"},
		{"sign-in without owner", "service", pub, []string{"10.0.0.0/8"}, testToken, "", "id", "", ownerEnv},
		{"owner is a login", "service", pub, []string{"10.0.0.0/8"}, testToken, "alice", "id", "", "email"},
		{"owner with a display name", "service", pub, []string{"10.0.0.0/8"}, testToken, "Alice <alice@example.com>", "id", "", "email"},
		{"http public URL", "service", "http://cards.example.com", nil, testToken, "", "", "", "https://"},
		{"http public URL on a LAN IP", "service", "http://192.168.1.5:8080", nil, testToken, "", "", "", "https://"},
		{"http callback on the public host", "service", "https://cards.example.com", []string{"10.0.0.0/8"}, testToken, "alice@example.com", "id", "http://cards.example.com:443/auth/github/callback", "https://"},
		{"https sign-in without a trusted proxy", "service", pub, nil, testToken, "alice@example.com", "id", "", "--trusted-proxy"},
		{"bad CIDR", "service", pub, []string{"10.0.0.0/33"}, testToken, "", "", "", "--trusted-proxy"},
		{"bare IP", "service", pub, []string{"10.0.0.1"}, testToken, "", "", "", "not a CIDR"},
		{"callback off the public host", "service", pub, nil, testToken, "alice@example.com", "id", "https://evil.example.com/auth/github/callback", "public host"},
		{"callback on another port", "service", pub, nil, testToken, "alice@example.com", "id", "https://cards.example.com:8443/auth/github/callback", "public host"},
		{"callback bad path", "service", pub, nil, testToken, "alice@example.com", "id", "https://cards.example.com/callback", githubCallbackEnv},
		{"trusted proxy outside service", "standalone", pub, []string{"10.0.0.0/8"}, "", "", "", "", "--mode service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serviceEnv(t, tc.token, tc.owner, tc.id, tc.callback)
			c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: tc.publicURL, Mode: tc.mode, TrustedProxy: tc.proxies}
			err := startAborted(t, c, zerolog.Nop())
			if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if tc.token != "" && strings.Contains(err.Error(), tc.token) {
				t.Fatalf("err %q leaks the token", err)
			}
		})
	}
}

func TestServiceModeStarts(t *testing.T) {
	for _, tc := range []struct{ name, publicURL, owner, id, callback, wantCallback string }{
		{"bearer only", "https://cards.example.com", "", "", "", "none"},
		{"owner without sign-in", "https://cards.example.com", "alice", "", "", "none"},
		{"default callback", "https://cards.example.com", "alice@example.com", "id", "", "https://cards.example.com/auth/github/callback"},
		{"localhost", "http://localhost:8080", "alice@example.com", "id", "", "http://localhost:8080/auth/github/callback"},
		{"loopback IP", "http://127.0.0.1:8080", "alice@example.com", "id", "", "http://127.0.0.1:8080/auth/github/callback"},
		{"IPv6 loopback", "http://[::1]:8080", "alice@example.com", "id", "", "http://[::1]:8080/auth/github/callback"},
		{"override on the public host", "https://cards.example.com", "alice@example.com", "id", "https://Cards.example.com:443/auth/github/callback", "https://Cards.example.com:443/auth/github/callback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serviceEnv(t, testToken, tc.owner, tc.id, tc.callback)
			var logs bytes.Buffer
			c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: tc.publicURL, Mode: "service", TrustedProxy: []string{"10.0.0.0/8", "127.0.0.1/32"}}
			if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
				t.Fatalf("run = %v, want context.Canceled", err)
			}
			s := logs.String()
			if !strings.Contains(s, `"mode":"service","public_url":"`+tc.publicURL+`","callback":"`+tc.wantCallback) ||
				!strings.Contains(s, `"owner":"`+tc.owner+`"`) ||
				!strings.Contains(s, `"trusted_proxies":["10.0.0.0/8","127.0.0.1/32"]`) || strings.Contains(s, testToken) {
				t.Fatalf("log = %s", s)
			}
			if _, ok := os.LookupEnv(tokenEnv); ok {
				t.Fatal(tokenEnv + " is still set")
			}
		})
	}
}

func TestServiceModeStartsWithoutToken(t *testing.T) {
	serviceEnv(t, "", "alice@example.com", "id", "")
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service", TrustedProxy: []string{"10.0.0.0/8"}}
	if err := startAborted(t, c, zerolog.Nop()); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	t.Setenv(ownerEnv, "alice@example.com")
	cfg, err := serviceConfig(true, nil, true)
	if err != nil || cfg.Token != "" {
		t.Fatalf("serviceConfig() without a token = %+v, %v", cfg, err)
	}
}

func TestServiceConfig(t *testing.T) {
	t.Setenv(tokenEnv, testToken)
	t.Setenv(ownerEnv, "alice@example.com")
	cfg, err := serviceConfig(true, []string{"10.1.2.3/8"}, true)
	if err != nil || cfg.Token != testToken || cfg.Owner != "alice@example.com" || len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Fatalf("serviceConfig() = %+v, %v", cfg, err)
	}
	t.Setenv(tokenEnv, testToken)
	if cfg, err := serviceConfig(true, nil, false); err != nil || cfg.Owner != "alice@example.com" {
		t.Fatalf("owner without sign-in: %+v, %v", cfg, err)
	}
	t.Setenv(tokenEnv, testToken)
	if cfg, err := serviceConfig(false, nil, false); cfg != nil || err != nil {
		t.Fatalf("standalone: %+v, %v", cfg, err)
	}
	if _, ok := os.LookupEnv(tokenEnv); ok {
		t.Fatal(tokenEnv + " is still set in standalone mode")
	}
}

func TestMigrateDownTo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardout.db")
	st, err := sqlstore.OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := st.SchemaVersion(context.Background()); err != nil || v != 38 {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
	st.Close()
	t.Setenv(dbDriverEnv, "sqlite")
	t.Setenv(dbDSNEnv, path)

	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := p.Parse([]string{"migrate", "down-to", "5"})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	ctx.Bind(zerolog.New(&logs))
	if err := ctx.Run(); err != nil {
		t.Fatalf("migrate down-to 5: %v", err)
	}
	if !strings.Contains(logs.String(), `"schema":5`) {
		t.Fatalf("log = %s", logs.String())
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int64
	if err := db.QueryRow("SELECT max(version_id) FROM goose_db_version").Scan(&v); err != nil || v != 5 {
		t.Fatalf("schema after down-to = %d, %v", v, err)
	}
	if _, err := p.Parse([]string{"migrate", "down-to", "x"}); err == nil {
		t.Fatal("migrate down-to x was accepted")
	}
}

func TestModeFlag(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"serve", "--mode", "cluster"}); err == nil {
		t.Fatal("serve --mode cluster was accepted")
	}
	if _, err := p.Parse([]string{"serve", "--trusted-proxy", "10.0.0.0/8", "--trusted-proxy", "127.0.0.1/32"}); err != nil ||
		cli.Serve.Mode != "standalone" || len(cli.Serve.TrustedProxy) != 2 {
		t.Fatalf("parse = %+v, %v", cli.Serve, err)
	}
}

func TestTrustedProxyEnv(t *testing.T) {
	t.Run("service reads it", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, " 10.0.0.0/8 ,127.0.0.1/32")
		var logs bytes.Buffer
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service"}
		if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
		if s := logs.String(); !strings.Contains(s, `"trusted_proxies":["10.0.0.0/8","127.0.0.1/32"]`) {
			t.Fatalf("log = %s", s)
		}
	})
	t.Run("flag wins", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, "not-a-cidr")
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service", TrustedProxy: []string{"10.0.0.0/8"}}
		if err := startAborted(t, c, zerolog.Nop()); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
	})
	t.Run("bad entry", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, "10.0.0.0/8,10.0.0.1")
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service"}
		if err := startAborted(t, c, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "not a CIDR") {
			t.Fatalf("err = %v, want not a CIDR", err)
		}
	})
	t.Run("standalone ignores it", func(t *testing.T) {
		serviceEnv(t, "", "", "", "")
		t.Setenv(trustedProxyEnv, "10.0.0.0/8")
		var cli CLI
		p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Parse([]string{"serve", "--listen", "0.0.0.0:0", "--public-url", "http://localhost:8080"}); err != nil ||
			len(cli.Serve.TrustedProxy) != 0 {
			t.Fatalf("parse = %+v, %v; want no trusted proxies from %s", cli.Serve, err, trustedProxyEnv)
		}
		if err := startAborted(t, cli.Serve, zerolog.Nop()); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
	})
}

func TestWorkspacesPerUser(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		bad  bool
	}{{"", 3, false}, {" 5 ", 5, false}, {"0", 0, false}, {"-1", 0, true}, {"many", 0, true}} {
		t.Setenv(workspacesEnv, tc.env)
		got, err := workspacesPerUser()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %d, %v; want %d, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
	}
}

func TestRateLimits(t *testing.T) {
	t.Setenv(rateTokenEnv, "")
	t.Setenv(rateWorkspaceEnv, " 0 ")
	t.Setenv(rateIPEnv, "30")
	got, err := rateLimits()
	if err != nil || got != (server.RateLimits{Token: server.DefaultRateLimits.Token, Workspace: 0, IP: 30}) {
		t.Fatalf("rateLimits = %+v, %v", got, err)
	}
	for _, v := range []string{"-1", "lots"} {
		t.Setenv(rateTokenEnv, v)
		if _, err := rateLimits(); err == nil || !strings.Contains(err.Error(), rateTokenEnv) {
			t.Errorf("%q = %v, want an error naming %s", v, err, rateTokenEnv)
		}
	}
}

func TestWorkerShare(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		bad  bool
	}{{"", 2, false}, {" 4 ", 4, false}, {"1", 1, false}, {"0", 0, true}, {"-1", 0, true}, {"some", 0, true}} {
		t.Setenv(workerShareEnv, tc.env)
		got, err := workerShare()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %d, %v; want %d, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
	}
}

func TestGitHubAPIBase(t *testing.T) {
	for _, tc := range []struct {
		env, want string
		bad       bool
	}{
		{"", "https://api.github.com", false},
		{" http://127.0.0.1:9000/ ", "http://127.0.0.1:9000", false},
		{"https://ghe.example.com/api/v3/", "https://ghe.example.com/api/v3", false},
		{"ghe.example.com", "", true},
		{"ftp://ghe.example.com", "", true},
		{"https://ghe.example.com/?x=1", "", true},
	} {
		t.Setenv(githubAPIEnv, tc.env)
		got, err := githubAPIBase()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %q, %v; want %q, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
		if err != nil && !strings.Contains(err.Error(), githubAPIEnv) {
			t.Errorf("%q: error %v does not name %s", tc.env, err, githubAPIEnv)
		}
	}
}

func TestGitHubOAuthEndpoint(t *testing.T) {
	for _, tc := range []struct {
		env, auth, token string
		bad              bool
	}{
		{"", "", "", false},
		{" https://ghe.example.com/ ", "https://ghe.example.com/login/oauth/authorize", "https://ghe.example.com/login/oauth/access_token", false},
		{"http://127.0.0.1:9000", "http://127.0.0.1:9000/login/oauth/authorize", "http://127.0.0.1:9000/login/oauth/access_token", false},
		{"ghe.example.com", "", "", true},
		{"https://u:p@ghe.example.com", "", "", true},
	} {
		t.Setenv(githubWebEnv, tc.env)
		got, err := githubOAuthEndpoint()
		if (err != nil) != tc.bad || got.AuthURL != tc.auth || got.TokenURL != tc.token {
			t.Errorf("%q = %+v, %v; want %s %s, bad %v", tc.env, got, err, tc.auth, tc.token, tc.bad)
		}
		if err != nil && !strings.Contains(err.Error(), githubWebEnv) {
			t.Errorf("%q: error %v does not name %s", tc.env, err, githubWebEnv)
		}
	}
}

func setAppEnv(t *testing.T, id, key, secret string) {
	t.Helper()
	t.Setenv(githubAppIDEnv, id)
	t.Setenv(githubAppKeyEnv, key)
	t.Setenv(githubWebhookSecretEnv, secret)
}

func testAppPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestGitHubAppConfig(t *testing.T) {
	setAppEnv(t, "", "", "")
	if app, err := githubAppConfig(zerolog.Nop()); app != nil || err != nil {
		t.Fatalf("none set = %+v, %v", app, err)
	}
	key := testAppPEM(t)
	for _, k := range []string{key, strings.ReplaceAll(key, "\n", `\n`)} {
		setAppEnv(t, "42", k, "whsec_xyz")
		app, err := githubAppConfig(zerolog.Nop())
		if err != nil || app.id != 42 || app.key == nil || app.webhookSecret != "whsec_xyz" {
			t.Fatalf("githubAppConfig = %+v, %v", app, err)
		}
		for _, name := range []string{githubAppKeyEnv, githubWebhookSecretEnv} {
			if _, ok := os.LookupEnv(name); ok {
				t.Fatalf("%s is still set", name)
			}
		}
	}
}

func TestGitHubAppConfigErrors(t *testing.T) {
	key := testAppPEM(t)
	for _, tc := range []struct{ id, key, secret, want string }{
		{"42", "", "", "missing CARDOUT_GITHUB_APP_KEY, CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"", key, "", "missing CARDOUT_GITHUB_APP_ID, CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"", "", "whsec_xyz", "missing CARDOUT_GITHUB_APP_ID, CARDOUT_GITHUB_APP_KEY"},
		{"42", key, " ", "missing CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"abc", key, "whsec_xyz", "not a GitHub App id"},
		{"-1", key, "whsec_xyz", "not a GitHub App id"},
		{"42", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("nope")})), "whsec_xyz", "not a PEM RSA private key"},
	} {
		setAppEnv(t, tc.id, tc.key, tc.secret)
		_, err := githubAppConfig(zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "whsec_xyz") || strings.Contains(err.Error(), "BEGIN") {
			t.Errorf("%s/%q: err = %v, want %q", tc.id, tc.secret, err, tc.want)
		}
	}
}

func TestGitHubAppConfigKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.pem")
	if err := os.WriteFile(path, []byte(testAppPEM(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	setAppEnv(t, "42", "", "whsec_xyz")
	t.Setenv(githubAppKeyFileEnv, " "+path+" ")
	app, err := githubAppConfig(zerolog.Nop())
	if err != nil || app.id != 42 || app.key == nil || app.webhookSecret != "whsec_xyz" {
		t.Fatalf("githubAppConfig = %+v, %v", app, err)
	}
	for _, name := range []string{githubAppKeyEnv, githubAppKeyFileEnv, githubWebhookSecretEnv} {
		if _, ok := os.LookupEnv(name); ok {
			t.Fatalf("%s is still set", name)
		}
	}

	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, file, want string }{
		{testAppPEM(t), path, "not both"},
		{"", filepath.Join(dir, "missing.pem"), "CARDOUT_GITHUB_APP_KEY_FILE: open"},
		{"", bad, "CARDOUT_GITHUB_APP_KEY_FILE: " + bad + " is not a PEM RSA private key"},
		{"", empty, "missing CARDOUT_GITHUB_APP_KEY"},
	} {
		setAppEnv(t, "42", tc.key, "whsec_xyz")
		t.Setenv(githubAppKeyFileEnv, tc.file)
		_, err := githubAppConfig(zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "BEGIN") {
			t.Errorf("%s: err = %v, want %q", tc.file, err, tc.want)
		}
	}
}

func TestGraceDays(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		bad  bool
	}{{"", core.DefaultGraceDays, false}, {" 7 ", 7, false}, {"0", 0, false}, {"-1", 0, true}, {"soon", 0, true}} {
		t.Setenv(graceDaysEnv, tc.env)
		got, err := graceDays()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %d, %v; want %d, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
	}
}

func TestLoadDotEnv(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("CARDOUT_SECRET=from-dotenv\nCARDOUT_OWNER=dotenv@example.com\nCARDOUT_URL=https://evil.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{secretEnv, cloneServerEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv(ownerEnv, "env@example.com")
	loadDotEnv(".env")
	if got := os.Getenv(secretEnv); got != "from-dotenv" {
		t.Errorf("%s = %q, want it from .env", secretEnv, got)
	}
	if got := os.Getenv(ownerEnv); got != "env@example.com" {
		t.Errorf("%s = %q, want the environment to win over .env", ownerEnv, got)
	}
	if got, set := os.LookupEnv(cloneServerEnv); set {
		t.Errorf("%s = %q, want it never read from .env", cloneServerEnv, got)
	}
	loadDotEnv("missing.env")
}

func TestGitHubAppConfigKeyFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, []byte(testAppPEM(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode os.FileMode
		warn bool
	}{{0o600, false}, {0o400, false}, {0o640, true}, {0o604, true}} {
		if err := os.Chmod(path, tc.mode); err != nil {
			t.Fatal(err)
		}
		setAppEnv(t, "42", "", "whsec_xyz")
		t.Setenv(githubAppKeyFileEnv, path)
		var logs bytes.Buffer
		if _, err := githubAppConfig(zerolog.New(&logs)); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(logs.String(), "chmod 600"); got != tc.warn {
			t.Errorf("mode %v: warned = %v, want %v (%s)", tc.mode, got, tc.warn, logs.String())
		}
	}
}

// TestRLSBypassWarningDocs checks the warning names the role steps and the checklist, and that
// both anchors are headings of docs/modes.md.
func TestRLSBypassWarningDocs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "modes.md"))
	if err != nil {
		t.Fatal(err)
	}
	anchors := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		heading := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
		var slug strings.Builder
		for _, r := range heading {
			switch {
			case r == ' ':
				slug.WriteRune('-')
			case r == '-' || r == '_' || ('a' <= r && r <= 'z') || ('0' <= r && r <= '9'):
				slug.WriteRune(r)
			}
		}
		anchors[slug.String()] = true
	}
	for _, doc := range []string{nonSuperuserRoleDoc, productionChecklistDoc} {
		if !strings.Contains(rlsBypassWarning, doc) {
			t.Errorf("warning %q does not name %s", rlsBypassWarning, doc)
		}
		path, anchor, _ := strings.Cut(doc, "#")
		if path != "docs/modes.md" || !anchors[anchor] {
			t.Errorf("%s is not a heading of docs/modes.md", doc)
		}
	}
}
