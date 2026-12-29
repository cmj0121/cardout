// Filing cards from GitHub issues and keeping the issue sync's cursor.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) ImportIssues(ctx context.Context, repo string, issues []core.NewIssue, by core.Actor) (core.IssueImport, error) {
	out := core.IssueImport{Imported: []core.Card{}}
	if by.Kind != "human" {
		return out, core.Errorf(core.Forbidden, "only a signed-in person can import issues")
	}
	if len(issues) > core.MaxIssues {
		return out, core.Errorf(core.Invalid, "at most %d issues can be imported at once", core.MaxIssues)
	}
	issues = slices.Clone(issues)
	for i := range issues {
		issue, err := core.CheckIssue(issues[i].Issue)
		if err != nil {
			return out, err
		}
		issues[i].Issue = issue
		if err := core.ValidateFields(issues[i].Type, issues[i].Subject, issues[i].Summary, nil); err != nil {
			return out, err
		}
	}
	err := s.write(ctx, repo, func(tx *sql.Tx) error {
		out = core.IssueImport{Imported: []core.Card{}}
		if err := s.approved(ctx, tx, repo); err != nil {
			return err
		}
		linked, err := s.linkedIssues(ctx, tx, repo)
		if err != nil {
			return err
		}
		rank, err := s.endRank(ctx, tx, repo, false)
		if err != nil {
			return err
		}
		var keys []string
		for _, in := range issues {
			if linked[in.Number] {
				out.Skipped++
				continue
			}
			linked[in.Number] = true
			waiting, found, err := s.linkMarked(ctx, tx, repo, in)
			if err != nil {
				return err
			}
			if found {
				out.Skipped++
				if waiting != "" {
					out.Linked = append(out.Linked, waiting)
				}
				continue
			}
			issue := in.Issue
			key, err := s.insertRow(ctx, tx, core.NewCard{Repo: repo, Type: in.Type, Subject: in.Subject,
				Summary: strings.TrimSpace(in.Summary), Issue: &issue}, rank, by)
			if err != nil {
				return err
			}
			rank += rankGap
			keys = append(keys, key)
		}
		if len(keys) == 0 {
			return nil
		}
		if err := s.cardQuota(ctx, tx, repo, 0); err != nil {
			return err
		}
		added := make(map[string]bool, len(keys))
		for _, k := range keys {
			added[k] = true
		}
		cards, err := s.loadCards(ctx, tx, "repo = ? AND issue_number IS NOT NULL", repo)
		if err != nil {
			return err
		}
		for _, c := range cards {
			if added[c.Key] {
				out.Imported = append(out.Imported, c)
			}
		}
		return nil
	})
	return out, err
}

// linkMarked reports whether in's marker names a card of repo by key and nonce, and returns the key
// of that card when it was waiting for its issue and is now linked to in. A waiting card has no
// issue but one its last create may have made: an older one only carries a copy of the marker.
func (s *SQL) linkMarked(ctx context.Context, tx *sql.Tx, repo string, in core.NewIssue) (linked string, found bool, err error) {
	if in.MarkerKey == "" || in.MarkerNonce == "" {
		return "", false, nil
	}
	var pending bool
	var at sql.NullString
	err = tx.QueryRowContext(ctx, s.q("SELECT issue_number IS NULL, issue_tried_at FROM cards WHERE key = ? AND repo = ? AND issue_nonce = ?"),
		in.MarkerKey, repo, in.MarkerNonce).Scan(&pending, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil || !pending {
		return "", err == nil, err
	}
	tried, err := triedAt(in.MarkerKey, at)
	if err != nil || tried == nil || !core.IssueMayBeCreated(in.CreatedAt, *tried) {
		return "", false, err
	}
	return in.MarkerKey, true, s.linkIssue(ctx, tx, in.MarkerKey, in.Issue)
}

// triedAt is the issue_tried_at column of card key, nil when NULL.
func triedAt(key string, v sql.NullString) (*time.Time, error) {
	if !v.Valid {
		return nil, nil
	}
	t, err := time.Parse(core.TimeLayout, v.String)
	if err != nil {
		return nil, fmt.Errorf("card %s issue_tried_at: %w", key, err)
	}
	return &t, nil
}

// linkIssue links key, which has no issue yet, to issue and forgets what its create recorded.
func (s *SQL) linkIssue(ctx context.Context, tx *sql.Tx, key string, issue core.Issue) error {
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET issue_number = ?, issue_url = ?, issue_tried_at = NULL, "+noIssueFailure+
		" WHERE key = ? AND issue_number IS NULL"), issue.Number, issue.URL, key)
	return err
}

// linkedIssues returns the issue numbers some card of repo links to.
func (s *SQL) linkedIssues(ctx context.Context, q querier, repo string) (map[int]bool, error) {
	rows, err := q.QueryContext(ctx, s.q("SELECT issue_number FROM cards WHERE repo = ? AND issue_number IS NOT NULL"), repo)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	linked := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		linked[n] = true
	}
	return linked, rows.Err()
}

