// Importing a board file into one workspace, with its preview and its audit row.

package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// importRefusal is a refused import's reasons; quota is set when each is a plan limit.
type importRefusal struct {
	reasons []string
	quota   bool
}

// ImportWorkspace reads a board file from r and imports its repositories into workspace,
// whatever workspace the file names: ImportBoard's checks, plus a repository whose hash another
// workspace holds is always refused, one already in workspace is refused unless opt replaces it
// with Confirm naming workspace's slug, and the result must stay within workspace's plan. Any
// refusal refuses the whole file. A dry run answers the preview, refusals included, and writes
// nothing; any other import, refused or not, is recorded in workspace's audit log as the actor
// AuditAs put in ctx. NotFound when ctx is scoped to another workspace.
func (s *SQL) ImportWorkspace(ctx context.Context, workspace int64, r io.Reader, opt core.WorkspaceImport) (core.ImportPreview, error) {
	if scoped, ok := store.WorkspaceOf(ctx); ok && scoped != workspace {
		return core.ImportPreview{}, core.Errorf(core.NotFound, "workspace not found")
	}
	opt.OnConflict = cmp.Or(opt.OnConflict, core.OnConflictRefuse)
	b, err := readWorkspaceBoard(r, opt)
	var p core.ImportPreview
	if err == nil {
		p, err = s.importWorkspace(ctx, workspace, b, opt)
	}
	if opt.DryRun {
		return p, err
	}
	if err == nil {
		return p, nil
	}
	detail := importDetail("refused", b, p, opt)
	detail["reason"] = importReason(err)
	// unscoped as the import is: its own write may be what failed, and the row is workspace's alone
	if aerr := s.writeAlways(store.Unscoped(ctx), workspacesLock, func(tx *sql.Tx) error {
		return s.audit(ctx, tx, workspace, core.AuditWorkspaceImport, detail)
	}); aerr != nil {
		return p, errors.Join(err, aerr)
	}
	return p, err
}

// readWorkspaceBoard parses and checks the file, dropping each repository's workspace: an
// import goes to the workspace it is sent to.
func readWorkspaceBoard(r io.Reader, opt core.WorkspaceImport) (core.BoardFile, error) {
	if opt.OnConflict != core.OnConflictRefuse && opt.OnConflict != core.OnConflictReplace {
		return core.BoardFile{}, core.Errorf(core.Invalid, "on_conflict must be %s or %s", core.OnConflictRefuse, core.OnConflictReplace)
	}
	b, err := core.ReadBoard(r)
	if _, ok := errors.AsType[*core.Error](err); err != nil && !ok {
		return core.BoardFile{}, &readError{err}
	}
	if err != nil {
		return core.BoardFile{}, err
	}
	for i := range b.Repositories {
		b.Repositories[i].Workspace = ""
	}
	if err := core.ValidateBoard(b); err != nil {
		return core.BoardFile{}, err
	}
	return b, nil
}

// importReason is the audit log's reason for a refused import: the store's own message, or
// that the file could not be read, never a database error's text.
func importReason(err error) string {
	if e, ok := errors.AsType[*core.Error](err); ok {
		return e.Message
	}
	if _, ok := errors.AsType[*readError](err); ok {
		return err.Error()
	}
	return "internal error"
}

// readError is a failure to read the file itself, such as a body over the server's limit.
type readError struct{ err error }

func (e *readError) Error() string { return "the file could not be read: " + e.err.Error() }
func (e *readError) Unwrap() error { return e.err }

