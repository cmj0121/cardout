// Importing a board file: the whole board in one transaction.

package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

// ImportResult counts what an import wrote.
type ImportResult struct {
	Repositories int
	Replaced     int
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
		if err := s.lockReplaced(ctx, tx, b, 0); err != nil {
			return err
		}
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

// lockReplaced takes, in order, the lock of each repository of b that exists in workspace, or in any
// when that is 0: an import replaces none while a write to it, such as the result of a remote read,
// is under way. A hash that is new, or another workspace's, takes none: each lock holds a slot of a
// table the whole database server shares, so a file may not decide how many are taken. The caller
// holds reposLock, so no other repository of b appears before it commits.
func (s *SQL) lockReplaced(ctx context.Context, tx *sql.Tx, b core.BoardFile, workspace int64) error {
	named := make(map[string]bool, len(b.Repositories))
	for _, r := range b.Repositories {
		named[r.Hash] = true
	}
	query, args := "SELECT hash FROM repos", []any{}
	if workspace != 0 {
		query, args = query+" WHERE workspace_id = ?", []any{workspace}
	}
	rows, err := tx.QueryContext(ctx, s.q(query), args...)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return err
		}
		if named[hash] {
			hashes = append(hashes, hash)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	slices.Sort(hashes)
	for _, hash := range hashes {
		if err := s.d.lock(ctx, tx, hash); err != nil {
			return err
		}
	}
	return nil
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
			rules_hash, cursor_sha, cursor_at, last_check_at, review)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.Hash, workspace, r.Name, r.NextID, r.URL, r.DefaultBranch, status, r.LastReadError, r.LastReadAt,
		r.RulesHash, core.NonEmpty(r.CursorSHA), r.CursorAt, r.LastCheckAt, cmp.Or(r.Review, core.ReviewApproved)); err != nil {
		return err
	}
	if r.Rules != nil {
		rules := core.NormalizeStoredRules(*r.Rules)
		// A file cannot turn on filing issues; the next read of the default branch's .cardout.yaml can.
		if rules.IssueSync == core.IssueSyncAll {
			rules.IssueSync = core.IssueSyncLinked
		}
		raw, err := json.Marshal(rules)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(
			"INSERT INTO repo_rules (repo, rules, synced_at, synced_by, source, issue_sync) VALUES (?, ?, ?, ?, ?, ?)"),
			r.Hash, string(raw), r.RulesSyncedAt, r.RulesSyncedBy, cmp.Or(r.RulesSource, core.SourceRemote), rules.IssueSync); err != nil {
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
	steps, err := stepsJSON(c.Steps)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`
		INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank,
			pick_at, pick_agent, lease_at, branch, pr, created_at, updated_at, passed_at,
			verify_failures, review_rounds, merge_checks, merge_due_at, verify_base, agent, model, issue_number, issue_url, stacked_on, depends_on, block_cause, routine, round, steps)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		c.Key, hash, c.ID, c.Type, c.Status, c.Subject, c.Summary, string(ac), c.Parent, c.Rank,
		pickAt, pickAgent, leaseAt, c.Branch, c.PR, c.CreatedAt, c.UpdatedAt, c.PassedAt,
		c.VerifyFailures, c.ReviewRounds, c.MergeChecks, c.MergeDueAt, c.VerifyBase, c.Agent, c.Model, issueNumber, issueURL, c.StackedOn, deps, c.BlockCause, c.Routine, c.Round, steps); err != nil {
		return err
	}
	for _, e := range c.Activity {
		if _, err := tx.ExecContext(ctx, s.q(
			"INSERT INTO activity (card, at, actor_kind, actor_name, actor_member, kind, text, from_status, to_status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"),
			c.Key, e.At, e.Actor.Kind, e.Actor.Name, e.Actor.Member, e.Kind, e.Text, core.NonEmpty(e.From), core.NonEmpty(e.To)); err != nil {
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
