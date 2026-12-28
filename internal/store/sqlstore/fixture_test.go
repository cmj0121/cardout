// The fixtures and helpers the tests of this package share: the backends the suite runs on, the
// boards it starts from, and the small assertions.

package sqlstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/migrations"
	"github.com/pressly/goose/v3"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
)

const (
	repoA = "3F9A1B2C"
	repoB = "A7C04E91"
)

var human = core.Actor{Kind: "human", Name: "local"}

// hashRand yields the bytes of hashes in order, so CreateRepo generates them, then random bytes.
func hashRand(hashes ...string) io.Reader {
	var b []byte
	for _, h := range hashes {
		d, err := hex.DecodeString(h)
		if err != nil {
			panic(err)
		}
		b = append(b, d...)
	}
	return io.MultiReader(bytes.NewReader(b), rand.Reader)
}

func testURL(hash string) string { return "https://example.invalid/test/" + strings.ToLower(hash) }

// addRepo creates a repo with a fixed hash and a URL under example.invalid.
func addRepo(t *testing.T, s *SQL, hash, name string) core.Repo {
	t.Helper()
	s.rand = hashRand(hash)
	r, err := s.CreateRepo(context.Background(), core.NewRepo{URL: testURL(hash), Name: name})
	if err != nil || r.Hash != hash {
		t.Fatalf("CreateRepo %s = %+v, %v", hash, r, err)
	}
	return r
}

func ka(id int) string { return fmt.Sprintf("CO-%s-%d", repoA, id) }

func kb(id int) string { return fmt.Sprintf("CO-%s-%d", repoB, id) }

// testClock ticks one second per reading and can jump ahead.
type testClock struct {
	mu   sync.Mutex
	tick time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = c.tick.Add(time.Second)
	return c.tick
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = c.tick.Add(d)
}

func open(t *testing.T) *SQL {
	s, _ := openClock(t)
	return s
}

func openClock(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	return openStore(t, WithClock(clock.now)), clock
}

// fixture builds repo A:
//
//	1 epic
//	├─ 2 story ─ 3 task, 4 task, 5 bug
//	├─ 6 story ─ 7 task
//	└─ 8 task
//
// plus repo B with card 1, in rank order A1..A8. Task 8 sits beneath the epic as a card filed
// before the hierarchy rule did: it is filed top-level and moved there in SQL.
func fixture(t *testing.T) *SQL {
	t.Helper()
	s, _ := fixtureClock(t)
	return s
}

func fixtureClock(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	s, clock := openClock(t)
	addRepo(t, s, repoA, "cmj/cardout")
	addRepo(t, s, repoB, "cmj/wisdom")
	cards := []core.NewCard{
		{Type: "epic", Subject: "epic"},
		{Type: "story", Subject: "story 2", Parent: new(ka(1))},
		{Type: "task", Subject: "task 3", Parent: new(ka(2))},
		{Type: "task", Subject: "task 4", Parent: new(ka(2))},
		{Type: "bug", Subject: "bug 5", Parent: new(ka(2))},
		{Type: "story", Subject: "story 6", Parent: new(ka(1))},
		{Type: "task", Subject: "task 7", Parent: new(ka(6))},
		{Type: "task", Subject: "task 8"},
	}
	for _, c := range cards {
		c.Repo = repoA
		mustCreate(t, s, c)
	}
	legacyParent(t, s, ka(8), ka(1))
	mustCreate(t, s, core.NewCard{Repo: repoB, Type: "task", Subject: "b1"})
	return s, clock
}

// legacyParent puts key beneath parent in SQL, bypassing the hierarchy rule, as a card filed
// before the rule was enforced.
func legacyParent(t *testing.T, s *SQL, key, parent string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET parent = ? WHERE key = ?"), parent, key); err != nil {
		t.Fatalf("legacyParent: %v", err)
	}
}

func mustCreate(t *testing.T, s *SQL, in core.NewCard) core.Card {
	t.Helper()
	c, err := s.CreateCard(context.Background(), in, human)
	if err != nil {
		t.Fatalf("CreateCard %+v: %v", in, err)
	}
	return c
}