func (s *SQL) importWorkspace(ctx context.Context, workspace int64, b core.BoardFile, opt core.WorkspaceImport) (core.ImportPreview, error) {
	ctx = store.Unscoped(ctx)
	if opt.DryRun {
		var p core.ImportPreview
		err := s.read(ctx, func(q querier) error {
			var err error
			p, _, _, err = s.planImport(ctx, q, workspace, b, opt)
			return err
		})
		return p, err
	}
	var p core.ImportPreview
	err := s.writeIn(ctx, workspace, workspacesLock, func(tx *sql.Tx) error {
		for _, key := range []string{reposLock, "cards:" + strconv.FormatInt(workspace, 10)} {
			if err := s.d.lock(ctx, tx, key); err != nil {
				return err
			}
		}
		if s.d.name() == "sqlite" {
			if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
				return err
			}
		}
		var refused importRefusal
		var replace []string
		var err error
		p, replace, refused, err = s.planImport(ctx, tx, workspace, b, opt)
		if err != nil {
			return err
		}
		if len(refused.reasons) > 0 {
			code := core.Conflict
			if refused.quota {
				code = core.Quota
			}
			return core.Errorf(code, "import refused: %s", strings.Join(refused.reasons, "; "))
		}
		if err := s.writeImport(ctx, tx, workspace, b, replace); err != nil {
			return err
		}
		if _, err := s.settle(ctx, tx, workspace); err != nil {
			return err
		}
		return s.audit(ctx, tx, workspace, core.AuditWorkspaceImport, importDetail("imported", b, p, opt))
	})
	return p, err
}

// importDetail is a workspace.import audit row's detail: what became of the import, how it
// treated conflicts, the repositories and cards the file held, and how many it added and replaced.
func importDetail(outcome string, b core.BoardFile, p core.ImportPreview, opt core.WorkspaceImport) map[string]any {
	cards := 0
	for _, r := range b.Repositories {
		cards += len(r.Cards)
	}
	return map[string]any{"outcome": outcome, "onConflict": opt.OnConflict, "repos": len(b.Repositories), "cards": cards,
		"added": len(p.Added), "replaced": len(p.Replaced)}
}

// planImport answers what b would add to and replace in workspace, every reason it is refused,
// and the hashes to delete before it is written.
func (s *SQL) planImport(ctx context.Context, q querier, workspace int64, b core.BoardFile, opt core.WorkspaceImport) (core.ImportPreview, []string, importRefusal, error) {
	p := core.ImportPreview{DryRun: opt.DryRun, Added: []core.ImportedRepo{}, Replaced: []core.ImportedRepo{}, Refused: []string{}}
	var refused importRefusal
	var replace []string
	var slug, state string
	if err := q.QueryRowContext(ctx, s.q("SELECT slug, state FROM workspaces WHERE id = ?"), workspace).Scan(&slug, &state); errors.Is(err, sql.ErrNoRows) {
		return p, nil, refused, core.Errorf(core.NotFound, "workspace not found")
	} else if err != nil {
		return p, nil, refused, err
	}
	// only a dry run gets here read only: the import's own write refuses it first
	if state == core.StateReadOnly {
		refused.reasons = append(refused.reasons, fmt.Sprintf("workspace %s is read only", slug))
	}
	if opt.OnConflict == core.OnConflictReplace && opt.Confirm != slug {
		refused.reasons = append(refused.reasons, fmt.Sprintf("on_conflict=%s needs confirm set to this workspace's slug %s", core.OnConflictReplace, slug))
	}
	exists := false
	replaced := map[string]bool{}
	for _, r := range b.Repositories {
		in := core.ImportedRepo{Hash: r.Hash, Name: r.Name, Cards: len(r.Cards)}
		var owner int64
		err := q.QueryRowContext(ctx, s.q("SELECT workspace_id, (SELECT COUNT(*) FROM cards WHERE repo = repos.hash) FROM repos WHERE hash = ?"),
			r.Hash).Scan(&owner, &in.CurrentCards)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			p.Added = append(p.Added, in)
		case err != nil:
			return p, nil, refused, err
		case owner != workspace:
			// nor that another workspace holds it, let alone which: a dry run would otherwise
			// tell which hashes other workspaces on this server have
			refused.reasons = append(refused.reasons, fmt.Sprintf("repository %s cannot be imported here", r.Hash))
		default:
			p.Replaced = append(p.Replaced, in)
			if opt.OnConflict == core.OnConflictReplace {
				replace = append(replace, r.Hash)
				replaced[r.Hash] = true
			} else {
				exists = true
				refused.reasons = append(refused.reasons, fmt.Sprintf("repository %s already exists", r.Hash))
			}
		}
	}
	if exists {
		refused.reasons = append(refused.reasons, fmt.Sprintf("pass on_conflict=%s with confirm=%s to replace a repository that already exists", core.OnConflictReplace, slug))
	}
	for _, r := range b.Repositories {
		if r.URL == nil {
			continue
		}
		// held to the allowed git hosts as CreateRepo is: the server reads every URL it is given
		u, err := core.ParseRepoURL(*r.URL)
		if err != nil {
			return p, nil, refused, err
		}
		if err := s.gitHost(ctx, q, workspace, u.Host); err != nil {
			e, ok := errors.AsType[*core.Error](err)
			if !ok || e.Code != core.Invalid {
				return p, nil, refused, err
			}
			refused.reasons = append(refused.reasons, e.Message)
			continue
		}
		var other string
		err = q.QueryRowContext(ctx, s.q("SELECT hash FROM repos WHERE workspace_id = ? AND url = ?"), workspace, *r.URL).Scan(&other)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p, nil, refused, err
		}
		if err == nil && other != r.Hash && !replaced[other] {
			refused.reasons = append(refused.reasons, fmt.Sprintf("repository URL %s is already %s", *r.URL, other))
		}
	}
	u, err := s.usage(ctx, q, workspace)
	if err != nil {
		return p, nil, refused, err
	}
	p.Repos, p.Cards = u.Repos+len(p.Added), u.Cards
	for _, r := range p.Added {
		p.Cards += r.Cards
	}
	if opt.OnConflict == core.OnConflictReplace {
		for _, r := range p.Replaced {
			p.Cards += r.Cards - r.CurrentCards
		}
	}
	plan, err := s.workspacePlan(ctx, q, workspace)
	if err != nil {
		return p, nil, refused, err
	}
	other := len(refused.reasons) > 0
	for _, l := range []struct {
		max  *int
		have int
		what string
	}{{plan.MaxRepos, p.Repos, "repositories"}, {plan.MaxCards, p.Cards, "cards"}} {
		if l.max != nil && l.have > *l.max {
			refused.reasons = append(refused.reasons, fmt.Sprintf("the %s plan allows %d %s, and this import would make %d", plan.Name, *l.max, l.what, l.have))
			refused.quota = !other
		}
	}
	p.Refused = append(p.Refused, refused.reasons...)
	return p, replace, refused, nil
}

