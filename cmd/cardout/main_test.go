package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

func TestServeStartupErrorStopsMergeCheck(t *testing.T) {
	st, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"))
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

// upgradeStore serves ListRepos and MergeDue from fixed data.
type upgradeStore struct {
	store.Store
	repos []store.Repo
	open  map[string][]string
}

func (s upgradeStore) ListRepos(context.Context) ([]store.Repo, error) { return s.repos, nil }
func (s upgradeStore) MergeDue(_ context.Context, hash string) ([]store.Card, []string, error) {
	return nil, s.open[hash], nil
}

func TestUpgradeWarnings(t *testing.T) {
	url := "https://github.com/a/b"
	st := upgradeStore{
		repos: []store.Repo{{Hash: "AAAAAAAA"}, {Hash: "BBBBBBBB"}, {Hash: "CCCCCCCC"}, {Hash: "DDDDDDDD", URL: &url, HasToken: true}},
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
	if err != nil || cfg != (store.Config{Driver: "sqlite", DSN: "cardout.db"}) {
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
	if cfg, err := authConfig("127.0.0.1:8080", false); cfg != nil || err != nil {
		t.Fatalf("authConfig() = %+v, %v", cfg, err)
	}
}

func TestAuthConfigDefaultCallback(t *testing.T) {
	for listen, want := range map[string]string{
		"127.0.0.1:8080": "http://127.0.0.1:8080/auth/github/callback",
		"localhost:9000": "http://127.0.0.1:9000/auth/github/callback",
		"[::1]:8080":     "http://[::1]:8080/auth/github/callback",
		"0.0.0.0:8080":   "http://127.0.0.1:8080/auth/github/callback",
		"127.0.0.1:80":   "http://127.0.0.1/auth/github/callback",
	} {
		setAuthEnv(t, "id", "client-secret-xyz", "")
		cfg, err := authConfig(listen, true)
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
		if cfg, err := authConfig("127.0.0.1:8080", true); err != nil || cfg.CallbackURL != cb {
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
		{"id", "client-secret-xyz", "http://cards.example.com:8080/auth/github/callback", "0.0.0.0:8080", "local-only"},
		{"id", "client-secret-xyz", "https://127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", "http://"},
		{"id", "client-secret-xyz", "https://127.0.0.1/auth/github/callback", "127.0.0.1:443", "http://"},
	} {
		setAuthEnv(t, tc.id, tc.secret, tc.callback)
		_, err := authConfig(tc.listen, true)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "client-secret-xyz") {
			t.Errorf("%+v: err = %v", tc, err)
		}
	}
	setAuthEnv(t, "id", "client-secret-xyz", "")
	if _, err := authConfig("127.0.0.1:8080", false); err == nil || err.Error() != "GitHub sign-in needs CARDOUT_SECRET" {
		t.Fatalf("no secret: err = %v", err)
	}
	if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
		t.Fatal(githubClientSecretEnv + " is still set after an error")
	}
}
