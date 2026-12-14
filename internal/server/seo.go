package server

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

const (
	textType = "text/plain; charset=utf-8"
	xmlType  = "application/xml; charset=utf-8"
	htmlType = "text/html; charset=utf-8"
)

// ParsePublicURL validates a --public-url value: an absolute http(s) URL with
// a host and no path, query, fragment or userinfo. The trailing "/" is trimmed.
func ParsePublicURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid public URL %q: %w", raw, err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("public URL %q must use http or https", raw)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("public URL %q has no host", raw)
	case u.User != nil:
		return "", fmt.Errorf("public URL %q must not contain userinfo", raw)
	case u.Path != "" && u.Path != "/", u.RawPath != "":
		return "", fmt.Errorf("public URL %q must not have a path", raw)
	case u.RawQuery != "" || u.ForceQuery:
		return "", fmt.Errorf("public URL %q must not have a query", raw)
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return "", fmt.Errorf("public URL %q must not have a fragment", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// repoLister is the one read the repository look-ups need of the store.
type repoLister interface {
	ListRepos(ctx context.Context) ([]core.Repo, error)
}

// seoStore is what the public pages read: the repositories and their cards' counts.
type seoStore interface {
	repoLister
	PublicRepos(ctx context.Context) ([]core.Repo, error)
	PublicRepo(ctx context.Context, hash string) (core.Repo, error)
	Counts(ctx context.Context, repo string) (map[string]int, error)
}

// findRepo returns the repo with hash, or a NotFound error.
func findRepo(ctx context.Context, st repoLister, hash string) (core.Repo, error) {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return core.Repo{}, err
	}
	for _, r := range repos {
		if r.Hash == hash {
			return r, nil
		}
	}
	return core.Repo{}, &core.Error{Code: core.NotFound, Message: "repository " + hash + " not found"}
}

type urlset struct {
	XMLName xml.Name `xml:"urlset"`
	Xmlns   string   `xml:"xmlns,attr"`
	URLs    []sitemapURL
}

type sitemapURL struct {
	XMLName xml.Name `xml:"url"`
	Loc     string   `xml:"loc"`
}

var entryPage = template.Must(template.New("entry").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Name}} — CardOut</title>
<meta name="description" content="{{.Name}} on CardOut: {{.Total}} cards.">
<link rel="canonical" href="{{.Canonical}}">
</head>
<body>
<h1>{{.Name}}</h1>
<ul>
{{range .Counts}}<li>{{.Status}}: {{.N}}</li>
{{end}}</ul>
</body>
</html>
`))

type statusCount struct {
	Status string
	N      int
}

// slugOf is the slug of the workspace owning repo; Repo.Workspace leaves the default one empty.
func slugOf(repo core.Repo) string {
	if repo.Workspace == "" {
		return "default"
	}
	return repo.Workspace
}

// pagePath is the entry page path of repo: /w/<slug>/r/<HASH>.
func pagePath(repo core.Repo) string { return "/w/" + slugOf(repo) + "/r/" + repo.Hash }

// registerSEO serves robots.txt, the sitemaps and the /w/:slug/r/:hash entry pages of
// public repos, and redirects the old /r/:hash to them. The origin is publicURL, else
// the request Host (hostGuard checked it).
func registerSEO(r *gin.Engine, logger zerolog.Logger, st seoStore, publicURL string) {
	getHead := []string{http.MethodGet, http.MethodHead}
	origin := func(c *gin.Context) string {
		if publicURL != "" {
			return publicURL
		}
		return "http://" + c.Request.Host
	}
	serve := func(c *gin.Context, status int, typ string, body []byte) {
		c.Header("Cache-Control", "no-cache")
		c.Data(status, typ, body)
	}
	internal := func(c *gin.Context, err error) {
		reqLog(c.Request.Context(), &logger).Error().Err(err).Str("path", c.Request.URL.Path).Msg("seo request failed")
		serve(c, http.StatusInternalServerError, textType, []byte("internal error\n"))
	}
	public := func(c *gin.Context) ([]core.Repo, bool) {
		repos, err := st.PublicRepos(c.Request.Context())
		if err != nil {
			internal(c, err)
			return nil, false
		}
		return repos, true
	}

	r.Match(getHead, "/robots.txt", func(c *gin.Context) {
		repos, ok := public(c)
		if !ok {
			return
		}
		var b strings.Builder
		b.WriteString("User-agent: *\nDisallow: /\n")
		for _, repo := range repos {
			b.WriteString("Allow: " + pagePath(repo) + "$\n")
		}
		if len(repos) > 0 {
			b.WriteString("Sitemap: " + origin(c) + "/sitemap.xml\n")
		}
		serve(c, http.StatusOK, textType, []byte(b.String()))
	})

	r.Match(getHead, "/sitemap.xml", func(c *gin.Context) {
		repos, ok := public(c)
		if !ok {
			return
		}
		set := urlset{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		for _, repo := range repos {
			set.URLs = append(set.URLs, sitemapURL{Loc: origin(c) + pagePath(repo)})
		}
		out, err := xml.MarshalIndent(set, "", "  ")
		if err != nil {
			internal(c, err)
			return
		}
		serve(c, http.StatusOK, xmlType, append([]byte(xml.Header), append(out, '\n')...))
	})

	r.Match(getHead, "/sitemap.txt", func(c *gin.Context) {
		repos, ok := public(c)
		if !ok {
			return
		}
		var b strings.Builder
		for _, repo := range repos {
			b.WriteString(origin(c) + pagePath(repo) + "\n")
		}
		serve(c, http.StatusOK, textType, []byte(b.String()))
	})

	// lookup finds the public repo of the :hash param; when there is none it has answered.
	lookup := func(c *gin.Context) (core.Repo, bool) {
		repo, err := st.PublicRepo(c.Request.Context(), strings.ToUpper(c.Param("hash")))
		if core.CodeOf(err) == core.NotFound {
			serve(c, http.StatusNotFound, textType, []byte("not found"))
			return core.Repo{}, false
		}
		if err != nil {
			internal(c, err)
			return core.Repo{}, false
		}
		return repo, true
	}
	redirect := func(c *gin.Context, repo core.Repo) {
		c.Header("Cache-Control", "no-cache")
		c.Redirect(http.StatusMovedPermanently, pagePath(repo))
	}

	r.Match(getHead, "/r/:hash", func(c *gin.Context) {
		if repo, ok := lookup(c); ok {
			redirect(c, repo)
		}
	})

	r.Match(getHead, "/w/:slug/r/:hash", func(c *gin.Context) {
		repo, ok := lookup(c)
		if !ok {
			return
		}
		if c.Param("slug") != slugOf(repo) {
			serve(c, http.StatusNotFound, textType, []byte("not found"))
			return
		}
		if c.Param("hash") != repo.Hash {
			redirect(c, repo)
			return
		}
		counts, err := st.Counts(c.Request.Context(), repo.Hash)
		if err != nil {
			internal(c, err)
			return
		}
		data := struct {
			Name, Canonical string
			Total           int
			Counts          []statusCount
		}{Name: repo.Name, Canonical: origin(c) + pagePath(repo)}
		for _, s := range core.Statuses {
			data.Counts = append(data.Counts, statusCount{s, counts[s]})
			data.Total += counts[s]
		}
		var b bytes.Buffer
		if err := entryPage.Execute(&b, data); err != nil {
			internal(c, err)
			return
		}
		serve(c, http.StatusOK, htmlType, b.Bytes())
	})
}
