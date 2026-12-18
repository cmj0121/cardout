// Whether the repository an MCP tool call registers waits for a CardOut admin's approval.

package mcpapi

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// reviewHeader carries, from the gin handler to the tool call, what the review decided: of a request
// the SDK hands a call only its headers and token. It is reviewSkip, or reviewBy and the login
// that asks. A call without it is reviewed while the review is on.
const (
	reviewHeader = "X-Cardout-Review"
	reviewSkip   = "skip"
	reviewBy     = "by:"
)

// markReview sets reviewHeader on c's request as review decides, whatever the client sent.
func markReview(c *gin.Context, review *auth.RepoReview) {
	if !review.Needs(c) {
		c.Request.Header.Set(reviewHeader, reviewSkip)
		return
	}
	who, _ := reqctx.CallerOf(c)
	c.Request.Header.Set(reviewHeader, reviewBy+who.Login)
}

// reviewKey carries, in a tool call's context, the value of reviewHeader.
type reviewKey struct{}

// withReview returns ctx carrying req's reviewHeader.
func withReview(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	if req == nil || req.Extra == nil {
		return ctx
	}
	return context.WithValue(ctx, reviewKey{}, req.Extra.Header.Get(reviewHeader))
}

// reviewed reports whether a repository ctx's call registers waits for review, and the login that
// asks, "" when unknown.
func (m *mcpTools) reviewed(ctx context.Context) (login string, pending bool) {
	v, _ := ctx.Value(reviewKey{}).(string)
	if !m.review || v == reviewSkip {
		return "", false
	}
	login, _ = strings.CutPrefix(v, reviewBy)
	return login, true
}
