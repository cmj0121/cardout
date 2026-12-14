package sqlstore

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/migrations"
)

const (
	pragmas  = "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
	cardCols = "key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at, " +
		"lease_at, passed_at, verify_failures, review_rounds, merge_checks, merge_due_at, verify_base, agent, model, issue_number, issue_url, " +
		"issue_sync_error, issue_sync_attempts, issue_sync_at, stacked_on, depends_on, block_cause, pick_model, routine, round, " +
		"queue_at, queue_actor_kind, queue_actor_name, block_at, block_actor_kind, block_actor_name, block_text"
)

// SQL is the Store backed by a SQL database; d holds what differs between databases.
type SQL struct {
	db         *sql.DB
	d          dialect
	migrations *goose.Provider
	now        func() time.Time
	box        *secret.Box    // nil: tokens cannot be stored or read
	rand       io.Reader      // source of generated repo hashes
	gitHosts   []string       // hosts a repo may use once workspaces are shared; nil = DefaultGitHosts
	single     bool           // the database holds only the default workspace (SQLite)
	grace      time.Duration  // how long a workspace over its plan stays writable; see WithGraceDays
	logger     zerolog.Logger // warnings the store survives, such as a token use it could not note
	noMigrate  bool           // Open checks the schema version instead of migrating; see WithoutMigrate
	fence      bool           // Open takes a new leader epoch and every write checks it; see WithLeaderFence
	epoch      int64          // the leader epoch Open took; 0 when writes are not fenced
}

var _ store.Store = (*SQL)(nil)

type Option func(*SQL)

// WithClock replaces the clock used for event and card timestamps.
func WithClock(now func() time.Time) Option {
	return func(s *SQL) { s.now = now }
}

// WithSecret sets the box that seals repository tokens.
func WithSecret(box *secret.Box) Option {
	return func(s *SQL) { s.box = box }
}

// WithGitHosts sets the hosts a repository URL may name while the server has more than one
// workspace, or for a repo outside the default one; empty keeps DefaultGitHosts.
func WithGitHosts(hosts []string) Option {
	return func(s *SQL) {
		s.gitHosts = nil
		for _, h := range hosts {
			if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
				s.gitHosts = append(s.gitHosts, h)
			}
		}
	}
}

// WithGraceDays sets how many days a workspace over its plan stays writable before it turns
// read only; 0 turns it read only at once. The default is DefaultGraceDays.
func WithGraceDays(days int) Option {
	return func(s *SQL) { s.grace = time.Duration(max(days, 0)) * 24 * time.Hour }
}

// WithLogger sets where the store logs the failures it survives; the default discards them.
func WithLogger(logger zerolog.Logger) Option {
	return func(s *SQL) { s.logger = logger }
}

// WithRand replaces the random source of generated repo hashes.
func WithRand(r io.Reader) Option {
	return func(s *SQL) { s.rand = r }
}

// Config names the database to open.
type Config struct {
	Driver string // "sqlite" or "postgres"
	DSN    string // for sqlite, the database file path; for postgres, a connection URL
}

// WithoutMigrate makes Open check the schema instead of migrating it: a database with no
// schema, or at any version but the latest this binary embeds, is refused and left as it is,
// and a SQLite file that does not exist is refused without being created.
func WithoutMigrate() Option {
	return func(s *SQL) { s.noMigrate = true }
}

// WithLeaderFence makes this store the leader's: on PostgreSQL, Open bumps the leader epoch
// in leader_fence, and every write checks that it is still the latest, failing with Busy
// once another process has bumped it. Only a caller holding the leader lock passes it, and
// only after taking the lock. A SQLite file lock cannot be lost, so SQLite ignores it.
func WithLeaderFence() Option {
	return func(s *SQL) { s.fence = true }
}

// Open connects to the database cfg names and migrates it.
func Open(ctx context.Context, cfg Config, opts ...Option) (*SQL, error) {
	s := &SQL{now: time.Now, rand: rand.Reader, grace: core.DefaultGraceDays * 24 * time.Hour, logger: zerolog.Nop()}
	for _, opt := range opts {
		opt(s)
	}
	if s.noMigrate && cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); errors.Is(err, fs.ErrNotExist) {
			return nil, core.Errorf(core.Invalid, "no database at %s, so no CardOut schema; start the server on it once to create one", cfg.DSN)
		}
	}
	db, d, err := connect(cfg)
	if err != nil {
		return nil, err
	}
	p, err := migrator(db, d)
	if err != nil {
		closeQuietly(db)
		return nil, err
	}
	s.db, s.d, s.migrations, s.single = db, d, p, d.name() == "sqlite"
	if s.noMigrate {
		err = checkSchema(ctx, db, d, p)
	} else if _, err = p.Up(ctx); err != nil {
		err = fmt.Errorf("migrate %s database: %w", d.name(), err) // the DSN may hold a password
	}
	if err == nil && s.fence && !s.single {
		err = db.QueryRowContext(ctx, "UPDATE leader_fence SET epoch = epoch + 1 WHERE id = 1 RETURNING epoch").Scan(&s.epoch)
		if err != nil {
			err = fmt.Errorf("take the leader epoch: %w", err)
		}
	}
	if err != nil {
		closeQuietly(db)
		return nil, err
	}
	// The pool is set after migrating: goose holds a connection for the whole run, and a
	// SQLite Go migration takes a second one.
	d.pool(db)
	return s, nil
}

// checkSchema refuses a database whose schema is not the latest p embeds, without writing:
// goose would create its version table on a fresh database, so whether it exists is checked first.
func checkSchema(ctx context.Context, db *sql.DB, d dialect, p *goose.Provider) error {
	exists, err := hasSchema(ctx, db, d)
	if err != nil {
		return err
	}
	if !exists {
		return core.Errorf(core.Invalid, "the database has no CardOut schema; start the server on it once to create one")
	}
	have, want, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("check %s schema: %w", d.name(), err)
	}
	switch {
	case have < want:
		return core.Errorf(core.Invalid, "the schema is at version %d and this binary expects %d; use the binary that matches it, or start this one's server to migrate first", have, want)
	case have > want:
		return core.Errorf(core.Invalid, "the schema is at version %d, newer than this binary knows (%d); use a binary that matches it", have, want)
	}
	return nil
}

// hasSchema reports whether db holds goose's version table, without creating it.
func hasSchema(ctx context.Context, db *sql.DB, d dialect) (bool, error) {
	vs, err := database.NewStore(d.goose(), goose.DefaultTablename)
	if err != nil {
		return false, err
	}
	exists, err := vs.(database.StoreExtender).TableExists(ctx, db)
	if errors.Is(err, errors.ErrUnsupported) { // goose has no such query for SQLite
		err = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)", goose.DefaultTablename).Scan(&exists)
	}
	if err != nil {
		return false, fmt.Errorf("check %s schema: %w", d.name(), err)
	}
	return exists, nil
}

// SchemaVersionOf returns the schema version the database cfg names is at, without migrating
// or writing it: 0 when there is no database or no CardOut schema yet.
func SchemaVersionOf(ctx context.Context, cfg Config) (int64, error) {
	if cfg.Driver == "sqlite" {
		if _, err := os.Stat(cfg.DSN); errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
	}
	db, d, err := connect(cfg)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(db)
	exists, err := hasSchema(ctx, db, d)
	if err != nil || !exists {
		return 0, err
	}
	p, err := migrator(db, d)
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

// MigrateDownTo rolls the database cfg names back to version with the migrations Open
// applies, and returns the version it is at afterwards.
func MigrateDownTo(ctx context.Context, cfg Config, version int64) (int64, error) {
	db, d, err := connect(cfg)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(db)
	p, err := migrator(db, d)
	if err != nil {
		return 0, err
	}
	have, err := p.GetDBVersion(ctx)
	if err != nil {
		return 0, err
	}
	known := slices.ContainsFunc(p.ListSources(), func(s *goose.Source) bool { return s.Version == version })
	if version < 1 || !known {
		return 0, core.Errorf(core.Invalid, "no schema version %d to roll back to", version)
	}
	if version >= have {
		return 0, core.Errorf(core.Invalid, "the schema is at version %d; roll back only to an earlier one", have)
	}
	if _, err := p.DownTo(ctx, version); err != nil {
		return 0, fmt.Errorf("migrate %s database down to %d: %w", d.name(), version, err)
	}
	return p.GetDBVersion(ctx)
}

// migrator is the goose Provider over d's embedded migrations.
func migrator(db *sql.DB, d dialect) (*goose.Provider, error) {
	fsys, err := fs.Sub(migrations.FS, d.name())
	if err != nil {
		return nil, err
	}
	gopts, err := d.gooseOptions()
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	p, err := goose.NewProvider(d.goose(), db, fsys, gopts...)
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	return p, nil
}

func connect(cfg Config) (*sql.DB, dialect, error) {
	switch cfg.Driver {
	case "sqlite":
		db, err := openSQLiteDB(cfg.DSN)
		return db, sqliteDialect{}, err
	case "postgres":
		pc, err := pgConfig(cfg.DSN)
		if err != nil {
			return nil, nil, fmt.Errorf("open postgres: %w", err)
		}
		return stdlib.OpenDB(*pc), postgresDialect{}, nil
	}
	return nil, nil, fmt.Errorf("unknown database driver %q", cfg.Driver)
}

// defaultConnectTimeout bounds each postgres connection attempt when the DSN sets
// no connect_timeout, so an unreachable host fails startup instead of hanging.
const defaultConnectTimeout = 10 * time.Second

// pgConfig parses dsn, applying defaultConnectTimeout unless it sets connect_timeout.
func pgConfig(dsn string) (*pgx.ConnConfig, error) {
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if pc.ConnectTimeout == 0 {
		pc.ConnectTimeout = defaultConnectTimeout
	}
	return pc, nil
}

// OpenSQLite opens the SQLite database at path, applies the pragmas and migrates it.
func OpenSQLite(ctx context.Context, path string, opts ...Option) (*SQL, error) {
	return Open(ctx, Config{Driver: "sqlite", DSN: path}, opts...)
}

// openSQLiteDB opens the file at path with the pragmas. A missing file is created
// 0600; SQLite gives its -wal and -shm files the same mode.
func openSQLiteDB(path string) (*sql.DB, error) {
	if err := createPrivate(path); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: pragmas}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// createPrivate creates path with mode 0600 unless it already exists.
func createPrivate(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	return f.Close()
}

// SchemaVersion returns the latest applied migration version.
func (s *SQL) SchemaVersion(ctx context.Context) (int64, error) {
	return s.migrations.GetDBVersion(ctx)
}

// Ready pings the database and checks its schema version is the latest embedded
// migration: one binary version per database, so a differing schema is not ready.
func (s *SQL) Ready(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping: %w", err)
	}
	have, err := s.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("schema version: %w", err)
	}
	src := s.migrations.ListSources()
	want := src[len(src)-1].Version
	if have != want {
		return fmt.Errorf("schema version %d, binary expects %d", have, want)
	}
	return nil
}

func (s *SQL) Close() error { return s.db.Close() }

type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *SQL) stamp() string { return s.now().UTC().Format(core.TimeLayout) }

// q rewrites a query's placeholders for the dialect; every SQL string with ? placeholders goes through it.
func (s *SQL) q(query string) string { return s.d.rebind(query) }

// write runs fn in one write transaction holding the lock on key: a repo hash,
// reposLock for repo-wide changes, or sessionsLock for accounts and sessions. Locks
// taken inside fn follow the order workspacesLock, tokensLock, reposLock, sessionsLock, repo hash.
// A write in a workspace ctx is scoped to fails with ReadOnly while that workspace is read
// only, unless ctx carries AllowReadOnly; writeAlways is the exceptions' entry point.
func (s *SQL) write(ctx context.Context, key string, fn func(tx *sql.Tx) error) error {
	return s.writeTx(ctx, key, true, 0, fn)
}

// writeIn is write for a change to workspace, which the read-only check covers too, whatever
// ctx is scoped to: the methods naming their workspace may run unscoped (OAuth's token grant).
func (s *SQL) writeIn(ctx context.Context, workspace int64, key string, fn func(tx *sql.Tx) error) error {
	return s.writeTx(ctx, key, true, workspace, fn)
}

// writeAlways is write without the read-only check, for the changes a read-only workspace
// still takes: removing repositories, members and agent tokens, deleting the workspace,
// changing plans and noting a token's use. Each caller is listed in readonly.go.
func (s *SQL) writeAlways(ctx context.Context, key string, fn func(tx *sql.Tx) error) error {
	return s.writeTx(ctx, key, false, 0, fn)
}

func (s *SQL) writeTx(ctx context.Context, key string, gate bool, workspace int64, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := s.fenced(ctx, tx); err != nil {
		rollback(tx)
		return err
	}
	if err := s.scope(ctx, tx); err != nil {
		rollback(tx)
		return err
	}
	if err := s.d.lock(ctx, tx, key); err != nil {
		rollback(tx)
		return pgCode(err)
	}
	if gate {
		if err := s.notReadOnly(ctx, tx, workspace); err != nil {
			rollback(tx)
			return err
		}
	}
	if err := fn(tx); err != nil {
		rollback(tx)
		return pgCode(err)
	}
	return pgCode(tx.Commit())
}

// fenced fails with Busy when a newer leader has bumped the epoch since Open took it. The share
// lock it reads under holds the bump off until tx ends, and a bump that committed first is the
// row it reads, so no write of an old leader commits after the new one took over.
func (s *SQL) fenced(ctx context.Context, tx *sql.Tx) error {
	if s.epoch == 0 {
		return nil
	}
	var epoch int64
	if err := tx.QueryRowContext(ctx, "SELECT epoch FROM leader_fence WHERE id = 1 FOR SHARE").Scan(&epoch); err != nil {
		return err
	}
	if epoch != s.epoch {
		return core.Errorf(core.Busy, "this process is no longer the leader: another cardout process took over the database (leader epoch %d, this process holds %d)", epoch, s.epoch)
	}
	return nil
}

