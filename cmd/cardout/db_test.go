package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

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

func TestDBFlagHintKeepsOtherErrors(t *testing.T) {
	if err := dbFlagHint(nil); err != nil {
		t.Fatalf("dbFlagHint(nil) = %v", err)
	}
	other := errors.New("unknown flag --dbx")
	if err := dbFlagHint(other); err != other {
		t.Fatalf("dbFlagHint(%v) = %v, want it unchanged", other, err)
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
