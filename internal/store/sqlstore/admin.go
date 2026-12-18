// The server-wide lists and counts of the CardOut admins, and their reviews of repositories.

package sqlstore

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"fmt"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// people is everyone who has signed in, with their account when it was not forgotten: the users,
// and the accounts from before user ids, whose id is 0 until they sign in again.
const people = "(SELECT u.user_id AS user_id, u.login AS login, COALESCE(a.name, '') AS name, COALESCE(a.avatar_url, '') AS avatar_url, " +
	"u.first_sign_in_at AS first_sign_in_at, u.last_sign_in_at AS last_sign_in_at, u.deactivated_at AS deactivated_at, u.deactivated_by AS deactivated_by, " +
	"a.login AS account FROM users u LEFT JOIN github_accounts a ON a.user_id = u.user_id " +
	"UNION ALL SELECT 0, o.login, o.name, o.avatar_url, NULL, NULL, NULL, NULL, o.login FROM github_accounts o WHERE o.user_id IS NULL)"

// userSQL reads people p as scanUser does; its arguments are the time now before each of
// sessions and tokens, conditions on the sessions and agent tokens counted with the arguments
// they take. Each is counted once per account, not once per row.
func userSQL(sessions, tokens string) string {
	return "SELECT p.user_id, p.login, p.name, p.avatar_url, p.first_sign_in_at, p.last_sign_in_at, p.deactivated_at, p.deactivated_by, " +
		"COALESCE(s.live, 0), COALESCE(t.live, 0) FROM " + people + " p " +
		"LEFT JOIN (SELECT login, COUNT(*) AS live FROM sessions WHERE expires_at > ?" + sessions + " GROUP BY login) s ON s.login = p.account " +
		"LEFT JOIN (SELECT user_id, COUNT(*) AS live FROM agent_tokens WHERE expires_at > ?" + tokens + " GROUP BY user_id) t ON t.user_id = p.user_id"
}

func scanUser(scan func(...any) error) (core.User, error) {
	var u core.User
	err := scan(&u.UserID, &u.Login, &u.Name, &u.AvatarURL, &u.FirstSignInAt, &u.LastSignInAt, &u.DeactivatedAt, &u.DeactivatedBy, &u.Sessions, &u.AgentTokens)
	return u, err
}

// filter is the WHERE conditions of an admin list with their arguments.
type filter struct {
	conds []string
	args  []any
}

func (f *filter) add(cond string, args ...any) {
	f.conds = append(f.conds, cond)
	f.args = append(f.args, args...)
}

// likeEscape makes a search text stand for itself in a LIKE pattern with ESCAPE '\'.
var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// search keeps the rows with text in one of cols, ignoring case; "" keeps every row. Both sides
// are lowered by the database, as SQLite lowers ASCII alone.
func (f *filter) search(text string, cols ...string) {
	if text == "" {
		return
	}
	pattern := "%" + likeEscape.Replace(text) + "%"
	conds, args := make([]string, len(cols)), make([]any, len(cols))
	for i, c := range cols {
		conds[i], args[i] = "lower("+c+`) LIKE lower(?) ESCAPE '\'`, pattern
	}
	f.add("("+strings.Join(conds, " OR ")+")", args...)
}

func (f *filter) where() string {
	if len(f.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.conds, " AND ")
}

