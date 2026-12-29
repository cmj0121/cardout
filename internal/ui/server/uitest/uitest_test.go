package uitest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/server"
)

// TestAPI: the bare API answers an agent's and a browser's request, and its helpers read the answers.
func TestAPI(t *testing.T) {
	e := NewAPI(t)
	e.Seed(t)
	if got := OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(got) != 2 {
		t.Fatalf("repos = %+v, want the two Seed registers", got)
	}
	e.SetStatus(t, apptest.KeyA(2), "queued")
	if c := OK[core.Card](t, e, "GET", "/api/v1/cards/"+apptest.KeyA(2), "", 200); c.Status != "queued" {
		t.Fatalf("status = %q, want queued", c.Status)
	}
	e.Fail(t, "GET", "/api/v1/cards/CO-NOPE-1", "", "not_found")
	if msg := AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":""}`), "invalid"); msg == "" {
		t.Fatal("an invalid request answers no message")
	}
	WantError(t, e.DoOrigin(t, "DELETE", "/api/v1/repos/NOPE", ""), http.StatusNotFound, "not_found")
	c := Created[core.Card](t, e.Do(t, "POST", "/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"New"}`))
	if c.Subject != "New" {
		t.Fatalf("created = %+v", c)
	}
}

// TestAuth: a sign-in through FakeOAuth yields a session, in local and in service mode.
func TestAuth(t *testing.T) {
	api := GitHub{Account: Octocat, Emails: OwnerEmails}
	for name, e := range map[string]*Auth{"local": NewAuth(t, api), "service": NewServiceAuth(t, api)} {
		t.Run(name, func(t *testing.T) {
			e.OAuth.Grant(`,"expires_in":28800`)
			cookie := e.SignIn(t)
			rec := e.Do(t, Req{Path: "/api/v1/session", Cookies: []*http.Cookie{cookie}})
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"login":"octocat"`) {
				t.Fatalf("session = %d %s", rec.Code, rec.Body)
			}
			if rec.Header().Get("X-Request-ID") == "" || rec.Header().Get("X-Frame-Options") != "DENY" {
				t.Fatalf("the listener's handlers did not run: %v", rec.Header())
			}
			if rec := e.Do(t, Req{Path: "/api/v1/session", Host: "evil.example"}); rec.Code != http.StatusForbidden {
				t.Fatalf("another host = %d, want 403 from the host guard", rec.Code)
			}
		})
	}
	// an environment built by hand is a local one
	bare := &Auth{H: Guard(t, zerolog.Nop(), NewServer(zerolog.Nop(), apptest.OpenStore(t)), Listen)}
	if rec := bare.Do(t, Req{Path: "/api/version"}); rec.Code != http.StatusOK {
		t.Fatalf("version = %d", rec.Code)
	}
}

// TestGitHub: the fake answers the signed-in account to its token and nothing else.
func TestGitHub(t *testing.T) {
	ctx := context.Background()
	f := GitHub{Account: Octocat, Emails: OwnerEmails, Accounts: map[string]gitsrc.GitHubUser{"octocat": Octocat}}
	if u, err := f.User(ctx, apptest.AccessToken); err != nil || u.Login != "octocat" {
		t.Fatalf("User = %+v, %v", u, err)
	}
	if e, err := f.UserEmails(ctx, apptest.AccessToken); err != nil || len(e) != 2 {
		t.Fatalf("UserEmails = %+v, %v", e, err)
	}
	if u, err := f.UserByLogin(ctx, "", "OctoCat"); err != nil || u.ID != GhID("octocat") {
		t.Fatalf("UserByLogin = %+v, %v", u, err)
	}
	if _, err := f.UserByLogin(ctx, "", "nobody"); err == nil {
		t.Fatal("UserByLogin found an unknown account")
	}
	if _, err := f.User(ctx, "other"); err == nil {
		t.Fatal("User answered another token")
	}
	if _, err := f.UserEmails(ctx, "other"); err == nil {
		t.Fatal("UserEmails answered another token")
	}
	down := GitHub{Err: io.ErrUnexpectedEOF}
	_, e1 := down.User(ctx, apptest.AccessToken)
	_, e2 := down.UserEmails(ctx, apptest.AccessToken)
	_, e3 := down.UserByLogin(ctx, "", "octocat")
	if e1 == nil || e2 == nil || e3 == nil {
		t.Fatalf("Err is not answered: %v, %v, %v", e1, e2, e3)
	}
	_, _, r1 := f.UserRepos(ctx, "", 1)
	_, r2 := f.RepoInfo(ctx, "", "o/r")
	_, r3 := f.IssueOpen(ctx, "", "o/r", 1)
	r4, r5 := f.CommentIssue(ctx, "", "o/r", 1, "x"), f.CloseIssue(ctx, "", "o/r", 1, "done")
	_, r6 := f.UserInstallations(ctx, "")
	_, r7 := f.OrgAdmin(ctx, "", "o")
	_, r8 := f.RepoIssues(ctx, "", "o/r")
	_, r9 := f.CreateIssue(ctx, "", "o/r", "title", "body")
	_, r10 := f.IssuesCreatedSince(ctx, "", "o/r", time.Time{})
	for i, err := range []error{r1, r2, r3, r4, r5, r6, r7, r8, r9, r10} {
		if err == nil {
			t.Errorf("read %d of an account without repositories succeeded", i+1)
		}
	}
	if GhID("someone") == GhID("someone-else") || GhID("ghost") != 10137 || GhID("mallory") != 66 || GhID("hubot") != 108 {
		t.Fatal("GhID does not tell accounts apart")
	}
}

// TestWS: signed-in browsers reach the workspaces they are members of.
func TestWS(t *testing.T) {
	e := NewWS(t)
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "monalisa": "viewer"})
	if rec := e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/one"}`); rec.Code != http.StatusCreated {
		t.Fatalf("owner registers = %d %s", rec.Code, rec.Body)
	}
	WantError(t, e.As(t, e.Other, "GET", "/api/v1/w/acme/repos", ""), http.StatusNotFound, "not_found")
	if got := Decode[[]core.Repo](t, e.As(t, e.SignIn(t, "monalisa"), "GET", "/api/v1/w/acme/repos", ""), http.StatusOK); len(got) != 0 {
		t.Fatalf("a viewer without a grant sees %+v", got)
	}
	if rec := e.As(t, nil, "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("local read = %d", rec.Code)
	}
}

// TestSvcAndTok: service mode authenticates the owner's session, the static bearer and an agent
// token, over HTTP and over MCP.
func TestSvcAndTok(t *testing.T) {
	s := NewSvc(t)
	h := s.Wrapped(t, s.Listen)
	if rec := s.Do(t, h, Browser(s.Owner), "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), s.Repo) {
		t.Fatalf("owner = %d %s", rec.Code, rec.Body)
	}
	if rec := s.Do(t, h, Bearer(SvcToken), "GET", "/api/v1/repos", ""); rec.Code != http.StatusOK {
		t.Fatalf("bearer = %d %s", rec.Code, rec.Body)
	}
	if rec := s.Do(t, h, Browser(s.Other), "GET", "/api/v1/repos", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a member of nothing = %d, want 401", rec.Code)
	}
	if !strings.Contains(s.Logs.String(), "unauthenticated request refused") {
		t.Fatalf("the refusal is not in Logs: %s", s.Logs.String())
	}

	e := NewTok(t)
	tok, value := e.Mint(t, e.Hubot, "/api/v1/tokens", `{"name":"ci","access":"read","allRepos":true}`)
	if tok.Name != "ci" || value == "" {
		t.Fatalf("minted %+v", tok)
	}
	if got := Decode[[]core.Repo](t, e.Bearer(t, value, "GET", "/api/v1/repos", ""), http.StatusOK); len(got) != 2 {
		t.Fatalf("the token sees %+v, want R1 and R2", got)
	}
	if rec := e.Board(t, e.Owner, "GET", "/api/v1/cards/"+e.K1, ""); rec.Code != http.StatusOK {
		t.Fatalf("owner reads K1 = %d", rec.Code)
	}
	sess := e.MCP(t, value)
	if c := Call[core.Card](t, sess, "card_get", map[string]any{"key": e.K2}); c.Repo != e.R2 {
		t.Fatalf("card_get = %+v", c)
	}
	ToolError(t, sess, "card_queue", map[string]any{"agent": "a", "key": e.K1}, "forbidden: this agent token only reads")
	if _, err := (bearer{"x"}).RoundTrip(&http.Request{Header: http.Header{}}); err == nil {
		t.Fatal("a request without a URL was sent")
	}
}

// TestAlertsAndAdmins: a server built with options of its own sends the alerts NewAlerts keeps, and
// Sent returns them without the server's name; Admins pins a login GitHub names.
func TestAlertsAndAdmins(t *testing.T) {
	a := NewAlerts(t)
	e := NewTok(t, server.WithAlerts(a.N))
	path := "/api/v1/admin/users/" + strconv.FormatInt(GhID("hubot"), 10) + "/deactivate"
	if rec := e.Board(t, e.Owner, "POST", path, ""); rec.Code != http.StatusOK {
		t.Fatalf("deactivate = %d %s", rec.Code, rec.Body)
	}
	if got, want := a.Sent(t), []string{`User deactivated by "octocat": "hubot"`}; !slices.Equal(got, want) {
		t.Fatalf("Sent = %q, want %q", got, want)
	}

	admins := Admins(t, GitHub{Accounts: map[string]gitsrc.GitHubUser{"boss": {ID: 7, Login: "boss"}}}, "boss")
	if !admins.Is(reqctx.Caller{ID: 7}) || admins.Is(reqctx.Caller{ID: 8}) {
		t.Fatal("Admins did not pin boss to user 7")
	}
}

// TestMCPAndStreams: an MCP session files a card, the repository's event stream reports it, and
// the raw client opens the session's own stream.
func TestMCPAndStreams(t *testing.T) {
	srv := MCPServer(t)
	sess := MCPSession(t, srv.URL)
	repo := Call[core.Repo](t, sess, "repo_register", map[string]any{"agent": "a", "url": "https://example.invalid/cmj/cardout"})
	CallFail(t, sess, "card_get", map[string]any{"key": "CO-NOPE-1"}, "not_found")
	if res := CallTool(t, sess, "card_get", map[string]any{"key": "CO-NOPE-1"}); !res.IsError || !strings.HasPrefix(ResultText(res), "not_found: ") {
		t.Fatalf("card_get = %+v", res)
	}

	s := OpenEvents(t, srv.URL, repo.Hash)
	Call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": repo.Hash, "type": "task", "subject": "One"})
	if ch := s.Change(t); ch.Repo != repo.Hash {
		t.Fatalf("change = %+v, want one of %s", ch, repo.Hash)
	}
	all := OpenStream(t, srv.URL+"/api/v1/events")
	Call[core.Card](t, sess, "card_file", map[string]any{"agent": "a", "repo": repo.Hash, "type": "task", "subject": "Two"})
	if b := all.Next(t); !strings.HasPrefix(b, "event: change") {
		t.Fatalf("block = %q, want a change", b)
	}
	s.Close()
	s.Ends(t)
	if _, open := <-s.Blocks(); open {
		t.Fatal("a closed stream still sends")
	}

	_, stream := OpenSSE(t, http.DefaultClient, srv.URL)
	stream.Body.Close()
	if resp := MCPDo(t, http.DefaultClient, http.MethodPost, srv.URL, "evil.example", "", InitBody); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("another host = %d, want 403", resp.StatusCode)
	}
}

// TestStreamAs: a signed-in browser's stream opens with its session.
func TestStreamAs(t *testing.T) {
	e := NewAuth(t, GitHub{Account: Octocat})
	cookie := e.SignIn(t)
	if cookie.Name != auth.SessionCookie {
		t.Fatalf("cookie = %+v", cookie)
	}
	srv := Serve(t, zerolog.Nop(), NewServer(zerolog.Nop(), e.St))
	s := StreamAs(t, srv.URL+"/api/v1/events", cookie)
	s.Close()
	s.Ends(t)
	n := 0
	WaitUntil(t, "the third poll", func() bool { n++; return n == 3 })
}

// TestFixtures: the panicking route logs its panic as a line LogLines decodes, and SeedSEO
// registers its three repositories with one task.
func TestFixtures(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	rec := Do(Guard(t, logger, Panicky(t, logger), Listen), Req{Path: "/api/panic", Host: Listen, Remote: Loopback})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic = %d, want 500", rec.Code)
	}
	lines := LogLines(t, &buf)
	if len(lines) == 0 || !slices.ContainsFunc(lines, func(l LogLine) bool { return l.Panic == "boom" }) {
		t.Fatalf("log lines = %+v, want the panic", lines)
	}
	if got := LogLines(t, &bytes.Buffer{}); len(got) != 0 {
		t.Fatalf("no log = %+v", got)
	}

	addrs := make(AddrWriter, 1)
	logger = zerolog.New(addrs)
	logger.Info().Msg("starting")
	logger.Info().Msg("listening on http://127.0.0.1:9")
	if got := <-addrs; got != "127.0.0.1:9" {
		t.Fatalf("address = %q", got)
	}

	st := apptest.OpenStore(t)
	SeedSEO(t, st)
	repos, err := st.ListRepos(t.Context())
	if err != nil || len(repos) != 3 {
		t.Fatalf("repos = %+v, %v; want three", repos, err)
	}
	if cards, err := st.ListCards(t.Context(), core.CardFilter{Repo: apptest.RepoB}); err != nil || len(cards) != 1 {
		t.Fatalf("cards of %s = %+v, %v; want one task", apptest.RepoB, cards, err)
	}
}

// TestAlertsOn: NewAlertsOn's Telegram alone is the one channel on, and keeps what it is sent.
func TestAlertsOn(t *testing.T) {
	a := NewAlertsOn(t, nil, TelegramOK)
	if got := a.N.Channels(); !slices.Equal(got, []string{"telegram"}) {
		t.Fatalf("channels = %q", got)
	}
	if res := a.N.Test(t.Context(), "octocat"); len(res) != 1 || !res[0].OK {
		t.Fatalf("Test = %+v", res)
	}
	if got := a.Sent(t); len(got) != 1 || !strings.HasSuffix(got[0], `sent by "octocat".`) {
		t.Fatalf("Sent = %q", got)
	}
}