// pgCode turns a PostgreSQL unique violation (SQLSTATE 23505) into Conflict, so a
// race the write locks miss still answers 409, and a lock wait that ran out
// (55P03, lock_not_available) into Busy.
func pgCode(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return core.Errorf(core.Conflict, "the change conflicts with an existing %s", pg.TableName)
		case "55P03":
			return core.Errorf(core.Busy, "the repository is busy, try again later")
		}
	}
	return err
}

// read runs fn in one read-only transaction so its statements see one snapshot.
// Only public entry points call it; helpers take the caller's querier, as a nested
// transaction would deadlock SQLite's single connection.
func (s *SQL) read(ctx context.Context, fn func(q querier) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer rollback(tx)
	if err := s.scope(ctx, tx); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// closeQuietly closes c where its error adds nothing: on a path that already returns an
// error, or for rows a full read has already closed, whose failure rows.Err reports.
func closeQuietly(c io.Closer) { _ = c.Close() }

// rollback ends tx on a path that already returns an error, or after Commit, where it only
// answers sql.ErrTxDone; either way its error adds nothing.
func rollback(tx *sql.Tx) { _ = tx.Rollback() }

// reposLock is the write lock of changes that span repositories, such as claiming a URL.
const reposLock = "repos"

// cardLock is the write lock of a card: its repo hash, parsed from the key.
// A malformed key cannot name a card, so it locks itself and the lookup fails.
func cardLock(key string) string {
	rest, ok := strings.CutPrefix(key, "CO-")
	if hash, _, ok2 := strings.Cut(rest, "-"); ok && ok2 && core.ValidHash(hash) {
		return hash
	}
	return key
}

const repoCols = "r.hash, r.name, r.next_id, r.url, (r.token_cipher IS NOT NULL), r.token_login, r.default_branch, r.read_status, r.last_read_error, r.last_read_at, r.rules_hash, r.cursor_sha, r.cursor_at, r.last_check_at, " +
	"(SELECT rx.rules FROM repo_rules rx WHERE rx.repo = r.hash), r.rules_file, " +
	"(SELECT rx.source FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT rx.synced_by FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT rx.synced_at FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT w.slug FROM workspaces w WHERE w.id = r.workspace_id AND w.id <> 1), r.needs_relink"

func scanRepo(row interface{ Scan(...any) error }) (core.Repo, error) {
	var r core.Repo
	var own bool
	var tokenLogin, cursorSHA, cursorAt, checkAt, rules, workspace sql.NullString
	if err := row.Scan(&r.Hash, &r.Name, &r.NextID, &r.URL, &own, &tokenLogin, &r.DefaultBranch, &r.ReadStatus,
		&r.LastReadError, &r.LastReadAt, &r.RulesHash, &cursorSHA, &cursorAt, &checkAt, &rules,
		&r.RulesFile, &r.RulesSource, &r.RulesSyncedBy, &r.RulesSyncedAt, &workspace, &r.NeedsRelink); err != nil {
		return core.Repo{}, err
	}
	r.Workspace = workspace.String
	r.TokenLogin = tokenLogin.String
	switch {
	case own:
		r.TokenSource = core.TokenFromRepo
	case tokenLogin.Valid:
		r.TokenSource = core.TokenFromLogin
	default:
		r.TokenSource = core.TokenNone
	}
	r.HasToken = r.TokenSource != core.TokenNone
	if r.URL == nil {
		r.ReadStatus = core.ReadNoURL
	}
	r.CursorSHA = cursorSHA.String
	if cursorAt.Valid {
		at, err := time.Parse(core.TimeLayout, cursorAt.String)
		if err != nil {
			return core.Repo{}, fmt.Errorf("repo %s cursor: %w", r.Hash, err)
		}
		r.CursorAt = &at
	}
	if checkAt.Valid {
		at, err := time.Parse(core.TimeLayout, checkAt.String)
		if err != nil {
			return core.Repo{}, fmt.Errorf("repo %s last check: %w", r.Hash, err)
		}
		r.CheckAt = &at
	}
	if r.CheckAt != nil && r.ReadStatus == core.ReadOK {
		interval, err := mergeInterval(rules)
		if err != nil {
			return core.Repo{}, fmt.Errorf("repo %s rules: %w", r.Hash, err)
		}
		r.LastCheckAt = new(r.CheckAt.UTC().Format(core.TimeLayout))
		r.NextCheckAt = new(r.CheckAt.Add(time.Duration(interval) * time.Minute).UTC().Format(core.TimeLayout))
	}
	return r, nil
}

// mergeInterval reads the merge interval in minutes from a repo's stored rules JSON; no rules
// (or no interval) means the default.
func mergeInterval(rules sql.NullString) (int, error) {
	def := core.DefaultRules().MergeInterval
	if !rules.Valid {
		return def, nil
	}
	var r struct {
		MergeInterval int `json:"mergeIntervalMinutes"`
	}
	if err := json.Unmarshal([]byte(rules.String), &r); err != nil {
		return 0, err
	}
	if r.MergeInterval <= 0 {
		return def, nil
	}
	return r.MergeInterval, nil
}

func (s *SQL) scanRepos(ctx context.Context, q querier, query string, args ...any) ([]core.Repo, error) {
	rows, err := q.QueryContext(ctx, s.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.Repo{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQL) getRepo(ctx context.Context, q querier, hash string) (core.Repo, error) {
	r, err := scanRepo(q.QueryRowContext(ctx, s.q("SELECT "+repoCols+" FROM repos r WHERE r.hash = ?"+repoScope(ctx, "r.")), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return core.Repo{}, core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return r, err
}

func (s *SQL) ListRepos(ctx context.Context) ([]core.Repo, error) {
	return s.listRepos(ctx, "TRUE")
}

func (s *SQL) ListReadable(ctx context.Context) ([]core.Repo, error) {
	return s.listRepos(ctx, "r.url IS NOT NULL")
}

// listRepos returns the repos matching where within ctx's workspace, in ListRepos order.
func (s *SQL) listRepos(ctx context.Context, where string) ([]core.Repo, error) {
	var out []core.Repo
	err := s.read(ctx, func(q querier) error {
		var err error
		out, err = s.scanRepos(ctx, q, "SELECT "+repoCols+" FROM repos r WHERE "+where+repoScope(ctx, "r.")+
			" ORDER BY r.name"+s.d.collate()+", r.hash")
		return err
	})
	return out, err
}

func (s *SQL) PublicRepos(ctx context.Context) ([]core.Repo, error) {
	return s.scanRepos(ctx, s.db, s.d.publicReposSQL()+" ORDER BY r.name"+s.d.collate()+", r.hash")
}

func (s *SQL) PublicRepo(ctx context.Context, hash string) (core.Repo, error) {
	r, err := scanRepo(s.db.QueryRowContext(ctx, s.q(s.d.publicReposSQL()+" AND r.hash = ?"), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return core.Repo{}, core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return r, err
}

// hashAttempts is how many generated hashes CreateRepo tries before it gives up.
const hashAttempts = 5

func (s *SQL) newHash() (string, error) {
	b := make([]byte, 4)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(b)), nil
}

// sealedToken is an encrypted token; every field is nil when there is none.
type sealedToken struct{ cipher, salt, nonce []byte }

// checkToken validates a token for the repository at u and returns it trimmed.
func (s *SQL) checkToken(u core.RepoURL, token string) (string, error) {
	if !u.GitHub {
		return "", core.Errorf(core.Invalid, "a token is only accepted for github.com repositories")
	}
	t, err := core.RequireText(token, "token", core.MaxToken)
	if err != nil {
		return "", err
	}
	if s.box == nil {
		return "", core.Errorf(core.Invalid, "set CARDOUT_SECRET to store a token")
	}
	return t, nil
}

// claimURL fails with Conflict when another repo in workspace already has the canonical URL.
func (s *SQL) claimURL(ctx context.Context, q querier, workspace int64, canonical string) error {
	var other string
	err := q.QueryRowContext(ctx, s.q("SELECT hash FROM repos WHERE workspace_id = ? AND url = ?"), workspace, canonical).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return core.Errorf(core.Conflict, "repository %s already exists as %s", canonical, other)
}

func (s *SQL) CreateRepo(ctx context.Context, in core.NewRepo) (core.Repo, error) {
	u, err := core.ParseRepoURL(in.URL)
	if err != nil {
		return core.Repo{}, err
	}
	name := u.DisplayName()
	if strings.TrimSpace(in.Name) != "" {
		name = in.Name
	}
	if name, err = core.RequireText(name, "name", core.MaxRepoName); err != nil {
		return core.Repo{}, err
	}
	var token string
	if in.Token != nil {
		if in.TokenLogin != nil {
			return core.Repo{}, core.Errorf(core.Invalid, "give a token or a linked GitHub account, not both")
		}
		if token, err = s.checkToken(u, *in.Token); err != nil {
			return core.Repo{}, err
		}
	}
	if in.TokenLogin != nil && !u.GitHub {
		return core.Repo{}, core.Errorf(core.Invalid, "a GitHub account is only linked to github.com repositories")
	}
	scoped, _ := store.WorkspaceOf(ctx)
	workspace := cmp.Or(in.Workspace, scoped, core.DefaultWorkspace)
	var repo core.Repo
	// workspacesLock keeps a workspace from being created while the host is checked
	err = s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, reposLock); err != nil {
			return err
		}
		if err := s.gitHost(ctx, tx, workspace, u.Host); err != nil {
			return err
		}
		if err := s.claimURL(ctx, tx, workspace, u.Canonical); err != nil {
			return err
		}
		if err := s.repoQuota(ctx, tx, workspace); err != nil {
			return err
		}
		if in.TokenLogin != nil {
			// sessionsLock keeps the account from being forgotten before the link is written
			if err := s.d.lock(ctx, tx, sessionsLock); err != nil {
				return err
			}
			if err := s.mustAccount(ctx, tx, *in.TokenLogin); err != nil {
				return err
			}
		}
		for range hashAttempts {
			hash, err := s.newHash()
			if err != nil {
				return err
			}
			if err := s.d.lock(ctx, tx, hash); err != nil {
				return err
			}
			taken, err := s.repoExists(ctx, tx, hash)
			if err != nil {
				return err
			}
			if taken {
				continue
			}
			var tok sealedToken
			if in.Token != nil {
				if tok, err = s.seal(ctx, tx, workspace, hash, token); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx,
				s.q("INSERT INTO repos (hash, workspace_id, name, next_id, url, token_cipher, token_salt, token_nonce, token_version, token_login) VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)"),
				hash, workspace, name, u.Canonical, tok.cipher, tok.salt, tok.nonce, tokenDataKey, in.TokenLogin); err != nil {
				return err
			}
			if repo, err = s.getRepo(ctx, tx, hash); err != nil {
				return err
			}
			return s.audit(ctx, tx, workspace, core.AuditRepoCreate, map[string]any{
				"repo": hash, "name": name, "url": u.Canonical, "token": in.Token != nil, "tokenLogin": in.TokenLogin != nil,
			})
		}
		return fmt.Errorf("no free repository hash after %d attempts", hashAttempts)
	})
	return repo, err
}

// resetRead marks a repo as not read since its URL or token changed.
const resetRead = ", read_status = 'unknown', last_read_error = NULL"

func (s *SQL) UpdateRepo(ctx context.Context, hash string, p core.RepoPatch) (core.Repo, error) {
	if p.SetToken && p.SetTokenLogin {
		return core.Repo{}, core.Errorf(core.Invalid, "give a token or a linked GitHub account, not both")
	}
	// setting the URL claims it across repos, and linking an account keeps it from being
	// forgotten meanwhile, so each takes its lock before the repo's own
	var locks []string
	if p.SetURL {
		locks = append(locks, workspacesLock, reposLock)
	}
	if p.SetTokenLogin {
		locks = append(locks, sessionsLock)
	}
	locks = append(locks, hash)
	var repo core.Repo
	err := s.write(ctx, locks[0], func(tx *sql.Tx) error {
		for _, l := range locks[1:] {
			if err := s.d.lock(ctx, tx, l); err != nil {
				return err
			}
		}
		cur, err := s.getRepo(ctx, tx, hash)
		if err != nil {
			return err
		}
		before := cur
		if p.SetURL {
			u, err := core.ParseRepoURL(p.URL)
			if err != nil {
				return err
			}
			if cur.URL != nil && *cur.URL != u.Canonical {
				return core.Errorf(core.Invalid, "repository %s already has a URL; it cannot be changed", hash)
			}
			if cur.URL == nil {
				var workspace int64
				if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
					return err
				}
				if err := s.gitHost(ctx, tx, workspace, u.Host); err != nil {
					return err
				}
				if err := s.claimURL(ctx, tx, workspace, u.Canonical); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET url = ?"+resetRead+" WHERE hash = ?"), u.Canonical, hash); err != nil {
					return err
				}
				cur.URL = &u.Canonical
			}
		}
		if p.SetName {
			name := p.Name
			if strings.TrimSpace(name) == "" && cur.URL != nil {
				u, err := core.ParseRepoURL(*cur.URL)
				if err != nil {
					return err
				}
				name = u.DisplayName()
			}
			name, err := core.RequireText(name, "name", core.MaxRepoName)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET name = ? WHERE hash = ?"), name, hash); err != nil {
				return err
			}
		}
		if p.SetToken {
			var tok sealedToken
			if p.Token != nil {
				if cur.URL == nil {
					return core.Errorf(core.Invalid, "add the repository URL before a token")
				}
				u, err := core.ParseRepoURL(*cur.URL)
				if err != nil {
					return err
				}
				t, err := s.checkToken(u, *p.Token)
				if err != nil {
					return err
				}
				var workspace int64
				if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
					return err
				}
				if tok, err = s.seal(ctx, tx, workspace, hash, t); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET token_cipher = ?, token_salt = ?, token_nonce = ?, token_version = ?, token_login = NULL"+resetRead+" WHERE hash = ?"),
				tok.cipher, tok.salt, tok.nonce, tokenDataKey, hash); err != nil {
				return err
			}
		}
		if p.SetTokenLogin {
			if err := s.linkLogin(ctx, tx, cur, p.TokenLogin); err != nil {
				return err
			}
		}
		if repo, err = s.getRepo(ctx, tx, hash); err != nil {
			return err
		}
		fields := repoChanges(before, repo, p)
		if len(fields) == 0 {
			return nil
		}
		var workspace int64
		if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditRepoUpdate, map[string]any{"repo": hash, "changed": fields})
	})
	return repo, err
}

