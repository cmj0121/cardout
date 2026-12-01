package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

// MaxIssues bounds one ImportIssues call.
const MaxIssues = 5000

// checkIssue rejects an issue whose number is not positive or whose URL is not an https URL with a host.
func checkIssue(i Issue) (Issue, error) {
	if i.Number <= 0 {
		return i, fail(Invalid, "issue number must be positive")
	}
	u, err := requireText(i.URL, "issue url", MaxPR)
	if err != nil {
		return i, err
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return i, fail(Invalid, "issue url must be an https URL")
	}
	return Issue{Number: i.Number, URL: u}, nil
}

func (s *SQL) ImportIssues(ctx context.Context, repo string, issues []NewIssue, by Actor) (IssueImport, error) {
	out := IssueImport{Imported: []Card{}}
	if by.Kind != "human" {
		return out, fail(Forbidden, "only a signed-in person can import issues")
	}
	if len(issues) > MaxIssues {
		return out, fail(Invalid, "at most %d issues can be imported at once", MaxIssues)
	}
	issues = slices.Clone(issues)
	for i := range issues {
		issue, err := checkIssue(issues[i].Issue)
		if err != nil {
			return out, err
		}
		issues[i].Issue = issue
		if err := validateFields(issues[i].Type, issues[i].Subject, issues[i].Summary, nil); err != nil {
			return out, err
		}
	}
	err := s.write(ctx, repo, func(tx *sql.Tx) error {
		out = IssueImport{Imported: []Card{}}
		if err := s.mustRepo(ctx, tx, repo); err != nil {
			return err
		}
		linked, err := s.linkedIssues(ctx, tx, repo)
		if err != nil {
			return err
		}
		order, err := s.rankedKeys(ctx, tx, repo)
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
			issue := in.Issue
			key, err := s.insertRow(ctx, tx, NewCard{Repo: repo, Type: in.Type, Subject: in.Subject,
				Summary: strings.TrimSpace(in.Summary), Issue: &issue}, by)
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		if len(keys) == 0 {
			return nil
		}
		if err := s.cardQuota(ctx, tx, repo, 0); err != nil {
			return err
		}
		if err := s.renumber(ctx, tx, append(order, keys...)); err != nil {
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

// maxSyncError bounds a recorded sync failure, in runes.
const maxSyncError = 500

func (s *SQL) IssueSyncDue(ctx context.Context, limit int) ([]IssueSync, error) {
	out := []IssueSync{}
	err := s.read(ctx, func(q querier) error {
		out = out[:0]
		rows, err := q.QueryContext(ctx, s.q(`
			SELECT c.key, c.repo, r.workspace_id, c.issue_number, c.issue_url, c.issue_sync_seq, c.issue_sync_attempts
			FROM cards c JOIN repos r ON r.hash = c.repo
			WHERE c.issue_number IS NOT NULL AND (c.issue_sync_at IS NULL OR c.issue_sync_at <= ?)
				AND EXISTS (SELECT 1 FROM activity a WHERE a.card = c.key AND a.seq > c.issue_sync_seq)
			ORDER BY c.updated_at, c.key LIMIT ?`), s.stamp(), limit)
		if err != nil {
			return err
		}
		var cursors []int64
		for rows.Next() {
			var is IssueSync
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
func (s *SQL) eventsAfter(ctx context.Context, q querier, key string, seq int64) ([]SyncEvent, error) {
	rows, err := q.QueryContext(ctx, s.q(
		"SELECT seq, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status FROM activity WHERE card = ? AND seq > ? ORDER BY seq"),
		key, seq)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var out []SyncEvent
	for rows.Next() {
		var e SyncEvent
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
			return fail(NotFound, "card %s not found", key)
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
			"UPDATE cards SET issue_sync_error = NULL, issue_sync_attempts = 0, issue_sync_at = NULL WHERE key = ?"), key)
		return err
	})
	return cleared, err
}

func (s *SQL) IssueSyncFailed(ctx context.Context, key, msg string, next time.Time) error {
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > maxSyncError {
		msg = string(r[:maxSyncError-1]) + "…"
	}
	if msg == "" {
		msg = "sync failed"
	}
	return s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.q(
			"UPDATE cards SET issue_sync_error = ?, issue_sync_attempts = issue_sync_attempts + 1, issue_sync_at = ? WHERE key = ?"),
			msg, next.UTC().Format(timeLayout), key)
		return mustAffect(res, err, "card %s not found", key)
	})
}
