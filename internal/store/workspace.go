package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Workspace is a tenant as one of its members sees it.
type Workspace struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Role      string `json:"role"` // the caller's role in it; "" for the default workspace without a member row
	CreatedAt string `json:"createdAt"`
}

// NewWorkspace is a workspace to create, owned by OwnerID.
type NewWorkspace struct {
	Slug    string
	Name    string // blank = Slug
	OwnerID int64  // the creating GitHub user id, who becomes its owner
	Owner   string // OwnerID's login, for display
	Limit   int    // how many workspaces OwnerID may own; 0 or less turns creating off
}

// Roles of a workspace member.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleViewer = "viewer"
)

// DefaultGitHosts are the hosts a repository may use while workspaces are shared and no
// hosts were set.
var DefaultGitHosts = []string{"github.com"}

// MaxWorkspaceName bounds a workspace's display name.
const MaxWorkspaceName = 100

// slugPattern: 3–40 characters of [a-z0-9-], starting with a letter.
var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)

// validSlug reports whether slug may be a workspace's slug.
func validSlug(slug string) bool { return slugPattern.MatchString(slug) }

// workspacesLock is the write lock of creating and deleting workspaces.
const workspacesLock = "workspaces"

func (s *SQL) ListWorkspaces(ctx context.Context, user int64) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, s.q("SELECT w.slug, w.name, COALESCE(m.role, ''), w.created_at FROM workspaces w "+
		"LEFT JOIN members m ON m.workspace_id = w.id AND m.user_id = ? WHERE w.id = ? OR m.user_id IS NOT NULL ORDER BY w.id"),
		user, DefaultWorkspace)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.Slug, &w.Name, &w.Role, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *SQL) CreateWorkspace(ctx context.Context, in NewWorkspace) (Workspace, error) {
	if in.OwnerID <= 0 {
		return Workspace{}, fail(Forbidden, "sign in with GitHub to create a workspace")
	}
	if in.Limit <= 0 {
		return Workspace{}, fail(Quota, "creating workspaces is turned off on this server")
	}
	if !validSlug(in.Slug) {
		return Workspace{}, fail(Invalid, "slug must be 3 to 40 characters of a-z, 0-9 and -, starting with a letter")
	}
	name := in.Name
	if strings.TrimSpace(name) == "" {
		name = in.Slug
	}
	name, err := requireText(name, "name", MaxWorkspaceName)
	if err != nil {
		return Workspace{}, err
	}
	if s.single {
		return Workspace{}, fail(Conflict, "more than one workspace needs PostgreSQL")
	}
	w := Workspace{Slug: in.Slug, Name: name, Role: RoleOwner, CreatedAt: s.now().UTC().Format(timeLayout)}
	err = s.write(ctx, workspacesLock, func(tx *sql.Tx) error {
		var taken int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM workspaces WHERE slug = ?"), in.Slug).Scan(&taken); err != nil {
			return err
		}
		if taken > 0 {
			return fail(Conflict, "workspace %s already exists", in.Slug)
		}
		var owned int
		if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM members WHERE user_id = ? AND role = ? AND workspace_id <> ?"),
			in.OwnerID, RoleOwner, DefaultWorkspace).Scan(&owned); err != nil {
			return err
		}
		if owned >= in.Limit {
			return fail(Quota, "you already own %d workspaces, the most this server allows", owned)
		}
		var id int64
		if err := tx.QueryRowContext(ctx, s.q("INSERT INTO workspaces (slug, name, created_at) VALUES (?, ?, ?) RETURNING id"),
			w.Slug, w.Name, w.CreatedAt).Scan(&id); err != nil {
			return err
		}
		if s.box != nil {
			if _, err := s.dataKey(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.q("INSERT INTO members (workspace_id, user_id, login, role) VALUES (?, ?, ?, ?)"),
			id, in.OwnerID, in.Owner, RoleOwner); err != nil {
			return err
		}
		return s.audit(ctx, tx, id, AuditWorkspaceCreate, map[string]any{"slug": w.Slug, "name": w.Name, "owner": in.Owner, "ownerId": in.OwnerID})
	})
	if err != nil {
		return Workspace{}, err
	}
	return w, nil
}