// repoChanges names the fields of a repo that patch p changed from before to after, never
// their values; setting a token counts as a change even when it replaces another.
func repoChanges(before, after core.Repo, p core.RepoPatch) []string {
	var fields []string
	if !core.EqualPtr(before.URL, after.URL) {
		fields = append(fields, "url")
	}
	if before.Name != after.Name {
		fields = append(fields, "name")
	}
	if p.SetToken && (p.Token != nil || before.TokenSource == core.TokenFromRepo) {
		fields = append(fields, "token")
	}
	if before.TokenLogin != after.TokenLogin {
		fields = append(fields, "tokenLogin")
	}
	return fields
}

// DeleteRepo removes repo hash for good, with its cards, their activity and dependencies, its
// run reports, rules and token, in one transaction; only a human may. NotFound when it is gone.
func (s *SQL) DeleteRepo(ctx context.Context, hash string, by core.Actor) error {
	if by.Kind != "human" {
		return core.Errorf(core.Forbidden, "only a human can delete a repository")
	}
	return s.writeAlways(ctx, reposLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, hash); err != nil {
			return err
		}
		if err := s.foundRepo(ctx, tx, hash); err != nil {
			return err
		}
		var workspace int64
		var name string
		if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id, name FROM repos WHERE hash = ?"), hash).Scan(&workspace, &name); err != nil {
			return err
		}
		if err := s.deleteRepo(ctx, tx, hash); err != nil {
			return err
		}
		by.Member = cmp.Or(by.Member, store.TokenMember(ctx))
		if err := s.auditBy(ctx, tx, workspace, by, core.AuditRepoDelete, map[string]string{"repo": hash, "name": name}); err != nil {
			return err
		}
		_, err := s.settle(ctx, tx, workspace)
		return err
	})
}

// linkLogin links the GitHub account login to repo cur; see RepoPatch.SetTokenLogin.
func (s *SQL) linkLogin(ctx context.Context, tx *sql.Tx, cur core.Repo, login string) error {
	if cur.URL == nil {
		return core.Errorf(core.Invalid, "add the repository URL before linking a GitHub account")
	}
	u, err := core.ParseRepoURL(*cur.URL)
	if err != nil {
		return err
	}
	if !u.GitHub {
		return core.Errorf(core.Invalid, "a GitHub account is only linked to github.com repositories")
	}
	switch {
	case cur.TokenSource == core.TokenFromRepo:
		return core.Errorf(core.Conflict, "repository %s has its own token; remove it before using a GitHub sign-in", cur.Hash)
	case cur.TokenLogin == login:
		return nil
	case cur.TokenLogin != "":
		return core.Errorf(core.Conflict, "repository %s already reads with another GitHub sign-in", cur.Hash)
	}
	if err := s.mustAccount(ctx, tx, login); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE repos SET token_login = ?"+resetRead+" WHERE hash = ? AND token_cipher IS NULL"), login, cur.Hash)
	return err
}

// borrowable is the condition under which repo r may read with the token of account a, which
// linked itself to it: a is a member of r's workspace, or r is in a default workspace without
// members, which everyone the server lets in owns. A member of another workspace lends nothing.
var borrowable = "(EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = r.workspace_id AND " +
	"(m.user_id = a.user_id OR (m.user_id IS NULL AND m.login = a.login))) OR " +
	"(r.workspace_id = " + strconv.FormatInt(core.DefaultWorkspace, 10) + " AND NOT EXISTS (SELECT 1 FROM members m WHERE m.workspace_id = r.workspace_id)))"

func (s *SQL) RepoToken(ctx context.Context, hash string) (string, error) {
	var own, linked sealedToken
	var login sql.NullString
	var workspace int64
	var version int
	var wrapped []byte
	err := s.db.QueryRowContext(ctx, s.q("SELECT r.workspace_id, r.token_version, w.key_cipher, r.token_cipher, r.token_salt, r.token_nonce, "+
		"a.login, a.token_ct, a.token_salt, a.token_nonce FROM repos r JOIN workspaces w ON w.id = r.workspace_id "+
		"LEFT JOIN github_accounts a ON a.login = r.token_login AND "+borrowable+" WHERE r.hash = ?"+repoScope(ctx, "r.")), hash).
		Scan(&workspace, &version, &wrapped, &own.cipher, &own.salt, &own.nonce, &login, &linked.cipher, &linked.salt, &linked.nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return "", core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	if err != nil {
		return "", err
	}
	switch {
	case own.cipher != nil:
		return s.openRepoToken(workspace, hash, version, wrapped, own)
	case login.Valid:
		return s.openAccount(login.String, linked)
	}
	return "", nil
}

func (s *SQL) SetRepoRead(ctx context.Context, hash string, st core.RepoRead) error {
	if st.Status != core.ReadUnknown && st.Status != core.ReadOK && st.Status != core.ReadUnreadable {
		return core.Errorf(core.Invalid, "bad read status %s", st.Status)
	}
	if (st.CursorSHA == "") != (st.CursorAt == nil) {
		return core.Errorf(core.Invalid, "a cursor needs both its SHA and its time")
	}
	if st.RulesFile != "" && st.RulesFile != core.RulesFilePresent && st.RulesFile != core.RulesFileMissing {
		return core.Errorf(core.Invalid, "bad rules file state %s", st.RulesFile)
	}
	var cursorAt *string
	if st.CursorAt != nil {
		cursorAt = new(st.CursorAt.UTC().Format(core.TimeLayout))
	}
	return s.write(ctx, hash, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			s.q("UPDATE repos SET read_status = ?1, last_read_error = ?2, last_read_at = ?3, last_check_at = ?3, "+
				"default_branch = coalesce(?4, default_branch), cursor_sha = coalesce(?5, cursor_sha), "+
				"cursor_at = coalesce(?6, cursor_at), rules_file = coalesce(?7, rules_file), "+
				"needs_relink = (needs_relink AND ?1 <> 'ok') WHERE hash = ?8"),
			st.Status, nullable(st.Error), s.stamp(), nullable(st.DefaultBranch), nullable(st.CursorSHA), cursorAt,
			nullable(st.RulesFile), hash)
		return mustAffect(res, err, "repository %s not found", hash)
	})
}

// mustAffect fails with NotFound when an update matched no row.
func mustAffect(res sql.Result, err error, format string, args ...any) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = core.Errorf(core.NotFound, format, args...)
	}
	return err
}

func (s *SQL) repoExists(ctx context.Context, q querier, hash string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, s.q("SELECT count(*) FROM repos WHERE hash = ?"+repoScope(ctx, "")), hash).Scan(&n)
	return n > 0, err
}

func (s *SQL) mustRepo(ctx context.Context, q querier, hash string) error {
	ok, err := s.repoExists(ctx, q, hash)
	if err != nil {
		return err
	}
	if !ok {
		// a workspace other than the default, or a grantee, answers a repo it cannot see as
		// missing, the same for one that does not exist, one of another workspace and one not granted
		_, limited := store.GranteeOf(ctx)
		if id, scoped := store.WorkspaceOf(ctx); limited || (scoped && id != core.DefaultWorkspace) {
			return core.Errorf(core.NotFound, "repository %s not found", hash)
		}
		return core.Errorf(core.Invalid, "unknown repository %s", hash)
	}
	return nil
}

func (s *SQL) ListCards(ctx context.Context, f core.CardFilter) ([]core.Card, error) {
	if err := core.CheckLength(f.Query, "query", core.MaxQuery); err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(f.Query))
	var cards []core.Card
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, f.Repo); err != nil {
			return err
		}
		for _, v := range f.Status {
			if !slices.Contains(core.Statuses, v) {
				return core.Errorf(core.Invalid, "bad status %s", v)
			}
		}
		for _, v := range f.Type {
			if !slices.Contains(core.Types, v) {
				return core.Errorf(core.Invalid, "bad type %s", v)
			}
		}
		var err error
		cards, err = s.ranked(ctx, q, f.Repo)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := []core.Card{}
	for _, c := range cards {
		if (len(f.Status) == 0 || slices.Contains(f.Status, c.Status)) &&
			(len(f.Type) == 0 || slices.Contains(f.Type, c.Type)) &&
			(query == "" || strings.Contains(strings.ToLower(c.Subject), query) || strings.Contains(strings.ToLower(c.Summary), query)) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *SQL) Counts(ctx context.Context, repo string) (map[string]int, error) {
	var status map[string]string
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		status, _, err = s.effective(ctx, q, repo)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(core.Statuses))
	for _, st := range core.Statuses {
		out[st] = 0
	}
	for _, st := range status {
		out[st]++
	}
	return out, nil
}

