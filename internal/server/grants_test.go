package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
)

// grantEnv is acme with two repos, r1 and r2, holding a card each: octocat owns acme, hubot
// is a member, monalisa a viewer and ghost an admin; none has a grant yet.
type grantEnv struct {
	*wsEnv
	r1, r2       string
	k1, k2       string
	mona, ghost  *http.Cookie
	hubotSubject string
}

func newGrantEnv(t *testing.T) *grantEnv {
	t.Helper()
	e := newWSEnv(t, WithGitHubAPI(memberAPI))
	e.addWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member", "monalisa": "viewer", "ghost": "admin"})
	g := &grantEnv{wsEnv: e, mona: e.signIn(t, "monalisa"), ghost: e.signIn(t, "ghost"), hubotSubject: strconv.FormatInt(ghID("hubot"), 10)}
	g.r1 = created[core.Repo](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/one"}`)).Hash
	g.r2 = created[core.Repo](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/two"}`)).Hash
	g.k1 = created[core.Card](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos/"+g.r1+"/cards", `{"type":"task","subject":"one"}`)).Key
	g.k2 = created[core.Card](t, e.as(t, e.owner, "POST", "/api/v1/w/acme/repos/"+g.r2+"/cards", `{"type":"task","subject":"two"}`)).Key
	return g
}

// grant gives login access to repo, as acme's owner.
func (g *grantEnv) grant(t *testing.T, login, repo, access string) {
	t.Helper()
	body := `{"subject":"` + strconv.FormatInt(ghID(login), 10) + `","repo":"` + repo + `","access":"` + access + `"}`
	if rec := g.as(t, g.owner, "PUT", "/api/v1/w/acme/grants", body); rec.Code != http.StatusOK {
		t.Fatalf("grant = %d %s", rec.Code, rec.Body)
	}
}

func TestGrantsAPI(t *testing.T) {
	g := newGrantEnv(t)
	const base = "/api/v1/w/acme/grants"
	body := `{"subject":"` + g.hubotSubject + `","repo":"` + g.r1 + `","access":"read"}`

	// only an owner or admin manages grants
	for _, ck := range []*http.Cookie{g.other, g.mona} {
		wantError(t, g.as(t, ck, "GET", base, ""), http.StatusConflict, "forbidden")
		wantError(t, g.as(t, ck, "PUT", base, body), http.StatusConflict, "forbidden")
		wantError(t, g.as(t, ck, "DELETE", base+"?subject="+g.hubotSubject+"&repo="+g.r1, ""), http.StatusConflict, "forbidden")
	}
	rec := g.as(t, g.ghost, "PUT", base, body)
	var got core.Grant
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		got != (core.Grant{SubjectKind: core.GrantMember, Subject: g.hubotSubject, Repo: g.r1, Access: core.AccessRead}) {
		t.Fatalf("admin grants = %d %s", rec.Code, rec.Body)
	}
	wantError(t, g.as(t, g.owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`","access":"all"}`), http.StatusBadRequest, "invalid")
	wantError(t, g.as(t, g.owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`","role":"x"}`), http.StatusBadRequest, "invalid")
	wantError(t, g.as(t, g.owner, "PUT", base, `{"subject":"1","repo":"`+g.r1+`","access":"read"}`), http.StatusNotFound, "not_found")
	wantError(t, g.as(t, g.owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"DEADBEEF","access":"read"}`), http.StatusNotFound, "not_found")
	rec = g.as(t, g.owner, "GET", base, "")
	var list []core.Grant
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0] != got {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}

	// taken back by body or query; a second time it is gone
	if rec := g.as(t, g.owner, "DELETE", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	wantError(t, g.as(t, g.owner, "DELETE", base+"?subject="+g.hubotSubject+"&repo="+g.r1, ""), http.StatusNotFound, "not_found")
	wantError(t, g.as(t, g.owner, "DELETE", base, `{"subject":"1","repo":"x","access":"read"}`), http.StatusBadRequest, "invalid")
	wantError(t, g.as(t, g.owner, "DELETE", base, `{"nope":1}`), http.StatusBadRequest, "invalid")
}

// TestGrantGatesRepos: a member reaches only granted repos, writes only with a write grant; a
// viewer only reads; owners and admins reach every repo; a grant taken back is gone at once.
func TestGrantGatesRepos(t *testing.T) {
	g := newGrantEnv(t)
	acme := "/api/v1/w/acme"
	hub := g.other

	// without a grant, a member sees no repo and every one answers not_found
	if got := hashesOf(t, g.as(t, hub, "GET", acme+"/repos", "")); len(got) != 0 {
		t.Fatalf("member's repos without a grant = %v", got)
	}
	if rec := g.as(t, hub, "GET", acme+"/overview", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), g.r1) {
		t.Fatalf("member's overview = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/repos/" + g.r1 + "/cards", "/repos/" + g.r1 + "/counts", "/repos/" + g.r1 + "/events", "/cards/" + g.k1, "/cards/CO-1"} {
		wantError(t, g.as(t, hub, "GET", acme+p, ""), http.StatusNotFound, "not_found")
	}

	// a read grant reads, and every write answers forbidden
	g.grant(t, "hubot", g.r1, core.AccessRead)
	if got := hashesOf(t, g.as(t, hub, "GET", acme+"/repos", "")); !slices.Equal(got, []string{g.r1}) {
		t.Fatalf("member's repos with a read grant = %v", got)
	}
	if rec := g.as(t, hub, "GET", acme+"/cards/"+g.k1, ""); rec.Code != http.StatusOK {
		t.Fatalf("read a granted card = %d %s", rec.Code, rec.Body)
	}
	if rec := g.as(t, hub, "GET", acme+"/cards/CO-1", ""); !strings.Contains(rec.Body.String(), g.k1) {
		t.Fatalf("search by short key = %d %s", rec.Code, rec.Body)
	}
	writes := []struct{ method, path, body string }{
		{"POST", "/repos/" + g.r1 + "/cards", `{"type":"task","subject":"x"}`},
		{"PATCH", "/cards/" + g.k1, `{"subject":"edited"}`},
		{"POST", "/cards/" + g.k1 + "/comments", `{"text":"hi"}`},
		{"POST", "/cards/" + g.k1 + "/queue", `{"text":""}`},
		{"POST", "/cards/" + g.k1 + "/move", `{"after":"` + g.k1 + `"}`},
		{"POST", "/cards/" + g.k1 + "/close", `{"text":"done"}`},
		{"POST", "/cards/" + g.k1 + "/tree", `{"roots":[{"type":"task","subject":"x"}],"queue":true}`},
	}
	for _, w := range writes {
		wantError(t, g.as(t, hub, w.method, acme+w.path, w.body), http.StatusConflict, "forbidden")
	}
	wantError(t, g.as(t, hub, "GET", acme+"/cards/"+g.k2, ""), http.StatusNotFound, "not_found")

	// a write grant files, edits, queues, reorders and closes; the repo's setup stays the admins'
	g.grant(t, "hubot", g.r1, core.AccessWrite)
	newKey := created[core.Card](t, g.as(t, hub, "POST", acme+"/repos/"+g.r1+"/cards", `{"type":"task","subject":"by hubot"}`)).Key
	for _, w := range []struct{ method, path, body string }{
		{"PATCH", "/cards/" + g.k1, `{"subject":"edited"}`},
		{"POST", "/cards/" + g.k1 + "/comments", `{"text":"hi"}`},
		{"POST", "/cards/" + g.k1 + "/queue", `{"text":""}`},
		{"POST", "/cards/" + newKey + "/move", `{"before":"` + g.k1 + `"}`},
		{"POST", "/cards/" + newKey + "/close", `{"text":"done"}`},
	} {
		if rec := g.as(t, hub, w.method, acme+w.path, w.body); rec.Code != http.StatusOK {
			t.Fatalf("%s %s with a write grant = %d %s", w.method, w.path, rec.Code, rec.Body)
		}
	}
	wantError(t, g.as(t, hub, "PATCH", acme+"/repos/"+g.r1, `{"name":"x"}`), http.StatusConflict, "forbidden")
	wantError(t, g.as(t, hub, "DELETE", acme+"/repos/"+g.r1, ""), http.StatusConflict, "forbidden")
	wantError(t, g.as(t, hub, "POST", acme+"/repos", `{"url":"https://github.com/o/three"}`), http.StatusConflict, "forbidden")

	// a viewer reads under a write grant, and writes nothing
	g.grant(t, "monalisa", g.r1, core.AccessWrite)
	if rec := g.as(t, g.mona, "GET", acme+"/repos/"+g.r1+"/cards", ""); rec.Code != http.StatusOK {
		t.Fatalf("viewer reads = %d %s", rec.Code, rec.Body)
	}
	for _, w := range writes {
		wantError(t, g.as(t, g.mona, w.method, acme+w.path, w.body), http.StatusConflict, "forbidden")
	}

	// owners and admins need no grant
	for _, ck := range []*http.Cookie{g.owner, g.ghost} {
		if got := hashesOf(t, g.as(t, ck, "GET", acme+"/repos", "")); len(got) != 2 {
			t.Fatalf("owner/admin repos = %v", got)
		}
		if rec := g.as(t, ck, "PATCH", acme+"/cards/"+g.k2, `{"subject":"x"}`); rec.Code != http.StatusOK {
			t.Fatalf("owner/admin edits = %d %s", rec.Code, rec.Body)
		}
	}

	// taken back, the next request answers not_found
	if rec := g.as(t, g.owner, "DELETE", acme+"/grants?subject="+g.hubotSubject+"&repo="+g.r1, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	wantError(t, g.as(t, hub, "GET", acme+"/cards/"+g.k1, ""), http.StatusNotFound, "not_found")
	if got := hashesOf(t, g.as(t, hub, "GET", acme+"/repos", "")); len(got) != 0 {
		t.Fatalf("member's repos after revoking = %v", got)
	}
}

// streamAs opens path's event stream on srv with cookie's session.
func streamAs(t *testing.T, srv *httptest.Server, path string, cookie *http.Cookie) *sseStream {
	t.Helper()
	req, err := http.NewRequest("GET", srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	return openStreamOf(t, req)
}

// ends waits for s to end, skipping what it still sends.
func (s *sseStream) ends(t *testing.T) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-s.blocks:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the stream is still open")
		}
	}
}

// TestStreamsFollowWorkspaceAndGrants: a stream gets only its workspace's changes, and of them
// only those of repos its caller sees, the changes to repositories too.
func TestStreamsFollowWorkspaceAndGrants(t *testing.T) {
	g := newGrantEnv(t)
	srv := httptest.NewServer(g.h)
	t.Cleanup(srv.Close)
	def := created[core.Repo](t, g.as(t, g.owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/def"}`)).Hash
	g.grant(t, "hubot", g.r1, core.AccessRead)

	inDefault := streamAs(t, srv, "/api/v1/events", g.owner)
	inAcme := streamAs(t, srv, "/api/v1/w/acme/events", g.owner)
	hubot := streamAs(t, srv, "/api/v1/w/acme/events", g.other)
	hubotR1 := streamAs(t, srv, "/api/v1/w/acme/repos/"+g.r1+"/events", g.other)

	// acme's changes reach neither the default workspace's streams nor, for r2, hubot's
	created[core.Card](t, g.as(t, g.owner, "POST", "/api/v1/w/acme/repos/"+g.r2+"/cards", `{"type":"task","subject":"r2"}`))
	if rec := g.as(t, g.owner, "PATCH", "/api/v1/w/acme/repos/"+g.r2, `{"name":"two"}`); rec.Code != http.StatusOK {
		t.Fatalf("rename r2 = %d %s", rec.Code, rec.Body)
	}
	created[core.Card](t, g.as(t, g.owner, "POST", "/api/v1/w/acme/repos/"+g.r1+"/cards", `{"type":"task","subject":"r1"}`))
	created[core.Card](t, g.as(t, g.owner, "POST", "/api/v1/repos/"+def+"/cards", `{"type":"task","subject":"def"}`))

	if c := inAcme.change(t); c.Repo != g.r2 || c.Kind != "cards" {
		t.Fatalf("acme's first = %+v", c)
	}
	if c := inAcme.change(t); c.Kind != "repos" {
		t.Fatalf("acme's second = %+v, want repos", c)
	}
	if c := inAcme.change(t); c.Repo != g.r1 {
		t.Fatalf("acme's third = %+v", c)
	}
	for _, s := range []*sseStream{hubot, hubotR1} {
		if c := s.change(t); c.Repo != g.r1 || c.Kind != "cards" {
			t.Fatalf("hubot's first = %+v, want r1's card", c)
		}
	}
	if c := inDefault.change(t); c.Repo != def {
		t.Fatalf("default's first = %+v, want %s", c, def)
	}

	// a grant changing tells hubot's overview; taking r1 back ends hubot's stream of it
	g.grant(t, "hubot", g.r2, core.AccessRead)
	if c := hubot.change(t); c.Kind != "repos" {
		t.Fatalf("after a new grant = %+v, want repos", c)
	}
	if rec := g.as(t, g.owner, "DELETE", "/api/v1/w/acme/grants?subject="+g.hubotSubject+"&repo="+g.r1, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	hubotR1.ends(t)
	if c := hubot.change(t); c.Kind != "repos" {
		t.Fatalf("after a revoke = %+v, want repos", c)
	}
}

func TestBrokerKeepsWorkspacesApart(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	sub := func(s Subscriber) <-chan Change {
		t.Helper()
		ch, cancel, ok := b.Subscribe(s)
		if !ok {
			t.Fatalf("subscribe %+v refused", s)
		}
		t.Cleanup(cancel)
		return ch
	}
	one := sub(Subscriber{Workspace: 1, Member: "u:1"})
	two := sub(Subscriber{Workspace: 2, Member: "u:2"})
	twoRepo := sub(Subscriber{Workspace: 2, Member: "u:3", Repo: apptest.RepoB})

	for _, c := range []Change{{Repo: apptest.RepoB, Kind: "cards"}, {Kind: "repos", About: apptest.RepoB}, {Kind: "members"}} {
		c.Workspace = 2
		b.Publish(c)
		if got := apptest.Recv(t, two); got.Kind != c.Kind {
			t.Errorf("workspace 2 got %+v, want %s", got, c.Kind)
		}
		if got := apptest.Recv(t, twoRepo); got.Kind != c.Kind {
			t.Errorf("workspace 2's repo stream got %+v, want %s", got, c.Kind)
		}
		apptest.AssertEmpty(t, one)
	}
	b.Publish(Change{Repo: apptest.RepoB, Kind: "cards"})
	apptest.AssertEmpty(t, two)
	b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace})
	apptest.Recv(t, one)
	apptest.Recv(t, two)
	apptest.Recv(t, twoRepo)
	b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace, Member: "u:2"})
	apptest.Recv(t, two)
	apptest.AssertEmpty(t, one)
	apptest.AssertEmpty(t, twoRepo)
}

