// Who a request was authenticated as: the actor, the caller, the credential and the agent token.

package reqctx

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
)

const (
	actorKey  = "cardout.actor"
	callerKey = "cardout.caller" // the person the request was authenticated as: a Caller
	credKey   = "cardout.cred"   // the credential the request was authenticated by
)

// The credentials a gate authenticates a request by.
const (
	CredSession = "session" // a board session's cookie
	CredBearer  = "bearer"  // the static bearer token
	CredAgent   = "agent"   // an agent token
)

// LocalActor is the actor of a request no gate authenticated.
var LocalActor = core.Actor{Kind: "human", Name: "local"}

// Caller is the person a request was authenticated as. ID is their GitHub user id (0 when
// unknown, as for an account signed in before user ids were kept); Owner is the server's owner:
// the account with CARDOUT_OWNER verified, the static bearer token, or anyone outside service mode.
// Token is the agent token a request authenticated by one acts with, which limits it to the
// token's workspace, repositories and access; nil for anything else.
type Caller struct {
	ID    int64
	Login string
	Owner bool
	Token *core.TokenAuth
}

// Authenticate records on c the actor, the caller and the credential a gate authenticated it by.
func Authenticate(c *gin.Context, by core.Actor, who Caller, cred string) {
	c.Set(actorKey, by)
	c.Set(callerKey, who)
	c.Set(credKey, cred)
}

// SetCaller replaces the caller a gate recorded on c, as a long-lived stream does when it reads
// them again.
func SetCaller(c *gin.Context, who Caller) { c.Set(callerKey, who) }

// Authenticated reports whether a gate has recorded c's actor.
func Authenticated(c *gin.Context) bool {
	_, ok := c.Get(actorKey)
	return ok
}

// Actor is the actor a gate recorded for c, else LocalActor.
func Actor(c *gin.Context) core.Actor {
	if v, ok := c.Get(actorKey); ok {
		return v.(core.Actor)
	}
	return LocalActor
}

// CallerOf is the caller a gate recorded for c; ok is false when none did.
func CallerOf(c *gin.Context) (who Caller, ok bool) {
	v, ok := c.Get(callerKey)
	if !ok {
		return Caller{}, false
	}
	who, _ = v.(Caller)
	return who, true
}

// Cred is the credential c was authenticated by, "" when no gate checked one.
func Cred(c *gin.Context) string { return c.GetString(credKey) }

// BoardSession reports whether c comes from a person on the board: a request authenticated by a
// session cookie, or, with no credential checked (local mode), a browser's, which carries an Origin
// that the host guard has already pinned to the listener. A bearer or OAuth token, or a client
// without an Origin such as an agent's script, is not one.
func BoardSession(c *gin.Context) bool {
	if v, ok := c.Get(credKey); ok {
		return v == CredSession
	}
	return c.Request.Header.Get("Origin") != ""
}

// tokenKey carries, in a request's context, the agent token it authenticated with.
type tokenKey struct{}

// WithToken returns ctx carrying the agent token its request authenticated with.
func WithToken(ctx context.Context, t *core.TokenAuth) context.Context {
	return context.WithValue(ctx, tokenKey{}, t)
}

// TokenOf is the agent token ctx's request authenticated with; nil for none.
func TokenOf(ctx context.Context) *core.TokenAuth {
	t, _ := ctx.Value(tokenKey{}).(*core.TokenAuth)
	return t
}