// adminPage reads the page in picks of the rows f keeps, in order, with the query sel, whose own
// arguments are args, and counts those rows in from; both in one snapshot of the whole server.
// more, which may be nil, then reads the rest of the page.
func adminPage[T any](ctx context.Context, s *SQL, in core.AdminQuery, f filter, sel, from, order string, args []any,
	scan func(scan func(...any) error) (T, error), more func(ctx context.Context, q querier, page []T) error) ([]T, int, error) {
	ctx = store.Unscoped(ctx)
	limit := in.Limit
	if limit <= 0 {
		limit = core.DefaultAdminPage
	}
	args = append(append(args, f.args...), min(limit, core.MaxAdminPage), max(in.Offset, 0))
	out, total := []T{}, 0
	err := s.read(ctx, func(q querier) error {
		if err := q.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM "+from+f.where()), f.args...).Scan(&total); err != nil {
			return err
		}
		err := eachRow(ctx, q, s.q(sel+f.where()+" ORDER BY "+order+" LIMIT ? OFFSET ?"), func(row func(...any) error) error {
			v, err := scan(row)
			out = append(out, v)
			return err
		}, args...)
		if err != nil || more == nil || len(out) == 0 {
			return err
		}
		return more(ctx, q, out)
	})
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *SQL) AdminOverview(ctx context.Context) (core.AdminOverview, error) {
	ctx = store.Unscoped(ctx)
	var out core.AdminOverview
	now := s.stamp()
	err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, s.q("SELECT (SELECT COUNT(*) FROM "+people+" p), "+
			"(SELECT COUNT(*) FROM users WHERE deactivated_at IS NOT NULL), "+
			"(SELECT COUNT(*) FROM workspaces), "+
			"(SELECT COUNT(*) FROM workspaces WHERE state = '"+core.StateGrace+"'), "+
			"(SELECT COUNT(*) FROM workspaces WHERE state = '"+core.StateReadOnly+"'), "+
			"(SELECT COUNT(*) FROM repos), "+
			"(SELECT COUNT(*) FROM repos WHERE url IS NOT NULL AND read_status = '"+core.ReadUnreadable+"'), "+
			"(SELECT COUNT(*) FROM repos WHERE review = '"+core.ReviewPending+"'), "+
			"(SELECT COUNT(*) FROM cards), "+
			"(SELECT COUNT(*) FROM sessions WHERE expires_at > ?), "+
			"(SELECT COUNT(*) FROM agent_tokens WHERE expires_at > ?)"), now, now).
			Scan(&out.Users.Total, &out.Users.Deactivated, &out.Workspaces.Total, &out.Workspaces.Grace, &out.Workspaces.ReadOnly,
				&out.Repos.Total, &out.Repos.Unreadable, &out.PendingRepos, &out.Cards, &out.Sessions, &out.AgentTokens)
	})
	return out, err
}

func (s *SQL) AdminUsers(ctx context.Context, in core.AdminQuery) ([]core.User, int, error) {
	var f filter
	f.search(in.Search, "p.login", "p.name")
	switch in.State {
	case core.UserActive:
		f.add("p.deactivated_at IS NULL")
	case core.UserDeactivated:
		f.add("p.deactivated_at IS NOT NULL")
	}
	now := s.stamp()
	return adminPage(ctx, s, in, f, userSQL("", ""), people+" p", "lower(p.login)"+s.d.collate()+", p.user_id, p.login"+s.d.collate(),
		[]any{now, now}, scanUser, nil)
}

func (s *SQL) AdminUser(ctx context.Context, user int64) (core.UserDetail, error) {
	ctx = store.Unscoped(ctx)
	out := core.UserDetail{Workspaces: []core.UserWorkspace{}, Borrowing: []core.BorrowingRepo{}}
	err := s.read(ctx, func(q querier) error {
		var err error
		if out.User, err = s.user(ctx, q, user); err != nil {
			return err
		}
		// another owner who is deactivated too looks after nothing, so they do not count, nor
		// does an owner row without a user id, which nobody holds
		err = eachRow(ctx, q, s.q("SELECT w.slug, w.name, m.role, m.role = 'owner' AND NOT EXISTS (SELECT 1 FROM members o "+
			"WHERE o.workspace_id = m.workspace_id AND o.role = 'owner' AND o.user_id <> m.user_id AND NOT "+deactivated("o.user_id")+") "+
			"FROM members m JOIN workspaces w ON w.id = m.workspace_id WHERE m.user_id = ? ORDER BY w.slug"+s.d.collate()), func(scan func(...any) error) error {
			var w core.UserWorkspace
			err := scan(&w.Slug, &w.Name, &w.Role, &w.SoleOwner)
			out.Workspaces = append(out.Workspaces, w)
			return err
		}, user)
		if err != nil {
			return err
		}
		return eachRow(ctx, q, s.q("SELECT r.hash, r.name, w.slug FROM repos r JOIN workspaces w ON w.id = r.workspace_id "+
			"JOIN github_accounts a ON a.login = r.token_login WHERE a.user_id = ? AND r.token_cipher IS NULL AND "+lends+
			" ORDER BY r.name"+s.d.collate()+", r.hash"), func(scan func(...any) error) error {
			var r core.BorrowingRepo
			err := scan(&r.Hash, &r.Name, &r.Workspace)
			out.Borrowing = append(out.Borrowing, r)
			return err
		}, user)
	})
	if err != nil {
		return core.UserDetail{}, err
	}
	return out, nil
}

