// Who may add a repository without a CardOut admin's approval.

package auth

import (
	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// RepoReview decides which repositories wait for a CardOut admin's approval before the server
// works with them; a nil *RepoReview lets every one in.
type RepoReview struct{ admins *Admins }

// NewRepoReview reviews the repositories of everyone but admins.
func NewRepoReview(admins *Admins) *RepoReview { return &RepoReview{admins: admins} }

// Needs reports whether a repository c's request adds, or gives its first URL, starts pending:
// unless it comes from the board session of a CardOut admin or with the server's own bearer token.
// Any agent token's does, an admin's included, as an agent acts without its person looking on.
func (r *RepoReview) Needs(c *gin.Context) bool {
	who, _ := reqctx.CallerOf(c)
	return r.needs(who, reqctx.Cred(c))
}

// needs is Needs for a request of who authenticated by cred.
func (r *RepoReview) needs(who reqctx.Caller, cred string) bool {
	switch {
	case r == nil || cred == reqctx.CredBearer:
		return false
	case cred == reqctx.CredSession:
		return !r.admins.Is(who)
	}
	return true
}
