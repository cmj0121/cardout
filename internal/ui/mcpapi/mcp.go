// Package mcpapi serves the MCP endpoint: the tools agents work the board with.
package mcpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/version"
)

// mcpMaxBody caps one MCP request body.
const mcpMaxBody = 1 << 20

type mcpTools struct {
	st      store.Store
	mc      *mergecheck.Checker
	logger  zerolog.Logger
	wake    waker // wakes a waiting card_wait when cards change
	drain   *reqctx.Drain
	waiters *atomic.Int64        // card_wait calls in progress
	waits   slots                // of card_wait
	asks    slots                // of card_edit, whose user is asked
	alerts  *adminalert.Notifier // tells the CardOut admins of registered repositories
	review  bool                 // a registered repository waits for a CardOut admin, unless its call skips that
}

// holderActor is the agent actor named name presenting token, the pick token its card_pick returned.
func holderActor(name, token string) (core.Actor, error) {
	by, err := agentActor(name)
	by.Token = token
	return by, err
}

// Register serves /mcp: the agent tools over st, each call scoped to the agent token the service
// gate authenticated, if any. A new stream (GET) is refused once d drains. service is service
// mode; wake tells a waiting card_wait that cards changed; waiters counts the card_wait calls in
// progress; review decides whose registered repositories wait for a CardOut admin.
func Register(r *gin.Engine, st store.Store, mc *mergecheck.Checker, wake *notify.Broker, logger zerolog.Logger, service bool, d *reqctx.Drain, waiters *atomic.Int64, alerts *adminalert.Notifier, review *auth.RepoReview) {
	raw := newMCP(st, mc, wake, logger, service, d, waiters, alerts, review != nil)
	plain, withToken := gin.WrapH(raw), gin.WrapH(agentToken(raw))
	r.Any("/mcp", func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && d.Draining() {
			reqctx.RefuseDraining(c)
			return
		}
		markReview(c, review)
		if reqctx.TokenOf(c.Request.Context()) != nil {
			withToken(c)
			return
		}
		plain(c)
	})
}

// newMCP returns the Streamable HTTP handler exposing the agent tools over st. In service
// mode the SDK's loopback Host check is off: the host guard checks Host, and a same-host proxy
// forwards the public one. card_wait returns at once once d drains, and counts itself in waiters.
// review is whether the review of new repositories is on.
func newMCP(st store.Store, mc *mergecheck.Checker, wake waker, logger zerolog.Logger, service bool, d *reqctx.Drain, waiters *atomic.Int64, alerts *adminalert.Notifier, review bool) http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "cardout", Version: version.Version}, nil)
	m := &mcpTools{st: st, mc: mc, wake: wake, logger: logger, drain: d, waiters: waiters, alerts: alerts, review: review}
	m.register(s)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		SessionTimeout:             30 * time.Minute,
		MaxRequestBodyBytes:        mcpMaxBody,
		DisableLocalhostProtection: service,
		Logger:                     slog.New(zerolog.NewSlogHandler(logger)),
	})
	return stopStreams(h)
}

// stopStreams lifts the server's read and write deadlines from long-lived SSE GET
// streams and ends them when the server begins shutting down, so graceful shutdown
// is not held open by an idle agent.
func stopStreams(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		reqctx.LiftDeadlines(w)
		ctx, cancel := reqctx.UntilStop(r.Context())
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func addTool[In, Out any](s *mcp.Server, m *mcpTools, name, desc string, fn func(context.Context, In) (Out, error)) {
	addSchemaTool(s, m, &mcp.Tool{Name: name, Description: desc}, fn)
}

// addSchemaTool registers a tool whose schemas may be preset (for recursive types). fn's context
// carries the call's request, for askUser.
func addSchemaTool[In, Out any](s *mcp.Server, m *mcpTools, t *mcp.Tool, fn func(context.Context, In) (Out, error)) {
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		ctx, err := m.scope(context.WithValue(withReview(ctx, req), callKey{}, req), req, t.Name, in)
		var out Out
		if err == nil {
			out, err = fn(ctx, in)
		}
		if err != nil {
			var zero Out
			return nil, zero, m.toolError(ctx, t.Name, err)
		}
		return nil, out, nil
	})
}

// recursiveSchema infers the schema of T, where every []R refers to the $defs entry name for R.
func recursiveSchema[T, R any](name string) *jsonschema.Schema {
	opts := &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[[]R](): {Type: "array", Items: &jsonschema.Schema{Ref: "#/$defs/" + name}},
	}}
	def, err := jsonschema.For[R](opts)
	if err != nil {
		panic(err)
	}
	s, err := jsonschema.For[T](opts)
	if err != nil {
		panic(err)
	}
	s.Defs = map[string]*jsonschema.Schema{name: def}
	return s
}

// toolError renders a store error as "<code>: <message>"; anything else is hidden.
func (m *mcpTools) toolError(ctx context.Context, name string, err error) error {
	if e, ok := errors.AsType[*core.Error](err); ok {
		return fmt.Errorf("%s: %s", e.Code, e.Message)
	}
	reqctx.Log(ctx, &m.logger).Error().Err(err).Str("tool", name).Msg("tool failed")
	return errors.New("internal: internal error")
}

// agentActor is the agent actor named name. A name with a character that
// does not show (see hidden) is Invalid, as it would pass for another agent's.
func agentActor(name string) (core.Actor, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > core.MaxAgentName {
		return core.Actor{}, reqctx.Invalid(fmt.Sprintf("agent must be 1..%d characters", core.MaxAgentName))
	}
	for _, r := range name {
		if hidden(r) {
			return core.Actor{}, reqctx.Invalid(fmt.Sprintf("agent must not contain the hidden character or unusual space U+%04X", r))
		}
	}
	return core.Actor{Kind: "agent", Name: name}, nil
}

// register adds every tool to s, group by group.
func (m *mcpTools) register(s *mcp.Server) {
	m.repoTools(s)
	m.skillTools(s)
	m.cardTools(s)
	m.dispatchTools(s)
	m.holderTools(s)
	m.mergeStubs(s)
}
