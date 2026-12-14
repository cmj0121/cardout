package server

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// tokenCtxKey carries, in a request's context, the agent token it authenticated with.
type tokenCtxKey struct{}

func withToken(ctx context.Context, t *core.TokenAuth) context.Context {
	return context.WithValue(ctx, tokenCtxKey{}, t)
}

// tokenOf is the agent token ctx's request authenticated with; nil for none.
func tokenOf(ctx context.Context) *core.TokenAuth {
	t, _ := ctx.Value(tokenCtxKey{}).(*core.TokenAuth)
	return t
}

// tokenLimit returns ctx, scoped to t's workspace, limited to what t reaches: the repositories
// granted to its member when their role needs grants, and to t itself unless it names every one.
func tokenLimit(ctx context.Context, t *core.TokenAuth, role string) context.Context {
	if needsGrant(role) {
		ctx = store.AsGrantee(ctx, core.GrantMember, strconv.FormatInt(t.UserID, 10))
	}
	if !t.AllRepos {
		ctx = store.AsGrantee(ctx, core.GrantToken, strconv.FormatInt(t.ID, 10))
	}
	return ctx
}

// tokenRepoAccess is what t may do to repo hash in its workspace, as its member's role allows
// now: needRead, needWrite, or ok false when it does not reach the repository. Owners and admins
// with an all-repos write token manage it too.
func tokenRepoAccess(ctx context.Context, st store.Grants, t *core.TokenAuth, role, hash string) (need, bool, error) {
	write := t.Access == core.AccessWrite && role != core.RoleViewer
	if needsGrant(role) {
		access, err := st.RepoAccess(ctx, t.Workspace, core.GrantMember, strconv.FormatInt(t.UserID, 10), hash)
		if err != nil || access == "" {
			return needRead, false, err
		}
		write = write && access == core.AccessWrite
	}
	if !t.AllRepos {
		access, err := st.RepoAccess(ctx, t.Workspace, core.GrantToken, strconv.FormatInt(t.ID, 10), hash)
		if err != nil || access == "" {
			return needRead, false, err
		}
		write = write && access == core.AccessWrite
	}
	switch {
	case !write:
		return needRead, true, nil
	case needsGrant(role) || !t.AllRepos:
		return needWrite, true, nil
	}
	return needManage, true, nil
}

// boardMember is the caller of a token route: a person on the board, signed in with GitHub.
// Anyone else, an agent token above all, is answered forbidden and ok is false.
func (a *api) boardMember(c *gin.Context) (ws, user int64, ok bool) {
	who := a.caller(c)
	if !boardSession(c) || who.Token != nil {
		a.fail(c, &core.Error{Code: core.Forbidden, Message: "only a person on the board can manage agent tokens"})
		return 0, 0, false
	}
	if who.ID <= 0 {
		a.fail(c, invalid("sign in with GitHub to hold agent tokens"))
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
	if err := bind(c, &in); err != nil {
		a.fail(c, err)
		return
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > int(core.MaxTokenTTL/(24*time.Hour)) {
		a.fail(c, invalid("expiresInDays must be 1.."+strconv.Itoa(int(core.MaxTokenTTL/(24*time.Hour)))+", or 0 for the default"))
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
		a.fail(c, invalid("an agent token is named by its id"))
		return
	}
	if err := a.st.RevokeAgentToken(c.Request.Context(), ws, user, id); err != nil {
		a.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// tokenInfoKey is where an MCP request's auth.TokenInfo carries the agent token it authenticated with.
const tokenInfoKey = "cardout.agent_token"

// mcpAgentToken hands the agent token the service gate authenticated to each MCP tool call, as
// the SDK's auth.TokenInfo: a tool call is then limited to the token, and an MCP session opened
// with one token answers no other.
func mcpAgentToken(next http.Handler) http.Handler {
	return mcpauth.RequireBearerToken(func(ctx context.Context, _ string, r *http.Request) (*mcpauth.TokenInfo, error) {
		t := tokenOf(r.Context())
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
	t := callToken(req)
	if t == nil {
		return store.InWorkspace(ctx, core.DefaultWorkspace), nil
	}
	ctx = tokenLimit(store.ByTokenOf(store.InWorkspace(withToken(ctx, t), t.Workspace), t.Login), t, t.Role)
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
		if needsGrant(t.Role) || !t.AllRepos {
			return nil, &core.Error{Code: core.Forbidden, Message: "only an owner's or admin's agent token for every repository can register one"}
		}
		return ctx, nil
	}
	may, reach, err := tokenRepoAccess(ctx, m.st, t, t.Role, hash)
	switch {
	case err != nil:
		return nil, err
	case !reach:
		return nil, repoNotFound(hash)
	case may < needWrite:
		return nil, &core.Error{Code: core.Forbidden, Message: "read-only access to repository " + hash}
	}
	return ctx, nil
}

// setsRules reports whether the agent token of ctx's tool call, if any, may send the rules of a
// repository (repo_sync's rules_yaml and defaults_yaml): only an owner's or admin's may, as the
// rules decide what every member's agents run on their own machines (verify, skills).
func setsRules(ctx context.Context) bool {
	t := tokenOf(ctx)
	return t == nil || !needsGrant(t.Role)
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
