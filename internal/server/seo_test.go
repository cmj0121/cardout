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

	"github.com/cmj0121/cardout/internal/store"
)

const repoC = "C0FFEE00"

type seoEnv struct {
	h  http.Handler
	st store.Store
}

func newSEO(t *testing.T, opts ...Option) *seoEnv {
	t.Helper()
	st := openStore(t)
	ctx := context.Background()
	for _, r := range []store.NewRepo{
		{URL: "https://example.invalid/cmj/cardout"},
		{URL: "https://example.invalid/cmj/wisdom", Name: "cmj/wisdom<b>"},
		{URL: "https://example.invalid/cmj/secret"},
	} {
		if _, err := st.CreateRepo(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateCard(ctx, store.NewCard{Repo: repoB, Type: "task", Subject: "one"}, localActor); err != nil {
		t.Fatal(err)
	}
	return &seoEnv{h: newTestServer(zerolog.Nop(), st, opts...), st: st}
}

func (e *seoEnv) visibility(t *testing.T, hash, v string) {
	t.Helper()
	text := "version: 1\nrepo:\n  hash: " + hash + "\nseo:\n  visibility: " + v + "\n"
	if _, _, err := e.st.SyncRules(context.Background(), hash, []byte(text), store.SourceAgent, store.Actor{Kind: "agent", Name: "claude"}); err != nil {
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
	e.visibility(t, repoC, "private")
	e.want(t, "/robots.txt", textType, "User-agent: *\nDisallow: /\n")
	e.want(t, "/sitemap.txt", textType, "")
	if locs := sitemapLocs(t, e.get(t, "/sitemap.xml")); len(locs) != 0 {
		t.Errorf("sitemap.xml locs = %v", locs)
	}
}

func TestSEOPublicRepos(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, repoA, "public")
	e.visibility(t, repoB, "public")
	e.visibility(t, repoC, "private")
	const o = "http://127.0.0.1:8080"
	e.want(t, "/robots.txt", textType,
		"User-agent: *\nDisallow: /\nAllow: /r/"+repoA+"$\nAllow: /r/"+repoB+"$\nSitemap: "+o+"/sitemap.xml\n")
	e.want(t, "/sitemap.txt", textType, o+"/r/"+repoA+"\n"+o+"/r/"+repoB+"\n")
	if got := strings.Join(sitemapLocs(t, e.get(t, "/sitemap.xml")), ","); got != o+"/r/"+repoA+","+o+"/r/"+repoB {
		t.Errorf("sitemap.xml locs = %s", got)
	}
}

func TestSEOEntryPage(t *testing.T) {
	e := newSEO(t)
	e.visibility(t, repoB, "public")
	e.visibility(t, repoC, "private")

	rec := e.get(t, "/r/"+repoB)
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != htmlType {
		t.Fatalf("entry = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, s := range []string{
		"<title>cmj/wisdom&lt;b&gt; — CardOut</title>",
		`<meta name="description"`,
		`<link rel="canonical" href="http://127.0.0.1:8080/r/` + repoB + `">`,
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

	rec = e.get(t, "/r/"+strings.ToLower(repoB))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/r/"+repoB {
		t.Errorf("lowercase = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	private, unknown := e.get(t, "/r/"+repoC), e.get(t, "/r/00000000")
	for _, rec := range []*httptest.ResponseRecorder{private, unknown, e.get(t, "/r/"+repoA), e.get(t, "/r/"+strings.ToLower(repoC))} {
		if rec.Code != 404 || rec.Body.String() != "not found" || rec.Header().Get("Content-Type") != textType {
			t.Errorf("hidden = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
}

func TestSEOPublicURL(t *testing.T) {
	e := newSEO(t, WithPublicURL("https://cards.example.com"))
	e.visibility(t, repoA, "public")
	const o = "https://cards.example.com"
	e.want(t, "/robots.txt", textType, "User-agent: *\nDisallow: /\nAllow: /r/"+repoA+"$\nSitemap: "+o+"/sitemap.xml\n")
	e.want(t, "/sitemap.txt", textType, o+"/r/"+repoA+"\n")
	if got := sitemapLocs(t, e.get(t, "/sitemap.xml")); len(got) != 1 || got[0] != o+"/r/"+repoA {
		t.Errorf("sitemap.xml locs = %v", got)
	}
	if body := e.get(t, "/r/"+repoA).Body.String(); !strings.Contains(body, `<link rel="canonical" href="`+o+`/r/`+repoA+`">`) {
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
	st := openStoreAt(t, path)
	if _, err := st.CreateRepo(context.Background(), store.NewRepo{URL: "https://example.invalid/cmj/legacy", Name: "legacy"}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := db.Exec("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')", repoA, legacy); err != nil {
		t.Fatal(err)
	}

	e := &apiEnv{h: newTestServer(zerolog.Nop(), st), path: path}
	if r := ok[store.Rules](t, e, "GET", "/api/v1/repos/"+repoA+"/rules", "", 200); r.Visibility != "private" || r.DefaultBranch != "trunk" {
		t.Errorf("REST rules = %+v", r)
	}

	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	if r := call[store.Rules](t, mcpSession(t, srv.URL), "repo_rules", map[string]any{"repo": repoA}); r.Visibility != "private" || r.DefaultBranch != "trunk" {
		t.Errorf("MCP repo_rules = %+v", r)
	}
}
