package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cmj0121/cardout/internal/core"
)

const (
	// BoardFormat is the format field of an exported board file.
	BoardFormat = "cardout-board"
	// BoardVersion is the file version this binary writes: version 3 added each repository's
	// workspace. It also reads versions 2 and LegacyBoardVersion, which carry no workspace.
	BoardVersion = 3
	// LegacyBoardVersion is a file from before goal verification: an epic or story whose children
	// had all ended with one merged was merged, and its import keeps it merged (keepLegacyMerged).
	LegacyBoardVersion = 1

	// OnConflictRefuse leaves the database unchanged when a repository is already there.
	OnConflictRefuse = "refuse"
	// OnConflictReplace deletes each repository whose hash is already present, then imports it.
	// A URL that belongs to a different hash is still refused.
	OnConflictReplace = "replace"

	maxBoardBytes = 64 << 20
)

// BoardFile is one board, without tokens, sessions or other secrets.
type BoardFile struct {
	Format       string      `json:"format"`
	Version      int         `json:"version"`
	ExportedAt   string      `json:"exportedAt"`
	Repositories []BoardRepo `json:"repositories"`
}

// BoardRepo is one repository and the cards on it. Rules is null when none were stored.
type BoardRepo struct {
	Hash          string      `json:"hash"`
	Workspace     string      `json:"workspace,omitempty"` // the owning workspace's slug; empty = default
	Name          string      `json:"name"`
	NextID        int         `json:"nextId"`
	URL           *string     `json:"url"`
	DefaultBranch *string     `json:"defaultBranch"`
	ReadStatus    string      `json:"readStatus"`
	LastReadError *string     `json:"lastReadError"`
	LastReadAt    *string     `json:"lastReadAt"`
	RulesHash     *string     `json:"rulesHash"`
	CursorSHA     string      `json:"cursorSha,omitempty"`
	CursorAt      *string     `json:"cursorAt"`
	LastCheckAt   *string     `json:"lastCheckAt"`
	Rules         *core.Rules `json:"rules"`
	RulesSyncedAt string      `json:"rulesSyncedAt,omitempty"`
	RulesSyncedBy string      `json:"rulesSyncedBy,omitempty"`
	RulesSource   string      `json:"rulesSource,omitempty"` // SourceRemote | SourceAgent; empty = remote
	Cards         []BoardCard `json:"cards"`
}

// BoardPick is a card's holder. LeaseAt is the stored lease, not the computed end.
type BoardPick struct {
	At      string `json:"at"`
	Agent   string `json:"agent"`
	LeaseAt string `json:"leaseAt"`
}

// BoardCard is a card as stored, including its activity in insertion order.
// Status is the stored status: an epic's derived status is not written here.
type BoardCard struct {
	Key            string       `json:"key"`
	ID             int          `json:"id"`
	Type           string       `json:"type"`
	Status         string       `json:"status"`
	Subject        string       `json:"subject"`
	Summary        string       `json:"summary"`
	AC             []string     `json:"ac"`
	Parent         *string      `json:"parent"`
	Rank           int          `json:"rank"`
	Pick           *BoardPick   `json:"pick,omitempty"`
	Branch         *string      `json:"branch"`
	PR             *string      `json:"pr"`
	CreatedAt      string       `json:"createdAt"`
	UpdatedAt      string       `json:"updatedAt"`
	PassedAt       *string      `json:"passedAt"`
	VerifyFailures int          `json:"verifyFailures"`
	ReviewRounds   int          `json:"reviewRounds,omitempty"`
	Routine        bool         `json:"routine,omitempty"`
	Round          int          `json:"round,omitempty"`
	MergeChecks    int          `json:"mergeChecks"`
	MergeDueAt     *string      `json:"mergeDueAt"`
	VerifyBase     *string      `json:"verifyBase"`
	StackedOn      *string      `json:"stackedOn,omitempty"`
	DependsOn      []string     `json:"dependsOn,omitempty"`
	Agent          *string      `json:"agent,omitempty"`
	Model          *string      `json:"model,omitempty"`
	Issue          *core.Issue  `json:"issue,omitempty"`
	BlockCause     *string      `json:"blockCause"` // null unless blocked; a file without it gives a blocked card BlockUnknown
	Activity       []core.Event `json:"activity"`
}

// ImportResult counts what an import wrote.
type ImportResult struct {
	Repositories int
	Replaced     int
}

