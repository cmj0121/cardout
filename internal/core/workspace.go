// Workspaces, their roles and their slugs.

package core

import "regexp"

// DefaultWorkspace is the id of the workspace slugged "default": it owns every repo created
// before workspaces, and every repo created without one.
const DefaultWorkspace int64 = 1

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
	Admin   bool   // OwnerID is a listed CardOut admin: creates, uncapped, while Limit turns creating off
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

// ValidSlug reports whether slug may be a workspace's slug.
func ValidSlug(slug string) bool { return slugPattern.MatchString(slug) }
