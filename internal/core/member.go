// Workspace members and who may manage them.

package core

// Member is one person in a workspace, identified by their GitHub user id: a login can be
// renamed and then taken by someone else, so Login is only for display and follows sign-ins.
type Member struct {
	UserID int64  `json:"userId"`
	Login  string `json:"login"`
	Role   string `json:"role"`
}

// ValidRole reports whether role is one of the four member roles.
func ValidRole(role string) bool {
	switch role {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	}
	return false
}

// MayManage fails with Forbidden unless by may give or take role (and a member's current one):
// owners manage everyone, admins everyone but owners.
func MayManage(by string, roles ...string) error {
	switch by {
	case RoleOwner:
		return nil
	case RoleAdmin:
		for _, r := range roles {
			if r == RoleOwner {
				return Errorf(Forbidden, "only an owner can make or change an owner")
			}
		}
		return nil
	}
	return Errorf(Forbidden, "only an owner or admin can manage members")
}
