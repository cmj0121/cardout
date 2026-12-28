// Exporting a board, or one workspace of it, to a board file.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// ExportBoard reads the whole board in one snapshot. Tokens and sessions are not read.
func (s *SQL) ExportBoard(ctx context.Context) (core.BoardFile, error) {
	var out core.BoardFile
	err := s.read(ctx, func(q querier) error {
		repos, err := s.exportRepos(ctx, q)
		if err != nil {
			return err
		}
		out = core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: s.stamp(), Repositories: repos}
		return nil
	})
	return out, err
}

// ExportWorkspace reads workspace's repositories, cards and rules in one snapshot, as
// ExportBoard does for the whole board, and records the export in workspace's audit log as the
// actor AuditAs put in ctx, with the repositories and cards it holds. A read-only workspace is
// still exported, so it can move. NotFound when ctx is scoped to another workspace.
func (s *SQL) ExportWorkspace(ctx context.Context, workspace int64) (core.BoardFile, error) {
	if scoped, ok := store.WorkspaceOf(ctx); ok && scoped != workspace {
		return core.BoardFile{}, core.Errorf(core.NotFound, "workspace not found")
	}
	ctx = store.InWorkspace(ctx, workspace)
	out, err := s.ExportBoard(ctx)
	if err != nil {
		return core.BoardFile{}, err
	}
	cards := 0
	for _, r := range out.Repositories {
		cards += len(r.Cards)
	}
	err = s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		return s.audit(ctx, tx, workspace, core.AuditWorkspaceExport, map[string]int{"repos": len(out.Repositories), "cards": cards})
	})
	if err != nil {
		return core.BoardFile{}, err
	}
	return out, nil
}

