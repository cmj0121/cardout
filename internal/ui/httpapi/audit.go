// The audit log routes, and the middleware that marks a request as audited.

package httpapi

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// audited records the request's caller as the actor of the audit rows its changes write: the
// person signed in, an agent token under its own name on behalf of its member, else local.
func (a *api) audited(c *gin.Context) {
	by := reqctx.Actor(c)
	if t := a.caller(c).Token; t != nil {
		by = core.Actor{Kind: "agent", Name: t.Name, Member: t.Login}
	}
	c.Request = c.Request.WithContext(store.AuditAs(c.Request.Context(), by))
}

// auditPage reads ?before=<seq> and ?limit=<n> (1..core.MaxAuditPage) of an audit log page.
func auditPage(c *gin.Context) (before int64, limit int, err error) {
	if v := c.Query("before"); v != "" {
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before <= 0 {
			return 0, 0, reqctx.Invalid("before must be a positive sequence number")
		}
	}
	limit, err = pageLimit(c, core.MaxAuditPage)
	return before, limit, err
}

// pageLimit reads ?limit=<n> (1..most); 0 when it is left out.
func pageLimit(c *gin.Context, most int) (int, error) {
	v := c.Query("limit")
	if v == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(v)
	if err != nil || limit < 1 || limit > most {
		return 0, reqctx.Invalid("limit must be 1 to " + strconv.Itoa(most))
	}
	return limit, nil
}

// workspaceAudit answers the request's workspace's audit log, newest first, a page at a time,
// to its owners and admins alone; an agent token never reads it.
func (a *api) workspaceAudit(c *gin.Context) {
	id, _, ok := a.managedWorkspace(c, "audit log")
	if !ok {
		return
	}
	before, limit, err := auditPage(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	page, err := a.st.ListAudit(c.Request.Context(), id, before, limit)
	respond(a, c, http.StatusOK, page, err)
}

// serverAudit answers the server-wide audit rows (what the CardOut admins changed, workspaces
// deleted) to a CardOut admin.
func (a *api) serverAudit(c *gin.Context) {
	before, limit, err := auditPage(c)
	if err != nil {
		a.fail(c, err)
		return
	}
	page, err := a.st.ListAudit(c.Request.Context(), 0, before, limit)
	respond(a, c, http.StatusOK, page, err)
}