func setStatus(t *testing.T, s *SQL, key, status string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET status = ? WHERE key = ?"), status, key); err != nil {
		t.Fatalf("setStatus: %v", err)
	}
}

// setVerifyBase gives key the verify base sha whatever state it is in.
func setVerifyBase(t *testing.T, s *SQL, key, sha string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET verify_base = ? WHERE key = ?"), sha, key); err != nil {
		t.Fatalf("setVerifyBase: %v", err)
	}
}

func setPick(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE cards SET pick_at = 'x', pick_agent = 'claude', lease_at = '2026-12-01T00:00:00.000Z' WHERE key = ?"), key); err != nil {
		t.Fatalf("setPick: %v", err)
	}
}

func keys(cards []core.Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Key
	}
	return out
}

func wantCode(t *testing.T, err error, code core.Code) {
	t.Helper()
	if got := core.CodeOf(err); got != code {
		t.Fatalf("code = %q (err %v), want %q", got, err, code)
	}
}

// wantRanks fails unless cards, a repository's list, are in rank order with no rank used twice.
func wantRanks(t *testing.T, cards []core.Card) {
	t.Helper()
	for i, c := range cards[1:] {
		if c.Rank <= cards[i].Rank {
			t.Fatalf("rank of %s = %d, want more than the %d of %s before it", c.Key, c.Rank, cards[i].Rank, cards[i].Key)
		}
	}
}

func last(c core.Card) core.Event { return c.Activity[len(c.Activity)-1] }

// full re-reads c, a card of a list or tree, with its activity.
func full(t *testing.T, s *SQL, c core.Card) core.Card {
	t.Helper()
	got, err := s.GetCard(context.Background(), c.Key)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var (
	agentA = core.Actor{Kind: "agent", Name: "claude"}
	agentB = core.Actor{Kind: "agent", Name: "codex"}
)

func giveAC(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.UpdateCard(context.Background(), key, core.CardPatch{AC: &[]string{"works"}}, human); err != nil {
		t.Fatalf("giveAC: %v", err)
	}
}

// queue moves an initial task or bug to queued, as a human would.
func queue(t *testing.T, s *SQL, key string) {
	t.Helper()
	if _, err := s.QueueCard(context.Background(), key, "", human); err != nil {
		t.Fatalf("QueueCard %s: %v", key, err)
	}
}

func mustPick(t *testing.T, s *SQL, key string, by core.Actor) core.Card {
	t.Helper()
	c, err := s.PickCard(context.Background(), key, nil, by)
	if err != nil {
		t.Fatalf("PickCard %s: %v", key, err)
	}
	return c
}

// hold picks key as by and returns by carrying its pick token, for the holder actions.
func hold(t *testing.T, s *SQL, key string, by core.Actor) core.Actor {
	t.Helper()
	by.Token = mustPick(t, s, key, by).PickToken
	return by
}

func plusMinutes(t *testing.T, at string, m int) string {
	t.Helper()
	ts, err := time.Parse(core.TimeLayout, at)
	if err != nil {
		t.Fatal(err)
	}
	return ts.Add(time.Duration(m) * time.Minute).Format(core.TimeLayout)
}

func syncRules(t *testing.T, s *SQL, yaml string) core.Rules {
	t.Helper()
	repo, _, _, _ := core.ParseRules([]byte(yaml))
	if repo == "" {
		repo = repoA
	}
	_, r, err := s.SyncRules(context.Background(), repo, []byte(yaml), core.SourceAgent, agentA)
	if err != nil {
		t.Fatalf("SyncRules: %v", err)
	}
	return r
}

// passed picks key, moves it to verifying and passes it.
func passed(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	giveAC(t, s, key)
	queue(t, s, key)
	claude := hold(t, s, key, agentA)
	setStatus(t, s, key, "verifying")
	c, err := s.PassCard(context.Background(), key, "ok", claude)
	if err != nil {
		t.Fatalf("PassCard %s: %v", key, err)
	}
	return c
}

func testBox(t *testing.T, master string) *secret.Box {
	t.Helper()
	b, err := secret.New(master)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// legacyRepo inserts a repo the way an older version did: no URL.
func legacyRepo(t *testing.T, s *SQL, hash string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)"), hash); err != nil {
		t.Fatal(err)
	}
}

