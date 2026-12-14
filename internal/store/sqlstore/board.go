package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// ImportResult counts what an import wrote.
type ImportResult struct {
	Repositories int
	Replaced     int
}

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
			rules_hash, cursor_sha, cursor_at, last_check_at,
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
			&rulesHash, &cursorSHA, &cursorAt, &checkAt, &rules, &syncedAt, &syncedBy, &source, &workspace); err != nil {
			return nil, err
		}
		r.Workspace = workspace.String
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
			agent, model, issue_number, issue_url, stacked_on, depends_on, block_cause, routine, round
		FROM cards WHERE repo = ? ORDER BY rank, id`), hash)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.BoardCard{}
	for rows.Next() {
		var c core.BoardCard
		var ac string
		var parent, pickAt, pickAgent, leaseAt, branch, pr, passed, due, base, agent, model, issueURL, stacked, deps, cause sql.NullString
		var issueNumber sql.NullInt64
		if err := rows.Scan(&c.Key, &c.ID, &c.Type, &c.Status, &c.Subject, &c.Summary, &ac, &parent, &c.Rank,
			&pickAt, &pickAgent, &leaseAt, &branch, &pr, &c.CreatedAt, &c.UpdatedAt, &passed,
			&c.VerifyFailures, &c.ReviewRounds, &c.MergeChecks, &due, &base, &agent, &model, &issueNumber, &issueURL, &stacked, &deps, &cause, &c.Routine, &c.Round); err != nil {
			return nil, err
		}
		if deps.Valid {
			if err := json.Unmarshal([]byte(deps.String), &c.DependsOn); err != nil {
				return nil, fmt.Errorf("card %s depends_on: %w", c.Key, err)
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

// ImportBoard writes b in one transaction. onConflict is core.OnConflictRefuse or core.OnConflictReplace.
func (s *SQL) ImportBoard(ctx context.Context, b core.BoardFile, onConflict string) (ImportResult, error) {
	if onConflict != core.OnConflictRefuse && onConflict != core.OnConflictReplace {
		return ImportResult{}, core.Errorf(core.Invalid, "on-conflict must be %s or %s", core.OnConflictRefuse, core.OnConflictReplace)
	}
	if err := core.ValidateBoard(b); err != nil {
		return ImportResult{}, err
	}
	var res ImportResult
	err := s.write(ctx, reposLock, func(tx *sql.Tx) error {
		if s.d.name() == "sqlite" {
			if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
				return err
			}
		}
		var err error
		res, err = s.importTx(ctx, tx, b, onConflict)
		return err
	})
	return res, err
}

func (s *SQL) importTx(ctx context.Context, tx *sql.Tx, b core.BoardFile, onConflict string) (ImportResult, error) {
	target, err := s.boardWorkspaces(ctx, tx, b)
	if err != nil {
		return ImportResult{}, err
	}
	type held struct {
		workspace int64
		slug      string
	}
	have := map[string]held{}
	byURL := map[int64]map[string]string{}
	rows, err := tx.QueryContext(ctx, "SELECT r.hash, r.workspace_id, w.slug, r.url FROM repos r JOIN workspaces w ON w.id = r.workspace_id")
	if err != nil {
		return ImportResult{}, err
	}
	for rows.Next() {
		var hash, slug string
		var workspace int64
		var url sql.NullString
		if err := rows.Scan(&hash, &workspace, &slug, &url); err != nil {
			closeQuietly(rows)
			return ImportResult{}, err
		}
		have[hash] = held{workspace, slug}
		if url.Valid {
			if byURL[workspace] == nil {
				byURL[workspace] = map[string]string{}
			}
			byURL[workspace][url.String] = hash
		}
	}
	if err := rows.Err(); err != nil {
		closeQuietly(rows)
		return ImportResult{}, err
	}
	if err := rows.Close(); err != nil {
		return ImportResult{}, err
	}

	var clashes []string
	var replace []string
	exists := false
	replaced := map[string]bool{}
	for _, r := range b.Repositories {
		h, ok := have[r.Hash]
		switch {
		case !ok:
		case h.workspace != target[r.Hash]:
			clashes = append(clashes, fmt.Sprintf("repository %s belongs to workspace %s, file says %s", r.Hash, h.slug, core.SlugOrDefault(r.Workspace)))
		case onConflict == core.OnConflictReplace:
			replace = append(replace, r.Hash)
			replaced[r.Hash] = true
		default:
			exists = true
			clashes = append(clashes, fmt.Sprintf("repository %s already exists", r.Hash))
		}
	}
	for _, r := range b.Repositories {
		if r.URL == nil {
			continue
		}
		other, ok := byURL[target[r.Hash]][*r.URL]
		if ok && other != r.Hash && !replaced[other] {
			clashes = append(clashes, fmt.Sprintf("repository URL %s is already %s", *r.URL, other))
		}
	}
	if len(clashes) > 0 {
		hint := ""
		if exists {
			hint = "; pass --on-conflict=replace to replace a repository that already exists"
		}
		return ImportResult{}, core.Errorf(core.Conflict, "import refused: %s%s", strings.Join(clashes, "; "), hint)
	}
	for _, hash := range replace {
		if err := s.deleteRepo(ctx, tx, hash); err != nil {
			return ImportResult{}, err
		}
	}
	for _, r := range b.Repositories {
		if err := s.insertRepo(ctx, tx, target[r.Hash], r); err != nil {
			return ImportResult{}, err
		}
		if b.Version == core.LegacyBoardVersion {
			if err := keepLegacyMerged(ctx, tx, s.q, r.Hash); err != nil {
				return ImportResult{}, err
			}
		}
		// A board exported before empty goals kept their status may store one its derived initial hid.
		if _, err := s.resetEmptyGoals(ctx, tx, "repo = ?", r.Hash); err != nil {
			return ImportResult{}, err
		}
	}
	return ImportResult{Repositories: len(b.Repositories), Replaced: len(replace)}, nil
}

// boardWorkspaces maps each repository hash of b to the id of the workspace it names. A slug the
// database does not have refuses the whole file: import never creates a workspace.
func (s *SQL) boardWorkspaces(ctx context.Context, tx *sql.Tx, b core.BoardFile) (map[string]int64, error) {
	ids := map[string]int64{}
	var unknown []string
	for _, r := range b.Repositories {
		slug := core.SlugOrDefault(r.Workspace)
		if _, ok := ids[slug]; ok || slices.Contains(unknown, slug) {
			continue
		}
		var id int64
		err := tx.QueryRowContext(ctx, s.q("SELECT id FROM workspaces WHERE slug = ?"), slug).Scan(&id)
		switch {
		case err == sql.ErrNoRows:
			unknown = append(unknown, slug)
		case err != nil:
			return nil, err
		default:
			ids[slug] = id
		}
	}
	if len(unknown) > 0 {
		return nil, core.Errorf(core.Invalid, "import refused: unknown workspace %s; create it first", strings.Join(unknown, ", "))
	}
	target := make(map[string]int64, len(b.Repositories))
	for _, r := range b.Repositories {
		target[r.Hash] = ids[core.SlugOrDefault(r.Workspace)]
	}
	return target, nil
}

// deleteRepo removes repo hash and everything keyed by it: its cards (their parents first, so
// the self-reference never blocks), their activity, run reports and rules; its token is on its row.
func (s *SQL) deleteRepo(ctx context.Context, tx *sql.Tx, hash string) error {
	steps := []string{
		"UPDATE cards SET parent = NULL WHERE repo = ?",
		"DELETE FROM activity WHERE card IN (SELECT key FROM cards WHERE repo = ?)",
		"DELETE FROM cards WHERE repo = ?",
		"DELETE FROM run_reports WHERE repo = ?",
		"DELETE FROM repo_rules_log WHERE repo = ?",
		"DELETE FROM repo_rules WHERE repo = ?",
		"DELETE FROM repo_grants WHERE repo = ?",
		"DELETE FROM repos WHERE hash = ?",
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, s.q(q), hash); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQL) insertRepo(ctx context.Context, tx *sql.Tx, workspace int64, r core.BoardRepo) error {
	status := r.ReadStatus
	if status == "" || status == core.ReadNoURL {
		status = core.ReadUnknown
	}
	if _, err := tx.ExecContext(ctx, s.q(`
		INSERT INTO repos (hash, workspace_id, name, next_id, url, default_branch, read_status, last_read_error, last_read_at,
			rules_hash, cursor_sha, cursor_at, last_check_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.Hash, workspace, r.Name, r.NextID, r.URL, r.DefaultBranch, status, r.LastReadError, r.LastReadAt,
		r.RulesHash, nullable(r.CursorSHA), r.CursorAt, r.LastCheckAt); err != nil {
		return err
	}
	if r.Rules != nil {
		raw, err := json.Marshal(core.NormalizeStoredRules(*r.Rules))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(
			"INSERT INTO repo_rules (repo, rules, synced_at, synced_by, source) VALUES (?, ?, ?, ?, ?)"),
			r.Hash, string(raw), r.RulesSyncedAt, r.RulesSyncedBy, cmp.Or(r.RulesSource, core.SourceRemote)); err != nil {
			return err
		}
	}
	cards, err := core.OrderBoardCards(r.Cards)
	if err != nil {
		return err
	}
	for _, c := range cards {
		if err := s.insertImportedCard(ctx, tx, r.Hash, c); err != nil {
			return err
		}
	}
	// The imported activity did not go through logEvent: derive each card's event summary from it.
	for _, q := range eventSummaries {
		if _, err := tx.ExecContext(ctx, s.q(q+" WHERE repo = ?"), r.Hash); err != nil {
			return err
		}
	}
	return nil
}

