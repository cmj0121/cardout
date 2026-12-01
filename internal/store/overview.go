package store

import (
	"context"
	"database/sql"
	"fmt"
)

// OverviewStatuses are the statuses RepoOverview counts, in board order.
var OverviewStatuses = []string{"queued", "planning", "processing", "verifying", "blocked"}

// RepoOverview is one repository's tasks and bugs at a glance.
type RepoOverview struct {
	Hash    string           `json:"hash"`
	Name    string           `json:"name"`
	Counts  map[string]int   `json:"counts"`  // every OverviewStatuses key, 0 when none
	Blocked []BlockedSummary `json:"blocked"` // never nil; rank order
}

// BlockedSummary is a blocked task or bug with the reason of its last move to blocked.
type BlockedSummary struct {
	Key     string  `json:"key"`
	Subject string  `json:"subject"`
	Reason  string  `json:"reason"` // "" when no move to blocked is recorded
	At      *string `json:"at"`     // null when no move to blocked is recorded
}

// overviewCountsSQL counts each repo's tasks and bugs per OverviewStatuses status in one pass.
const overviewCountsSQL = `SELECT r.hash, r.name,
	COALESCE(SUM(CASE WHEN c.status = 'queued' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN c.status = 'planning' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN c.status = 'processing' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN c.status = 'verifying' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN c.status = 'blocked' THEN 1 ELSE 0 END), 0)
	FROM repos r LEFT JOIN cards c ON c.repo = r.hash AND c.type IN ('task', 'bug')
	WHERE TRUE%s
	GROUP BY r.hash, r.name`

// overviewBlockedSQL lists every blocked task and bug with its last move to blocked.
const overviewBlockedSQL = `SELECT c.repo, c.key, c.subject, a.text, a.at
	FROM cards c LEFT JOIN activity a ON a.seq =
		(SELECT MAX(b.seq) FROM activity b WHERE b.card = c.key AND b.to_status = 'blocked')
	WHERE c.status = 'blocked' AND c.type IN ('task', 'bug')%s
	ORDER BY c.repo, c.rank`

func (s *SQL) Overview(ctx context.Context) ([]RepoOverview, error) {
	var out []RepoOverview
	err := s.read(ctx, func(q querier) error {
		out = []RepoOverview{}
		rows, err := q.QueryContext(ctx, s.q(fmt.Sprintf(overviewCountsSQL, repoScope(ctx, "r.workspace_id"))+" ORDER BY r.name"+s.d.collate()+", r.hash"))
		if err != nil {
			return err
		}
		defer closeQuietly(rows)
		at := map[string]int{}
		for rows.Next() {
			o := RepoOverview{Counts: make(map[string]int, len(OverviewStatuses)), Blocked: []BlockedSummary{}}
			n := make([]int, len(OverviewStatuses))
			if err := rows.Scan(&o.Hash, &o.Name, &n[0], &n[1], &n[2], &n[3], &n[4]); err != nil {
				return err
			}
			for i, st := range OverviewStatuses {
				o.Counts[st] = n[i]
			}
			at[o.Hash] = len(out)
			out = append(out, o)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		blocked, err := q.QueryContext(ctx, s.q(fmt.Sprintf(overviewBlockedSQL, hashScope(ctx, "c.repo"))))
		if err != nil {
			return err
		}
		defer closeQuietly(blocked)
		for blocked.Next() {
			var repo string
			var b BlockedSummary
			var reason sql.NullString
			if err := blocked.Scan(&repo, &b.Key, &b.Subject, &reason, &b.At); err != nil {
				return err
			}
			b.Reason = reason.String
			if i, ok := at[repo]; ok {
				out[i].Blocked = append(out[i].Blocked, b)
			}
		}
		return blocked.Err()
	})
	return out, err
}