// effective returns the status of every card in repo, an epic's or story's derived
// from its children (D4) unless it is stored as closed or it has none (an empty goal), and
// the keys of the epics and stories whose status was derived.
func (s *SQL) effective(ctx context.Context, q querier, repo string) (map[string]string, map[string]bool, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT key, type, status, parent, routine FROM cards WHERE repo = ?"), repo)
	if err != nil {
		return nil, nil, err
	}
	defer closeQuietly(rows)
	type row struct {
		typ, status string
		routine     bool
	}
	cards := map[string]row{}
	children := map[string][]string{}
	for rows.Next() {
		var key string
		var r row
		var parent sql.NullString
		if err := rows.Scan(&key, &r.typ, &r.status, &parent, &r.routine); err != nil {
			return nil, nil, err
		}
		cards[key] = r
		if parent.Valid {
			children[parent.String] = append(children[parent.String], key)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	out := make(map[string]string, len(cards))
	derived := map[string]bool{}
	idle := map[string]bool{} // goals that are initial only because their routine tasks wait between rounds
	var status func(key string) string
	status = func(key string) string {
		if st, ok := out[key]; ok {
			return st
		}
		r := cards[key]
		st := r.status
		if (r.typ == "epic" || r.typ == "story") && st != "closed" && len(children[key]) > 0 {
			kids := make([]string, len(children[key]))
			between := true // every child has ended or waits between the rounds of a routine task
			for i, k := range children[key] {
				kids[i] = status(k)
				between = between && (kids[i] == "merged" || kids[i] == "closed" || kids[i] == "initial" && (cards[k].routine || idle[k]))
			}
			st = core.DeriveStatus(kids)
			if between && st == "queued" {
				st, idle[key] = "initial", true
			}
			st, derived[key] = core.GoalStatus(st, r.status), true
		}
		out[key] = st
		return st
	}
	for key := range cards {
		status(key)
	}
	return out, derived, nil
}

func (s *SQL) GetCard(ctx context.Context, key string) (core.Card, error) {
	var c core.Card
	err := s.read(ctx, func(q querier) error {
		var err error
		c, err = s.fullCard(ctx, q, key)
		return err
	})
	return c, err
}

func (s *SQL) ResolveKey(ctx context.Context, key, repo string) (string, error) {
	digits, ok := core.ShortKeyID(key)
	if !ok {
		return key, nil
	}
	if repo != "" {
		return "CO-" + repo + "-" + digits, nil
	}
	id, err := strconv.ParseInt(digits, 10, 32)
	if err != nil {
		return key, nil // beyond the id column's range: no card has it, so the lookup fails as not found
	}
	var keys []string
	err = s.read(ctx, func(q querier) error {
		var err error
		keys, err = s.keys(ctx, q, "id = ?", id)
		return err
	})
	switch {
	case err != nil:
		return "", err
	case len(keys) == 1:
		return keys[0], nil
	case len(keys) > 1:
		slices.Sort(keys)
		return "", core.Errorf(core.Invalid, "%s is in several repositories (%s); pass repo or the full key", key, strings.Join(keys, ", "))
	}
	return key, nil
}

func (s *SQL) Ancestors(ctx context.Context, key string) ([]core.Card, error) {
	out := []core.Card{}
	err := s.read(ctx, func(q querier) error {
		c, err := s.mustFind(ctx, q, key)
		if err != nil {
			return err
		}
		for c.Parent != nil {
			if c, err = s.mustFind(ctx, q, *c.Parent); err != nil {
				return err
			}
			out = append(out, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

func (s *SQL) Tree(ctx context.Context, key string) (core.Node, error) {
	var n core.Node
	err := s.read(ctx, func(q querier) error {
		var err error
		n, err = s.tree(ctx, q, key)
		return err
	})
	return n, err
}

func (s *SQL) tree(ctx context.Context, q querier, key string) (core.Node, error) {
	root, err := s.mustFind(ctx, q, key)
	if err != nil {
		return core.Node{}, err
	}
	cards, err := s.ranked(ctx, q, root.Repo)
	if err != nil {
		return core.Node{}, err
	}
	children := make(map[string][]core.Card)
	for _, c := range cards {
		if c.Parent != nil {
			children[*c.Parent] = append(children[*c.Parent], c)
		}
	}
	var build func(core.Card) core.Node
	build = func(c core.Card) core.Node {
		n := core.Node{Card: c, Children: make([]core.Node, 0, len(children[c.Key]))}
		for _, child := range children[c.Key] {
			n.Children = append(n.Children, build(child))
		}
		return n
	}
	return build(root), nil
}

func (s *SQL) CreateCard(ctx context.Context, in core.NewCard, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, in.Repo, func(tx *sql.Tx) error {
		key, err := s.insertCard(ctx, tx, in, by)
		if err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// insertCard validates and inserts one card, returning its key.
func (s *SQL) insertCard(ctx context.Context, tx *sql.Tx, in core.NewCard, by core.Actor) (string, error) {
	if err := s.mustRepo(ctx, tx, in.Repo); err != nil {
		return "", err
	}
	if err := core.ValidateFields(in.Type, in.Subject, in.Summary, in.AC); err != nil {
		return "", err
	}
	if err := core.CheckRoutine(in.Type, in.Routine); err != nil {
		return "", err
	}
	if err := s.cardQuota(ctx, tx, in.Repo, 1); err != nil {
		return "", err
	}
	if _, _, err := core.CheckAssign(in.Agent, in.Model); err != nil {
		return "", err
	}
	place := in.Place
	if place == "" {
		place = "bottom"
	}
	if place != "top" && place != "bottom" {
		return "", core.Errorf(core.Invalid, "bad place %s", place)
	}
	if err := s.checkNewParent(ctx, tx, in.Repo, in.Type, in.Parent); err != nil {
		return "", err
	}
	deps, err := s.checkDeps(ctx, tx, core.Card{Repo: in.Repo, Type: in.Type}, in.DependsOn)
	if err != nil {
		return "", err
	}
	in.DependsOn = deps
	order, err := s.rankedKeys(ctx, tx, in.Repo)
	if err != nil {
		return "", err
	}
	key, err := s.insertRow(ctx, tx, in, by)
	if err != nil {
		return "", err
	}
	if err := s.reopenGoals(ctx, tx, in.Parent, key, by); err != nil {
		return "", err
	}
	if place == "top" {
		order = append([]string{key}, order...)
	} else {
		order = append(order, key)
	}
	return key, s.renumber(ctx, tx, order)
}

// checkNewParent rejects filing a card of repo and type typ under parent when parent is
// unknown, in another repository, closed or of a type the hierarchy does not allow it beneath.
func (s *SQL) checkNewParent(ctx context.Context, tx *sql.Tx, repo, typ string, parent *string) error {
	if parent == nil {
		return nil
	}
	p, err := s.mustFind(ctx, tx, *parent)
	if err != nil {
		return err
	}
	if p.Repo != repo {
		return core.Errorf(core.CrossRepo, "parent must be in the same repository")
	}
	if err := core.CheckParentOpen(p); err != nil {
		return err
	}
	return core.CheckPlacement(typ, &p.Type)
}

// insertRow inserts in's row and created event, leaving the rank to the caller;
// the repo, fields and parent are already checked.
func (s *SQL) insertRow(ctx context.Context, tx *sql.Tx, in core.NewCard, by core.Actor) (string, error) {
	subject := strings.TrimSpace(in.Subject)
	acJSON, err := json.Marshal(core.TrimAC(in.AC))
	if err != nil {
		return "", err
	}
	var nextID int
	if err := tx.QueryRowContext(ctx, s.q("UPDATE repos SET next_id = next_id + 1 WHERE hash = ? RETURNING next_id - 1"), in.Repo).Scan(&nextID); err != nil {
		return "", err
	}
	agent, model, err := core.CheckAssign(in.Agent, in.Model)
	if err != nil {
		return "", err
	}
	at := s.stamp()
	key := core.CardKey(in.Repo, nextID)
	var issueNumber *int
	var issueURL *string
	text := "Created " + in.Type
	if in.Routine {
		text = "Created routine " + in.Type
	}
	if in.Issue != nil {
		issueNumber, issueURL = &in.Issue.Number, &in.Issue.URL
		text += fmt.Sprintf(" from GitHub issue #%d", in.Issue.Number)
	}
	deps, err := depsJSON(in.DependsOn)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx,
		s.q("INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank, created_at, updated_at, agent, model, issue_number, issue_url, depends_on, routine) "+
			"VALUES (?, ?, ?, ?, 'initial', ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)"),
		key, in.Repo, nextID, in.Type, subject, strings.TrimSpace(in.Summary), string(acJSON), in.Parent, at, at, agent, model, issueNumber, issueURL, deps, in.Routine)
	if err != nil {
		return "", err
	}
	if err := s.logEvent(ctx, tx, key, at, by, "created", text, "", ""); err != nil {
		return "", err
	}
	if len(in.DependsOn) > 0 {
		return key, s.logEvent(ctx, tx, key, at, by, "link", dependsText(in.DependsOn), "", "")
	}
	return key, nil
}

func (s *SQL) UpdateCard(ctx context.Context, key string, p core.CardPatch, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot edit a %s card", c.Status)
		}
		var changed []string
		next := c
		if p.Subject != nil {
			subject, err := core.RequireText(*p.Subject, "subject", core.MaxSubject)
			if err != nil {
				return err
			}
			if subject != c.Subject {
				next.Subject = subject
				changed = append(changed, "Changed subject")
			}
		}
		if p.Summary != nil {
			if err := core.CheckLength(*p.Summary, "summary", core.MaxSummary); err != nil {
				return err
			}
			if summary := strings.TrimSpace(*p.Summary); summary != c.Summary {
				next.Summary = summary
				changed = append(changed, "Changed summary")
			}
		}
		if p.AC != nil {
			if err := core.CheckAC(*p.AC); err != nil {
				return err
			}
			if ac := core.TrimAC(*p.AC); !slices.Equal(ac, c.AC) {
				next.AC = ac
				changed = append(changed, "Changed ac")
			}
		}
		if p.Type != nil {
			if !slices.Contains(core.Types, *p.Type) {
				return core.Errorf(core.Invalid, "bad type %s", *p.Type)
			}
			if *p.Type != c.Type {
				next.Type = *p.Type
				changed = append(changed, "Changed type")
			}
		}
		if p.SetParent {
			if p.Parent != nil {
				if err := s.checkParent(ctx, tx, c, *p.Parent); err != nil {
					return err
				}
			}
			if !core.EqualPtr(p.Parent, c.Parent) {
				next.Parent = p.Parent
				changed = append(changed, "Changed parent")
			}
		}
		if p.SetBranch {
			branch, err := core.CheckLink(p.Branch, core.CheckBranch)
			if err != nil {
				return err
			}
			if !core.EqualPtr(branch, c.Branch) {
				next.Branch = branch
				changed = append(changed, linkText("Branch", branch))
			}
		}
		if p.SetPR {
			pr, err := core.CheckLink(p.PR, core.CheckPR)
			if err != nil {
				return err
			}
			if !core.EqualPtr(pr, c.PR) {
				next.PR = pr
				changed = append(changed, linkText("Pull request", pr))
			}
		}
		if p.SetAgent {
			agent, err := core.CheckCardAgent(p.Agent)
			if err != nil {
				return err
			}
			if !core.EqualPtr(agent, c.Agent) {
				next.Agent = agent
				changed = append(changed, linkText("Agent", agent))
			}
		}
		if p.SetModel {
			model, err := core.CheckCardModel(p.Model)
			if err != nil {
				return err
			}
			if !core.EqualPtr(model, c.Model) {
				next.Model = model
				changed = append(changed, linkText("Model", model))
			}
		}
		if p.DependsOn != nil {
			deps, err := s.checkDeps(ctx, tx, next, *p.DependsOn)
			if err != nil {
				return err
			}
			if !slices.Equal(deps, c.DependsOn) {
				next.DependsOn = deps
				changed = append(changed, dependsText(deps))
			}
		}
		var linked string
		if p.SetStackedOn {
			var b *string
			if p.StackedOn != nil && strings.TrimSpace(*p.StackedOn) != "" {
				if c.Type != "task" && c.Type != "bug" {
					return core.Errorf(core.Invalid, "only a task or bug can be stacked")
				}
				k := strings.ToUpper(strings.TrimSpace(*p.StackedOn))
				if err := s.checkStack(ctx, tx, c, k); err != nil {
					return err
				}
				b = &k
			}
			if !core.EqualPtr(b, c.StackedOn) {
				next.StackedOn = b
				linked = "Stack cleared"
				if b != nil {
					linked = "Stacked on " + *b
				}
			}
		}
		if p.Routine != nil && *p.Routine != c.Routine {
			next.Routine = *p.Routine
			changed = append(changed, routineText(next.Routine))
			if next.Routine {
				if err := s.noDependents(ctx, tx, core.Card{Key: c.Key, Repo: c.Repo}, "it cannot be a routine task"); err != nil {
					return err
				}
				stacked, err := s.keys(ctx, tx, "stacked_on = ? AND status NOT IN ('merged', 'closed')", c.Key)
				if err != nil {
					return err
				}
				if len(stacked) > 0 {
					return core.Errorf(core.Invalid, "%s is stacked on this card, so it cannot be a routine task", strings.Join(stacked, ", "))
				}
			}
		}
		if err := core.CheckRoutine(next.Type, next.Routine); err != nil {
			return err
		}
		if next.Type != c.Type || !core.EqualPtr(next.Parent, c.Parent) {
			if err := s.checkHierarchy(ctx, tx, next, next.Type != c.Type); err != nil {
				return err
			}
		}
		if next.Type != c.Type && next.Type != "task" && next.Type != "bug" {
			if err := s.noDependents(ctx, tx, next, "it must stay a task or bug"); err != nil {
				return err
			}
		}
		if len(changed) == 0 && linked == "" {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		acJSON, err := json.Marshal(next.AC)
		if err != nil {
			return err
		}
		deps, err := depsJSON(next.DependsOn)
		if err != nil {
			return err
		}
		at := s.stamp()
		_, err = tx.ExecContext(ctx,
			s.q("UPDATE cards SET subject = ?, summary = ?, ac = ?, type = ?, parent = ?, branch = ?, pr = ?, agent = ?, model = ?, depends_on = ?, routine = ?, stacked_on = ?, updated_at = ? WHERE key = ?"),
			next.Subject, next.Summary, string(acJSON), next.Type, next.Parent, next.Branch, next.PR, next.Agent, next.Model, deps, next.Routine, next.StackedOn, at, key)
		if err != nil {
			return err
		}
		for _, text := range changed {
			if err := s.logEvent(ctx, tx, key, at, by, "edit", text, "", ""); err != nil {
				return err
			}
		}
		if linked != "" {
			if err := s.logEvent(ctx, tx, key, at, by, "link", linked, "", ""); err != nil {
				return err
			}
		}
		if !core.EqualPtr(next.Parent, c.Parent) {
			if err := s.reopenGoals(ctx, tx, next.Parent, key, by); err != nil {
				return err
			}
			if c.Parent != nil {
				text := fmt.Sprintf("%s, its last card, was moved away: it is an empty goal again", key)
				if err := s.emptied(ctx, tx, *c.Parent, text, by); err != nil {
					return err
				}
			}
		}
		if next.Type != c.Type && core.IsGoal(next) {
			if err := s.emptied(ctx, tx, key, "Now an empty goal: its status starts over from initial", by); err != nil {
				return err
			}
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkParent rejects a parent in another repo or one that would close a cycle.
func (s *SQL) checkParent(ctx context.Context, q querier, c core.Card, parent string) error {
	if parent == c.Key {
		return core.Errorf(core.Invalid, "a card cannot be its own parent")
	}
	p, err := s.mustFind(ctx, q, parent)
	if err != nil {
		return err
	}
	if p.Repo != c.Repo {
		return core.Errorf(core.CrossRepo, "parent must be in the same repository")
	}
	if err := core.CheckParentOpen(p); err != nil {
		return err
	}
	for p.Parent != nil {
		if *p.Parent == c.Key {
			return core.Errorf(core.Invalid, "parent %s would create a cycle", parent)
		}
		if p, err = s.mustFind(ctx, q, *p.Parent); err != nil {
			return err
		}
	}
	return nil
}

// linkText describes setting or clearing a card field such as a branch, pull request, agent or model.
func linkText(what string, v *string) string {
	if v == nil {
		return what + " cleared"
	}
	return what + " set to " + *v
}

func (s *SQL) MoveCard(ctx context.Context, key string, t core.Target, by core.Actor) ([]core.Card, error) {
	var out []core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if (t.Before == "") == (t.After == "") {
			return core.Errorf(core.Invalid, "give exactly one of before or after")
		}
		anchorKey, where := t.Before, "before"
		if t.After != "" {
			anchorKey, where = t.After, "after"
		}
		if anchorKey == key {
			return core.Errorf(core.Invalid, "cannot move a card onto itself")
		}
		anchor, err := s.mustFind(ctx, tx, anchorKey)
		if err != nil {
			return err
		}
		if anchor.Repo != c.Repo {
			return core.Errorf(core.CrossRepo, "cards are in different repositories")
		}
		order, err := s.rankedKeys(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		order = slices.DeleteFunc(order, func(k string) bool { return k == key })
		at := slices.Index(order, anchorKey)
		if where == "after" {
			at++
		}
		order = slices.Insert(order, at, key)
		if err := s.renumber(ctx, tx, order); err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "reorder", "Moved "+where+" "+anchorKey, "", ""); err != nil {
			return err
		}
		out, err = s.ranked(ctx, tx, c.Repo)
		return err
	})
	return out, err
}

func (s *SQL) Comment(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		var err error
		if _, by, err = s.actorWritable(ctx, tx, key, by); err != nil {
			return err
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "comment", body, "", ""); err != nil {
			return err
		}
		if by.Kind == "agent" {
			if err := s.renew(ctx, tx, key); err != nil {
				return err
			}
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQL) CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	return s.closeCard(ctx, key, text, false, by)
}

func (s *SQL) CloseLanded(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	return s.closeCard(ctx, key, text, true, by)
}

// closeCard closes key. A close of a card that never merged blocks the open cards stacked on it,
// unless landed says its trailer is on the default branch: then the passed ones start their merge
// checks over, as they do when the base merges.
func (s *SQL) closeCard(ctx context.Context, key, text string, landed bool, by core.Actor) (core.Closed, error) {
	out := core.Closed{StackedRestarted: []string{}}
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Status == "closed" || (c.Status == "merged" && by.Kind != "human") {
			return core.Errorf(core.Forbidden, "cannot close a %s card", c.Status)
		}
		reason, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		_, out.StackedBlocked, err = s.moveStatus(ctx, tx, c, "closed", core.BlockUnknown, "close", reason, by, dropPick, !landed)
		if err != nil {
			return err
		}
		if landed && c.Status != "merged" {
			out.StackedRestarted, err = s.restartStacked(ctx, tx, c.Key,
				fmt.Sprintf("Base %s landed on the default branch and was closed; merge checks start over", c.Key), by)
			if err != nil {
				return err
			}
		}
		out.Card, err = s.fullCard(ctx, tx, c.Key)
		return err
	})
	return out, err
}

func (s *SQL) CloseMerged(ctx context.Context, repo, text string, by core.Actor) ([]core.Card, error) {
	if by.Kind != "human" {
		return nil, core.Errorf(core.Forbidden, "only a human can close merged cards")
	}
	reason, err := core.RequireText(text, "reason", core.MaxEventText)
	if err != nil {
		return nil, err
	}
	out := []core.Card{}
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		cards, err := s.ranked(ctx, tx, repo)
		if err != nil {
			return err
		}
		for _, c := range cards {
			if c.Status != "merged" {
				continue
			}
			closed, err := s.setStatus(ctx, tx, c, "closed", "close", reason, by, dropPick)
			if err != nil {
				return err
			}
			out = append(out, closed)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *SQL) Unblock(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status != "blocked" {
			return core.Errorf(core.Forbidden, "only a blocked card can be unblocked")
		}
		if core.IsGoal(c) {
			return s.unblockGoal(ctx, tx, c, to, text, by, &card)
		}
		if !slices.Contains(core.Statuses, to) || to == "merged" || to == "blocked" {
			return core.Errorf(core.Invalid, "cannot unblock to %s", to)
		}
		reason, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		if _, err = s.setStatus(ctx, tx, c, to, "status", reason, by, dropPick+resetMerge+", verify_failures = 0, review_rounds = 0"); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQL) QueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return s.queue(ctx, key, text, by, "initial", "queued", "queue", "Queued")
}

func (s *SQL) UnqueueCard(ctx context.Context, key, text string, by core.Actor) ([]core.Card, error) {
	return s.queue(ctx, key, text, by, "queued", "initial", "unqueue", "Unqueued")
}

// queue moves unpicked from-cards to status to: a task, bug or empty goal itself, an epic or story
// every task, bug or empty goal beneath it, in rank order, logging one kind event per moved card.
// Queuing an epic or story first orders those cards by their depends_on (see orderByDeps).
func (s *SQL) queue(ctx context.Context, key, text string, by core.Actor, from, to, kind, fallback string) ([]core.Card, error) {
	if by.Kind == "agent" {
		var err error
		if by, err = core.AgentActor(by); err != nil {
			return nil, err
		}
	}
	if err := core.CheckLength(text, "comment", core.MaxEventText); err != nil {
		return nil, err
	}
	body := strings.TrimSpace(text)
	if body == "" {
		body = fallback
	}
	out := []core.Card{}
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		var targets []core.Card
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return err
		}
		if c.Type == "task" || c.Type == "bug" || empty {
			if c.Status != from {
				return core.Errorf(core.Forbidden, "cannot %s a %s card", kind, c.Status)
			}
			if c.Pick != nil {
				return core.Errorf(core.Forbidden, "%s is held by %s", key, c.Pick.Agent)
			}
			targets = []core.Card{c}
		} else {
			below, err := s.descendants(ctx, tx, c)
			if err != nil {
				return err
			}
			for _, d := range below {
				if d.Status != from || d.Pick != nil {
					continue
				}
				target := d.Type == "task" || d.Type == "bug"
				if !target {
					if target, err = s.isEmptyGoal(ctx, tx, d); err != nil {
						return err
					}
				}
				if target {
					targets = append(targets, d)
				}
			}
			if len(targets) == 0 {
				return core.Errorf(core.Invalid, "nothing to %s", kind)
			}
			if kind == "queue" {
				if targets, err = s.orderByDeps(ctx, tx, targets, c.Key, by); err != nil {
					return err
				}
			}
		}
		for _, t := range targets {
			moved, err := s.setStatus(ctx, tx, t, to, kind, body, by, dropPick)
			if err != nil {
				return err
			}
			out = append(out, moved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// orderByDeps puts cards, given in rank order, in a stable topological order of their depends_on
// within the set: each card goes after the cards of the set it depends on, and among the cards
// ready at each step the earliest in rank goes first. Dependencies outside the set are ignored.
// The cards take over the set's own rank slots, so no other card moves, and each card whose rank
// changes logs a reorder event. A cycle within the set is Invalid and names its keys.
func (s *SQL) orderByDeps(ctx context.Context, tx *sql.Tx, cards []core.Card, queued string, by core.Actor) ([]core.Card, error) {
	order, err := core.OrderByDeps(cards)
	if err != nil {
		return nil, err
	}
	text := "Ordered by depends_on when queuing " + queued
	for i := range order {
		rank := cards[i].Rank
		if order[i].Rank == rank {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ?"), rank, order[i].Key); err != nil {
			return nil, err
		}
		if err := s.touch(ctx, tx, order[i].Key, by, "reorder", text, "", ""); err != nil {
			return nil, err
		}
		order[i].Rank = rank
	}
	return order, nil
}

// descendants returns every card beneath c at any depth, in rank order.
func (s *SQL) descendants(ctx context.Context, q querier, c core.Card) ([]core.Card, error) {
	cards, err := s.ranked(ctx, q, c.Repo)
	if err != nil {
		return nil, err
	}
	parent := make(map[string]string, len(cards))
	for _, d := range cards {
		if d.Parent != nil {
			parent[d.Key] = *d.Parent
		}
	}
	under := func(key string) bool {
		for p, ok := parent[key]; ok; p, ok = parent[p] {
			if p == c.Key {
				return true
			}
		}
		return false
	}
	out := []core.Card{}
	for _, d := range cards {
		if under(d.Key) {
			out = append(out, d)
		}
	}
	return out, nil
}

// clearPick drops a card's pick and its token.
const clearPick = "pick_at = NULL, pick_agent = NULL, pick_model = NULL, lease_at = NULL, pick_token_hash = NULL"

// clearCause drops a card's block cause, for a move out of blocked.
const clearCause = "block_cause = NULL"

// Extra assignments for setStatus.
const (
	dropPick   = ", " + clearPick
	resetMerge = ", passed_at = NULL, merge_checks = 0, merge_due_at = NULL"
	keepLease  = ", lease_at = ?2" // renews the holder's lease at the event time
)

// setStatus moves c to status to, applies the extra assignments and logs one event; a move to
// blocked records BlockUnknown as its cause.
func (s *SQL) setStatus(ctx context.Context, tx *sql.Tx, c core.Card, to, kind, text string, by core.Actor, extra string) (core.Card, error) {
	return s.setStatusCause(ctx, tx, c, to, core.BlockUnknown, kind, text, by, extra)
}

// setStatusCause is setStatus recording cause as the block cause when to is blocked; a move to
// any other status clears it.
func (s *SQL) setStatusCause(ctx context.Context, tx *sql.Tx, c core.Card, to, cause, kind, text string, by core.Actor, extra string) (core.Card, error) {
	card, _, err := s.moveStatus(ctx, tx, c, to, cause, kind, text, by, extra, true)
	return card, err
}

// moveStatus is setStatusCause that also returns the keys, in rank order, of the stacked cards
// a close of a card that never merged blocked, when blockStack lets it block them; never nil.
func (s *SQL) moveStatus(ctx context.Context, tx *sql.Tx, c core.Card, to, cause, kind, text string, by core.Actor, extra string,
	blockStack bool) (core.Card, []string, error) {
	at := s.stamp()
	args := []any{to, at, c.Key}
	if to == "blocked" {
		extra += ", block_cause = ?4"
		args = append(args, cause)
	} else {
		extra += ", " + clearCause
	}
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET status = ?1, updated_at = ?2"+extra+" WHERE key = ?3"), args...)
	if err != nil {
		return core.Card{}, nil, err
	}
	if err := s.logEvent(ctx, tx, c.Key, at, by, kind, text, c.Status, to); err != nil {
		return core.Card{}, nil, err
	}
	blocked := []string{}
	if to == "closed" && c.Status != "merged" && blockStack {
		if blocked, err = s.blockStacked(ctx, tx, c.Key, by); err != nil {
			return core.Card{}, nil, err
		}
	}
	card, err := s.mustFind(ctx, tx, c.Key)
	return card, blocked, err
}

// blockStacked blocks the open cards stacked on base, which was closed before the board saw its
// trailer land: their branches may build on work that will not land, and only a human can say
// where they go now. It returns their keys in rank order.
func (s *SQL) blockStacked(ctx context.Context, tx *sql.Tx, base string, by core.Actor) ([]string, error) {
	cards, err := s.loadCards(ctx, tx, "stacked_on = ? AND status IN ('initial', 'queued', 'planning', 'processing', 'verifying')", base)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Base %s was closed before the board saw it land on the default branch; restack this card onto the default branch or close it", base)
	keys := make([]string, 0, len(cards))
	for _, c := range cards {
		if _, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockBaseClosed, "block", text, by, dropPick); err != nil {
			return nil, err
		}
		keys = append(keys, c.Key)
	}
	return keys, nil
}

// restartStacked starts the merge checks over for the passed cards stacked on base, which has
// just merged or been closed once landed, logging text on each, and returns their keys in rank order.
func (s *SQL) restartStacked(ctx context.Context, tx *sql.Tx, base, text string, by core.Actor) ([]string, error) {
	keys, err := s.keys(ctx, tx, "stacked_on = ? AND status = 'verifying' AND passed_at IS NOT NULL", base)
	if err != nil {
		return nil, err
	}
	at := s.stamp()
	for _, key := range keys {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ?1, merge_checks = 0, merge_due_at = ?1 WHERE key = ?2"), at, key); err != nil {
			return nil, err
		}
		if err := s.logEvent(ctx, tx, key, at, by, "merge", text, "", ""); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// keys returns the keys of the cards matching where, in rank order.
func (s *SQL) keys(ctx context.Context, q querier, where string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT key FROM cards WHERE ("+where+")"+hashScope(ctx, "repo")+" ORDER BY rank, id"), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// actorWritable loads a card for a write by: an agent must hold it (and comes back with the
// holder's name), anyone else goes through writable.
func (s *SQL) actorWritable(ctx context.Context, tx *sql.Tx, key string, by core.Actor) (core.Card, core.Actor, error) {
	if by.Kind == "agent" {
		return s.held(ctx, tx, key, by)
	}
	c, err := s.writable(ctx, tx, key)
	return c, by, err
}

// leaseRenew is the extra assignment that renews an agent holder's lease with its write.
func leaseRenew(by core.Actor) string {
	if by.Kind == "agent" {
		return ", lease_at = updated_at"
	}
	return ""
}

// writable loads a card for a write and clears an expired pick.
func (s *SQL) writable(ctx context.Context, tx *sql.Tx, key string) (core.Card, error) {
	c, err := s.mustFind(ctx, tx, key)
	if err != nil || c.Pick != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+" WHERE key = ? AND pick_at IS NOT NULL"), key)
	return c, err
}

// held loads a card for a write by its holder: Forbidden unless by holds a live pick on it
// and presents its pick token.
func (s *SQL) held(ctx context.Context, tx *sql.Tx, key string, by core.Actor) (core.Card, core.Actor, error) {
	token := by.Token
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, by, err
	}
	c, err := s.writable(ctx, tx, key)
	if err != nil {
		return c, by, err
	}
	ok := c.Pick != nil && c.Pick.Agent == by.Name
	if ok {
		if ok, err = s.tokenMatches(ctx, tx, key, token); err != nil {
			return c, by, err
		}
	}
	if !ok {
		return c, by, core.Errorf(core.Forbidden, "%s does not hold %s", by.Name, key)
	}
	return c, by, nil
}

// pickTokenBytes is the size of a pick token before encoding: 256 random bits.
const pickTokenBytes = 32

// newPickToken returns a fresh pick token and the hash stored for it.
func (s *SQL) newPickToken() (token, hash string, err error) {
	b := make([]byte, pickTokenBytes)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashPickToken(token), nil
}

func hashPickToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// tokenMatches reports whether token is the one issued at key's current pick. A pick
// without a stored hash (made before tokens existed) matches no token.
func (s *SQL) tokenMatches(ctx context.Context, tx *sql.Tx, key, token string) (bool, error) {
	var stored sql.NullString
	if err := tx.QueryRowContext(ctx, s.q("SELECT pick_token_hash FROM cards WHERE key = ?"), key).Scan(&stored); err != nil {
		return false, err
	}
	if !stored.Valid || token == "" {
		return false, nil
	}
	return subtle.ConstantTimeCompare([]byte(stored.String), []byte(hashPickToken(token))) == 1, nil
}

// renew restarts the holder's lease at the card's last update.
func (s *SQL) renew(ctx context.Context, tx *sql.Tx, key string) error {
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET lease_at = updated_at WHERE key = ?"), key)
	return err
}

func (s *SQL) rules(ctx context.Context, q querier, repo string) (core.Rules, error) {
	var text string
	err := q.QueryRowContext(ctx, s.q("SELECT rules FROM repo_rules WHERE repo = ?"), repo).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return core.DefaultRules(), nil
	}
	if err != nil {
		return core.Rules{}, err
	}
	r := core.DefaultRules()
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return core.Rules{}, fmt.Errorf("repo %s rules: %w", repo, err)
	}
	if r.Visibility == "" {
		r.Visibility = "private"
	}
	if r.Parallel == 0 {
		r.Parallel = core.DefaultRules().Parallel
	}
	if r.Skills == nil {
		r.Skills = []string{}
	}
	if r.AutoQueuedBy == "" {
		r.AutoQueuedBy = core.DefaultRules().AutoQueuedBy
	}
	if r.MergeMethod == "" {
		r.MergeMethod = core.DefaultRules().MergeMethod
	}
	if r.MaxReviewRounds == 0 {
		r.MaxReviewRounds = core.DefaultRules().MaxReviewRounds
	}
	return r, nil
}

func (s *SQL) GetRules(ctx context.Context, repo string) (core.Rules, error) {
	var r core.Rules
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		r, err = s.rules(ctx, q, repo)
		return err
	})
	return r, err
}

func (s *SQL) SyncRules(ctx context.Context, repo string, text []byte, source string, by core.Actor) (core.Repo, core.Rules, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	if source != core.SourceRemote && source != core.SourceAgent {
		return core.Repo{}, core.Rules{}, core.Errorf(core.Invalid, "bad rules source %s", source)
	}
	if text != nil {
		if _, _, _, err := core.ParseRules(text); err != nil {
			return core.Repo{}, core.Rules{}, err
		}
	}
	var out core.Repo
	var r core.Rules
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		row, err := s.rulesRow(ctx, tx, repo)
		if err != nil {
			return err
		}
		if source == core.SourceRemote && text == nil && row.source.String == core.SourceAgent {
			// The default branch has no .cardout.yaml: the rules an agent sent stay in force.
			if r, err = s.rules(ctx, tx, repo); err != nil {
				return err
			}
			out, err = s.getRepo(ctx, tx, repo)
			return err
		}
		if r, err = s.storeRules(ctx, tx, repo, row, text, nullBytes(row.defaults), row.defaultsBy.String, source, by); err != nil {
			return err
		}
		out, err = s.getRepo(ctx, tx, repo)
		return err
	})
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	return out, r, nil
}