// eventSummaries set every card's latest queue event and latest move into blocked from its
// activity, as migration 38 does and logEvent keeps them.
var eventSummaries = []string{
	`UPDATE cards SET (queue_at, queue_actor_kind, queue_actor_name) = (
		SELECT at, actor_kind, actor_name FROM activity
		WHERE card = cards.key AND kind = 'queue' ORDER BY seq DESC LIMIT 1)`,
	`UPDATE cards SET (block_at, block_actor_kind, block_actor_name, block_text) = (
		SELECT at, actor_kind, actor_name, text FROM activity
		WHERE card = cards.key AND to_status = 'blocked' ORDER BY seq DESC LIMIT 1)`,
}

func (s *SQL) insertImportedCard(ctx context.Context, tx *sql.Tx, hash string, c core.BoardCard) error {
	ac, err := json.Marshal(c.AC)
	if err != nil {
		return err
	}
	var pickAt, pickAgent, leaseAt, issueURL *string
	if c.Pick != nil {
		pickAt, pickAgent, leaseAt = &c.Pick.At, &c.Pick.Agent, &c.Pick.LeaseAt
	}
	var issueNumber *int
	if c.Issue != nil {
		issueNumber, issueURL = &c.Issue.Number, &c.Issue.URL
	}
	deps, err := depsJSON(c.DependsOn)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`
		INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank,
			pick_at, pick_agent, lease_at, branch, pr, created_at, updated_at, passed_at,
			verify_failures, review_rounds, merge_checks, merge_due_at, verify_base, agent, model, issue_number, issue_url, stacked_on, depends_on, block_cause, routine, round)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.Key, hash, c.ID, c.Type, c.Status, c.Subject, c.Summary, string(ac), c.Parent, c.Rank,
		pickAt, pickAgent, leaseAt, c.Branch, c.PR, c.CreatedAt, c.UpdatedAt, c.PassedAt,
		c.VerifyFailures, c.ReviewRounds, c.MergeChecks, c.MergeDueAt, c.VerifyBase, c.Agent, c.Model, issueNumber, issueURL, c.StackedOn, deps, c.BlockCause, c.Routine, c.Round); err != nil {
		return err
	}
	for _, e := range c.Activity {
		if _, err := tx.ExecContext(ctx, s.q(
			"INSERT INTO activity (card, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"),
			c.Key, e.At, e.Actor.Kind, e.Actor.Name, e.Actor.Member, e.Kind, e.Text, nullable(e.From), nullable(e.To)); err != nil {
			return err
		}
	}
	if c.Issue == nil {
		return nil
	}
	// An imported card's history is not new: its issue sync starts after its last event.
	_, err = tx.ExecContext(ctx, s.q(
		"UPDATE cards SET issue_sync_seq = COALESCE((SELECT MAX(seq) FROM activity WHERE card = ?), 0) WHERE key = ?"), c.Key, c.Key)
	return err
}