func (s *SQL) AdminRepos(ctx context.Context, in core.AdminQuery) ([]core.AdminRepo, int, error) {
	var f filter
	f.search(in.Search, "r.name", "r.url")
	if in.Workspace != "" {
		f.add("r.workspace_id IN (SELECT id FROM workspaces WHERE slug = ?)", in.Workspace)
	}
	switch in.Status {
	case "":
	case core.ReadNoURL: // what scanRepo derives for a repository without a URL
		f.add("r.url IS NULL")
	default:
		f.add("r.url IS NOT NULL AND r.read_status = ?", in.Status)
	}
	if in.Repo != "" {
		f.add("r.hash = ?", in.Repo)
	}
	if in.Review != "" {
		f.add("r.review = ?", in.Review)
	}
	return adminPage(ctx, s, in, f, adminRepoSQL, "repos r", "r.name"+s.d.collate()+", r.hash", nil, scanAdminRepo, nil)
}

// adminRepoSQL reads repos r as scanAdminRepo does: what AdminRepo shows alone, derived as
// scanRepo derives it; the rules are not read.
const adminRepoSQL = "SELECT r.hash, r.name, r.url, w.slug, r.read_status, r.last_read_error, r.last_check_at, " +
	"(r.token_cipher IS NOT NULL), (r.token_login IS NOT NULL), " + linkDeactivatedSQL +
	", r.review, r.review_requested_by, r.review_requested_at, r.reviewed_by, r.reviewed_at FROM repos r JOIN workspaces w ON w.id = r.workspace_id"

// DecideRepo holds reposLock, which every change of a repo's URL holds too: an import that
// replaces the repo, and the patch that gives it its first one.
func (s *SQL) DecideRepo(ctx context.Context, hash, url string, approve bool, by core.Actor) (core.AdminRepo, bool, error) {
	// the hash is a lock key below: another lock's name in its place would take the locks out of order
	if !core.ValidHash(hash) {
		return core.AdminRepo{}, false, core.Errorf(core.NotFound, "repository not found")
	}
	if url == "" {
		return core.AdminRepo{}, false, core.Errorf(core.Invalid, "url must be the repository URL the decision is about")
	}
	review, action := core.ReviewRejected, core.AuditRepoReject
	if approve {
		review, action = core.ReviewApproved, core.AuditRepoApprove
	}
	ctx = store.Unscoped(ctx)
	var out core.AdminRepo
	changed := false
	err := s.writeAlways(ctx, reposLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, hash); err != nil {
			return err
		}
		read := func() error {
			var err error
			out, err = scanAdminRepo(tx.QueryRowContext(ctx, s.q(adminRepoSQL+" WHERE r.hash = ?"), hash).Scan)
			return err
		}
		if err := read(); errors.Is(err, sql.ErrNoRows) {
			return core.Errorf(core.NotFound, "repository %s not found", hash)
		} else if err != nil {
			return err
		}
		switch {
		case out.URL == nil:
			return core.Errorf(core.Conflict, "repository %s has no URL to review", hash)
		case *out.URL != url:
			return core.Errorf(core.Conflict, "repository %s now has the URL %s, not the one this decision is about", hash, *out.URL)
		case out.Review == review:
			return nil
		case out.Review == core.ReviewApproved:
			return core.Errorf(core.Conflict, "repository %s is already approved; it can no longer be rejected", hash)
		}
		if _, err := tx.ExecContext(ctx, s.q("UPDATE repos SET review = ?, reviewed_by = ?, reviewed_at = ? WHERE hash = ?"),
			review, cmp.Or(by.Member, by.Name), s.stamp(), hash); err != nil {
			return err
		}
		var workspace int64
		if err := tx.QueryRowContext(ctx, s.q("SELECT workspace_id FROM repos WHERE hash = ?"), hash).Scan(&workspace); err != nil {
			return err
		}
		// in the workspace's own log, and in the server-wide one as every change of a CardOut admin
		for _, log := range []int64{workspace, 0} {
			if err := s.auditBy(ctx, tx, log, by, action, map[string]string{"workspace": out.Workspace, "repo": hash, "url": url}); err != nil {
				return err
			}
		}
		changed = true
		return read()
	})
	if err != nil {
		return core.AdminRepo{}, false, err
	}
	return out, changed, nil
}

