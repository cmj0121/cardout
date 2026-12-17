// Reading repositories and scanning their rows.

package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

const repoCols = "r.hash, r.name, r.next_id, r.url, (r.token_cipher IS NOT NULL), r.token_login, r.default_branch, r.read_status, r.last_read_error, r.last_read_at, r.rules_hash, r.cursor_sha, r.cursor_at, r.last_check_at, " +
	"(SELECT rx.rules FROM repo_rules rx WHERE rx.repo = r.hash), r.rules_file, " +
	"(SELECT rx.source FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT rx.synced_by FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT rx.synced_at FROM repo_rules rx WHERE rx.repo = r.hash), " +
	"(SELECT w.slug FROM workspaces w WHERE w.id = r.workspace_id AND w.id <> 1), r.needs_relink, " + linkDeactivatedSQL + ", r.review"

// linkDeactivatedSQL is Repo.LinkDeactivated of repo r.
const linkDeactivatedSQL = "(r.token_cipher IS NULL AND EXISTS (SELECT 1 FROM github_accounts a JOIN users u ON u.user_id = a.user_id " +
	"WHERE a.login = r.token_login AND u.deactivated_at IS NOT NULL))"

// tokenSource is where a repository's token comes from: its own (own), else the sign-in it is
// linked to (linked) unless that one is deactivated.
func tokenSource(own, linked, deactivated bool) string {
	switch {
	case own:
		return core.TokenFromRepo
	case linked && !deactivated:
		return core.TokenFromLogin
	}
	return core.TokenNone
}

// lastCheck is Repo.LastCheckAt of a repository last checked at checkAt (NULL: never) whose
// read status is status: only a readable repository has one.
func lastCheck(checkAt sql.NullString, status string) (*string, *time.Time, error) {
	if !checkAt.Valid {
		return nil, nil, nil
	}
	at, err := time.Parse(core.TimeLayout, checkAt.String)
	if err != nil || status != core.ReadOK {
		return nil, &at, err
	}
	return new(at.UTC().Format(core.TimeLayout)), &at, nil
}

func scanRepo(row interface{ Scan(...any) error }) (core.Repo, error) {
	var r core.Repo
	var own bool
	var tokenLogin, cursorSHA, cursorAt, checkAt, rules, workspace sql.NullString
	if err := row.Scan(&r.Hash, &r.Name, &r.NextID, &r.URL, &own, &tokenLogin, &r.DefaultBranch, &r.ReadStatus,
		&r.LastReadError, &r.LastReadAt, &r.RulesHash, &cursorSHA, &cursorAt, &checkAt, &rules,
		&r.RulesFile, &r.RulesSource, &r.RulesSyncedBy, &r.RulesSyncedAt, &workspace, &r.NeedsRelink, &r.LinkDeactivated, &r.Review); err != nil {
		return core.Repo{}, err
	}
	r.Workspace = workspace.String
	r.TokenLogin = tokenLogin.String
	r.TokenSource = tokenSource(own, tokenLogin.Valid, r.LinkDeactivated)
	r.HasToken = r.TokenSource != core.TokenNone
	if r.URL == nil {
		r.ReadStatus = core.ReadNoURL
	}
	r.CursorSHA = cursorSHA.String
	if cursorAt.Valid {
		at, err := time.Parse(core.TimeLayout, cursorAt.String)
		if err != nil {
			return core.Repo{}, fmt.Errorf("repo %s cursor: %w", r.Hash, err)
		}
		r.CursorAt = &at
	}
	var err error
	if r.LastCheckAt, r.CheckAt, err = lastCheck(checkAt, r.ReadStatus); err != nil {
		return core.Repo{}, fmt.Errorf("repo %s last check: %w", r.Hash, err)
	}
	if r.LastCheckAt != nil {
		interval, err := mergeInterval(rules)
		if err != nil {
			return core.Repo{}, fmt.Errorf("repo %s rules: %w", r.Hash, err)
		}
		r.NextCheckAt = new(r.CheckAt.Add(time.Duration(interval) * time.Minute).UTC().Format(core.TimeLayout))
	}
	return r, nil
}

