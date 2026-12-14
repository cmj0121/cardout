// The agent tokens a person on the board holds.

package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// boardMember is the caller of a token route: a person on the board, signed in with GitHub.
// Anyone else, an agent token above all, is answered forbidden and ok is false.
func (a *api) boardMember(c *gin.Context) (ws, user int64, ok bool) {
	who := a.caller(c)
	if !reqctx.BoardSession(c) || who.Token != nil {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can manage agent tokens"})
		return 0, 0, false
	}
	if who.ID <= 0 {
		a.fail(c, reqctx.Invalid("sign in with GitHub to hold agent tokens"))
		return 0, 0, false
	}
	ws, _ = store.WorkspaceOf(c.Request.Context())
	return ws, who.ID, true
}

// listTokens lists the caller's own agent tokens in the workspace, without their values.
func (a *api) listTokens(c *gin.Context) {
	ws, user, ok := a.boardMember(c)
	if !ok {
		return
	}
	list, err := a.st.ListAgentTokens(c.Request.Context(), ws, user)
	respond(a, c, http.StatusOK, list, err)
}

// createdToken is a new agent token with its value, the one time it is shown.
type createdToken struct {
	core.AgentToken
	Token string `json:"token"`
}

// createToken gives the caller a new agent token in the workspace from {"name", "access",
// "allRepos"?, "repos"?, "expiresInDays"?}; the answer carries its value, which is not kept.
func (a *api) createToken(c *gin.Context) {
	ws, user, ok := a.boardMember(c)
	if !ok {
		return
	}
	var in struct {
		Name          string   `json:"name"`
		Access        string   `json:"access"`
		AllRepos      bool     `json:"allRepos"`
		Repos         []string `json:"repos"`
		ExpiresInDays int      `json:"expiresInDays"`
	}
	if err := reqctx.Bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > int(core.MaxTokenTTL/(24*time.Hour)) {
		a.fail(c, reqctx.Invalid("expiresInDays must be 1.."+strconv.Itoa(int(core.MaxTokenTTL/(24*time.Hour)))+", or 0 for the default"))
		return
	}
	t, value, err := a.st.CreateAgentToken(c.Request.Context(), ws, core.NewAgentToken{
		UserID: user, Name: in.Name, Access: in.Access, AllRepos: in.AllRepos, Repos: in.Repos,
		TTL: time.Duration(in.ExpiresInDays) * 24 * time.Hour,
	})
	c.Header("Cache-Control", "no-store")
	respond(a, c, http.StatusCreated, createdToken{AgentToken: t, Token: value}, err)
}

// revokeToken revokes the caller's agent token :id at once: its next request answers 401.
func (a *api) revokeToken(c *gin.Context) {
	ws, user, ok := a.boardMember(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(c, reqctx.Invalid("an agent token is named by its id"))
		return
	}
	if err := a.st.RevokeAgentToken(c.Request.Context(), ws, user, id); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