func (s *SQL) DeleteWorkspace(ctx context.Context, slug, confirm string, user int64) error {
	return s.writeAlways(ctx, workspacesLock, func(tx *sql.Tx) error {
		if err := s.d.lock(ctx, tx, reposLock); err != nil {
			return err
		}
		var id int64
		var role sql.NullString
		err := tx.QueryRowContext(ctx, s.q("SELECT w.id, m.role FROM workspaces w LEFT JOIN members m ON m.workspace_id = w.id AND m.user_id = ? WHERE w.slug = ?"),
			user, slug).Scan(&id, &role)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && id != DefaultWorkspace && !role.Valid) {
			return fail(NotFound, "workspace %s not found", slug)
		}
		if err != nil {
			return err
		}
		switch {
		case id == DefaultWorkspace:
			return fail(Conflict, "the default workspace cannot be deleted")
		case role.String != RoleOwner:
			return fail(Forbidden, "only an owner of workspace %s can delete it", slug)
		case confirm != slug:
			return fail(Invalid, "confirm the deletion with the workspace slug %s", slug)
		}
		hashes, err := s.workspaceRepos(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, h := range hashes {
			if err := s.d.lock(ctx, tx, h); err != nil {
				return err
			}
			if err := s.deleteRepo(ctx, tx, h); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM repo_grants WHERE workspace_id = ?"), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM agent_tokens WHERE workspace_id = ?"), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM installations WHERE workspace_id = ?"), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q("DELETE FROM members WHERE workspace_id = ?"), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.q("DELETE FROM workspaces WHERE id = ?"), id); err != nil {
			return err
		}
		return s.audit(ctx, tx, 0, AuditWorkspaceDelete, map[string]any{"slug": slug, "workspaceId": id, "repos": len(hashes)})
	})
}

func (s *SQL) workspaceRepos(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.q("SELECT hash FROM repos WHERE workspace_id = ? ORDER BY hash"), id)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *SQL) CheckGitHost(ctx context.Context, workspace, host string) error {
	id, err := s.WorkspaceID(ctx, workspace)
	if err != nil {
		return err
	}
	return s.gitHost(ctx, s.db, id, host)
}

func (s *SQL) WorkspaceID(ctx context.Context, slug string) (int64, error) {
	if slug == "" {
		return DefaultWorkspace, nil
	}
	var id int64
	err := s.db.QueryRowContext(ctx, s.q("SELECT id FROM workspaces WHERE slug = ?"), slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fail(NotFound, "workspace %s not found", slug)
	}
	return id, err
}

// gitHost fails with Invalid when the server has more than one workspace, or workspace is not
// the default one, and host is not one of the allowed git hosts. A server with only the default
// workspace keeps ParseRepoURL's rules alone. A missing workspace is NotFound.
func (s *SQL) gitHost(ctx context.Context, q querier, workspace int64, host string) error {
	var found, total int
	if err := q.QueryRowContext(ctx, s.q("SELECT (SELECT COUNT(*) FROM workspaces WHERE id = ?), (SELECT COUNT(*) FROM workspaces)"),
		workspace).Scan(&found, &total); err != nil {
		return err
	}
	if found == 0 {
		return fail(NotFound, "workspace %d not found", workspace)
	}
	if workspace == DefaultWorkspace && total <= 1 {
		return nil
	}
	hosts := s.gitHosts
	if len(hosts) == 0 {
		hosts = DefaultGitHosts
	}
	if slices.Contains(hosts, strings.ToLower(host)) {
		return nil
	}
	return fail(Invalid, "repository host %s is not allowed: with more than one workspace a repository must be on %s (CARDOUT_GIT_HOSTS)",
		host, strings.Join(hosts, ", "))
}