// The parts of the statements on a card's issue_* columns.
const (
	// issuePending holds for a card waiting for its issue.
	issuePending = "issue_nonce IS NOT NULL AND issue_number IS NULL"
	// noIssueFailure forgets a recorded failure.
	noIssueFailure = "issue_sync_error = NULL, issue_sync_attempts = 0, issue_sync_at = NULL"
	// dropIssueCreate stops a card from waiting for an issue.
	dropIssueCreate = "issue_nonce = NULL, issue_tried_at = NULL, " + noIssueFailure
)

// maxSyncError bounds a recorded sync failure, in runes.
const maxSyncError = 500

func (s *SQL) IssueSyncDue(ctx context.Context, limit int) ([]core.IssueSync, error) {
	out := []core.IssueSync{}
	err := s.read(ctx, func(q querier) error {
		out = out[:0]
		rows, err := q.QueryContext(ctx, s.q(`
			SELECT c.key, c.repo, r.workspace_id, c.issue_number, c.issue_url, c.issue_sync_seq, c.issue_sync_attempts
			FROM cards c JOIN repos r ON r.hash = c.repo LEFT JOIN repo_rules rr ON rr.repo = c.repo
			WHERE COALESCE(rr.issue_sync, 'linked') <> 'off' AND r.review = 'approved' AND c.issue_number IS NOT NULL AND (c.issue_sync_at IS NULL OR c.issue_sync_at <= ?)
				AND EXISTS (SELECT 1 FROM activity a WHERE a.card = c.key AND a.seq > c.issue_sync_seq)
			ORDER BY c.updated_at, c.key LIMIT ?`), s.stamp(), limit)
		if err != nil {
			return err
		}
		var cursors []int64
		for rows.Next() {
			var is core.IssueSync
			var cursor int64
			if err := rows.Scan(&is.Key, &is.Repo, &is.Workspace, &is.Issue.Number, &is.Issue.URL, &cursor, &is.Attempts); err != nil {
				closeQuietly(rows)
				return err
			}
			out = append(out, is)
			cursors = append(cursors, cursor)
		}
		if err := rows.Err(); err != nil {
			closeQuietly(rows)
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for i := range out {
			if out[i].Events, err = s.eventsAfter(ctx, q, out[i].Key, cursors[i]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// eventsAfter returns the events of key past seq, in order.
func (s *SQL) eventsAfter(ctx context.Context, q querier, key string, seq int64) ([]core.SyncEvent, error) {
	rows, err := q.QueryContext(ctx, s.q(
		"SELECT seq, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status FROM activity WHERE card = ? AND seq > ? ORDER BY seq"),
		key, seq)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var out []core.SyncEvent
	for rows.Next() {
		var e core.SyncEvent
		var from, to sql.NullString
		if err := rows.Scan(&e.Seq, &e.At, &e.Actor.Kind, &e.Actor.Name, &e.Actor.Member, &e.Kind, &e.Text, &from, &to); err != nil {
			return nil, err
		}
		e.From, e.To = from.String, to.String
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *SQL) IssueSynced(ctx context.Context, key string, seq int64) (bool, error) {
	var cleared bool
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		var failure sql.NullString
		err := tx.QueryRowContext(ctx, s.q("SELECT issue_sync_error FROM cards WHERE key = ?"), key).Scan(&failure)
		if errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "card %s not found", key)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET issue_sync_seq = ? WHERE key = ? AND issue_sync_seq < ?"), seq, key, seq); err != nil {
			return err
		}
		if cleared = failure.Valid; !cleared {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.q(
			"UPDATE cards SET "+noIssueFailure+" WHERE key = ?"), key)
		return err
	})
	return cleared, err
}

// syncError is msg as it is recorded on a card: trimmed, bounded and never empty.
func syncError(msg string) string {
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > maxSyncError {
		msg = string(r[:maxSyncError-1]) + "…"
	}
	if msg == "" {
		msg = "sync failed"
	}
	return msg
}

func (s *SQL) IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error {
	return s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q(
			"UPDATE cards SET issue_sync_error = ?, issue_sync_attempts = issue_sync_attempts + 1, issue_sync_at = ? WHERE key = ?"),
			syncError(msg), next.UTC().Format(core.TimeLayout), key)
		return mustAffect(res, err, "card %s not found", key)
	})
}

// filesIssues reports whether the rules in force of repo ask for a GitHub issue for each new card.
func (s *SQL) filesIssues(ctx context.Context, tx *sql.Tx, repo string) (bool, error) {
	var mode string
	err := tx.QueryRowContext(ctx, s.q("SELECT issue_sync FROM repo_rules WHERE repo = ?"), repo).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return mode == core.IssueSyncAll, err
}

// issueWaiting selects the cards c waiting for an issue in repositories in mode all, whose rules are
// rr. It names the condition of the index cards_issue_waiting, so that no other card is read.
const issueWaiting = "rr.issue_sync = 'all' AND c.issue_nonce IS NOT NULL AND c.issue_number IS NULL"