// writeImport deletes the repositories b replaces and writes b's into workspace, as
// ImportBoard's importTx does. A file carries no token, so without a GitHub App installation
// linked to workspace each repository it writes needs re-linking. Unlike the operator's import,
// it drops what the file cannot vouch for: each card's pick, whose token it does not carry, and
// each card's GitHub issue link, which the issue sync would comment on and close. Rules that make
// a repository public are written with a repo.visibility row naming the importer.
func (s *SQL) writeImport(ctx context.Context, tx *sql.Tx, workspace int64, b core.BoardFile, replace []string) error {
	public := map[string]bool{}
	for _, hash := range replace {
		var rules sql.NullString
		err := tx.QueryRowContext(ctx, s.q("SELECT rules FROM repo_rules WHERE repo = ?"), hash).Scan(&rules)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		public[hash] = wasPublic(rules)
		if err := s.deleteRepo(ctx, tx, hash); err != nil {
			return err
		}
	}
	var installed int
	if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM installations WHERE workspace_id = ?"), workspace).Scan(&installed); err != nil {
		return err
	}
	for _, r := range b.Repositories {
		if err := s.insertRepo(ctx, tx, workspace, r); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+
			", issue_number = NULL, issue_url = NULL, issue_sync_seq = 0, issue_sync_error = NULL, issue_sync_attempts = 0, issue_sync_at = NULL WHERE repo = ?"),
			r.Hash); err != nil {
			return err
		}
		if r.Rules != nil && r.Rules.Visibility == "public" && !public[r.Hash] {
			if err := s.audit(ctx, tx, workspace, core.AuditRepoVisibility,
				map[string]string{"repo": r.Hash, "source": "import", "from": "private", "to": "public"}); err != nil {
				return err
			}
		}
		if installed == 0 {
			if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET needs_relink = ? WHERE hash = ?"), true, r.Hash); err != nil {
				return err
			}
		}
		if b.Version == core.LegacyBoardVersion {
			if err := keepLegacyMerged(ctx, tx, s.q, r.Hash); err != nil {
				return err
			}
		}
		if _, err := s.resetEmptyGoals(ctx, tx, "repo = ?", r.Hash); err != nil {
			return err
		}
	}
	return nil
}