func (s *SQL) exportRepos(ctx context.Context, q querier) ([]core.BoardRepo, error) {
	rows, err := q.QueryContext(ctx, s.q(`
		SELECT hash, name, next_id, url, default_branch, read_status, last_read_error, last_read_at,
			rules_hash, cursor_sha, cursor_at, last_check_at, review,
			(SELECT rules FROM repo_rules rr WHERE rr.repo = repos.hash),
			(SELECT synced_at FROM repo_rules rr WHERE rr.repo = repos.hash),
			(SELECT synced_by FROM repo_rules rr WHERE rr.repo = repos.hash),
			(SELECT source FROM repo_rules rr WHERE rr.repo = repos.hash),
			(SELECT slug FROM workspaces w WHERE w.id = repos.workspace_id AND w.id <> ?)
		FROM repos WHERE TRUE`+repoScope(ctx, "")+` ORDER BY hash`), core.DefaultWorkspace)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.BoardRepo{}
	for rows.Next() {
		var r core.BoardRepo
		var url, branch, readErr, readAt, rulesHash, cursorSHA, cursorAt, checkAt, rules, syncedAt, syncedBy, source, workspace sql.NullString
		if err := rows.Scan(&r.Hash, &r.Name, &r.NextID, &url, &branch, &r.ReadStatus, &readErr, &readAt,
			&rulesHash, &cursorSHA, &cursorAt, &checkAt, &r.Review, &rules, &syncedAt, &syncedBy, &source, &workspace); err != nil {
			return nil, err
		}
		r.Workspace = workspace.String
		if r.Review == core.ReviewApproved {
			r.Review = "" // the file's default, as the default workspace's slug is left out
		}
		r.URL, r.DefaultBranch, r.LastReadError, r.LastReadAt = nullStr(url), nullStr(branch), nullStr(readErr), nullStr(readAt)
		r.RulesHash, r.CursorAt, r.LastCheckAt = nullStr(rulesHash), nullStr(cursorAt), nullStr(checkAt)
		r.CursorSHA = cursorSHA.String
		if rules.Valid {
			parsed, err := core.NormalizeRules(rules.String)
			if err != nil {
				return nil, err
			}
			r.Rules = &parsed
			r.RulesSyncedAt = syncedAt.String
			r.RulesSyncedBy = syncedBy.String
			r.RulesSource = source.String
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Close before the per-repo queries. pgx cannot run another statement on this
	// transaction while these rows are open; SQLite can, so the tests still passed.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		cards, err := s.exportCards(ctx, q, out[i].Hash)
		if err != nil {
			return nil, err
		}
		out[i].Cards = cards
	}
	return out, nil
}

func (s *SQL) exportCards(ctx context.Context, q querier, hash string) ([]core.BoardCard, error) {
	rows, err := q.QueryContext(ctx, s.q(`
		SELECT key, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, lease_at,
			branch, pr, created_at, updated_at, passed_at, verify_failures, review_rounds, merge_checks, merge_due_at, verify_base,
			agent, model, issue_number, issue_url, stacked_on, depends_on, block_cause, routine, round, steps
		FROM cards WHERE repo = ? ORDER BY rank, id`), hash)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.BoardCard{}
	for rows.Next() {
		var c core.BoardCard
		var ac string
		var parent, pickAt, pickAgent, leaseAt, branch, pr, passed, due, base, agent, model, issueURL, stacked, deps, cause, steps sql.NullString
		var issueNumber sql.NullInt64
		if err := rows.Scan(&c.Key, &c.ID, &c.Type, &c.Status, &c.Subject, &c.Summary, &ac, &parent, &c.Rank,
			&pickAt, &pickAgent, &leaseAt, &branch, &pr, &c.CreatedAt, &c.UpdatedAt, &passed,
			&c.VerifyFailures, &c.ReviewRounds, &c.MergeChecks, &due, &base, &agent, &model, &issueNumber, &issueURL, &stacked, &deps, &cause, &c.Routine, &c.Round, &steps); err != nil {
			return nil, err
		}
		if deps.Valid {
			if err := json.Unmarshal([]byte(deps.String), &c.DependsOn); err != nil {
				return nil, fmt.Errorf("card %s depends_on: %w", c.Key, err)
			}
		}
		if steps.Valid {
			if err := json.Unmarshal([]byte(steps.String), &c.Steps); err != nil {
				return nil, fmt.Errorf("card %s steps: %w", c.Key, err)
			}
		}
		if issueNumber.Valid {
			c.Issue = &core.Issue{Number: int(issueNumber.Int64), URL: issueURL.String}
		}
		if err := json.Unmarshal([]byte(ac), &c.AC); err != nil {
			return nil, fmt.Errorf("card %s ac: %w", c.Key, err)
		}
		if c.AC == nil {
			c.AC = []string{}
		}
		c.Parent, c.Branch, c.PR = nullStr(parent), nullStr(branch), nullStr(pr)
		c.PassedAt, c.MergeDueAt, c.VerifyBase = nullStr(passed), nullStr(due), nullStr(base)
		c.Agent, c.Model, c.StackedOn, c.BlockCause = nullStr(agent), nullStr(model), nullStr(stacked), nullStr(cause)
		if pickAt.Valid {
			lease := leaseAt.String
			if lease == "" {
				lease = pickAt.String
			}
			c.Pick = &core.BoardPick{At: pickAt.String, Agent: pickAgent.String, LeaseAt: lease}
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		activity, err := s.exportActivity(ctx, q, out[i].Key)
		if err != nil {
			return nil, err
		}
		out[i].Activity = activity
	}
	return out, nil
}

func (s *SQL) exportActivity(ctx context.Context, q querier, key string) ([]core.Event, error) {
	rows, err := q.QueryContext(ctx, s.q(`
		SELECT at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status
		FROM activity WHERE card = ? ORDER BY seq`), key)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.Event{}
	for rows.Next() {
		var e core.Event
		var from, to sql.NullString
		if err := rows.Scan(&e.At, &e.Actor.Kind, &e.Actor.Name, &e.Actor.Member, &e.Kind, &e.Text, &from, &to); err != nil {
			return nil, err
		}
		e.From, e.To = from.String, to.String
		out = append(out, e)
	}
	return out, rows.Err()
}

func nullStr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}