// ReadBoard parses one board file. Unknown fields are rejected, so a token key cannot be ignored.
func ReadBoard(r io.Reader) (BoardFile, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBoardBytes+1))
	if err != nil {
		return BoardFile{}, err
	}
	if len(data) > maxBoardBytes {
		return BoardFile{}, core.Errorf(core.Invalid, "board file is larger than %d bytes", maxBoardBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var b BoardFile
	if err := dec.Decode(&b); err != nil {
		return BoardFile{}, core.Errorf(core.Invalid, "board file: %s", err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return BoardFile{}, core.Errorf(core.Invalid, "board file has trailing data")
	}
	return b, nil
}

// WriteBoard writes b as indented JSON.
func WriteBoard(w io.Writer, b BoardFile) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = w.Write(data)
	return err
}

// ExportBoard reads the whole board in one snapshot. Tokens and sessions are not read.
func (s *SQL) ExportBoard(ctx context.Context) (BoardFile, error) {
	var out BoardFile
	err := s.read(ctx, func(q querier) error {
		repos, err := s.exportRepos(ctx, q)
		if err != nil {
			return err
		}
		out = BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: s.stamp(), Repositories: repos}
		return nil
	})
	return out, err
}

// ExportWorkspace reads workspace's repositories, cards and rules in one snapshot, as
// ExportBoard does for the whole board, and records the export in workspace's audit log as the
// actor AuditAs put in ctx, with the repositories and cards it holds. A read-only workspace is
// still exported, so it can move. NotFound when ctx is scoped to another workspace.
func (s *SQL) ExportWorkspace(ctx context.Context, workspace int64) (BoardFile, error) {
	if scoped, ok := WorkspaceOf(ctx); ok && scoped != workspace {
		return BoardFile{}, core.Errorf(core.NotFound, "workspace not found")
	}
	ctx = InWorkspace(ctx, workspace)
	out, err := s.ExportBoard(ctx)
	if err != nil {
		return BoardFile{}, err
	}
	cards := 0
	for _, r := range out.Repositories {
		cards += len(r.Cards)
	}
	err = s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		return s.audit(ctx, tx, workspace, core.AuditWorkspaceExport, map[string]int{"repos": len(out.Repositories), "cards": cards})
	})
	if err != nil {
		return BoardFile{}, err
	}
	return out, nil
}

