package surface

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPathKinds(t *testing.T) {
	kinds := map[string]func(string) bool{"api": IsAPI, "probe": IsProbe, "seo": IsSEO, "oauth": IsOAuth, "protected": IsProtected}
	for _, tt := range []struct {
		path string
		is   []string
	}{
		{"/api", []string{"api", "protected"}},
		{"/api/v1/repos", []string{"api", "protected"}},
		{"/apiary", nil},
		{"/healthz", []string{"probe"}},
		{"/readyz", []string{"probe"}},
		{"/readyz/", nil},
		{"/robots.txt", []string{"seo"}},
		{"/sitemap.xml", []string{"seo"}},
		{"/sitemap.txt", []string{"seo"}},
		{"/ROBOTS.TXT", nil},
		{"/r/ABCDEFGH", []string{"seo"}},
		{"/r/", nil},
		{"/r/..", nil},
		{"/r/.", nil},
		{"/r/ABCDEFGH/x", nil},
		{"/w/acme/r/ABCDEFGH", []string{"seo"}},
		{"/w/acme", nil},
		{"/w/acme/r/", nil},
		{"/w//r/ABCDEFGH", nil},
		{"/w/../r/ABCDEFGH", nil},
		{"/w/a/b/r/ABCDEFGH", nil},
		{"/w/acme/r/ABCDEFGH/x", nil},
		{OAuthResource, []string{"oauth"}},
		{OAuthResource + "/mcp", []string{"oauth"}},
		{OAuthMetadata, []string{"oauth"}},
		{OAuthAuthorize, []string{"oauth"}},
		{OAuthToken, []string{"oauth"}},
		{OAuthRegister, []string{"oauth"}},
		{"/oauth/revoke", nil},
		{"/mcp", []string{"protected"}},
		{"/mcp/x", nil},
		{"/skill", []string{"protected"}},
		{"/skill/cardout/SKILL.md", []string{"protected"}},
		{"/skills", nil},
		{Metrics, []string{"protected"}},
		{Webhook, nil},
		{"/", nil},
	} {
		want := map[string]bool{}
		for _, k := range tt.is {
			want[k] = true
		}
		for name, is := range kinds {
			if got := is(tt.path); got != want[name] {
				t.Errorf("%s: %s = %v, want %v", tt.path, name, got, want[name])
			}
		}
	}
}

func TestOpenRequests(t *testing.T) {
	for _, tt := range []struct {
		method, path  string
		read, webhook bool
	}{
		{http.MethodGet, "/robots.txt", true, false},
		{http.MethodHead, "/w/acme/r/ABCDEFGH", true, false},
		{http.MethodGet, "/healthz", true, false},
		{http.MethodHead, "/readyz", true, false},
		{http.MethodPost, "/robots.txt", false, false},
		{http.MethodPut, "/healthz", false, false},
		{http.MethodGet, "/api/v1/repos", false, false},
		{http.MethodGet, "/", false, false},
		{http.MethodPost, Webhook, false, true},
		{http.MethodGet, Webhook, false, false},
		{http.MethodPost, Webhook + "/", false, false},
	} {
		r := httptest.NewRequest(tt.method, tt.path, nil)
		if got := OpenRead(r); got != tt.read {
			t.Errorf("OpenRead(%s %s) = %v, want %v", tt.method, tt.path, got, tt.read)
		}
		if got := OpenWebhook(r); got != tt.webhook {
			t.Errorf("OpenWebhook(%s %s) = %v, want %v", tt.method, tt.path, got, tt.webhook)
		}
	}
}
