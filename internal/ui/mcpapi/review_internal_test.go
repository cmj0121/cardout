package mcpapi

import (
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// TestRegisterWithoutReviewHeader: a call that reaches the tools with no decision of the review waits,
// unread, while the review is on, and names no agent as who asked; with the review off it does not.
func TestRegisterWithoutReviewHeader(t *testing.T) {
	for _, on := range []bool{true, false} {
		st := apptest.OpenStore(t)
		rd := &apptest.CountingReader{Reader: apptest.NewReader()}
		mc := mergecheck.New(st, rd, repocreds.New(st, nil, nil), zerolog.Nop())
		srv := httptest.NewServer(newMCP(st, mc, nil, zerolog.Nop(), false, &reqctx.Drain{}, new(atomic.Int64), nil, on))
		t.Cleanup(srv.Close)
		sess, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		const url = "https://github.com/o/new"
		if res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "repo_register", Arguments: map[string]any{"agent": "claude", "url": url}}); err != nil || res.IsError {
			t.Fatalf("repo_register = %+v, %v", res, err)
		}
		repos, _, err := st.AdminRepos(t.Context(), core.AdminQuery{Search: url})
		if err != nil || len(repos) != 1 {
			t.Fatalf("repositories = %+v, %v", repos, err)
		}
		r, read := repos[0], rd.Reads.Load() > 0
		if on && (r.Review != core.ReviewPending || core.Deref(r.ReviewRequestedBy) != "unknown" || read) || !on && (r.Review != core.ReviewApproved || !read) {
			t.Errorf("review on=%v: %+v by %q, read=%v", on, r, core.Deref(r.ReviewRequestedBy), read)
		}
	}
}