func (s *SQL) exportRepos(ctx context.Context, q querier) ([]BoardRepo, error) {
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
	out := []BoardRepo{}
	for rows.Next() {
		var r BoardRepo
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
			parsed, err := normalizeRules(rules.String)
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

func (s *SQL) exportCards(ctx context.Context, q querier, hash string) ([]BoardCard, error) {
	rows, err := q.QueryContext(ctx, s.q(`
		SELECT key, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, lease_at,
			branch, pr, created_at, updated_at, passed_at, verify_failures, review_rounds, merge_checks, merge_due_at, verify_base,
			agent, model, issue_number, issue_url, stacked_on, depends_on, block_cause, routine, round
		FROM cards WHERE repo = ? ORDER BY rank, id`), hash)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []BoardCard{}
	for rows.Next() {
		var c BoardCard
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
			c.Pick = &BoardPick{At: pickAt.String, Agent: pickAgent.String, LeaseAt: lease}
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

// ImportBoard writes b in one transaction. onConflict is OnConflictRefuse or OnConflictReplace.
func (s *SQL) ImportBoard(ctx context.Context, b BoardFile, onConflict string) (ImportResult, error) {
	if onConflict != OnConflictRefuse && onConflict != OnConflictReplace {
		return ImportResult{}, core.Errorf(core.Invalid, "on-conflict must be %s or %s", OnConflictRefuse, OnConflictReplace)
	}
	if err := validateBoard(b); err != nil {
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

func (s *SQL) importTx(ctx context.Context, tx *sql.Tx, b BoardFile, onConflict string) (ImportResult, error) {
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
			clashes = append(clashes, fmt.Sprintf("repository %s belongs to workspace %s, file says %s", r.Hash, h.slug, cmpSlug(r.Workspace)))
		case onConflict == OnConflictReplace:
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
		if b.Version == LegacyBoardVersion {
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
func (s *SQL) boardWorkspaces(ctx context.Context, tx *sql.Tx, b BoardFile) (map[string]int64, error) {
	ids := map[string]int64{}
	var unknown []string
	for _, r := range b.Repositories {
		slug := cmpSlug(r.Workspace)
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
		target[r.Hash] = ids[cmpSlug(r.Workspace)]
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

func (s *SQL) insertRepo(ctx context.Context, tx *sql.Tx, workspace int64, r BoardRepo) error {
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
		raw, err := json.Marshal(normalizeStoredRules(*r.Rules))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(
			"INSERT INTO repo_rules (repo, rules, synced_at, synced_by, source) VALUES (?, ?, ?, ?, ?)"),
			r.Hash, string(raw), r.RulesSyncedAt, r.RulesSyncedBy, cmp.Or(r.RulesSource, core.SourceRemote)); err != nil {
			return err
		}
	}
	cards, err := orderCards(r.Cards)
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

func (s *SQL) insertImportedCard(ctx context.Context, tx *sql.Tx, hash string, c BoardCard) error {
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

func validateBoard(b BoardFile) error {
	if b.Format != BoardFormat {
		return core.Errorf(core.Invalid, "board format %q is not %s", b.Format, BoardFormat)
	}
	if b.Version < LegacyBoardVersion || b.Version > BoardVersion {
		return core.Errorf(core.Invalid, "board version %d is not supported", b.Version)
	}
	if _, err := parseStamp(b.ExportedAt, "exportedAt"); err != nil {
		return err
	}
	seenHash := map[string]bool{}
	seenURL := map[string]string{}
	for i := range b.Repositories {
		r := &b.Repositories[i]
		if !core.ValidHash(r.Hash) {
			return core.Errorf(core.Invalid, "repository hash %q is not 8 hex digits", r.Hash)
		}
		if seenHash[r.Hash] {
			return core.Errorf(core.Invalid, "repository %s is listed twice", r.Hash)
		}
		seenHash[r.Hash] = true
		if r.Workspace != "" && b.Version < BoardVersion {
			return core.Errorf(core.Invalid, "repository %s names a workspace, which a version %d board file cannot", r.Hash, b.Version)
		}
		if _, err := core.RequireText(r.Name, "name", core.MaxRepoName); err != nil {
			return err
		}
		if r.URL != nil {
			u, err := core.ParseRepoURL(*r.URL)
			if err != nil {
				return err
			}
			r.URL = &u.Canonical
			// a URL is unique within a workspace (repos_url), not across them
			key := cmpSlug(r.Workspace) + " " + u.Canonical
			if other, ok := seenURL[key]; ok {
				return core.Errorf(core.Invalid, "repository URL %s is used by %s and %s", u.Canonical, other, r.Hash)
			}
			seenURL[key] = r.Hash
		}
		if r.ReadStatus != "" && r.ReadStatus != core.ReadUnknown && r.ReadStatus != core.ReadOK && r.ReadStatus != core.ReadUnreadable && r.ReadStatus != core.ReadNoURL {
			return core.Errorf(core.Invalid, "repository %s has read status %s", r.Hash, r.ReadStatus)
		}
		for _, p := range []struct {
			v    *string
			what string
		}{
			{r.LastReadAt, "lastReadAt"},
			{r.CursorAt, "cursorAt"},
			{r.LastCheckAt, "lastCheckAt"},
		} {
			if p.v != nil {
				if _, err := parseStamp(*p.v, p.what); err != nil {
					return err
				}
			}
		}
		if (r.CursorSHA == "") != (r.CursorAt == nil) {
			return core.Errorf(core.Invalid, "repository %s cursor needs both cursorSha and cursorAt, or neither", r.Hash)
		}
		if r.Rules != nil {
			if _, err := parseStamp(r.RulesSyncedAt, "rulesSyncedAt"); err != nil {
				return err
			}
			if _, err := core.RequireText(r.RulesSyncedBy, "rulesSyncedBy", core.MaxAgentName); err != nil {
				return err
			}
			if r.RulesSource != "" && r.RulesSource != core.SourceRemote && r.RulesSource != core.SourceAgent {
				return core.Errorf(core.Invalid, "repository %s has a bad rulesSource %s", r.Hash, r.RulesSource)
			}
			*r.Rules = normalizeStoredRules(*r.Rules)
			if err := checkBoardRules(r.Hash, *r.Rules); err != nil {
				return err
			}
		} else if r.RulesSyncedAt != "" || r.RulesSyncedBy != "" || r.RulesSource != "" {
			return core.Errorf(core.Invalid, "repository %s has rules sync fields but no rules", r.Hash)
		}
		if err := validateCards(r.Hash, r.NextID, r.Cards); err != nil {
			return err
		}
	}
	return nil
}

// legacyBranch is core.CheckBranch as it was before 10b574d tightened it to validBranch (which also
// refuses a trailing .lock and a leading or trailing /): a card's branch stored then must still import.
func legacyBranch(branch string) (string, error) {
	b, err := core.RequireText(branch, "branch", core.MaxBranch)
	if err != nil {
		return "", err
	}
	if !core.BranchChars(b) || strings.HasPrefix(b, "-") || strings.Contains(b, "..") {
		return "", core.Errorf(core.Invalid, "bad branch %s", b)
	}
	return b, nil
}

// checkBoardRules holds a file's rules to the ranges a .cardout.yaml may set (rulesFile.apply).
func checkBoardRules(hash string, r core.Rules) error {
	// Looser than validBranch, which 10b574d made git.default_branch's rule: a database from before
	// may hold a value such as x..y that validBranch refuses, and its export must still import. The
	// characters stay those of branchPattern, since agents paste the value into shell commands.
	if !core.BranchChars(r.DefaultBranch) || utf8.RuneCountInString(r.DefaultBranch) > core.MaxBranch {
		return core.Errorf(core.Invalid, "repository %s rules defaultBranch %q must be 1..%d characters of [A-Za-z0-9._/-]", hash, r.DefaultBranch, core.MaxBranch)
	}
	for _, n := range []struct {
		what      string
		v, lo, hi int
	}{
		{"maxRetries", r.MaxRetries, 1, 20},
		{"maxReviewRounds", r.MaxReviewRounds, 1, 20},
		{"handleTimeMinutes", r.HandleTime, 5, 24 * 60},
		{"mergeIntervalMinutes", r.MergeInterval, 1, 24 * 60},
		{"mergeLimit", r.MergeLimit, 1, 100},
		{"parallel", r.Parallel, 1, 8},
	} {
		if n.v < n.lo || n.v > n.hi {
			return core.Errorf(core.Invalid, "repository %s rules %s is %d, it must be %d..%d", hash, n.what, n.v, n.lo, n.hi)
		}
	}
	return nil
}

func validateCards(hash string, nextID int, cards []BoardCard) error {
	if nextID < 1 {
		return core.Errorf(core.Invalid, "repository %s nextId must be at least 1", hash)
	}
	ids := map[int]bool{}
	keys := map[string]bool{}
	maxID := 0
	for i := range cards {
		c := &cards[i]
		if c.ID < 1 || ids[c.ID] {
			return core.Errorf(core.Invalid, "repository %s has a bad card id %d", hash, c.ID)
		}
		ids[c.ID] = true
		if c.ID > maxID {
			maxID = c.ID
		}
		want := core.CardKey(hash, c.ID)
		if c.Key != want {
			return core.Errorf(core.Invalid, "card key %s does not match %s", c.Key, want)
		}
		if keys[c.Key] {
			return core.Errorf(core.Invalid, "card %s is listed twice", c.Key)
		}
		keys[c.Key] = true
		if !slices.Contains(core.Types, c.Type) {
			return core.Errorf(core.Invalid, "card %s has type %s", c.Key, c.Type)
		}
		if !slices.Contains(core.Statuses, c.Status) {
			return core.Errorf(core.Invalid, "card %s has status %s", c.Key, c.Status)
		}
		if _, err := core.RequireText(c.Subject, "subject", core.MaxSubject); err != nil {
			return err
		}
		if err := core.CheckLength(c.Summary, "summary", core.MaxSummary); err != nil {
			return err
		}
		c.Summary = strings.TrimSpace(c.Summary)
		if err := core.CheckAC(c.AC); err != nil {
			return err
		}
		c.AC = core.TrimAC(c.AC)
		if c.VerifyFailures < 0 || c.ReviewRounds < 0 || c.MergeChecks < 0 || c.Round < 0 {
			return core.Errorf(core.Invalid, "card %s has a negative counter", c.Key)
		}
		if err := core.CheckRoutine(c.Type, c.Routine); err != nil {
			return core.Errorf(core.Invalid, "card %s: %s", c.Key, err.Error())
		}
		var err error
		if c.BlockCause, err = core.CheckBlockCause(c.Key, c.Status, c.BlockCause); err != nil {
			return err
		}
		if c.Branch, err = core.CheckLink(c.Branch, legacyBranch); err != nil {
			return core.Errorf(core.Invalid, "card %s %s", c.Key, err.Error())
		}
		if c.PR, err = core.CheckLink(c.PR, core.CheckPR); err != nil {
			return core.Errorf(core.Invalid, "card %s %s", c.Key, err.Error())
		}
		for _, p := range []struct {
			v    *string
			what string
		}{
			{c.PassedAt, "passedAt"},
			{c.MergeDueAt, "mergeDueAt"},
		} {
			if p.v != nil {
				if _, err := parseStamp(*p.v, p.what); err != nil {
					return err
				}
			}
		}
		if c.VerifyBase != nil && *c.VerifyBase == "" {
			return core.Errorf(core.Invalid, "card %s verifyBase is empty", c.Key)
		}
		if _, err := parseStamp(c.CreatedAt, "createdAt"); err != nil {
			return err
		}
		if _, err := parseStamp(c.UpdatedAt, "updatedAt"); err != nil {
			return err
		}
		if c.Pick != nil {
			if _, err := parseStamp(c.Pick.At, "pick.at"); err != nil {
				return err
			}
			if _, err := parseStamp(c.Pick.LeaseAt, "pick.leaseAt"); err != nil {
				return err
			}
			if _, err := core.RequireText(c.Pick.Agent, "pick.agent", core.MaxAgentName); err != nil {
				return err
			}
		}
		if c.Activity == nil {
			c.Activity = []core.Event{}
		}
		for _, e := range c.Activity {
			if err := validateEvent(c.Key, e); err != nil {
				return err
			}
		}
	}
	if nextID <= maxID {
		return core.Errorf(core.Invalid, "repository %s nextId %d is not above card id %d", hash, nextID, maxID)
	}
	issues := map[int]bool{}
	for i := range cards {
		c := &cards[i]
		agent, err := core.CheckCardAgent(c.Agent)
		if err != nil {
			return err
		}
		model, err := core.CheckCardModel(c.Model)
		if err != nil {
			return err
		}
		c.Agent, c.Model = agent, model
		if c.Issue != nil {
			issue, err := core.CheckIssue(*c.Issue)
			if err != nil {
				return core.Errorf(core.Invalid, "card %s %s", c.Key, err.Error())
			}
			if issues[issue.Number] {
				return core.Errorf(core.Invalid, "card %s issue #%d is linked to another card", c.Key, issue.Number)
			}
			issues[issue.Number] = true
			c.Issue = &issue
		}
		if c.Parent == nil {
			continue
		}
		if *c.Parent == c.Key || !keys[*c.Parent] {
			return core.Errorf(core.Invalid, "card %s parent %s is not in this repository", c.Key, *c.Parent)
		}
	}
	if err := checkStacks(cards); err != nil {
		return err
	}
	if err := checkBoardDeps(cards); err != nil {
		return err
	}
	if _, err := orderCards(cards); err != nil {
		return err
	}
	return nil
}

// checkStacks rejects a stackedOn that names the card itself or anything but another task or bug
// of its repository, or that closes a loop.
func checkStacks(cards []BoardCard) error {
	types := map[string]string{}
	for _, c := range cards {
		types[c.Key] = c.Type
	}
	stacked := map[string]string{}
	for _, c := range cards {
		if c.StackedOn == nil {
			continue
		}
		if t := types[*c.StackedOn]; *c.StackedOn == c.Key || (t != "task" && t != "bug") {
			return core.Errorf(core.Invalid, "card %s stackedOn %s is not another task or bug of this repository", c.Key, *c.StackedOn)
		}
		stacked[c.Key] = *c.StackedOn
	}
	for key := range stacked {
		seen := map[string]bool{key: true}
		for b, ok := stacked[key]; ok; b, ok = stacked[b] {
			if seen[b] {
				return core.Errorf(core.Invalid, "card %s stackedOn forms a cycle", key)
			}
			seen[b] = true
		}
	}
	return nil
}

// checkBoardDeps rejects a dependsOn on anything but a task or bug, or naming the card itself,
// a repeat or anything but another task or bug of its repository, or one that closes a loop.
func checkBoardDeps(cards []BoardCard) error {
	types := map[string]string{}
	deps := map[string][]string{}
	for _, c := range cards {
		types[c.Key] = c.Type
		deps[c.Key] = c.DependsOn
	}
	for _, c := range cards {
		if len(c.DependsOn) == 0 {
			continue
		}
		if c.Type != "task" && c.Type != "bug" {
			return core.Errorf(core.Invalid, "card %s is not a task or bug but has dependsOn", c.Key)
		}
		if len(c.DependsOn) > core.MaxDepends {
			return core.Errorf(core.Invalid, "card %s depends on more than %d cards", c.Key, core.MaxDepends)
		}
		for i, d := range c.DependsOn {
			if t := types[d]; d == c.Key || (t != "task" && t != "bug") || slices.Contains(c.DependsOn[:i], d) {
				return core.Errorf(core.Invalid, "card %s dependsOn %s is not another task or bug of this repository", c.Key, d)
			}
		}
	}
	// Depth-first search with colours: 1 = on the current path, 2 = done.
	state := map[string]int{}
	var visit func(k string) bool
	visit = func(k string) bool {
		switch state[k] {
		case 1:
			return false
		case 2:
			return true
		}
		state[k] = 1
		for _, d := range deps[k] {
			if !visit(d) {
				return false
			}
		}
		state[k] = 2
		return true
	}
	for _, c := range cards {
		if !visit(c.Key) {
			return core.Errorf(core.Invalid, "card %s dependsOn forms a cycle", c.Key)
		}
	}
	return nil
}

func validateEvent(key string, e core.Event) error {
	if _, err := parseStamp(e.At, "activity.at"); err != nil {
		return err
	}
	switch e.Actor.Kind {
	case "human", "agent", "system":
	default:
		return core.Errorf(core.Invalid, "card %s has activity actor %s", key, e.Actor.Kind)
	}
	if _, err := core.RequireText(e.Actor.Name, "activity actor", core.MaxAgentName); err != nil {
		return err
	}
	if err := core.CheckLength(e.Actor.Member, "activity member", core.MaxRepoName); err != nil {
		return err
	}
	if !eventKinds[e.Kind] {
		return core.Errorf(core.Invalid, "card %s has activity kind %s", key, e.Kind)
	}
	if err := core.CheckLength(e.Text, "activity", core.MaxEventText); err != nil {
		return err
	}
	for _, st := range []string{e.From, e.To} {
		if st != "" && !slices.Contains(core.Statuses, st) {
			return core.Errorf(core.Invalid, "card %s has activity status %s", key, st)
		}
	}
	return nil
}

var eventKinds = map[string]bool{
	"created": true, "reorder": true, "comment": true, "close": true, "status": true,
	"edit": true, "pick": true, "release": true, "renew": true, "fail": true,
	"pass": true, "block": true, "merge": true, "rules": true, "link": true,
	"queue": true, "unqueue": true, "reinit": true,
}

func orderCards(cards []BoardCard) ([]BoardCard, error) {
	byKey := map[string]BoardCard{}
	for _, c := range cards {
		byKey[c.Key] = c
	}
	seen := map[string]bool{}
	var out []BoardCard
	var visit func(c BoardCard, stack map[string]bool) error
	visit = func(c BoardCard, stack map[string]bool) error {
		if seen[c.Key] {
			return nil
		}
		if stack[c.Key] {
			return core.Errorf(core.Invalid, "card %s has a parent cycle", c.Key)
		}
		stack[c.Key] = true
		if c.Parent != nil {
			if err := visit(byKey[*c.Parent], stack); err != nil {
				return err
			}
		}
		delete(stack, c.Key)
		seen[c.Key] = true
		out = append(out, c)
		return nil
	}
	for _, c := range cards {
		if err := visit(c, map[string]bool{}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func parseStamp(v, what string) (time.Time, error) {
	t, err := time.Parse(timeLayout, v)
	if err != nil {
		return time.Time{}, core.Errorf(core.Invalid, "%s must be a UTC timestamp such as 2026-01-02T03:04:05.000Z", what)
	}
	return t, nil
}

func normalizeRules(text string) (core.Rules, error) {
	if len(text) > core.MaxRulesText {
		return core.Rules{}, core.Errorf(core.Invalid, "rules are %d bytes, the limit is %d", len(text), core.MaxRulesText)
	}
	r := core.DefaultRules()
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return core.Rules{}, fmt.Errorf("rules: %w", err)
	}
	return normalizeStoredRules(r), nil
}

func normalizeStoredRules(r core.Rules) core.Rules {
	if r.Verify == nil {
		r.Verify = []string{}
	}
	if r.Skills == nil {
		r.Skills = []string{}
	}
	if r.Visibility == "" {
		r.Visibility = "private"
	}
	if r.Parallel == 0 {
		r.Parallel = core.DefaultRules().Parallel
	}
	// A file exported before review rounds has no maxReviewRounds; read it as s.rules does.
	if r.MaxReviewRounds == 0 {
		r.MaxReviewRounds = core.DefaultRules().MaxReviewRounds
	}
	return r
}