// TestBrokerCapsPerWorkspaceAndMember: a workspace or member at its cap leaves the others theirs.
func TestBrokerCapsPerWorkspaceAndMember(t *testing.T) {
	setCaps(t, 100, 2, 100, 100)
	b := NewBroker(zerolog.Nop())
	for range 2 {
		if _, _, ok := b.Subscribe(Subscriber{Workspace: 1}); !ok {
			t.Fatal("refused under the workspace cap")
		}
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Repo: apptest.RepoB}); ok {
		t.Fatal("a full workspace took another stream")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 2}); !ok {
		t.Fatal("another workspace was refused")
	}

	setCaps(t, 100, 100, 1, 100)
	b = NewBroker(zerolog.Nop())
	_, cancel, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1"})
	if !ok {
		t.Fatal("refused under the member cap")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1", Repo: apptest.RepoB}); ok {
		t.Fatal("a member over their cap took another stream")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:2"}); !ok {
		t.Fatal("another member was refused")
	}
	cancel()
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1"}); !ok {
		t.Fatal("a freed slot was refused")
	}

	setCaps(t, 1, 100, 100, 100)
	b = NewBroker(zerolog.Nop())
	b.Subscribe(Subscriber{Workspace: 1})
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 2}); ok {
		t.Fatal("over the server's cap")
	}
}

