package server

import (
	"context"
	"database/sql"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

type seoEnv struct {
	h    http.Handler
	st   store.Store
	path string
}

func newSEO(t *testing.T, opts ...Option) *seoEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path)
	ctx := context.Background()
	for _, r := range []core.NewRepo{
		{URL: "https://example.invalid/cmj/cardout"},
		{URL: "https://example.invalid/cmj/wisdom", Name: "cmj/wisdom<b>"},
		{URL: "https://example.invalid/cmj/secret"},
	} {
		if _, err := st.CreateRepo(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateCard(ctx, core.NewCard{Repo: apptest.RepoB, Type: "task", Subject: "one"}, localActor); err != nil {
		t.Fatal(err)
	}
	return &seoEnv{h: newTestServer(zerolog.Nop(), st, opts...), st: st, path: path}
}

// move puts repo hash in a new workspace slug; SQLite creates no workspace of its own.
func (e *seoEnv) move(t *testing.T, hash, slug string) {
	t.Helper()
	db, err := sql.Open("sqlite", e.path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"INSERT INTO workspaces (slug, name, plan, created_at) VALUES ('" + slug + "', '" + slug + "', 'unlimited', '2026-12-01T00:00:00.000Z')",
		"UPDATE repos SET workspace_id = (SELECT id FROM workspaces WHERE slug = '" + slug + "') WHERE hash = '" + hash + "'",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func (e *seoEnv) visibility(t *testing.T, hash, v string) {
	t.Helper()
	text := "version: 1\nrepo:\n  hash: " + hash + "\nseo:\n  visibility: " + v + "\n"
	// only the default branch's .cardout.yaml makes a repository public
	if _, _, err := e.st.SyncRules(context.Background(), hash, []byte(text), core.SourceRemote, core.Actor{Kind: "agent", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
}

func (e *seoEnv) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently && rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("GET %s Cache-Control = %q", path, rec.Header().Get("Cache-Control"))
	}
	return rec
}

func (e *seoEnv) want(t *testing.T, path, typ, body string) {
	t.Helper()
	rec := e.get(t, path)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != typ || rec.Body.String() != body {
		t.Errorf("GET %s = %d %q %q, want 200 %q %q", path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String(), typ, body)
	}
}

func sitemapLocs(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != xmlType || !strings.HasPrefix(rec.Body.String(), "<?xml") {
		t.Fatalf("sitemap.xml = %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	var set struct {
		XMLName xml.Name
		URLs    []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &set); err != nil {
		t.Fatalf("sitemap.xml: %v", err)
	}
	if set.XMLName.Space != "http://www.sitemaps.org/schemas/sitemap/0.9" || set.XMLName.Local != "urlset" {
		t.Errorf("root = %+v", set.XMLName)
	}
	var out []string
	for _, u := range set.URLs {
		out = append(out, u.Loc)
	}
	return out
}

func TestSEONoPublicRepo(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, apptest.RepoC, "private")
	e.want(t, "/robots.txt", textType, "User-agent: *\nDisallow: /\n")
	e.want(t, "/sitemap.txt", textType, "")
	if locs := sitemapLocs(t, e.get(t, "/sitemap.xml")); len(locs) != 0 {
		t.Errorf("sitemap.xml locs = %v", locs)
	}
}

func TestSEOPublicRepos(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, apptest.RepoA, "public")
	e.visibility(t, apptest.RepoB, "public")
	e.visibility(t, apptest.RepoC, "private")
	e.move(t, apptest.RepoB, "acme")
	const o = "http://127.0.0.1:8080"
	a, b := "/w/default/r/"+apptest.RepoA, "/w/acme/r/"+apptest.RepoB
	e.want(t, "/robots.txt", textType,
		"User-agent: *\nDisallow: /\nAllow: "+a+"$\nAllow: "+b+"$\nSitemap: "+o+"/sitemap.xml\n")
	e.want(t, "/sitemap.txt", textType, o+a+"\n"+o+b+"\n")
	if got := strings.Join(sitemapLocs(t, e.get(t, "/sitemap.xml")), ","); got != o+a+","+o+b {
		t.Errorf("sitemap.xml locs = %s", got)
	}
	if rec := e.get(t, b); rec.Code != 200 || !strings.Contains(rec.Body.String(), `<link rel="canonical" href="`+o+b+`">`) {
		t.Errorf("GET %s = %d:\n%s", b, rec.Code, rec.Body.String())
	}
	if rec := e.get(t, "/r/"+apptest.RepoB); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != b {
		t.Errorf("GET /r/%s = %d %q, want 301 %s", apptest.RepoB, rec.Code, rec.Header().Get("Location"), b)
	}
	if rec := e.get(t, "/w/default/r/"+apptest.RepoB); rec.Code != 404 {
		t.Errorf("GET under the wrong workspace = %d, want 404", rec.Code)
	}
}

func TestSEOEntryPage(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, apptest.RepoB, "public")
	e.visibility(t, apptest.RepoC, "private")

	page := "/w/default/r/" + apptest.RepoB
	rec := e.get(t, page)
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != htmlType {
		t.Fatalf("entry = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, s := range []string{
		"<title>cmj/wisdom&lt;b&gt; — CardOut</title>",
		`<meta name="description"`,
		`<link rel="canonical" href="http://127.0.0.1:8080` + page + `">`,
		"<h1>cmj/wisdom&lt;b&gt;</h1>",
		"<li>initial: 1</li>\n<li>queued: 0</li>",
		"<li>closed: 0</li>",
	} {
		if !strings.Contains(body, s) {
			t.Errorf("entry page lacks %q:\n%s", s, body)
		}
	}
	for _, s := range []string{"stylesheet", "<script", "<img", "style="} {
		if strings.Contains(body, s) {
			t.Errorf("entry page links an asset (%q)", s)
		}
	}

	for _, old := range []string{"/r/" + apptest.RepoB, "/r/" + strings.ToLower(apptest.RepoB), "/w/default/r/" + strings.ToLower(apptest.RepoB)} {
		rec = e.get(t, old)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != page {
			t.Errorf("GET %s = %d %q, want 301 %s", old, rec.Code, rec.Header().Get("Location"), page)
		}
	}

	var hidden []*httptest.ResponseRecorder
	for _, path := range []string{
		"/r/" + apptest.RepoC, "/r/00000000", "/r/" + apptest.RepoA, "/r/" + strings.ToLower(apptest.RepoC),
		"/w/default/r/" + apptest.RepoC, "/w/default/r/00000000", "/w/default/r/" + apptest.RepoA,
		"/w/acme/r/" + apptest.RepoB, "/w/DEFAULT/r/" + apptest.RepoB,
	} {
		hidden = append(hidden, e.get(t, path))
	}
	for _, rec := range hidden {
		if rec.Code != 404 || rec.Body.String() != "not found" || rec.Header().Get("Content-Type") != textType {
			t.Errorf("hidden = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
}

func TestSEOPublicURL(t *testing.T) {
	e := newSEO(t, WithPublicURL("https://cards.example.com"))
	e.visibility(t, apptest.RepoA, "public")
	const o = "https://cards.example.com"
	const page = "/w/default/r/" + apptest.RepoA
	e.want(t, "/robots.txt", textType, "User-agent: *\nDisallow: /\nAllow: "+page+"$\nSitemap: "+o+"/sitemap.xml\n")
	e.want(t, "/sitemap.txt", textType, o+page+"\n")
	if got := sitemapLocs(t, e.get(t, "/sitemap.xml")); len(got) != 1 || got[0] != o+page {
		t.Errorf("sitemap.xml locs = %v", got)
	}
	if body := e.get(t, page).Body.String(); !strings.Contains(body, `<link rel="canonical" href="`+o+page+`">`) {
		t.Errorf("canonical missing:\n%s", body)
	}
}

func TestParsePublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://cards.example.com":     "https://cards.example.com",
		"https://cards.example.com/":    "https://cards.example.com",
		"http://cards.example.com:8443": "http://cards.example.com:8443",
		"http://127.0.0.1:8080/":        "http://127.0.0.1:8080",
		"https://[2001:db8::1]:443":     "https://[2001:db8::1]:443",
	} {
		if got, err := ParsePublicURL(in); err != nil || got != want {
			t.Errorf("ParsePublicURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "cards.example.com", "/r", "ftp://cards.example.com", "https://", "https://:443",
		"https://cards.example.com/app", "https://cards.example.com//", "https://cards.example.com?x=1",
		"https://cards.example.com/?", "https://cards.example.com#top", "https://cards.example.com/#",
		"https://user:pw@cards.example.com", "https://user@cards.example.com", "https://cards.example.com/%2F",
	} {
		if got, err := ParsePublicURL(in); err == nil {
			t.Errorf("ParsePublicURL(%q) = %q, want error", in, got)
		}
	}
}

func TestLegacyRulesReadPrivateViaRESTAndMCP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := apptest.OpenStoreAt(t, path)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/cmj/legacy", Name: "legacy"}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := db.Exec("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')", apptest.RepoA, legacy); err != nil {
		t.Fatal(err)
	}

	e := &apiEnv{h: newTestServer(zerolog.Nop(), st), path: path}
	if r := ok[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); r.Visibility != "private" || r.DefaultBranch != "trunk" {
		t.Errorf("REST rules = %+v", r)
	}

	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	if r := call[core.Rules](t, mcpSession(t, srv.URL), "repo_rules", map[string]any{"repo": apptest.RepoA}); r.Visibility != "private" || r.DefaultBranch != "trunk" {
		t.Errorf("MCP repo_rules = %+v", r)
	}
}