// SyncDefaults stores the home defaults an agent sent (nil = none) and rebuilds the rules in force
// from them and the repository file they were last built from. Unchanged defaults write nothing;
// rows synced before the file was kept get the defaults on their next SyncRules.
func (s *SQL) SyncDefaults(ctx context.Context, repo string, defaults []byte, by core.Actor) (core.Repo, core.Rules, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	if defaults != nil {
		if err := core.ParseDefaults(defaults); err != nil {
			return core.Repo{}, core.Rules{}, err
		}
	}
	var out core.Repo
	var r core.Rules
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		row, err := s.rulesRow(ctx, tx, repo)
		if err != nil {
			return err
		}
		switch {
		case row.defaults.Valid == (defaults != nil) && row.defaults.String == string(defaults):
			r, err = s.rules(ctx, tx, repo)
		case row.exists && !row.text.Valid:
			if _, err = tx.ExecContext(ctx, s.q("UPDATE repo_rules SET defaults = ?, defaults_by = ? WHERE repo = ?"),
				nullable(string(defaults)), by.Name, repo); err == nil {
				r, err = s.rules(ctx, tx, repo)
			}
		default:
			source := cmp.Or(row.source.String, core.SourceRemote)
			r, err = s.storeRules(ctx, tx, repo, row, nullBytes(row.text), defaults, by.Name, source, by)
		}
		if err != nil {
			return err
		}
		out, err = s.getRepo(ctx, tx, repo)
		return err
	})
	if err != nil {
		return core.Repo{}, core.Rules{}, err
	}
	return out, r, nil
}

