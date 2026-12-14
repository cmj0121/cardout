// Package surface names the parts of the server's surface the gates, the rate limits and the
// routes must agree on: which paths are the API, the probes, the SEO pages and the OAuth routes,
// and which are open without a credential.
package surface

import (
	"net/http"
	"strings"
)

// The fixed paths more than one package names.
const (
	Metrics = "/metrics"         // the Prometheus metrics: loopback only, or authenticated in service mode
	Webhook = "/webhooks/github" // where the GitHub App sends its webhooks

	OAuthResource  = "/.well-known/oauth-protected-resource"
	OAuthMetadata  = "/.well-known/oauth-authorization-server"
	OAuthAuthorize = "/oauth/authorize"
	OAuthToken     = "/oauth/token"
	OAuthRegister  = "/oauth/register"
)

// IsAPI reports whether p is under /api.
func IsAPI(p string) bool { return p == "/api" || strings.HasPrefix(p, "/api/") }

// IsProbe reports whether p is a health or readiness probe.
func IsProbe(p string) bool { return p == "/healthz" || p == "/readyz" }

// IsSEO reports whether p is robots.txt, a sitemap or a repository's entry page.
func IsSEO(p string) bool {
	switch p {
	case "/robots.txt", "/sitemap.xml", "/sitemap.txt":
		return true
	}
	if hash, ok := strings.CutPrefix(p, "/r/"); ok {
		return isSegment(hash)
	}
	rest, ok := strings.CutPrefix(p, "/w/")
	if !ok {
		return false
	}
	slug, hash, ok := strings.Cut(rest, "/r/")
	return ok && isSegment(slug) && isSegment(hash)
}

// isSegment reports whether s is one non-empty path segment other than "." and "..".
func isSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.Contains(s, "/")
}

// IsOAuth reports whether p is one of the OAuth routes service mode leaves open.
func IsOAuth(p string) bool {
	switch p {
	case OAuthResource, OAuthResource + "/mcp", OAuthMetadata, OAuthAuthorize, OAuthToken, OAuthRegister:
		return true
	}
	return false
}

// IsProtected reports whether an unauthenticated request to p gets 401 rather than 404 in
// service mode: the API, MCP, the skill and the metrics.
func IsProtected(p string) bool {
	return IsAPI(p) || p == "/mcp" || p == "/skill" || strings.HasPrefix(p, "/skill/") || p == Metrics
}

// OpenRead reports whether r is a GET or HEAD of the SEO surface or the probes, the reads
// every gate lets through.
func OpenRead(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && (IsSEO(r.URL.Path) || IsProbe(r.URL.Path))
}

// OpenWebhook reports whether r is a GitHub App webhook, which GitHub sends without a credential.
func OpenWebhook(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == Webhook
}
