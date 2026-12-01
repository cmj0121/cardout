package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
)

var runKeyPattern = regexp.MustCompile(`^CO-([0-9A-F]{8})-[1-9][0-9]*$`)

// checkRunReport trims and checks a run report filed by the agent named agent.
func checkRunReport(in NewRunReport, agent string) (NewRunReport, error) {
	out := NewRunReport{Repo: in.Repo, Cards: make([]RunCard, 0, len(in.Cards))}
	var err error
	run := in.Run
	if strings.TrimSpace(run) == "" {
		run = agent
	}
	if out.Run, err = requireText(run, "run", MaxRunName); err != nil {
		return out, err
	}
	if out.Reason, err = requireText(in.Reason, "reason", MaxRunReason); err != nil {
		return out, err
	}
	out.Text = strings.TrimSpace(in.Text)
	if err := maxRunes(out.Text, "text", MaxRunText); err != nil {
		return out, err
	}
	if len(in.Cards) > MaxRunCards {
		return out, fail(Invalid, "a run report holds at most %d cards", MaxRunCards)
	}
	for _, c := range in.Cards {
		key := strings.TrimSpace(c.Key)
		m := runKeyPattern.FindStringSubmatch(key)
		if m == nil || m[1] != in.Repo {
			return out, fail(Invalid, "card key %q is not a card of repository %s", key, in.Repo)
		}
		outcome, err := requireText(c.Outcome, "outcome of "+key, MaxRunOutcome)
		if err != nil {
			return out, err
		}
		reason := strings.TrimSpace(c.Reason)
		if err := maxRunes(reason, "reason of "+key, MaxRunReason); err != nil {
			return out, err
		}
		out.Cards = append(out.Cards, RunCard{Key: key, Outcome: outcome, Reason: reason})
	}
	return out, nil
}

// foundRepo answers NotFound unless the repository hash exists.
func (s *SQL) foundRepo(ctx context.Context, q querier, hash string) error {
	ok, err := s.repoExists(ctx, q, hash)
	if err == nil && !ok {
		err = fail(NotFound, "repository %s not found", hash)
	}
	return err
}

func (s *SQL) CreateRunReport(ctx context.Context, in NewRunReport, by Actor) (RunReport, error) {
	by, err := agentActor(by)
	if err != nil {
		return RunReport{}, err
	}
	in, err = checkRunReport(in, by.Name)
	if err != nil {
		return RunReport{}, err
	}
	cards, err := json.Marshal(in.Cards)
	if err != nil {
		return RunReport{}, err
	}
	out := RunReport{Repo: in.Repo, Agent: by.Name, Run: in.Run, Reason: in.Reason, Text: in.Text, Cards: in.Cards, At: s.stamp()}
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
			(SELECT id FROM run_reports WHERE repo = ? ORDER BY id DESC LIMIT ?)`), in.Repo, in.Repo, MaxRunReports)
		return err
	})
	return out, err
}

func (s *SQL) ListRunReports(ctx context.Context, repo string, limit int) ([]RunReport, error) {
	if limit < 1 || limit > MaxRunReports {
		return nil, fail(Invalid, "limit must be 1..%d", MaxRunReports)
	}
	out := []RunReport{}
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
			var r RunReport
			var cards string
			if err := rows.Scan(&r.ID, &r.Repo, &r.Agent, &r.Run, &r.Reason, &r.Text, &cards, &r.At); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(cards), &r.Cards); err != nil {
				return err
			}
			if r.Cards == nil {
				r.Cards = []RunCard{}
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