// RulesSources returns the source of each of RuleKeys in force, and the agent that sent the home
// defaults when a key in force comes from them; sources is nil for rules synced before sources
// were kept.
func (s *SQL) RulesSources(ctx context.Context, repo string) (sources map[string]string, defaultsBy string, err error) {
	err = s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var raw, by sql.NullString
		err := q.QueryRowContext(ctx, s.q("SELECT sources, defaults_by FROM repo_rules WHERE repo = ?"), repo).Scan(&raw, &by)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			sources = core.BuiltInSources()
			return nil
		case err != nil || !raw.Valid:
			return err
		}
		if json.Unmarshal([]byte(raw.String), &sources) != nil {
			sources = nil
		}
		for _, from := range sources {
			if from == core.FromHome {
				defaultsBy = by.String
			}
		}
		return nil
	})
	return sources, defaultsBy, err
}

// rulesRow is the stored repo_rules row of a repository; exists is false when none.
type rulesRow struct {
	exists                                    bool
	rules, source, text, defaults, defaultsBy sql.NullString
}

func (s *SQL) rulesRow(ctx context.Context, tx *sql.Tx, repo string) (rulesRow, error) {
	var row rulesRow
	err := tx.QueryRowContext(ctx, s.q("SELECT rules, source, text, defaults, defaults_by FROM repo_rules WHERE repo = ?"), repo).
		Scan(&row.rules, &row.source, &row.text, &row.defaults, &row.defaultsBy)
	if errors.Is(err, sql.ErrNoRows) {
		return rulesRow{}, nil
	}
	row.exists = err == nil
	return row, err
}

// nullBytes is a nullable text column as MergeRules input: nil for NULL or the empty file.
func nullBytes(v sql.NullString) []byte {
	if !v.Valid || v.String == "" {
		return nil
	}
	return []byte(v.String)
}

// storeRules builds the rules from defaults (sent by defaultsBy) and text, nil = none, and writes
// them, both texts and each key's source over row, logging the change.
func (s *SQL) storeRules(ctx context.Context, tx *sql.Tx, repo string, row rulesRow, text, defaults []byte,
	defaultsBy, source string, by core.Actor) (core.Rules, error) {
	yamlHash, name, r, sources, err := core.MergeRules(defaults, text)
	if err != nil {
		return core.Rules{}, err
	}
	if r.Visibility == "public" && agentSentVisibility(source, sources) && !wasPublic(row.rules) {
		r.Visibility, sources[visibilityKey] = "private", core.FromBuiltIn
	}
	newJSON, err := json.Marshal(r)
	if err != nil {
		return core.Rules{}, err
	}
	sourcesJSON, err := json.Marshal(sources)
	if err != nil {
		return core.Rules{}, err
	}
	var defaultsText, sentBy *string
	if defaults != nil {
		defaultsText, sentBy = new(string(defaults)), &defaultsBy
	}
	at := s.stamp()
	if _, err := tx.ExecContext(ctx,
		s.q(`INSERT INTO repo_rules (repo, rules, synced_at, synced_by, source, text, defaults, defaults_by, sources)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (repo) DO UPDATE SET rules = excluded.rules,
			synced_at = excluded.synced_at, synced_by = excluded.synced_by, source = excluded.source,
			text = excluded.text, defaults = excluded.defaults, defaults_by = excluded.defaults_by,
			sources = excluded.sources`),
		repo, string(newJSON), at, by.Name, source, string(text), defaultsText, sentBy, string(sourcesJSON)); err != nil {
		return core.Rules{}, err
	}
	if _, err := tx.ExecContext(ctx,
		s.q("INSERT INTO repo_rules_log (repo, at, actor_kind, actor_name, actor_member, old_rules, new_rules, source) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"),
		repo, at, by.Kind, by.Name, cmp.Or(by.Member, store.TokenMember(ctx)), row.rules, string(newJSON), source); err != nil {
		return core.Rules{}, err
	}
	if err := s.auditRules(ctx, tx, repo, row.rules, newJSON, yamlHash, source, by); err != nil {
		return core.Rules{}, err
	}
	if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET rules_hash = ? WHERE hash = ?"), nullable(yamlHash), repo); err != nil {
		return core.Rules{}, err
	}
	if name != "" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET name = ? WHERE hash = ?"), name, repo); err != nil {
			return core.Rules{}, err
		}
	}
	return r, nil
}

// auditRules writes, when the rules of repo change from old to next, a rules.change row naming
// the keys that changed, where the rules came from and who sent them, and a repo.visibility row
// when its visibility changed. The texts themselves stay in repo_rules_log.
func (s *SQL) auditRules(ctx context.Context, tx *sql.Tx, repo string, old sql.NullString, next []byte, yamlHash, source string, by core.Actor) error {
	var before, after map[string]json.RawMessage
	if old.Valid {
		if err := json.Unmarshal([]byte(old.String), &before); err != nil {
			return err
		}
	}
	if err := json.Unmarshal(next, &after); err != nil {
		return err
	}
	changed := []string{}
	for k, v := range after {
		if !bytes.Equal(before[k], v) {
			changed = append(changed, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changed = append(changed, k)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	slices.Sort(changed)
	var workspace int64
	if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), repo).Scan(&workspace); err != nil {
		return err
	}
	by.Member = cmp.Or(by.Member, store.TokenMember(ctx))
	if err := s.auditBy(ctx, tx, workspace, by, core.AuditRulesChange, map[string]any{
		"repo": repo, "source": source, "rulesHash": yamlHash, "changed": changed,
	}); err != nil {
		return err
	}
	from, to := "private", "private"
	if wasPublic(old) {
		from = "public"
	}
	if wasPublic(sql.NullString{String: string(next), Valid: true}) {
		to = "public"
	}
	if from == to {
		return nil
	}
	return s.auditBy(ctx, tx, workspace, by, core.AuditRepoVisibility, map[string]string{"repo": repo, "source": source, "from": from, "to": to})
}

// visibilityKey is the RuleKeys entry of seo.visibility.
const visibilityKey = "seo.visibility"

// agentSentVisibility reports whether the visibility in force came from an agent: its home
// defaults, or rules_yaml standing in for the repository's file.
func agentSentVisibility(source string, sources map[string]string) bool {
	from := sources[visibilityKey]
	return from == core.FromHome || from == core.FromRepo && source == core.SourceAgent
}

// wasPublic reports whether the stored rules made the repository public. Rules an agent sends
// keep a repository public but never make it so: that takes the default branch's .cardout.yaml.
func wasPublic(rules sql.NullString) bool {
	var r struct {
		Visibility string `json:"visibility"`
	}
	return rules.Valid && json.Unmarshal([]byte(rules.String), &r) == nil && r.Visibility == "public"
}

func (s *SQL) CreateTree(ctx context.Context, repo string, parent *string, root core.NewTree, by core.Actor) (core.Node, error) {
	nodes, err := s.fileTrees(ctx, repo, parent, []core.NewTree{root}, false, by)
	if err != nil {
		return core.Node{}, err
	}
	return nodes[0], nil
}

func (s *SQL) FileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error) {
	if len(roots) == 0 {
		return nil, core.Errorf(core.Invalid, "roots must hold at least one card tree")
	}
	if queue && by.Kind != "human" {
		return nil, core.Errorf(core.Forbidden, "only a person can queue the cards filed")
	}
	return s.fileTrees(ctx, repo, parent, roots, queue, by)
}

// fileTrees files every root beneath parent in one transaction, in order, and with queue moves
// each filed task, bug and empty goal to queued.
func (s *SQL) fileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error) {
	size := 0
	for _, root := range roots {
		if err := core.CheckTree(root); err != nil {
			return nil, err
		}
		size += core.TreeSize(root)
	}
	if size > core.MaxTreeNodes {
		return nil, core.Errorf(core.Invalid, "trees have more than %d cards", core.MaxTreeNodes)
	}
	refs, err := core.TreeRefs(roots)
	if err != nil {
		return nil, err
	}
	var nodes []core.Node
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		filed := map[string]string{}
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		for _, root := range roots {
			if err := core.ValidateTree(root); err != nil {
				return err
			}
		}
		if err := s.cardQuota(ctx, tx, repo, size); err != nil {
			return err
		}
		for _, root := range roots {
			if err := s.checkNewParent(ctx, tx, repo, root.Type, parent); err != nil {
				return err
			}
		}
		order, err := s.rankedKeys(ctx, tx, repo)
		if err != nil {
			return err
		}
		var toQueue []string
		var insert func(t core.NewTree, parent *string) (string, error)
		insert = func(t core.NewTree, parent *string) (string, error) {
			deps, err := core.ResolveRefs(t.DependsOn, refs, filed)
			if err != nil {
				return "", err
			}
			if deps, err = s.checkDeps(ctx, tx, core.Card{Repo: repo, Type: t.Type}, deps); err != nil {
				return "", err
			}
			key, err := s.insertRow(ctx, tx, core.NewCard{Repo: repo, Type: t.Type, Subject: t.Subject, Summary: t.Summary, AC: t.AC, Parent: parent, Agent: t.Agent, Model: t.Model, DependsOn: deps, Routine: t.Routine}, by)
			if err != nil {
				return "", err
			}
			order = append(order, key)
			if t.Ref != "" {
				filed[t.Ref] = key
			}
			if len(t.Children) == 0 {
				toQueue = append(toQueue, key)
			}
			for _, child := range t.Children {
				if _, err := insert(child, &key); err != nil {
					return "", err
				}
			}
			return key, nil
		}
		var keys []string
		for _, root := range roots {
			key, err := insert(root, parent)
			if err != nil {
				return err
			}
			if err := s.reopenGoals(ctx, tx, parent, key, by); err != nil {
				return err
			}
			keys = append(keys, key)
		}
		if err := s.renumber(ctx, tx, order); err != nil {
			return err
		}
		if queue {
			for _, key := range toQueue {
				c, err := s.mustFind(ctx, tx, key)
				if err != nil {
					return err
				}
				if _, err := s.setStatus(ctx, tx, c, "queued", "queue", "Queued", by, dropPick); err != nil {
					return err
				}
			}
		}
		nodes = make([]core.Node, 0, len(keys))
		for _, key := range keys {
			node, err := s.tree(ctx, tx, key)
			if err != nil {
				return err
			}
			nodes = append(nodes, node)
		}
		return nil
	})
	return nodes, err
}

func (s *SQL) PickCard(ctx context.Context, key string, model *string, by core.Actor) (core.Card, error) {
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, err
	}
	model, err = core.CheckCardModel(model)
	if err != nil {
		return core.Card{}, err
	}
	reported := ""
	if model != nil {
		reported = *model
	}
	var card core.Card
	err = s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return err
		}
		if empty && c.Status != "initial" && c.Status != "queued" && c.Status != "planning" {
			return core.Errorf(core.Forbidden, "an empty epic or story can be picked only to plan it, while it is queued or planning")
		}
		if core.IsGoal(c) && !empty && c.Status != "verifying" {
			return core.Errorf(core.Forbidden, "an epic or story can be picked only to verify its goal, while it is verifying")
		}
		if c.Status == "initial" {
			return core.Errorf(core.Forbidden, "cannot pick an initial card: queue it first")
		}
		if !slices.Contains(core.Pickable, c.Status) {
			return core.Errorf(core.Forbidden, "cannot pick a %s card", c.Status)
		}
		if c.Pick != nil {
			return core.Errorf(core.Conflict, "%s is held by %s", key, c.Pick.Agent)
		}
		if !core.AgentMatches(c.Agent, by.Name) {
			return core.Errorf(core.Forbidden, "%s is for %s agents", key, *c.Agent)
		}
		if !core.ModelMatches(c.Model, reported) {
			return core.Errorf(core.Forbidden, "%s is for model %s", key, *c.Model)
		}
		if len(c.WaitingOn) > 0 {
			return core.Errorf(core.Forbidden, "%s waits on %s", key, strings.Join(c.WaitingOn, ", "))
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		if (c.Status == "queued" || core.IsGoal(c)) && r.OnMissingAC && len(c.AC) == 0 {
			_, err = s.setStatusCause(ctx, tx, c, "blocked", core.BlockMissingAC, "block", "missing acceptance criteria", by, dropPick)
			if err != nil {
				return err
			}
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		text := "Picked"
		if model != nil {
			text = "Picked (model " + *model + ")"
		}
		if err := s.touch(ctx, tx, key, by, "pick", text, "", ""); err != nil {
			return err
		}
		token, hash, err := s.newPickToken()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			s.q("UPDATE cards SET pick_at = updated_at, lease_at = updated_at, pick_agent = ?, pick_model = ?, pick_token_hash = ? WHERE key = ?"), by.Name, model, hash, key); err != nil {
			return err
		}
		if card, err = s.fullCard(ctx, tx, key); err != nil {
			return err
		}
		card.PickToken = token
		return nil
	})
	return card, err
}