// pgDSNEnv names a PostgreSQL database; when set, the suite runs again on it.
const pgDSNEnv = "CARDOUT_TEST_PG_DSN"

// backend is the driver the running pass of the suite opens stores on.
var backend = "sqlite"

func TestMain(m *testing.M) {
	code := m.Run()
	if os.Getenv(pgDSNEnv) != "" {
		backend = "postgres"
		fmt.Println("--- store suite on postgres")
		if c := m.Run(); c != 0 {
			code = c
		}
	}
	os.Exit(code)
}

// openStore opens a fresh store on the current backend. A SQLite one starts from a copy of
// migratedSQLite: running every migration for each test takes most of the suite's time under -race.
func openStore(t *testing.T, opts ...Option) *SQL {
	t.Helper()
	cfg := testDB(t)
	if cfg.Driver == "sqlite" {
		db, err := migratedSQLite()
		if err == nil {
			err = os.WriteFile(cfg.DSN, db, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return openConfig(t, cfg, opts...)
}

// migratedSQLite returns the bytes of an empty SQLite database at the latest schema.
var migratedSQLite = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "cardout-sqlstore")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "cardout.db")
	s, err := Open(context.Background(), Config{Driver: "sqlite", DSN: path})
	if err != nil {
		return nil, err
	}
	if err := s.Close(); err != nil { // a closed database has no -wal file left to copy
		return nil, err
	}
	return os.ReadFile(path)
})

// testDB names a fresh database on the current backend: a temp SQLite file, or a
// PostgreSQL schema of its own, dropped when the test ends. Opening it twice opens
// the same data.
func testDB(t *testing.T) Config {
	t.Helper()
	if backend == "postgres" {
		return Config{Driver: "postgres", DSN: pgSchema(t)}
	}
	return Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
}