// mergeInterval reads the merge interval in minutes from a repo's stored rules JSON; no rules
// (or no interval) means the default.
func mergeInterval(rules sql.NullString) (int, error) {
	def := core.DefaultRules().MergeInterval
	if !rules.Valid {
		return def, nil
	}
	var r struct {
		MergeInterval int `json:"mergeIntervalMinutes"`
	}
	if err := json.Unmarshal([]byte(rules.String), &r); err != nil {
		return 0, err
	}
	if r.MergeInterval <= 0 {
		return def, nil
	}
	return r.MergeInterval, nil
}

func (s *SQL) scanRepos(ctx context.Context, q querier, query string, args ...any) ([]core.Repo, error) {
	rows, err := q.QueryContext(ctx, s.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []core.Repo{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *SQL) getRepo(ctx context.Context, q querier, hash string) (core.Repo, error) {
	r, err := scanRepo(q.QueryRowContext(ctx, s.q("SELECT "+repoCols+" FROM repos r WHERE r.hash = ?"+repoScope(ctx, "r.")), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return core.Repo{}, core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return r, err
}

func (s *SQL) ListRepos(ctx context.Context) ([]core.Repo, error) {
	return s.listRepos(ctx, "TRUE")
}

func (s *SQL) ListReadable(ctx context.Context) ([]core.Repo, error) {
	return s.listRepos(ctx, "r.url IS NOT NULL AND r.review = 'approved'")
}

// listRepos returns the repos matching where within ctx's workspace, in ListRepos order.
func (s *SQL) listRepos(ctx context.Context, where string) ([]core.Repo, error) {
	var out []core.Repo
	err := s.read(ctx, func(q querier) error {
		var err error
		out, err = s.scanRepos(ctx, q, "SELECT "+repoCols+" FROM repos r WHERE "+where+repoScope(ctx, "r.")+
			" ORDER BY r.name"+s.d.collate()+", r.hash")
		return err
	})
	return out, err
}

func (s *SQL) PublicRepos(ctx context.Context) ([]core.Repo, error) {
	return s.scanRepos(ctx, s.db, s.d.publicReposSQL()+" ORDER BY r.name"+s.d.collate()+", r.hash")
}

func (s *SQL) PublicRepo(ctx context.Context, hash string) (core.Repo, error) {
	r, err := scanRepo(s.db.QueryRowContext(ctx, s.q(s.d.publicReposSQL()+" AND r.hash = ?"), hash))
	if errors.Is(err, sql.ErrNoRows) {
		return core.Repo{}, core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return r, err
}

func (s *SQL) repoExists(ctx context.Context, q querier, hash string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, s.q("SELECT count(*) FROM repos WHERE hash = ?"+repoScope(ctx, "")), hash).Scan(&n)
	return n > 0, err
}

func (s *SQL) mustRepo(ctx context.Context, q querier, hash string) error {
	ok, err := s.repoExists(ctx, q, hash)
	if err != nil {
		return err
	}
	if !ok {
		return missingRepo(ctx, hash)
	}
	return nil
}

// approved is mustRepo, in the same one query, that also answers NotApproved for a repository
// whose review is pending or rejected: no card is filed, queued or picked there, and no rules
// are taken.
func (s *SQL) approved(ctx context.Context, q querier, repo string) error {
	var review string
	err := q.QueryRowContext(ctx, s.q("SELECT review FROM repos WHERE hash = ?"+repoScope(ctx, "")), repo).Scan(&review)
	if errors.Is(err, sql.ErrNoRows) {
		return missingRepo(ctx, repo)
	}
	if err != nil {
		return err
	}
	return core.CheckReview(repo, review)
}

// missingRepo is the answer for a repository ctx cannot see.
func missingRepo(ctx context.Context, hash string) error {
	// a workspace other than the default, or a grantee, answers a repo it cannot see as
	// missing, the same for one that does not exist, one of another workspace and one not granted
	limited := len(store.Grantees(ctx)) > 0
	if id, scoped := store.WorkspaceOf(ctx); limited || (scoped && id != core.DefaultWorkspace) {
		return core.Errorf(core.NotFound, "repository %s not found", hash)
	}
	return core.Errorf(core.Invalid, "unknown repository %s", hash)
}