// holderWrite runs fn on a card held by by and returns the card afterwards.
func (s *SQL) holderWrite(ctx context.Context, key string, by core.Actor, fn func(tx *sql.Tx, c core.Card, by core.Actor) error) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, by, err := s.held(ctx, tx, key, by)
		if err != nil {
			return err
		}
		if err := fn(tx, c, by); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQL) ReleaseCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if err := core.CheckLength(text, "comment", core.MaxEventText); err != nil {
			return err
		}
		body := strings.TrimSpace(text)
		if body == "" {
			body = "Released"
		}
		if err := s.touch(ctx, tx, key, by, "release", body, "", ""); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+" WHERE key = ?"), key)
		return err
	})
}

func (s *SQL) RenewCard(ctx context.Context, key string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if err := s.touch(ctx, tx, key, by, "renew", "Renewed", "", ""); err != nil {
			return err
		}
		return s.renew(ctx, tx, key)
	})
}

func (s *SQL) SetStatus(ctx context.Context, key, to, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return err
		}
		if empty && (c.Status != "queued" || to != "planning") {
			return core.Errorf(core.Invalid, "an empty epic or story is planned and filed, not built: it moves only from queued to planning")
		}
		if core.IsGoal(c) && !empty {
			return core.Errorf(core.Invalid, "an epic's or story's status is derived: pass or block its goal verification")
		}
		if core.HolderMoves[c.Status] != to {
			return core.Errorf(core.Invalid, "cannot move %s to %s", c.Status, to)
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		extra := keepLease
		if c.Status == "verifying" {
			extra += resetMerge
		}
		_, err = s.setStatus(ctx, tx, c, to, "status", body, by, extra)
		return err
	})
}

func (s *SQL) FailVerify(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if core.IsGoal(c) {
			return core.Errorf(core.Invalid, "a goal verification that fails blocks the epic or story: use card_block with the gaps")
		}
		if c.Status != "verifying" {
			return core.Errorf(core.Invalid, "only a verifying card can fail verification")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		n := c.VerifyFailures + 1
		to, extra := "processing", keepLease
		if n >= r.MaxRetries {
			to, extra = "blocked", dropPick
		}
		_, err = s.setStatusCause(ctx, tx, c, to, core.BlockRetryLimit, "fail", body, by, extra+resetMerge+fmt.Sprintf(", verify_failures = %d", n))
		return err
	})
}

func (s *SQL) RequestChanges(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if core.IsGoal(c) {
			return core.Errorf(core.Invalid, "an epic or story has no pull request to review")
		}
		if c.Status != "verifying" {
			return core.Errorf(core.Invalid, "only a verifying card can get requested changes")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		n := c.ReviewRounds + 1
		rounds := fmt.Sprintf(", review_rounds = %d", n)
		if n >= r.MaxReviewRounds {
			// the notice is an event of its own, so the reviewer's comment keeps its whole limit
			b, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockReviewLimit, "block", body, by, dropPick+resetMerge+rounds)
			if err != nil {
				return err
			}
			return s.logEvent(ctx, tx, c.Key, b.UpdatedAt, core.System, "block",
				fmt.Sprintf("Review round limit reached: changes requested %d of %d times (blocked.max_review_rounds); a human decides what happens next.",
					n, r.MaxReviewRounds), "", "")
		}
		_, err = s.setStatus(ctx, tx, c, "processing", "status", body, by, keepLease+resetMerge+rounds)
		return err
	})
}

func (s *SQL) PassCard(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if c.Status != "verifying" {
			return core.Errorf(core.Invalid, "only a verifying card can pass")
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		if core.IsGoal(c) {
			_, err := s.setStatus(ctx, tx, c, "merged", "pass", body, by, dropPick+", passed_at = ?2")
			return err
		}
		if err := s.touch(ctx, tx, key, by, "pass", body, "", ""); err != nil {
			return err
		}
		if c.Routine && c.Branch == nil && c.PR == nil {
			return s.reinitRoutine(ctx, tx, c, "Round passed without a branch or pull request", by)
		}
		_, err = tx.ExecContext(ctx,
			s.q("UPDATE cards SET passed_at = updated_at, merge_due_at = updated_at, merge_checks = 0, lease_at = updated_at WHERE key = ?"), key)
		return err
	})
}

func (s *SQL) BlockCard(ctx context.Context, key, text, cause string, by core.Actor) (core.Card, error) {
	cause, err := core.AgentBlockCause(cause)
	if err != nil {
		return core.Card{}, err
	}
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		body, err := core.RequireText(text, "reason", core.MaxEventText)
		if err != nil {
			return err
		}
		_, err = s.setStatusCause(ctx, tx, c, "blocked", cause, "block", body, by, dropPick)
		return err
	})
}

func (s *SQL) LinkCard(ctx context.Context, key string, branch, pr *string, by core.Actor) (core.Card, error) {
	return s.holderWrite(ctx, key, by, func(tx *sql.Tx, c core.Card, by core.Actor) error {
		if branch == nil && pr == nil {
			return core.Errorf(core.Invalid, "branch or pr is required")
		}
		b, err := core.CheckLink(branch, core.CheckBranch)
		if err != nil {
			return err
		}
		p, err := core.CheckLink(pr, core.CheckPR)
		if err != nil {
			return err
		}
		var parts []string
		if b != nil {
			parts = append(parts, linkText("Branch", b))
		} else {
			b = c.Branch
		}
		if p != nil {
			parts = append(parts, linkText("Pull request", p))
		} else {
			p = c.PR
		}
		if err := s.touch(ctx, tx, key, by, "link", strings.Join(parts, "; "), "", ""); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET branch = ?, pr = ?, lease_at = updated_at WHERE key = ?"), b, p, key)
		return err
	})
}

func (s *SQL) StackCard(ctx context.Context, key string, base *string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Type != "task" && c.Type != "bug" {
			return core.Errorf(core.Invalid, "only a task or bug can be stacked")
		}
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot stack a %s card", c.Status)
		}
		var b *string
		if base != nil && strings.TrimSpace(*base) != "" {
			k := strings.ToUpper(strings.TrimSpace(*base))
			if err := s.checkStack(ctx, tx, c, k); err != nil {
				return err
			}
			b = &k
		}
		if core.EqualPtr(b, c.StackedOn) {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		text := "Stack cleared"
		if b != nil {
			text = "Stacked on " + *b
		}
		if err := s.touch(ctx, tx, key, by, "link", text, "", ""); err != nil {
			return err
		}
		renew := leaseRenew(by)
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET stacked_on = ?"+renew+" WHERE key = ?"), b, key); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkStack rejects a base that is c itself, missing, in another repo, not a task or bug,
// closed, or stacked (through any chain) on c.
func (s *SQL) checkStack(ctx context.Context, q querier, c core.Card, base string) error {
	if base == c.Key {
		return core.Errorf(core.Invalid, "a card cannot be stacked on itself")
	}
	b, err := s.mustFind(ctx, q, base)
	if err != nil {
		return err
	}
	if b.Repo != c.Repo {
		return core.Errorf(core.CrossRepo, "base must be in the same repository")
	}
	if b.Type != "task" && b.Type != "bug" {
		return core.Errorf(core.Invalid, "base %s is not a task or bug", base)
	}
	if b.Status == "closed" {
		return core.Errorf(core.Invalid, "base %s is closed", base)
	}
	if b.Routine {
		return core.Errorf(core.Invalid, "base %s is a routine task, which never stays merged", base)
	}
	for seen := map[string]bool{b.Key: true}; b.StackedOn != nil; seen[b.Key] = true {
		if *b.StackedOn == c.Key || seen[*b.StackedOn] {
			return core.Errorf(core.Invalid, "stacking on %s would create a cycle", base)
		}
		if b, err = s.mustFind(ctx, q, *b.StackedOn); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQL) DependCard(ctx context.Context, key string, deps []string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, held, err := s.actorWritable(ctx, tx, key, by)
		if err != nil {
			return err
		}
		by = held
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot change the dependencies of a %s card", c.Status)
		}
		d, err := s.checkDeps(ctx, tx, c, deps)
		if err != nil {
			return err
		}
		if slices.Equal(d, c.DependsOn) {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		if err := s.touch(ctx, tx, key, by, "link", dependsText(d), "", ""); err != nil {
			return err
		}
		renew := leaseRenew(by)
		j, err := depsJSON(d)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET depends_on = ?"+renew+" WHERE key = ?"), j, key); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkDeps normalises deps (trimmed, upper-cased, blanks and repeats dropped, in order) for
// card c, which has no key yet when it is new. c must be a task or bug, and each dependency
// another task or bug of c's repository that is not closed, with no chain leading back to c.
func (s *SQL) checkDeps(ctx context.Context, q querier, c core.Card, deps []string) ([]string, error) {
	out := []string{}
	for _, d := range deps {
		k := strings.ToUpper(strings.TrimSpace(d))
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	if c.Type != "task" && c.Type != "bug" {
		return nil, core.Errorf(core.Invalid, "only a task or bug can depend on other cards")
	}
	if len(out) > core.MaxDepends {
		return nil, core.Errorf(core.Invalid, "a card may depend on at most %d cards", core.MaxDepends)
	}
	for _, k := range out {
		if k == c.Key {
			return nil, core.Errorf(core.Invalid, "a card cannot depend on itself")
		}
		d, err := s.mustFind(ctx, q, k)
		if err != nil {
			return nil, err
		}
		if d.Repo != c.Repo {
			return nil, core.Errorf(core.CrossRepo, "dependency %s must be in the same repository", k)
		}
		if d.Type != "task" && d.Type != "bug" {
			return nil, core.Errorf(core.Invalid, "dependency %s is not a task or bug", k)
		}
		if d.Status == "closed" {
			return nil, core.Errorf(core.Invalid, "dependency %s is closed", k)
		}
		if d.Routine {
			return nil, core.Errorf(core.Invalid, "dependency %s is a routine task, which never stays done", k)
		}
	}
	if c.Key == "" {
		return out, nil
	}
	seen := map[string]bool{}
	todo := slices.Clone(out)
	for len(todo) > 0 {
		k := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if k == c.Key {
			return nil, core.Errorf(core.Invalid, "depending on %s would create a cycle", strings.Join(out, ", "))
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		d, err := s.mustFind(ctx, q, k)
		if err != nil {
			return nil, err
		}
		todo = append(todo, d.DependsOn...)
	}
	return out, nil
}

// noDependents rejects turning c into an epic or story, or a routine task, while it has
// dependencies or other cards depend on it; then says what may not change.
func (s *SQL) noDependents(ctx context.Context, q querier, c core.Card, then string) error {
	if len(c.DependsOn) > 0 {
		return core.Errorf(core.Invalid, "a card with dependencies must stay a task or bug")
	}
	keys, err := s.keys(ctx, q, "repo = ? AND depends_on LIKE ?", c.Repo, `%"`+c.Key+`"%`)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return core.Errorf(core.Invalid, "%s depends on this card, so %s", strings.Join(keys, ", "), then)
	}
	return nil
}

// depsJSON is the stored form of deps: NULL when there are none.
func depsJSON(deps []string) (*string, error) {
	if len(deps) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(deps)
	if err != nil {
		return nil, err
	}
	return new(string(b)), nil
}

// dependsText is the event text of setting a card's dependencies to deps.
func dependsText(deps []string) string {
	if len(deps) == 0 {
		return "Dependencies cleared"
	}
	return "Depends on " + strings.Join(deps, ", ")
}

var shaPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// SetVerifyBase records the default-branch head at the card's move to verifying; nil clears it. No event is logged.
func (s *SQL) SetVerifyBase(ctx context.Context, key string, sha *string) error {
	if sha != nil && !shaPattern.MatchString(*sha) {
		return core.Errorf(core.Invalid, "verify base must be a 40 or 64 hex digit commit SHA")
	}
	return s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q("UPDATE cards SET verify_base = ? WHERE key = ?"), sha, key)
		return mustAffect(res, err, "card %s not found", key)
	})
}

func (s *SQL) MergeDue(ctx context.Context, repo string) ([]core.Card, []string, error) {
	var due []core.Card
	open := []string{}
	err := s.read(ctx, func(q querier) error {
		if err := s.mustRepo(ctx, q, repo); err != nil {
			return err
		}
		var err error
		due, err = s.loadCards(ctx, q,
			"repo = ? AND type IN ('task', 'bug') AND (status = 'verifying' AND passed_at IS NOT NULL AND merge_due_at <= ? OR "+
				awaitingRules+") AND NOT "+waiting,
			repo, s.stamp())
		if err != nil {
			return err
		}
		open, err = s.keys(ctx, q,
			"repo = ? AND type IN ('task', 'bug') AND status IN ('initial', 'queued', 'planning', 'processing', 'verifying')", repo)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return due, open, nil
}

// waiting matches a card stacked on a base that has not merged (nor been closed): its merge
// check waits for the base, so it is not due and counts no check.
const waiting = "EXISTS (SELECT 1 FROM cards b WHERE b.key = cards.stacked_on AND b.status NOT IN ('merged', 'closed'))"

// awaitingRules matches a card blocked while its rules change waits on a human's review: the
// merge check scans it on every check, counting none, and merges it once its trailer lands.
const awaitingRules = "status = 'blocked' AND block_cause = '" + core.BlockRulesChange + "'"

func (s *SQL) MergeReport(ctx context.Context, repo string, landed, checked []string, by core.Actor) (core.MergeResult, error) {
	scan := core.MergeScan{Checked: checked}
	for _, k := range landed {
		scan.Landed = append(scan.Landed, core.Landing{Key: k})
	}
	return s.mergeReport(ctx, repo, scan, false, by)
}

func (s *SQL) MergeCheck(ctx context.Context, repo string, scan core.MergeScan, by core.Actor) (core.MergeResult, error) {
	return s.mergeReport(ctx, repo, scan, true, by)
}

// mergeReport merges scan's landed cards and counts a check for its other checked cards. With
// strict a landed card must be passed, verifying and still have the verify base it was scanned from.
func (s *SQL) mergeReport(ctx context.Context, repo string, scan core.MergeScan, strict bool, by core.Actor) (core.MergeResult, error) {
	by, err := core.WorkerActor(by)
	if err != nil {
		return core.MergeResult{}, err
	}
	res := core.MergeResult{Merged: []string{}, Counted: []string{}, Blocked: []string{}, Skipped: []string{}, Restarted: []string{}}
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		r, err := s.rules(ctx, tx, repo)
		if err != nil {
			return err
		}
		// load returns the repo's task or bug with key, or ok false when there is none.
		load := func(key string) (core.Card, bool, error) {
			c, err := s.writable(ctx, tx, key)
			if core.CodeOf(err) == core.NotFound {
				return c, false, nil
			}
			if err != nil {
				return c, false, err
			}
			return c, c.Repo == repo && (c.Type == "task" || c.Type == "bug"), nil
		}
		landed := make([]string, len(scan.Landed))
		for i, l := range scan.Landed {
			key := l.Key
			landed[i] = key
			c, ok, err := load(key)
			if err != nil {
				return err
			}
			if ok {
				ok = core.Mergeable(c, strict) && (!strict || core.EqualPtr(c.VerifyBase, l.Base))
			}
			if !ok {
				res.Skipped = append(res.Skipped, key)
				continue
			}
			merged, err := s.setStatus(ctx, tx, c, "merged", "merge", "Landed on "+r.DefaultBranch, by, dropPick)
			if err != nil {
				return err
			}
			if c.Routine {
				if err := s.reinitRoutine(ctx, tx, merged, "Round landed on "+r.DefaultBranch, by); err != nil {
					return err
				}
			}
			res.Merged = append(res.Merged, key)
			restarted, err := s.restartStacked(ctx, tx, key, fmt.Sprintf("Base %s merged; merge checks start over", key), by)
			if err != nil {
				return err
			}
			res.Restarted = append(res.Restarted, restarted...)
		}
		for _, key := range scan.Checked {
			if slices.Contains(landed, key) {
				continue
			}
			c, ok, err := load(key)
			if err != nil {
				return err
			}
			now := s.now().UTC()
			at := now.Format(core.TimeLayout)
			if ok {
				ok = c.Status == "verifying" && c.PassedAt != nil && c.MergeDueAt != nil && *c.MergeDueAt <= at &&
					!slices.Contains(res.Restarted, key)
			}
			if ok && c.StackedOn != nil {
				wait, err := s.keys(ctx, tx, "key = ? AND "+waiting, key)
				if err != nil {
					return err
				}
				ok = len(wait) == 0
			}
			if !ok {
				res.Skipped = append(res.Skipped, key)
				continue
			}
			note := ""
			if scan.Notes[key] != "" {
				note = "; " + scan.Notes[key]
			}
			n := c.MergeChecks + 1
			if n >= r.MergeLimit {
				text := fmt.Sprintf("Not landed after %d merge checks", n) + note
				if _, err := s.setStatusCause(ctx, tx, c, "blocked", core.BlockMergeLimit, "block", text, by, dropPick+fmt.Sprintf(", merge_checks = %d", n)); err != nil {
					return err
				}
				res.Blocked = append(res.Blocked, key)
				continue
			}
			next := now.Add(time.Duration(r.MergeInterval) * time.Minute).Format(core.TimeLayout)
			if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ?, merge_checks = ?, merge_due_at = ? WHERE key = ?"), at, n, next, key); err != nil {
				return err
			}
			if err := s.logEvent(ctx, tx, key, at, by, "merge", fmt.Sprintf("Not landed (check %d of %d)", n, r.MergeLimit)+note, "", ""); err != nil {
				return err
			}
			res.Counted = append(res.Counted, key)
		}
		return nil
	})
	if err != nil {
		return core.MergeResult{}, err
	}
	return res, nil
}

