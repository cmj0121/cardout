package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// grantEnv is acme with two repos, r1 and r2, holding a card each: uitest.Octocat owns acme, hubot
// is a member, monalisa a viewer and ghost an admin; none has a grant yet.
type grantEnv struct {
	*uitest.WS
	r1, r2       string
	k1, k2       string
	mona, ghost  *http.Cookie
	hubotSubject string
}

func newGrantEnv(t *testing.T) *grantEnv {
	t.Helper()
	e := uitest.NewWS(t, server.WithGitHubAPI(memberAPI))
	e.AddWorkspace(t, "acme", map[string]string{"octocat": "owner", "hubot": "member", "monalisa": "viewer", "ghost": "admin"})
	g := &grantEnv{WS: e, mona: e.SignIn(t, "monalisa"), ghost: e.SignIn(t, "ghost"), hubotSubject: strconv.FormatInt(uitest.GhID("hubot"), 10)}
	g.r1 = uitest.Created[core.Repo](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/one"}`)).Hash
	g.r2 = uitest.Created[core.Repo](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos", `{"url":"https://github.com/o/two"}`)).Hash
	g.k1 = uitest.Created[core.Card](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos/"+g.r1+"/cards", `{"type":"task","subject":"one"}`)).Key
	g.k2 = uitest.Created[core.Card](t, e.As(t, e.Owner, "POST", "/api/v1/w/acme/repos/"+g.r2+"/cards", `{"type":"task","subject":"two"}`)).Key
	return g
}

// grant gives login access to repo, as acme's owner.
func (g *grantEnv) grant(t *testing.T, login, repo, access string) {
	t.Helper()
	body := `{"subject":"` + strconv.FormatInt(uitest.GhID(login), 10) + `","repo":"` + repo + `","access":"` + access + `"}`
	if rec := g.As(t, g.Owner, "PUT", "/api/v1/w/acme/grants", body); rec.Code != http.StatusOK {
		t.Fatalf("grant = %d %s", rec.Code, rec.Body)
	}
}

func TestGrantsAPI(t *testing.T) {
	g := newGrantEnv(t)
	const base = "/api/v1/w/acme/grants"
	body := `{"subject":"` + g.hubotSubject + `","repo":"` + g.r1 + `","access":"read"}`

	// only an owner or admin manages grants
	for _, ck := range []*http.Cookie{g.Other, g.mona} {
		uitest.WantError(t, g.As(t, ck, "GET", base, ""), http.StatusConflict, "forbidden")
		uitest.WantError(t, g.As(t, ck, "PUT", base, body), http.StatusConflict, "forbidden")
		uitest.WantError(t, g.As(t, ck, "DELETE", base+"?subject="+g.hubotSubject+"&repo="+g.r1, ""), http.StatusConflict, "forbidden")
	}
	rec := g.As(t, g.ghost, "PUT", base, body)
	var got core.Grant
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		got != (core.Grant{SubjectKind: core.GrantMember, Subject: g.hubotSubject, Repo: g.r1, Access: core.AccessRead}) {
		t.Fatalf("admin grants = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, g.As(t, g.Owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`","access":"all"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, g.As(t, g.Owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`","role":"x"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, g.As(t, g.Owner, "PUT", base, `{"subject":"1","repo":"`+g.r1+`","access":"read"}`), http.StatusNotFound, "not_found")
	uitest.WantError(t, g.As(t, g.Owner, "PUT", base, `{"subject":"`+g.hubotSubject+`","repo":"DEADBEEF","access":"read"}`), http.StatusNotFound, "not_found")
	rec = g.As(t, g.Owner, "GET", base, "")
	var list []core.Grant
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0] != got {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}

	// taken back by body or query; a second time it is gone
	if rec := g.As(t, g.Owner, "DELETE", base, `{"subject":"`+g.hubotSubject+`","repo":"`+g.r1+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, g.As(t, g.Owner, "DELETE", base+"?subject="+g.hubotSubject+"&repo="+g.r1, ""), http.StatusNotFound, "not_found")
	uitest.WantError(t, g.As(t, g.Owner, "DELETE", base, `{"subject":"1","repo":"x","access":"read"}`), http.StatusBadRequest, "invalid")
	uitest.WantError(t, g.As(t, g.Owner, "DELETE", base, `{"nope":1}`), http.StatusBadRequest, "invalid")
}

// TestGrantGatesRepos: a member reaches only granted repos, writes only with a write grant; a
// viewer only reads; owners and admins reach every repo; a grant taken back is gone at once.
func TestGrantGatesRepos(t *testing.T) {
	g := newGrantEnv(t)
	acme := "/api/v1/w/acme"
	hub := g.Other

	// without a grant, a member sees no repo and every one answers not_found
	if got := hashesOf(t, g.As(t, hub, "GET", acme+"/repos", "")); len(got) != 0 {
		t.Fatalf("member's repos without a grant = %v", got)
	}
	if rec := g.As(t, hub, "GET", acme+"/overview", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), g.r1) {
		t.Fatalf("member's overview = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/repos/" + g.r1 + "/cards", "/repos/" + g.r1 + "/counts", "/repos/" + g.r1 + "/events", "/cards/" + g.k1, "/cards/CO-1"} {
		uitest.WantError(t, g.As(t, hub, "GET", acme+p, ""), http.StatusNotFound, "not_found")
	}

	// a read grant reads, and every write answers forbidden
	g.grant(t, "hubot", g.r1, core.AccessRead)
	if got := hashesOf(t, g.As(t, hub, "GET", acme+"/repos", "")); !slices.Equal(got, []string{g.r1}) {
		t.Fatalf("member's repos with a read grant = %v", got)
	}
	if rec := g.As(t, hub, "GET", acme+"/cards/"+g.k1, ""); rec.Code != http.StatusOK {
		t.Fatalf("read a granted card = %d %s", rec.Code, rec.Body)
	}
	if rec := g.As(t, hub, "GET", acme+"/cards/CO-1", ""); !strings.Contains(rec.Body.String(), g.k1) {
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
		uitest.WantError(t, g.As(t, hub, w.method, acme+w.path, w.body), http.StatusConflict, "forbidden")
	}
	uitest.WantError(t, g.As(t, hub, "GET", acme+"/cards/"+g.k2, ""), http.StatusNotFound, "not_found")

	// a write grant files, edits, queues, reorders and closes; the repo's setup stays the admins'
	g.grant(t, "hubot", g.r1, core.AccessWrite)
	newKey := uitest.Created[core.Card](t, g.As(t, hub, "POST", acme+"/repos/"+g.r1+"/cards", `{"type":"task","subject":"by hubot"}`)).Key
	for _, w := range []struct{ method, path, body string }{
		{"PATCH", "/cards/" + g.k1, `{"subject":"edited"}`},
		{"POST", "/cards/" + g.k1 + "/comments", `{"text":"hi"}`},
		{"POST", "/cards/" + g.k1 + "/queue", `{"text":""}`},
		{"POST", "/cards/" + newKey + "/move", `{"before":"` + g.k1 + `"}`},
		{"POST", "/cards/" + newKey + "/close", `{"text":"done"}`},
	} {
		if rec := g.As(t, hub, w.method, acme+w.path, w.body); rec.Code != http.StatusOK {
			t.Fatalf("%s %s with a write grant = %d %s", w.method, w.path, rec.Code, rec.Body)
		}
	}
	uitest.WantError(t, g.As(t, hub, "PATCH", acme+"/repos/"+g.r1, `{"name":"x"}`), http.StatusConflict, "forbidden")
	uitest.WantError(t, g.As(t, hub, "DELETE", acme+"/repos/"+g.r1, ""), http.StatusConflict, "forbidden")
	uitest.WantError(t, g.As(t, hub, "POST", acme+"/repos", `{"url":"https://github.com/o/three"}`), http.StatusConflict, "forbidden")

	// a viewer reads under a write grant, and writes nothing
	g.grant(t, "monalisa", g.r1, core.AccessWrite)
	if rec := g.As(t, g.mona, "GET", acme+"/repos/"+g.r1+"/cards", ""); rec.Code != http.StatusOK {
		t.Fatalf("viewer reads = %d %s", rec.Code, rec.Body)
	}
	for _, w := range writes {
		uitest.WantError(t, g.As(t, g.mona, w.method, acme+w.path, w.body), http.StatusConflict, "forbidden")
	}

	// owners and admins need no grant
	for _, ck := range []*http.Cookie{g.Owner, g.ghost} {
		if got := hashesOf(t, g.As(t, ck, "GET", acme+"/repos", "")); len(got) != 2 {
			t.Fatalf("owner/admin repos = %v", got)
		}
		if rec := g.As(t, ck, "PATCH", acme+"/cards/"+g.k2, `{"subject":"x"}`); rec.Code != http.StatusOK {
			t.Fatalf("owner/admin edits = %d %s", rec.Code, rec.Body)
		}
	}

	// taken back, the next request answers not_found
	if rec := g.As(t, g.Owner, "DELETE", acme+"/grants?subject="+g.hubotSubject+"&repo="+g.r1, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	uitest.WantError(t, g.As(t, hub, "GET", acme+"/cards/"+g.k1, ""), http.StatusNotFound, "not_found")
	if got := hashesOf(t, g.As(t, hub, "GET", acme+"/repos", "")); len(got) != 0 {
		t.Fatalf("member's repos after revoking = %v", got)
	}
}

// TestStreamsFollowWorkspaceAndGrants: a stream gets only its workspace's changes, and of them
// only those of repos its caller sees, the changes to repositories too.
func TestStreamsFollowWorkspaceAndGrants(t *testing.T) {
	g := newGrantEnv(t)
	srv := httptest.NewServer(g.H)
	t.Cleanup(srv.Close)
	def := uitest.Created[core.Repo](t, g.As(t, g.Owner, "POST", "/api/v1/repos", `{"url":"https://github.com/o/def"}`)).Hash
	g.grant(t, "hubot", g.r1, core.AccessRead)

	inDefault := uitest.StreamAs(t, srv.URL+"/api/v1/events", g.Owner)
	inAcme := uitest.StreamAs(t, srv.URL+"/api/v1/w/acme/events", g.Owner)
	hubot := uitest.StreamAs(t, srv.URL+"/api/v1/w/acme/events", g.Other)
	hubotR1 := uitest.StreamAs(t, srv.URL+"/api/v1/w/acme/repos/"+g.r1+"/events", g.Other)

	// acme's changes reach neither the default workspace's streams nor, for r2, hubot's
	uitest.Created[core.Card](t, g.As(t, g.Owner, "POST", "/api/v1/w/acme/repos/"+g.r2+"/cards", `{"type":"task","subject":"r2"}`))
	if rec := g.As(t, g.Owner, "PATCH", "/api/v1/w/acme/repos/"+g.r2, `{"name":"two"}`); rec.Code != http.StatusOK {
		t.Fatalf("rename r2 = %d %s", rec.Code, rec.Body)
	}
	uitest.Created[core.Card](t, g.As(t, g.Owner, "POST", "/api/v1/w/acme/repos/"+g.r1+"/cards", `{"type":"task","subject":"r1"}`))
	uitest.Created[core.Card](t, g.As(t, g.Owner, "POST", "/api/v1/repos/"+def+"/cards", `{"type":"task","subject":"def"}`))

	if c := inAcme.Change(t); c.Repo != g.r2 || c.Kind != "cards" {
		t.Fatalf("acme's first = %+v", c)
	}
	if c := inAcme.Change(t); c.Kind != "repos" {
		t.Fatalf("acme's second = %+v, want repos", c)
	}
	if c := inAcme.Change(t); c.Repo != g.r1 {
		t.Fatalf("acme's third = %+v", c)
	}
	for _, s := range []*uitest.Stream{hubot, hubotR1} {
		if c := s.Change(t); c.Repo != g.r1 || c.Kind != "cards" {
			t.Fatalf("hubot's first = %+v, want r1's card", c)
		}
	}
	if c := inDefault.Change(t); c.Repo != def {
		t.Fatalf("default's first = %+v, want %s", c, def)
	}

	// a grant changing tells hubot's overview; taking r1 back ends hubot's stream of it
	g.grant(t, "hubot", g.r2, core.AccessRead)
	if c := hubot.Change(t); c.Kind != "repos" {
		t.Fatalf("after a new grant = %+v, want repos", c)
	}
	if rec := g.As(t, g.Owner, "DELETE", "/api/v1/w/acme/grants?subject="+g.hubotSubject+"&repo="+g.r1, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	hubotR1.Ends(t)
	if c := hubot.Change(t); c.Kind != "repos" {
		t.Fatalf("after a revoke = %+v, want repos", c)
	}
}

// TestClearStackGrants: clearing a card's stackedOn takes write access; a reader or a viewer is
// refused and the card keeps its stack, and the one who clears it is the human on the event.
func TestClearStackGrants(t *testing.T) {
	g := newGrantEnv(t)
	const acme = "/api/v1/w/acme"
	top := uitest.Created[core.Card](t, g.As(t, g.Owner, "POST", acme+"/repos/"+g.r1+"/cards", `{"type":"task","subject":"top"}`)).Key
	if rec := g.As(t, g.Owner, "PATCH", acme+"/cards/"+top, `{"stackedOn":"`+g.k1+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("stack = %d %s", rec.Code, rec.Body)
	}
	clear := `{"stackedOn":null}`

	g.grant(t, "hubot", g.r1, core.AccessRead)
	g.grant(t, "monalisa", g.r1, core.AccessWrite)
	for _, ck := range []*http.Cookie{g.Other, g.mona} {
		uitest.WantError(t, g.As(t, ck, "PATCH", acme+"/cards/"+top, clear), http.StatusConflict, "forbidden")
	}
	if c := okCard(t, g.As(t, g.Owner, "GET", acme+"/cards/"+top, "")); c.StackedOn == nil {
		t.Fatal("a refused clear dropped the stack")
	}

	g.grant(t, "hubot", g.r1, core.AccessWrite)
	rec := g.As(t, g.Other, "PATCH", acme+"/cards/"+top, clear)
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

// TestTouchedFollowsGrants: a member lists through ?touched= only the cards of a repository
// they are granted, as with the plain list: without a grant it answers not_found whatever the
// keys, and with one a key of a repository they are not granted names nothing.
func TestTouchedFollowsGrants(t *testing.T) {
	g := newGrantEnv(t)
	acme := "/api/v1/w/acme"
	both := "?touched=" + g.k1 + "&touched=" + g.k2
	for _, repo := range []string{g.r1, g.r2} {
		uitest.WantError(t, g.As(t, g.Other, "GET", acme+"/repos/"+repo+"/cards"+both, ""), http.StatusNotFound, "not_found")
	}
	g.grant(t, "hubot", g.r1, core.AccessRead)
	got := uitest.Decode[[]core.Card](t, g.As(t, g.Other, "GET", acme+"/repos/"+g.r1+"/cards"+both, ""), http.StatusOK)
	if len(got) != 1 || got[0].Key != g.k1 {
		t.Errorf("granted %s: touched = %+v, want %s alone", g.r1, got, g.k1)
	}
	plain, touched := g.As(t, g.Other, "GET", acme+"/repos/"+g.r2+"/cards", ""), g.As(t, g.Other, "GET", acme+"/repos/"+g.r2+"/cards"+both, "")
	uitest.WantError(t, touched, http.StatusNotFound, "not_found")
	if plain.Body.String() != touched.Body.String() {
		t.Errorf("not granted %s: touched answers %s, the plain list %s", g.r2, touched.Body, plain.Body)
	}
}

// keySpy is a store that records the card keys it is asked to read.
type keySpy struct {
	store.Store
	mu   sync.Mutex
	keys []string
}

func (s *keySpy) GetCard(ctx context.Context, key string) (core.Card, error) {
	s.mu.Lock()
	s.keys = append(s.keys, key)
	s.mu.Unlock()
	return s.Store.GetCard(ctx, key)
}

// TestRepoAccessFailsClosedOnBadKey: a card key the grant gate cannot read a repository from,
// for a caller who reaches repositories only through grants, answers not_found at the gate; the
// store is never asked for it.
func TestRepoAccessFailsClosedOnBadKey(t *testing.T) {
	st, path := uitest.SecretStore(t)
	spy := &keySpy{Store: st}
	h := server.New(zerolog.Nop(), nil, spy, server.WithReader(apptest.NewReader()),
		server.WithGitHubAPI(memberAPI), server.WithAuth(uitest.SignInConfig(uitest.Canonical, uitest.NoOAuth)))
	uitest.AddWorkspace(t, path, "acme", map[string]string{"hubot": "member"})
	hub := uitest.Session(t, st, "hubot", "")
	for _, key := range []string{"co-0000abcd-1", "CO-0000ABCD-01", "nonsense"} {
		rec := uitest.Do(h, uitest.Req{Method: "GET", Path: "/api/v1/w/acme/cards/" + key, Origin: uitest.Canonical, Cookies: []*http.Cookie{hub}})
		uitest.WantError(t, rec, http.StatusNotFound, "not_found")
	}
	if len(spy.keys) != 0 {
		t.Fatalf("the store was asked for %v", spy.keys)
	}
}
