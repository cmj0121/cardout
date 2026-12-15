// The per-repository overview of card counts and blocked cards.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

// overviewCountsSQL counts each repo's tasks and bugs per OverviewStatuses status in one pass,
// one column per status in that order.
var overviewCountsSQL = func() string {
	cols := make([]string, len(core.OverviewStatuses))
	for i, st := range core.OverviewStatuses {
		cols[i] = fmt.Sprintf("COALESCE(SUM(CASE WHEN c.status = '%s' THEN 1 ELSE 0 END), 0)", st)
	}
	return `SELECT r.hash, r.name,
	` + strings.Join(cols, ",\n\t") + `
	FROM repos r LEFT JOIN cards c ON c.repo = r.hash AND c.type IN ('task', 'bug')
	WHERE TRUE%s
	GROUP BY r.hash, r.name`
}()

// overviewBlockedSQL lists every blocked task and bug with its last move to blocked.
const overviewBlockedSQL = `SELECT c.repo, c.key, c.subject, a.text, a.at
	FROM cards c LEFT JOIN activity a ON a.seq =
		(SELECT MAX(b.seq) FROM activity b WHERE b.card = c.key AND b.to_status = 'blocked')
	WHERE c.status = 'blocked' AND c.type IN ('task', 'bug')%s
	ORDER BY c.repo, c.rank`

func (s *SQL) Overview(ctx context.Context) ([]core.RepoOverview, error) {
	var out []core.RepoOverview
	err := s.read(ctx, func(q querier) error {
		out = []core.RepoOverview{}
		rows, err := q.QueryContext(ctx, s.q(fmt.Sprintf(overviewCountsSQL, repoScope(ctx, "r."))+" ORDER BY r.name"+s.d.collate()+", r.hash"))
		if err != nil {
			return err
		}
		defer closeQuietly(rows)
		at := map[string]int{}
		for rows.Next() {
			o := core.RepoOverview{Counts: make(map[string]int, len(core.OverviewStatuses)), Blocked: []core.BlockedSummary{}}
			n := make([]int, len(core.OverviewStatuses))
			dest := []any{&o.Hash, &o.Name}
			for i := range n {
				dest = append(dest, &n[i])
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			for i, st := range core.OverviewStatuses {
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
			var b core.BlockedSummary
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