// touch logs one event and sets the card's updated_at to its time.
func (s *SQL) touch(ctx context.Context, tx *sql.Tx, key string, by core.Actor, kind, text, from, to string) error {
	at := s.stamp()
	if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET updated_at = ? WHERE key = ?"), at, key); err != nil {
		return err
	}
	return s.logEvent(ctx, tx, key, at, by, kind, text, from, to)
}

func (s *SQL) logEvent(ctx context.Context, tx *sql.Tx, key, at string, by core.Actor, kind, text, from, to string) error {
	_, err := tx.ExecContext(ctx,
		s.q("INSERT INTO activity (card, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"),
		key, at, by.Kind, by.Name, cmp.Or(by.Member, store.TokenMember(ctx)), kind, text, nullable(from), nullable(to))
	if err != nil {
		return err
	}
	if kind == "queue" {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET queue_at = ?, queue_actor_kind = ?, queue_actor_name = ? WHERE key = ?"),
			at, by.Kind, by.Name, key); err != nil {
			return err
		}
	}
	if to == "blocked" {
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET block_at = ?, block_actor_kind = ?, block_actor_name = ?, block_text = ? WHERE key = ?"),
			at, by.Kind, by.Name, text, key)
	}
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *SQL) rankedKeys(ctx context.Context, q querier, repo string) ([]string, error) {
	return s.keys(ctx, q, "repo = ?", repo)
}

func (s *SQL) renumber(ctx context.Context, tx *sql.Tx, order []string) error {
	for i, k := range order {
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET rank = ? WHERE key = ? AND rank <> ?"), i, k, i); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQL) mustFind(ctx context.Context, q querier, key string) (core.Card, error) {
	cards, err := s.loadCards(ctx, q, "key = ?", key)
	if err != nil {
		return core.Card{}, err
	}
	if len(cards) == 0 {
		return core.Card{}, core.Errorf(core.NotFound, "card %s not found", key)
	}
	return cards[0], nil
}

// fullCard is mustFind with the card's activity, for a method that returns one card.
func (s *SQL) fullCard(ctx context.Context, q querier, key string) (core.Card, error) {
	c, err := s.mustFind(ctx, q, key)
	if err != nil {
		return core.Card{}, err
	}
	c.Activity, err = s.exportActivity(ctx, q, key)
	return c, err
}

func (s *SQL) ranked(ctx context.Context, q querier, repo string) ([]core.Card, error) {
	return s.loadCards(ctx, q, "repo = ?", repo)
}

// loadCards returns the cards matching where in rank order, each with an epic's or story's
// derived status and without its activity (see fullCard).
func (s *SQL) loadCards(ctx context.Context, q querier, where string, args ...any) ([]core.Card, error) {
	where = "(" + where + ")" + hashScope(ctx, "repo")
	cards, err := s.scanCards(ctx, q, "SELECT "+cardCols+", (SELECT p.type FROM cards AS p WHERE p.key = cards.parent) FROM cards WHERE "+where+" ORDER BY rank, id", args...)
	if err != nil {
		return nil, err
	}
	statuses := map[string]map[string]string{}
	derived := map[string]map[string]bool{}
	for i := range cards {
		c := &cards[i]
		if (c.Type != "epic" && c.Type != "story") || c.Status == "closed" {
			continue
		}
		m, ok := statuses[c.Repo]
		if !ok {
			if m, derived[c.Repo], err = s.effective(ctx, q, c.Repo); err != nil {
				return nil, err
			}
			statuses[c.Repo] = m
		}
		c.Status, c.Derived = m[c.Key], derived[c.Repo][c.Key]
	}
	for i := range cards {
		if cards[i].Status != "blocked" {
			cards[i].BlockCause, cards[i].LastBlock = nil, nil
		}
	}
	return cards, nil
}

func (s *SQL) scanCards(ctx context.Context, q querier, query string, args ...any) ([]core.Card, error) {
	rows, err := q.QueryContext(ctx, s.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	cards := []core.Card{}
	var leases []sql.NullString
	for rows.Next() {
		var c core.Card
		var ac string
		var pickAt, pickAgent, leaseAt, issueURL sql.NullString
		var pickModel *string
		var issueNumber sql.NullInt64
		var syncError, syncAt sql.NullString
		var syncAttempts int
		var deps, parentType sql.NullString
		var queueAt, queueKind, queueName, blockAt, blockKind, blockName, blockText sql.NullString
		if err := rows.Scan(&c.Key, &c.Repo, &c.ID, &c.Type, &c.Status, &c.Subject, &c.Summary, &ac,
			&c.Parent, &c.Rank, &pickAt, &pickAgent, &c.Branch, &c.PR, &c.CreatedAt, &c.UpdatedAt,
			&leaseAt, &c.PassedAt, &c.VerifyFailures, &c.ReviewRounds, &c.MergeChecks, &c.MergeDueAt, &c.VerifyBase, &c.Agent, &c.Model,
			&issueNumber, &issueURL, &syncError, &syncAttempts, &syncAt, &c.StackedOn, &deps, &c.BlockCause, &pickModel, &c.Routine, &c.Round,
			&queueAt, &queueKind, &queueName, &blockAt, &blockKind, &blockName, &blockText, &parentType); err != nil {
			return nil, err
		}
		if parentType.Valid {
			c.HierarchyViolation = nullable(core.Placement(c.Type, &parentType.String))
		}
		c.ShortKey = core.ShortKey(c.ID)
		c.DependsOn, c.WaitingOn, c.ClosedDeps = []string{}, []string{}, []string{}
		if deps.Valid {
			if err := json.Unmarshal([]byte(deps.String), &c.DependsOn); err != nil {
				return nil, fmt.Errorf("card %s depends_on: %w", c.Key, err)
			}
		}
		if issueNumber.Valid {
			c.Issue = &core.Issue{Number: int(issueNumber.Int64), URL: issueURL.String}
			if syncError.Valid {
				c.Issue.Sync = &core.SyncState{Error: syncError.String, Attempts: syncAttempts, NextAt: syncAt.String}
			}
		}
		if err := json.Unmarshal([]byte(ac), &c.AC); err != nil {
			return nil, fmt.Errorf("card %s ac: %w", c.Key, err)
		}
		if c.AC == nil {
			c.AC = []string{}
		}
		if pickAt.Valid {
			c.Pick = &core.Pick{At: pickAt.String, Agent: pickAgent.String, Model: pickModel}
		}
		if queueAt.Valid {
			c.LastQueue = &core.EventRef{At: queueAt.String, Actor: core.Actor{Kind: queueKind.String, Name: queueName.String}}
		}
		if blockAt.Valid {
			c.LastBlock = &core.EventRef{At: blockAt.String, Actor: core.Actor{Kind: blockKind.String, Name: blockName.String}, Text: blockText.String}
		}
		cards = append(cards, c)
		leases = append(leases, leaseAt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.waiting(ctx, q, cards); err != nil {
		return nil, err
	}
	return cards, s.expire(ctx, q, cards, leases)
}

// waiting sets the WaitingOn of each initial or queued card, its dependencies that have
// neither merged nor passed (verifying with passedAt), and its ClosedDeps, those closed. A
// dependency closed after it passed or merged (a pass event, or an event moving it to merged) is
// done.
func (s *SQL) waiting(ctx context.Context, q querier, cards []core.Card) error {
	var want []any
	seen := map[string]bool{}
	for _, c := range cards {
		if c.Status != "initial" && c.Status != "queued" {
			continue
		}
		for _, d := range c.DependsOn {
			if !seen[d] {
				seen[d] = true
				want = append(want, d)
			}
		}
	}
	if len(want) == 0 {
		return nil
	}
	rows, err := q.QueryContext(ctx, s.q("SELECT key, status, passed_at IS NOT NULL, "+
		"EXISTS (SELECT 1 FROM activity a WHERE a.card = cards.key AND (a.kind = 'pass' OR a.to_status = 'merged')) FROM cards WHERE key IN (?"+strings.Repeat(", ?", len(want)-1)+")"), want...)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	done, closed := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var k, status string
		var passed, wasDone bool
		if err := rows.Scan(&k, &status, &passed, &wasDone); err != nil {
			return err
		}
		done[k] = status == "merged" || status == "verifying" && passed || status == "closed" && wasDone
		closed[k] = status == "closed" && !wasDone
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range cards {
		c := &cards[i]
		if c.Status != "initial" && c.Status != "queued" {
			continue
		}
		for _, d := range c.DependsOn {
			if !done[d] {
				c.WaitingOn = append(c.WaitingOn, d)
			}
			if closed[d] {
				c.ClosedDeps = append(c.ClosedDeps, d)
			}
		}
	}
	return nil
}

// expire sets each pick's lease end from its repo's handle time and drops the
// picks whose lease has run out.
func (s *SQL) expire(ctx context.Context, q querier, cards []core.Card, leases []sql.NullString) error {
	now := s.now().UTC()
	handle := map[string]time.Duration{}
	for i := range cards {
		c := &cards[i]
		if c.Pick == nil {
			continue
		}
		d, ok := handle[c.Repo]
		if !ok {
			r, err := s.rules(ctx, q, c.Repo)
			if err != nil {
				return err
			}
			d = time.Duration(r.HandleTime) * time.Minute
			handle[c.Repo] = d
		}
		lease, err := time.Parse(core.TimeLayout, leases[i].String)
		if err != nil || !now.Before(lease.Add(d)) {
			c.Pick = nil
			continue
		}
		c.Pick.LeaseUntil = lease.Add(d).Format(core.TimeLayout)
	}
	return nil
}