func scanAdminRepo(scan func(...any) error) (core.AdminRepo, error) {
	var r core.AdminRepo
	var checkAt sql.NullString
	var own, linked bool
	if err := scan(&r.Hash, &r.Name, &r.URL, &r.Workspace, &r.ReadStatus, &r.LastReadError, &checkAt, &own, &linked, &r.LinkDeactivated,
		&r.Review, &r.ReviewRequestedBy, &r.ReviewRequestedAt, &r.ReviewedBy, &r.ReviewedAt); err != nil {
		return r, err
	}
	if r.URL == nil {
		r.ReadStatus = core.ReadNoURL
	}
	r.TokenSource = tokenSource(own, linked, r.LinkDeactivated)
	var err error
	if r.LastCheckAt, _, err = lastCheck(checkAt, r.ReadStatus); err != nil {
		return r, fmt.Errorf("repo %s last check: %w", r.Hash, err)
	}
	return r, nil
}

// listedWorkspace is a row of AdminWorkspaces with the id its owners are read by.
type listedWorkspace struct {
	id int64
	core.AdminWorkspace
}

func (s *SQL) AdminWorkspaces(ctx context.Context, in core.AdminQuery) ([]core.AdminWorkspace, int, error) {
	var f filter
	f.search(in.Search, "w.slug", "w.name")
	// a plan that is not defined holds its workspaces to PlanFree's limits, as workspacePlan
	page, total, err := adminPage(ctx, s, in, f, "SELECT w.id, w.slug, w.name, w.created_at, w.state, w.grace_until, w.plan, p.max_repos, p.max_members, p.max_cards, "+
		"(SELECT COUNT(*) FROM repos r WHERE r.workspace_id = w.id), (SELECT COUNT(*) FROM members m WHERE m.workspace_id = w.id), "+
		"(SELECT COUNT(*) FROM cards c JOIN repos r ON r.hash = c.repo WHERE r.workspace_id = w.id) FROM workspaces w "+
		"LEFT JOIN plans p ON p.name = COALESCE((SELECT d.name FROM plans d WHERE d.name = w.plan), '"+core.PlanFree+"')",
		"workspaces w", "w.slug"+s.d.collate(), nil, scanListedWorkspace, s.listedOwners)
	if err != nil {
		return nil, 0, err
	}
	out := make([]core.AdminWorkspace, len(page))
	for i, w := range page {
		out[i] = w.AdminWorkspace
	}
	return out, total, nil
}

func scanListedWorkspace(scan func(...any) error) (listedWorkspace, error) {
	var w listedWorkspace
	var repos, members, cards sql.NullInt64
	err := scan(&w.id, &w.Workspace, &w.Name, &w.CreatedAt, &w.State, &w.GraceUntil, &w.Plan.Name, &repos, &members, &cards,
		&w.Usage.Repos, &w.Usage.Members, &w.Usage.Cards)
	w.Plan.MaxRepos, w.Plan.MaxMembers, w.Plan.MaxCards = limit(repos), limit(members), limit(cards)
	w.Owners = []string{}
	return w, err
}

// listedOwners fills in the owners of a page of workspaces with one query.
func (s *SQL) listedOwners(ctx context.Context, q querier, page []listedWorkspace) error {
	at, ids := make(map[int64]int, len(page)), make([]string, len(page))
	for i, w := range page {
		at[w.id], ids[i] = i, strconv.FormatInt(w.id, 10)
	}
	return eachRow(ctx, q, "SELECT workspace_id, login FROM members WHERE role = 'owner' AND workspace_id IN ("+strings.Join(ids, ", ")+
		") ORDER BY login"+s.d.collate(), func(scan func(...any) error) error {
		var id int64
		var login string
		if err := scan(&id, &login); err != nil {
			return err
		}
		w := &page[at[id]]
		w.Owners = append(w.Owners, login)
		return nil
	})
}