// openConfig opens cfg and closes the store when the test ends.
func openConfig(t *testing.T, cfg Config, opts ...Option) *SQL {
	t.Helper()
	s, err := Open(context.Background(), cfg, opts...)
	if err != nil {
		t.Fatalf("Open %s: %v", backend, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// pgSchema creates schema t_<rand> and returns a DSN whose every connection uses it.
func pgSchema(t *testing.T) string {
	t.Helper()
	base := os.Getenv(pgDSNEnv)
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	b := make([]byte, 6)
	rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("%s must be a postgres:// URL", pgDSNEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// sqliteOnly skips a test that inspects the SQLite file on the postgres pass.
func sqliteOnly(t *testing.T) {
	t.Helper()
	if backend != "sqlite" {
		t.Skip("inspects the SQLite file")
	}
}

// validBoard is a board file an import accepts: one repository without cards.
func validBoard() core.BoardFile {
	const stamp = "2026-01-02T03:04:05.000Z"
	return core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: stamp, Repositories: []core.BoardRepo{{
		Hash: "0A1B2C3D", Name: "repo", NextID: 1, ReadStatus: core.ReadOK, Cards: []core.BoardCard{},
	}}}
}

// auditOf returns workspace's whole audit log, oldest first, reading it a page of two at a time.
func auditOf(t *testing.T, s *SQL, workspace int64) []core.AuditEntry {
	t.Helper()
	var out []core.AuditEntry
	var before int64
	for {
		page, err := s.ListAudit(context.Background(), workspace, before, 2)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, page.Entries...)
		if page.Next == nil {
			break
		}
		before = *page.Next
	}
	slices.Reverse(out)
	return out
}

func actions(entries []core.AuditEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Action
	}
	return out
}

// detail decodes e's detail into a map.
func detail(t *testing.T, e core.AuditEntry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Detail, &m); err != nil {
		t.Fatalf("%s detail %s: %v", e.Action, e.Detail, err)
	}
	return m
}

// wantCause fails unless c is blocked with cause, or, for cause "", is not blocked and has none.
func wantCause(t *testing.T, c core.Card, cause string) {
	t.Helper()
	if cause == "" {
		if c.BlockCause != nil {
			t.Fatalf("%s (%s) blockCause = %q, want null", c.Key, c.Status, *c.BlockCause)
		}
		return
	}
	if c.Status != "blocked" || c.BlockCause == nil || *c.BlockCause != cause {
		t.Fatalf("%s: status %s, blockCause %v, want blocked with %q", c.Key, c.Status, c.BlockCause, cause)
	}
}

func getCard(t *testing.T, s *SQL, key string) core.Card {
	t.Helper()
	c, err := s.GetCard(context.Background(), key)
	if err != nil {
		t.Fatalf("GetCard %s: %v", key, err)
	}
	return c
}

func boardJSON(t *testing.T, b core.BoardFile) string {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func depend(t *testing.T, s *SQL, key string, by core.Actor, deps ...string) core.Card {
	t.Helper()
	c, err := s.DependCard(context.Background(), key, deps, by)
	if err != nil {
		t.Fatalf("DependCard %s on %v: %v", key, deps, err)
	}
	return c
}

// doneStory2 ends story 2's children with one merged: 3 and 4 merged, 5 closed.
func doneStory2(t *testing.T, s *SQL) {
	t.Helper()
	setStatus(t, s, ka(3), "merged")
	setStatus(t, s, ka(4), "merged")
	setStatus(t, s, ka(5), "closed")
}

// alice is a member of the default workspace in the grant tests.
const alice int64 = 501

func addAlice(t *testing.T, s *SQL, role string) {
	t.Helper()
	if _, err := s.AddMember(context.Background(), core.DefaultWorkspace, core.RoleOwner, core.Member{UserID: alice, Login: "alice", Role: role}); err != nil {
		t.Fatal(err)
	}
}

func grant(t *testing.T, s *SQL, repo, access string) {
	t.Helper()
	g := core.Grant{SubjectKind: core.GrantMember, Subject: strconv.FormatInt(alice, 10), Repo: repo, Access: access}
	if got, err := s.SetGrant(context.Background(), core.DefaultWorkspace, g); err != nil || got != g {
		t.Fatalf("SetGrant = %+v, %v", got, err)
	}
}

// asAlice is a request context of alice's, limited to her grants.
func asAlice() context.Context {
	return store.AsGrantee(store.InWorkspace(context.Background(), core.DefaultWorkspace), core.GrantMember, strconv.FormatInt(alice, 10))
}

func repoHashes(t *testing.T, s *SQL, ctx context.Context) []string {
	t.Helper()
	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range repos {
		out = append(out, r.Hash)
	}
	return out
}

func newIssue(n int, typ, subject string) core.NewIssue {
	return core.NewIssue{
		Issue: core.Issue{Number: n, URL: fmt.Sprintf("https://github.com/cmj/cardout/issues/%d", n)},
		Type:  typ, Subject: subject, Summary: "body of " + subject,
	}
}

func intp(n int) *int { return &n }

// dumpRows returns every row of query, each formatted as one string.
func dumpRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%v", vals))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

var runner = core.Actor{Kind: "agent", Name: "claude-run"}

// twoWorkspaces fills the default workspace and acme with a repo each, holding a card with a
// comment, rules and a run report; it returns acme's id and the two repo hashes.
func twoWorkspaces(t *testing.T, s *SQL) (acme int64, def, other string) {
	t.Helper()
	ctx := context.Background()
	acme = addWorkspace(t, s, "acme")
	for i, ws := range []int64{core.DefaultWorkspace, acme} {
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/r" + string(rune('a'+i)), Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.CreateCard(ctx, core.NewCard{Repo: r.Hash, Type: "task", Subject: "s"}, human)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Comment(ctx, c.Key, "hello", human); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SyncRules(ctx, r.Hash, []byte("version: 1\n"), core.SourceAgent, agentA); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: r.Hash, Reason: "done"}, agentA); err != nil {
			t.Fatal(err)
		}
		if ws == core.DefaultWorkspace {
			def = r.Hash
		} else {
			other = r.Hash
		}
	}
	return acme, def, other
}

func openAuth(t *testing.T) (*SQL, *testClock) {
	t.Helper()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	return openStore(t, WithClock(clock.now), WithSecret(testBox(t, strings.Repeat("k", 32)))), clock
}

// userID is a stable GitHub user id for login in tests.
func userID(login string) int64 {
	var h int64 = 7
	for _, c := range login {
		h = (h*31 + int64(c)) % 1_000_000_007
	}
	return h + 1
}

func signIn(t *testing.T, s *SQL, login, token string) string {
	t.Helper()
	cookie, err := s.SignIn(context.Background(), core.GitHubAccount{UserID: userID(login), Login: login, Name: "Name " + login, AvatarURL: "https://avatars.example/" + login, Token: token}, time.Hour)
	if err != nil || cookie == "" {
		t.Fatalf("SignIn %s = %q, %v", login, cookie, err)
	}
	return cookie
}

func signInExpiring(t *testing.T, s *SQL, login, token, refresh string, expiry, refreshExpiry time.Time) {
	t.Helper()
	if _, err := s.SignIn(context.Background(), core.GitHubAccount{UserID: userID(login), Login: login, Token: token,
		RefreshToken: refresh, TokenExpiry: expiry, RefreshExpiry: refreshExpiry}, time.Hour); err != nil {
		t.Fatal(err)
	}
}

func stack(t *testing.T, s *SQL, key, base string, by core.Actor) core.Card {
	t.Helper()
	c, err := s.StackCard(context.Background(), key, &base, by)
	if err != nil {
		t.Fatalf("StackCard %s on %s: %v", key, base, err)
	}
	return c
}

func newToken(t *testing.T, s *SQL, in core.NewAgentToken) (core.AgentToken, string) {
	t.Helper()
	tok, value, err := s.CreateAgentToken(context.Background(), core.DefaultWorkspace, in)
	if err != nil {
		t.Fatalf("CreateAgentToken(%+v) = %v", in, err)
	}
	return tok, value
}

// migrationProvider opens a fresh database on the current backend, closed when the test ends,
// and the goose provider over its migrations: SQLite's Go migrations are registered, and on
// PostgreSQL the ones given in pg.
func migrationProvider(t *testing.T, pg ...*goose.Migration) (*sql.DB, *goose.Provider) {
	t.Helper()
	return providerOn(t, testDB(t), pg...)
}

// providerOn is migrationProvider for the database cfg names, which must be on the current backend.
func providerOn(t *testing.T, cfg Config, pg ...*goose.Migration) (*sql.DB, *goose.Provider) {
	t.Helper()
	var (
		db   *sql.DB
		err  error
		opts []goose.ProviderOption
	)
	dialect := goose.DialectSQLite3
	if backend == "postgres" {
		dialect = goose.DialectPostgres
		db, err = sql.Open("pgx", cfg.DSN)
		if len(pg) > 0 {
			opts = append(opts, goose.WithGoMigrations(pg...))
		}
	} else {
		db, err = openSQLiteDB(cfg.DSN)
		opts = append(opts, goose.WithGoMigrations(sqliteMigrations()...))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fsys, err := fs.Sub(migrations.FS, backend)
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(dialect, db, fsys, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return db, p
}

// addWorkspace adds a workspace by hand, as the workspace API does not exist yet.
func addWorkspace(t *testing.T, s *SQL, slug string) int64 {
	t.Helper()
	if _, err := s.db.Exec(s.q("INSERT INTO workspaces (slug, name, plan, created_at) VALUES (?, ?, 'unlimited', 't')"), slug, slug); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.db.QueryRow(s.q("SELECT id FROM workspaces WHERE slug = ?"), slug).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func repoWorkspace(t *testing.T, s *SQL, hash string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// shared opens a store that creates workspaces on the current backend, as PostgreSQL does.
func shared(t *testing.T, opts ...Option) *SQL {
	t.Helper()
	s := openStore(t, opts...)
	s.single = false
	return s
}
