// The run reports agents file on a repository.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/cmj0121/cardout/internal/core"
)

// foundRepo answers NotFound unless the repository hash exists.
func (s *SQL) foundRepo(ctx context.Context, q querier, hash string) error {
	ok, err := s.repoExists(ctx, q, hash)
	if err == nil && !ok {
		err = core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return err
}

func (s *SQL) CreateRunReport(ctx context.Context, in core.NewRunReport, by core.Actor) (core.RunReport, error) {
	by, err := core.AgentActor(by)
	if err != nil {
		return core.RunReport{}, err
	}
	in, err = core.CheckRunReport(in, by.Name)
	if err != nil {
		return core.RunReport{}, err
	}
	cards, err := json.Marshal(in.Cards)
	if err != nil {
		return core.RunReport{}, err
	}
	out := core.RunReport{Repo: in.Repo, Agent: by.Name, Run: in.Run, Reason: in.Reason, Text: in.Text, Cards: in.Cards, At: s.stamp()}
	err = s.write(ctx, in.Repo, func(tx *sql.Tx) error {
		if err := s.foundRepo(ctx, tx, in.Repo); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, s.q(`INSERT INTO run_reports (repo, agent, run, reason, text, cards, at)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`),
			out.Repo, out.Agent, out.Run, out.Reason, out.Text, string(cards), out.At).Scan(&out.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q(`DELETE FROM run_reports WHERE repo = ? AND id NOT IN
			(SELECT id FROM run_reports WHERE repo = ? ORDER BY id DESC LIMIT ?)`), in.Repo, in.Repo, core.MaxRunReports)
		return err
	})
	return out, err
}

func (s *SQL) ListRunReports(ctx context.Context, repo string, limit int) ([]core.RunReport, error) {
	if limit < 1 || limit > core.MaxRunReports {
		return nil, core.Errorf(core.Invalid, "limit must be 1..%d", core.MaxRunReports)
	}
	out := []core.RunReport{}
	err := s.read(ctx, func(q querier) error {
		out = out[:0]
		if err := s.foundRepo(ctx, q, repo); err != nil {
			return err
		}
		rows, err := q.QueryContext(ctx, s.q(`SELECT id, repo, agent, run, reason, text, cards, at FROM run_reports
			WHERE repo = ? ORDER BY id DESC LIMIT ?`), repo, limit)
		if err != nil {
			return err
		}
		defer closeQuietly(rows)
		for rows.Next() {
			var r core.RunReport
			var cards string
			if err := rows.Scan(&r.ID, &r.Repo, &r.Agent, &r.Run, &r.Reason, &r.Text, &cards, &r.At); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(cards), &r.Cards); err != nil {
				return err
			}
			if r.Cards == nil {
				r.Cards = []core.RunCard{}
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
