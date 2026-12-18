package auth_test

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestRepoReviewNeeds: only an admin's session and the static bearer skip the review; the server's
// owner is an admin only while CARDOUT_ADMINS lists nobody.
func TestRepoReviewNeeds(t *testing.T) {
	gh := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{"hubot": {ID: 7, Login: "hubot"}}}
	listed, unlisted := auth.NewRepoReview(uitest.Admins(t, gh, "hubot")), auth.NewRepoReview(nil)
	owner, hubot := reqctx.Caller{ID: 1, Login: "octocat", Owner: true}, reqctx.Caller{ID: 7, Login: "hubot"}
	agent := hubot
	agent.Token = &core.TokenAuth{}
	for _, tc := range []struct {
		name   string
		review *auth.RepoReview
		who    reqctx.Caller
		cred   string
		want   bool
	}{
		{"off", nil, reqctx.Caller{ID: 9}, reqctx.CredSession, false},
		{"admin's session", listed, hubot, reqctx.CredSession, false},
		{"admin's agent", listed, agent, reqctx.CredAgent, true},
		{"owner's session, not listed", listed, owner, reqctx.CredSession, true},
		{"owner's session, nobody listed", unlisted, owner, reqctx.CredSession, false},
		{"member's session, nobody listed", unlisted, hubot, reqctx.CredSession, true},
		{"static bearer", listed, owner, reqctx.CredBearer, false},
		{"no credential", unlisted, owner, "", true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		reqctx.Authenticate(c, core.Actor{}, tc.who, tc.cred)
		if got := tc.review.Needs(c); got != tc.want {
			t.Errorf("%s: Needs = %v, want %v", tc.name, got, tc.want)
		}
	}
}