// issueCreateDue is the statement of IssueCreateDue, scope a condition on c.repo starting with AND.
func issueCreateDue(scope string) string {
	return `
		SELECT key, repo, workspace_id, issue_nonce, issue_tried_at, issue_sync_attempts FROM (
			SELECT c.key, c.repo, r.workspace_id, c.issue_nonce, c.issue_tried_at, c.issue_sync_attempts,
				ROW_NUMBER() OVER (PARTITION BY c.repo ORDER BY c.id) AS place
			FROM cards c JOIN repos r ON r.hash = c.repo JOIN repo_rules rr ON rr.repo = c.repo
			WHERE ` + issueWaiting + ` AND r.review = 'approved'
				AND (c.issue_sync_at IS NULL OR c.issue_sync_at <= ?)` + scope + `
		) AS due WHERE place <= ? ORDER BY place, repo LIMIT ?`
}

func (s *SQL) IssueCreateDue(ctx context.Context, repo string, perRepo, limit int) ([]core.IssueCreate, error) {
	out := []core.IssueCreate{}
	scope, args := hashScope(ctx, "c.repo"), []any{s.stamp()}
	if repo != "" {
		scope += " AND c.repo = ?"
		args = append(args, repo)
	}
	args = append(args, perRepo, limit)
	err := s.read(ctx, func(q querier) error {
		out = out[:0]
		rows, err := q.QueryContext(ctx, s.q(issueCreateDue(scope)), args...)
		if err != nil {
			return err
		}
		defer closeQuietly(rows)
		for rows.Next() {
			var c core.IssueCreate
			var tried sql.NullString
			if err := rows.Scan(&c.Key, &c.Repo, &c.Workspace, &c.Nonce, &tried, &c.Attempts); err != nil {
				return err
			}
			if c.TriedAt, err = triedAt(c.Key, tried); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

// issuesWaiting is the statement of IssuesWaiting for every workspace.
const issuesWaiting = "SELECT COUNT(*) FROM cards c JOIN repo_rules rr ON rr.repo = c.repo WHERE " + issueWaiting

func (s *SQL) IssuesWaiting(ctx context.Context) (int, error) {
	var n int
	err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, issuesWaiting+hashScope(ctx, "c.repo")).Scan(&n)
	})
	return n, err
}

func (s *SQL) IssueCreating(ctx context.Context, key string) (bool, error) {
	var ok bool
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q("UPDATE cards SET issue_tried_at = ? WHERE key = ? AND "+issuePending+`
			AND EXISTS (SELECT 1 FROM repos r JOIN repo_rules rr ON rr.repo = r.hash
				WHERE r.hash = cards.repo AND r.review = 'approved' AND rr.issue_sync = 'all')`), s.stamp(), key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		ok = n > 0
		return err
	})
	return ok && err == nil, err
}

func (s *SQL) IssueCreated(ctx context.Context, key string, issue core.Issue) error {
	issue, err := core.CheckIssue(issue)
	if err != nil {
		return err
	}
	var holder string
	err = s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		var repo string
		var number sql.NullInt64
		err := tx.QueryRowContext(ctx, s.q("SELECT repo, issue_number FROM cards WHERE key = ?"), key).Scan(&repo, &number)
		if errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "card %s not found", key)
		}
		if err != nil || number.Valid {
			return err
		}
		err = tx.QueryRowContext(ctx, s.q("SELECT key FROM cards WHERE repo = ? AND issue_number = ?"), repo, issue.Number).Scan(&holder)
		if errors.Is(err, sql.ErrNoRows) {
			return s.linkIssue(ctx, tx, key, issue)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET "+dropIssueCreate+" WHERE key = ?"), key)
		return err
	})
	if err == nil && holder != "" {
		// answered only now, so that the card's change above commits
		return core.Errorf(core.Conflict, "GitHub issue #%d is already linked to %s", issue.Number, holder)
	}
	return err
}

func (s *SQL) IssueCreateFailed(ctx context.Context, key, msg string, next time.Time, maybe bool) error {
	set := "issue_sync_error = ?, issue_sync_attempts = issue_sync_attempts + 1, issue_sync_at = ?"
	if !maybe {
		set += ", issue_tried_at = NULL"
	}
	return s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		var pending bool
		err := tx.QueryRowContext(ctx, s.q("SELECT "+issuePending+" FROM cards WHERE key = ?"), key).Scan(&pending)
		if errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "card %s not found", key)
		}
		if err != nil || !pending {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET "+set+" WHERE key = ?"), syncError(msg), next.UTC().Format(core.TimeLayout), key)
		return err
	})
}

func (s *SQL) IssueCreateHold(ctx context.Context, repo string, until time.Time, refused string) (int, error) {
	at := until.UTC().Format(core.TimeLayout)
	var held int64
	err := s.write(ctx, repo, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q("UPDATE cards SET issue_sync_at = ? WHERE repo = ? AND "+issuePending+
			" AND (issue_sync_at IS NULL OR issue_sync_at < ?)"), at, repo, at)
		if err != nil {
			return err
		}
		if held, err = res.RowsAffected(); err != nil || refused == "" {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET issue_tried_at = NULL WHERE key = ? AND repo = ? AND "+issuePending), refused, repo)
		return err
	})
	if err != nil {
		return 0, err
	}
	return int(held), nil
}
