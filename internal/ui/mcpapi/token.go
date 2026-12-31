// What an agent token may do over MCP: each tool call is scoped to the token and its member.

package mcpapi

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// tokenInfoKey is where an MCP request's auth.TokenInfo carries the agent token it authenticated with.
const tokenInfoKey = "cardout.agent_token"

// agentToken hands the agent token the service gate authenticated to each MCP tool call, as
// the SDK's auth.TokenInfo: a tool call is then limited to the token, and an MCP session opened
// with one token answers no other.
func agentToken(next http.Handler) http.Handler {
	return mcpauth.RequireBearerToken(func(ctx context.Context, _ string, r *http.Request) (*mcpauth.TokenInfo, error) {
		t := reqctx.TokenOf(r.Context())
		if t == nil {
			return nil, mcpauth.ErrInvalidToken
		}
		exp, err := time.Parse(time.RFC3339, t.ExpiresAt)
		if err != nil {
			return nil, mcpauth.ErrInvalidToken
		}
		return &mcpauth.TokenInfo{
			UserID:     "token:" + strconv.FormatInt(t.ID, 10),
			Expiration: exp,
			Extra:      map[string]any{tokenInfoKey: t},
		}, nil
	}, nil)(next)
}

// readTools are the MCP tools that change nothing: a read-only agent token may call only these.
// Every other tool, card_convert with dry_run included, needs write access to its repository.
var readTools = map[string]bool{
	"repo_rules": true, "skill_version": true, "skill_install": true, "card_list": true, "card_get": true,
	"card_tree": true, "card_wait": true, "merge_due": true, "merge_report": true,
}

// callToken is the agent token an MCP tool call authenticated with; nil for none.
func callToken(req *mcp.CallToolRequest) *core.TokenAuth {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return nil
	}
	t, _ := req.Extra.TokenInfo.Extra[tokenInfoKey].(*core.TokenAuth)
	return t
}

// scope returns ctx for a call of tool with in: without an agent token, the default workspace,
// as for CARDOUT_TOKEN and local mode; with one, its workspace limited to what the token and its
// member reach, its events recording the member. A tool that changes something needs write
// access to the repository it names (not_found when the token does not reach it, forbidden when
// it only reads); one naming none, registering a repository, needs an owner's or admin's token
// for every repository.
func (m *mcpTools) scope(ctx context.Context, req *mcp.CallToolRequest, tool string, in any) (context.Context, error) {
	return m.scopeTo(ctx, callToken(req), tool, in)
}

// rescope is scope again, for a call of tool that has waited since: its agent token is read from
// the store anew, with its member's role and grants, as they may have changed. One expired,
// revoked or of a member removed or deactivated is NotFound, as in card_wait. A call without an
// agent token has no access to read again: scope limits it to nothing but the default workspace.
func (m *mcpTools) rescope(ctx context.Context, tool string, in any) (context.Context, error) {
	req := callOf(ctx)
	if callToken(req) == nil {
		return m.scopeTo(ctx, nil, tool, in)
	}
	_, value, _ := strings.Cut(req.Extra.Header.Get("Authorization"), " ")
	t, err := m.st.AgentTokenAuth(ctx, value)
	if core.CodeOf(err) == core.NotFound {
		return nil, core.Errorf(core.NotFound, "the agent token is no longer valid")
	}
	if err != nil {
		return nil, err
	}
	return m.scopeTo(ctx, &t, tool, in)
}

// scopeTo is scope for a call with agent token t; nil for none.
func (m *mcpTools) scopeTo(ctx context.Context, t *core.TokenAuth, tool string, in any) (context.Context, error) {
	if t == nil {
		return store.InWorkspace(ctx, core.DefaultWorkspace), nil
	}
	ctx = auth.TokenLimit(store.ByTokenOf(store.InWorkspace(reqctx.WithToken(ctx, t), t.Workspace), t.Login), t, t.Role)
	if readTools[tool] {
		return ctx, nil
	}
	if t.Access != core.AccessWrite || t.Role == core.RoleViewer {
		return nil, &core.Error{Code: core.Forbidden, Message: "this agent token only reads"}
	}
	hash, err := m.callRepo(ctx, in)
	if err != nil {
		return nil, err
	}
	if hash == "" {
		if auth.NeedsGrant(t.Role) || !t.AllRepos {
			return nil, &core.Error{Code: core.Forbidden, Message: "only an owner's or admin's agent token for every repository can register one"}
		}
		return ctx, nil
	}
	may, reach, err := auth.TokenRepoAccess(ctx, m.st, t, t.Role, hash)
	switch {
	case err != nil:
		return nil, err
	case !reach:
		return nil, repoNotFound(hash)
	case may < auth.NeedWrite:
		return nil, &core.Error{Code: core.Forbidden, Message: "read-only access to repository " + hash}
	}
	return ctx, nil
}

// setsRules reports whether the agent token of ctx's tool call, if any, may send the rules of a
// repository (repo_sync's rules_yaml and defaults_yaml): only an owner's or admin's may, as the
// rules decide what every member's agents run on their own machines (verify, skills).
func setsRules(ctx context.Context) bool {
	t := reqctx.TokenOf(ctx)
	return t == nil || !auth.NeedsGrant(t.Role)
}

// errRulesByManager answers a member's or viewer's agent token sending rules.
var errRulesByManager = &core.Error{Code: core.Forbidden,
	Message: "only an owner's or admin's agent token can send rules_yaml or defaults_yaml"}

// callRepo is the repository a tool's input names: its card key's, else its repo; "" for neither.
func (m *mcpTools) callRepo(ctx context.Context, in any) (string, error) {
	v := reflect.Indirect(reflect.ValueOf(in))
	if v.Kind() != reflect.Struct {
		return "", nil
	}
	field := func(name string) string {
		if f := v.FieldByName(name); f.IsValid() && f.Kind() == reflect.String {
			return f.String()
		}
		return ""
	}
	key, repo := field("Key"), field("Repo")
	if key == "" {
		return repo, nil
	}
	full, err := m.st.ResolveKey(ctx, key, repo)
	if err != nil {
		return "", err
	}
	hash, _ := core.KeyRepo(full)
	return hash, nil
}
