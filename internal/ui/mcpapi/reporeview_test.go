package mcpapi_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// headers sends every request with the headers it holds.
type headers map[string]string

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// TestRegisterReview: with the review on, what repo_register adds waits unread, and the alert names
// the member behind the agent, never the agent, unless the static bearer token or an admin's session
// asked. No header a client sends changes that, and with the review off nothing waits.
func TestRegisterReview(t *testing.T) {
	const url = "https://github.com/o/three"
	const waits = `": "hxxps[:]//github[.]com/o/three"` + "\nReview: " + uitest.SvcPublic + "/#/admin/repos"
	mint := func(who func(*uitest.Tok) *http.Cookie, path string) func(*testing.T, *uitest.Tok) headers {
		return func(t *testing.T, e *uitest.Tok) headers {
			_, token := e.Mint(t, who(e), path, `{"name":"ci","access":"write","allRepos":true}`)
			return headers{"Authorization": "Bearer " + token, "X-Cardout-Review": "skip"}
		}
	}
	session := func(_ *testing.T, e *uitest.Tok) headers {
		return headers{"Cookie": auth.SecureSessionCookie + "=" + e.Owner.Value}
	}
	owner := func(e *uitest.Tok) *http.Cookie { return e.Owner }
	for _, tc := range []struct {
		name   string
		off    bool
		admin  string
		with   func(*testing.T, *uitest.Tok) headers
		review string
		by     string
		alert  string
	}{
		{"member's agent", false, "octocat", mint(func(e *uitest.Tok) *http.Cookie { return e.Hubot }, "/api/v1/w/acme/tokens"), core.ReviewPending, "hubot",
			`Repository waits for review in workspace "acme" by "hubot` + waits},
		{"admin's agent", false, "octocat", mint(owner, "/api/v1/tokens"), core.ReviewPending, "octocat",
			`Repository waits for review in workspace "default" by "octocat` + waits},
		{"admin's agent, review off", true, "octocat", mint(owner, "/api/v1/tokens"), core.ReviewApproved, "",
			`New repository in workspace "default" by "claude (octocat)": "o/three"`},
		{"static bearer", false, "octocat", func(*testing.T, *uitest.Tok) headers {
			return headers{"Authorization": "Bearer " + uitest.SvcToken, "X-Cardout-Review": "by:mallory"}
		}, core.ReviewApproved, "", `New repository in workspace "default" by "claude": "o/three"`},
		{"admin's session", false, "octocat", session, core.ReviewApproved, "", `New repository in workspace "default" by "claude": "o/three"`},
		{"owner's session, not an admin", false, "hubot", session, core.ReviewPending, "octocat",
			`Repository waits for review in workspace "default" by "octocat` + waits},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := uitest.NewAlerts(t)
			rd := &apptest.CountingReader{Reader: apptest.NewReader()}
			gh := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{tc.admin: {ID: uitest.GhID(tc.admin), Login: tc.admin}}}
			opts := []server.Option{server.WithAlerts(a.N), server.WithReader(rd), server.WithAdmins(uitest.Admins(t, gh, tc.admin))}
			if !tc.off {
				opts = append(opts, server.WithRepoReview())
			}
			e := uitest.NewTok(t, opts...)
			srv := uitest.Serve(t, zerolog.Nop(), e.Svc.H, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, Owner: uitest.SvcOwner}))
			sess := uitest.MCPSessionWith(t, srv.URL, &http.Client{Transport: tc.with(t, e)})
			r := uitest.Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "claude", "url": url})
			repos, _, err := e.St.AdminRepos(t.Context(), core.AdminQuery{Search: url})
			if err != nil || len(repos) != 1 || r.Review != tc.review || repos[0].Review != tc.review || core.Deref(repos[0].ReviewRequestedBy) != tc.by {
				t.Errorf("answered %+v, stored %+v, %v; want %s by %q", r, repos, err, tc.review, tc.by)
			}
			if read := rd.Reads.Load() > 0; read != (tc.review == core.ReviewApproved) {
				t.Errorf("%d reads of a repository %s", rd.Reads.Load(), tc.review)
			}
			if got := a.Sent(t); !slices.Equal(got, []string{tc.alert}) {
				t.Errorf("alerts = %q, want %q", got, tc.alert)
			}
		})
	}
}

// TestRegisterDescribesPending: repo_register's description says its answer can be pending, so an
// agent knows why nothing is read or queued yet.
func TestRegisterDescribesPending(t *testing.T) {
	sess := uitest.MCPSession(t, uitest.MCPServer(t).URL)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Tools, func(tool *mcp.Tool) bool { return tool.Name == "repo_register" })
	if i < 0 {
		t.Fatal("no repo_register tool")
	}
	for _, want := range []string{`review "pending"`, "CardOut admin"} {
		if !strings.Contains(res.Tools[i].Description, want) {
			t.Errorf("repo_register description %q lacks %s", res.Tools[i].Description, want)
		}
	}
}