func TestStreamMember(t *testing.T) {
	for _, tc := range []struct {
		id    int64
		login string
		want  string
	}{{7, "x", "u:7"}, {0, "x", "l:x"}, {0, "", ""}} {
		if got := streamMember(tc.id, tc.login); got != tc.want {
			t.Errorf("streamMember(%d, %q) = %q, want %q", tc.id, tc.login, got, tc.want)
		}
	}
}

// TestNotifyingWorkspaceChanges: a new workspace is told only to its owner's streams; a deleted
// one's streams read their access again.
func TestNotifyingWorkspaceChanges(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	owner, cancelO, _ := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Member: streamMember(101, "alice")})
	defer cancelO()
	other, cancelX, _ := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Member: streamMember(5, "bob")})
	defer cancelX()
	st := Notifying(fakeStore{}, b)
	if _, err := st.CreateWorkspace(t.Context(), core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, owner); c.Kind != "repos" {
		t.Fatalf("owner got %+v", c)
	}
	apptest.AssertEmpty(t, other)
	if err := st.DeleteWorkspace(t.Context(), "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan Change{owner, other} {
		if c := apptest.Recv(t, ch); c.Kind != "members" {
			t.Fatalf("after delete = %+v, want members", c)
		}
	}
}

// TestClearStackGrants: clearing a card's stackedOn takes write access; a reader or a viewer is
// refused and the card keeps its stack, and the one who clears it is the human on the event.
func TestClearStackGrants(t *testing.T) {
	g := newGrantEnv(t)
	const acme = "/api/v1/w/acme"
	top := created[core.Card](t, g.as(t, g.owner, "POST", acme+"/repos/"+g.r1+"/cards", `{"type":"task","subject":"top"}`)).Key
	if rec := g.as(t, g.owner, "PATCH", acme+"/cards/"+top, `{"stackedOn":"`+g.k1+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("stack = %d %s", rec.Code, rec.Body)
	}
	clear := `{"stackedOn":null}`

	g.grant(t, "hubot", g.r1, core.AccessRead)
	g.grant(t, "monalisa", g.r1, core.AccessWrite)
	for _, ck := range []*http.Cookie{g.other, g.mona} {
		wantError(t, g.as(t, ck, "PATCH", acme+"/cards/"+top, clear), http.StatusConflict, "forbidden")
	}
	if c := okCard(t, g.as(t, g.owner, "GET", acme+"/cards/"+top, "")); c.StackedOn == nil {
		t.Fatal("a refused clear dropped the stack")
	}

	g.grant(t, "hubot", g.r1, core.AccessWrite)
	rec := g.as(t, g.other, "PATCH", acme+"/cards/"+top, clear)
	c := okCard(t, rec)
	if ev := c.Activity[len(c.Activity)-1]; c.StackedOn != nil || ev.Kind != "link" || ev.Text != "Stack cleared" || ev.Actor != (core.Actor{Kind: "human", Name: "hubot"}) {
		t.Fatalf("cleared = %v, event %+v", c.StackedOn, ev)
	}
}

// okCard decodes the card a 200 answers with.
func okCard(t *testing.T, rec *httptest.ResponseRecorder) core.Card {
	t.Helper()
	var c core.Card
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}
