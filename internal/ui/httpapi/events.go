// The event streams of the API: who their caller is, and what they still reach.

package httpapi

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// events streams a repo's Changes as Server-Sent Events.
func (a *api) events(c *gin.Context) { a.streams.Repo(c, c.Param("hash"), a) }

// allEvents streams the Changes of every repo as Server-Sent Events.
func (a *api) allEvents(c *gin.Context) { a.streams.All(c, a) }

// Member is the caller's key among the open streams (sse.Viewer).
func (a *api) Member(c *gin.Context) string {
	who := a.caller(c)
	return notify.MemberKey(who.ID, who.Login)
}

// Reach reads the caller's role in the stream's workspace again and returns base limited to the
// repos they now see (sse.Viewer): NotFound when they are no longer a member, their session is
// signed out or expired, or their agent token is revoked or expired.
func (a *api) Reach(c *gin.Context, base context.Context) (context.Context, error) {
	if reqctx.Cred(c) == reqctx.CredSession && a.au != nil {
		ck, err := c.Request.Cookie(auth.SessionCookie)
		if err != nil {
			return nil, &core.Error{Code: core.NotFound, Message: "no session"}
		}
		s, err := a.au.Lookup(base, ck.Value)
		if err != nil {
			return nil, err
		}
		reqctx.SetCaller(c, a.au.Caller(s))
	}
	if who := a.caller(c); who.Token != nil {
		_, value, _ := strings.Cut(c.Request.Header.Get("Authorization"), " ")
		t, err := a.st.AgentTokenAuth(base, value)
		if err != nil {
			return nil, err
		}
		who.Token = &t
		reqctx.SetCaller(c, who)
	}
	role, err := a.role(base, c, routeSlug(c))
	if err != nil {
		return nil, err
	}
	return a.limit(base, c, role), nil
}
