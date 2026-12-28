// The read and write transactions every query runs in, their locks and their error mapping.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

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
// only, unless ctx carries AllowReadOnly; writeAlways is the exceptions' entry point. A write under
// store.ReadOf of the repository key also fails once that was replaced or closed (see stillRead).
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
// changing plans, reviewing repositories and noting a token's use. Each caller is listed in readonly.go.
func (s *SQL) writeAlways(ctx context.Context, key string, fn func(tx *sql.Tx) error) error {
	return s.writeTx(ctx, key, false, 0, fn)
}

func (s *SQL) writeTx(ctx context.Context, key string, gate bool, workspace int64, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if s.readOnlyHook != nil {
		// forgets the moves of a transaction that did not commit, a panic in fn included
		defer s.takeMoves(tx)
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
	if err := s.stillRead(ctx, tx, key); err != nil {
		rollback(tx)
		return err
	}
	if err := fn(tx); err != nil {
		rollback(tx)
		return pgCode(err)
	}
	if err := tx.Commit(); err != nil {
		return pgCode(err)
	}
	if s.readOnlyHook != nil {
		for _, slug := range s.takeMoves(tx) {
			s.readOnlyHook(slug)
		}
	}
	return nil
}

// stillRead fails, when ctx carries store.ReadOf of repository key, unless that is still approved and
// has the URL that was read. The caller holds key's lock, which replacing or deleting it takes too.
func (s *SQL) stillRead(ctx context.Context, tx *sql.Tx, key string) error {
	read, ok := store.ReadURL(ctx, key)
	if !ok {
		return nil
	}
	return s.unchanged(ctx, tx, key, read)
}

// unchanged fails unless repository key is still approved and has the URL read: with NotFound,
// NotApproved or store.ErrReplaced.
func (s *SQL) unchanged(ctx context.Context, tx *sql.Tx, key string, read *string) error {
	var url *string
	var review string
	err := tx.QueryRowContext(ctx, s.q("SELECT url, review FROM repos WHERE hash = ?"), key).Scan(&url, &review)
	if errors.Is(err, sql.ErrNoRows) {
		// not left to the write's own lookup: an import that brings the hash back takes no lock of it,
		// so the write could find the new repository
		return core.Errorf(core.NotFound, "repository %s not found", key)
	}
	if err != nil {
		return err
	}
	if err := core.CheckReview(key, review); err != nil {
		return err
	}
	if !core.EqualPtr(url, read) {
		return store.ErrReplaced
	}
	return nil
}

// noteMove records that tx moved workspace slug into read only, for the hook to hear once tx
// commits.
func (s *SQL) noteMove(tx *sql.Tx, slug string) {
	s.movesMu.Lock()
	defer s.movesMu.Unlock()
	if s.moves == nil {
		s.moves = map[*sql.Tx][]string{}
	}
	s.moves[tx] = append(s.moves[tx], slug)
}

// takeMoves returns and forgets the moves tx recorded.
func (s *SQL) takeMoves(tx *sql.Tx) []string {
	s.movesMu.Lock()
	defer s.movesMu.Unlock()
	m := s.moves[tx]
	delete(s.moves, tx)
	return m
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
