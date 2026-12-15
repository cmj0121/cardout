package auth_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/skill"
)

const (
	oauthVerifier = "verifier-0123456789-abcdefghijklmnopqrstuvwxyz"
	oauthRedirect = "http://localhost:53682/callback"
	oauthClientID = "cardout-test-client"
)

func oauthChallenge(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// oauthReq builds a request to target as a remote peer on the public host over https, where a
// session cookie goes by its __Host- name.
func oauthReq(method, target, body string, cookie *http.Cookie, header map[string]string) *http.Request {
	req := httptest.NewRequest(method, uitest.SvcPublic+target, strings.NewReader(body))
	req.RemoteAddr = uitest.SvcRemote
	req.Host = uitest.SvcHost
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		ck := *cookie
		if ck.Name == auth.SessionCookie {
			ck.Name = auth.SecureSessionCookie
		}
		req.AddCookie(&ck)
	}
	return req
}

func serveOAuth(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func authorizeQuery(redirect string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {oauthClientID}, "redirect_uri": {redirect},
		"code_challenge": {oauthChallenge(oauthVerifier)}, "code_challenge_method": {"S256"},
		"state": {"st-1"}, "resource": {uitest.SvcPublic + "/mcp"},
	}
}

// approve runs the consent form as the owner and returns the redirect back to the client.
func approve(t *testing.T, h http.Handler, cookie *http.Cookie, decision string) *url.URL {
	t.Helper()
	form := authorizeQuery(oauthRedirect)
	form.Set("decision", decision)
	rec := serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), cookie, map[string]string{
		"Origin": uitest.SvcPublic, "Content-Type": "application/x-www-form-urlencoded",
	}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("consent %s = %d %s", decision, rec.Code, rec.Body.String())
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(u.String(), oauthRedirect+"?") {
		t.Fatalf("consent redirect = %q", rec.Header().Get("Location"))
	}
	if u.Query().Get("state") != "st-1" || u.Query().Get("iss") != uitest.SvcPublic {
		t.Fatalf("consent redirect %q lacks state or iss", u)
	}
	return u
}

func exchange(h http.Handler, code, verifier string) *httptest.ResponseRecorder {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {oauthClientID},
		"redirect_uri": {oauthRedirect}, "code_verifier": {verifier},
	}
	return serveOAuth(h, oauthReq("POST", surface.OAuthToken, form.Encode(), nil, map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}))
}

func TestOAuthDiscovery(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)

	rec := serveOAuth(h, oauthReq("POST", "/mcp", "{}", nil, nil))
	if want := `Bearer resource_metadata="` + uitest.SvcPublic + surface.OAuthResource + `"`; rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != want {
		t.Fatalf("/mcp unauthenticated = %d %q, want 401 %q", rec.Code, rec.Header().Get("WWW-Authenticate"), want)
	}
	for _, p := range []string{surface.OAuthResource, surface.OAuthResource + "/mcp"} {
		rec = serveOAuth(h, oauthReq("GET", p, "", nil, nil))
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &prm) != nil || prm.Resource != uitest.SvcPublic+"/mcp" ||
			len(prm.AuthorizationServers) != 1 || prm.AuthorizationServers[0] != uitest.SvcPublic {
			t.Fatalf("%s = %d %s", p, rec.Code, rec.Body.String())
		}
	}
	rec = serveOAuth(h, oauthReq("GET", surface.OAuthMetadata, "", nil, nil))
	var md map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &md) != nil {
		t.Fatalf("metadata = %d %s", rec.Code, rec.Body.String())
	}
	for k, want := range map[string]string{
		"issuer": uitest.SvcPublic, "authorization_endpoint": uitest.SvcPublic + surface.OAuthAuthorize,
		"token_endpoint": uitest.SvcPublic + surface.OAuthToken, "registration_endpoint": uitest.SvcPublic + surface.OAuthRegister,
	} {
		if md[k] != want {
			t.Errorf("metadata %s = %v, want %s", k, md[k], want)
		}
	}
}

func TestOAuthRegister(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"redirect_uris":["http://localhost:53682/callback"],"client_name":"Claude Code"}`, 201},
		{`{"redirect_uris":["http://127.0.0.1:9/cb","http://[::1]:9/cb"],"token_endpoint_auth_method":"none"}`, 201},
		{`{"redirect_uris":["https://evil.example/cb"]}`, 400},
		{`{"redirect_uris":["http://localhost.evil.example/cb"]}`, 400},
		{`{"redirect_uris":["http://user@localhost/cb"]}`, 400},
		{`{"redirect_uris":[]}`, 400},
		{`{"redirect_uris":["http://localhost/cb"],"token_endpoint_auth_method":"client_secret_basic"}`, 400},
		{`not json`, 400},
	} {
		rec := serveOAuth(h, oauthReq("POST", surface.OAuthRegister, tc.body, nil, map[string]string{"Content-Type": "application/json"}))
		if rec.Code != tc.want {
			t.Errorf("register %s = %d %s, want %d", tc.body, rec.Code, rec.Body.String(), tc.want)
			continue
		}
		if tc.want == 201 && !strings.Contains(rec.Body.String(), `"client_id":"cardout-`) {
			t.Errorf("register %s = %s, want a client_id", tc.body, rec.Body.String())
		}
	}
}

func TestOAuthFlow(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen) // as Run serves it, security headers and all, so the consent page's policy must win
	q := authorizeQuery(oauthRedirect).Encode()

	rec := serveOAuth(h, oauthReq("GET", surface.OAuthAuthorize+"?"+q, "", nil, nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/github/login?next="+url.QueryEscape(surface.OAuthAuthorize+"?"+q) {
		t.Fatalf("authorize signed out = %d %q, want the GitHub sign-in back here", rec.Code, rec.Header().Get("Location"))
	}
	rec = serveOAuth(h, oauthReq("GET", surface.OAuthAuthorize+"?"+q, "", e.Owner, nil))
	if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, "octocat") || !strings.Contains(body, "localhost:53682") {
		t.Fatalf("consent page = %d %s", rec.Code, body)
	}
	// The consent form posts here and is answered with a redirect to the client's loopback callback,
	// which form-action checks too: the page's policy adds that origin and keeps the rest.
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self' http://localhost:53682") ||
		!strings.Contains(csp, "require-trusted-types-for 'script'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("consent page CSP = %q", csp)
	}
	// The browser sends the consent POST's Origin only under a policy that allows it; no-referrer sends null.
	if rp := rec.Header().Get("Referrer-Policy"); rp != "same-origin" || strings.Contains(rec.Body.String(), "no-referrer") {
		t.Fatalf("consent page Referrer-Policy = %q, want same-origin", rp)
	}
	form := authorizeQuery(oauthRedirect)
	form.Set("decision", "approve")
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), e.Owner, map[string]string{
		"Origin": "null", "Content-Type": "application/x-www-form-urlencoded",
	})); rec.Code != http.StatusForbidden {
		t.Fatalf("consent with Origin null = %d, want 403", rec.Code)
	}

	code := approve(t, h, e.Owner, "approve").Query().Get("code")
	if code == "" {
		t.Fatal("approve returned no code")
	}
	if rec := exchange(h, code, "wrong-verifier-0123456789-abcdefghijklmnopqrstuvwxyz"); rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_grant") {
		t.Fatalf("bad verifier = %d %s", rec.Code, rec.Body.String())
	}
	if rec := exchange(h, code, oauthVerifier); rec.Code != 400 {
		t.Fatalf("code reused after a failed exchange = %d, want 400", rec.Code)
	}

	code = approve(t, h, e.Owner, "approve").Query().Get("code")
	rec = exchange(h, code, oauthVerifier)
	var tok struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tok) != nil || tok.AccessToken == "" || tok.TokenType != "Bearer" ||
		tok.ExpiresIn <= 0 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token = %d %s", rec.Code, rec.Body.String())
	}
	if rec := exchange(h, code, oauthVerifier); rec.Code != 400 {
		t.Fatalf("code reused = %d, want 400", rec.Code)
	}

	// the access token is an agent token of uitest.Octocat's, kept as a hash, and no session cookie
	if !strings.HasPrefix(tok.AccessToken, "cot_") {
		t.Fatalf("access token %q is not an agent token", tok.AccessToken)
	}
	if rec := serveOAuth(h, oauthReq("GET", "/api/v1/repos", "", &http.Cookie{Name: auth.SessionCookie, Value: tok.AccessToken}, nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("access token as a cookie = %d, want 401", rec.Code)
	}
	bearer := map[string]string{"Authorization": "Bearer " + tok.AccessToken}
	if rec := serveOAuth(h, oauthReq("GET", "/api/v1/repos", "", nil, bearer)); rec.Code != 200 {
		t.Fatalf("API with the access token = %d %s", rec.Code, rec.Body.String())
	}
	// Writes are logged with their credential: the access token is an agent token of uitest.Octocat.
	serveOAuth(h, oauthReq("POST", "/api/v1/repos/"+e.Repo+"/cards", `{}`, nil, map[string]string{
		"Authorization": "Bearer " + tok.AccessToken, "Content-Type": "application/json",
	}))
	if logs := e.Logs.String(); !strings.Contains(logs, `"cred":"agent","actor":"octocat"`) {
		t.Fatalf("a write with the access token logs %s, want cred agent as octocat", logs)
	}
}

func TestOAuthDenyAndRefusals(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)

	if u := approve(t, h, e.Owner, "deny"); u.Query().Get("error") != "access_denied" || u.Query().Get("code") != "" {
		t.Fatalf("deny redirect = %s", u)
	}
	form := authorizeQuery(oauthRedirect)
	form.Set("decision", "approve")
	formHeader := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), e.Owner, formHeader)); rec.Code != http.StatusForbidden {
		t.Errorf("consent without Origin = %d, want 403", rec.Code)
	}
	formHeader["Origin"] = uitest.SvcPublic
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), e.Other, formHeader)); rec.Code != http.StatusUnauthorized {
		t.Errorf("consent by another login = %d, want 401", rec.Code)
	}
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthAuthorize, form.Encode(), nil, formHeader)); rec.Code != http.StatusUnauthorized {
		t.Errorf("consent signed out = %d, want 401", rec.Code)
	}

	q := authorizeQuery("https://evil.example/cb").Encode()
	if rec := serveOAuth(h, oauthReq("GET", surface.OAuthAuthorize+"?"+q, "", e.Owner, nil)); rec.Code != 400 || rec.Header().Get("Location") != "" {
		t.Errorf("authorize to a remote redirect = %d %q, want 400 without a redirect", rec.Code, rec.Header().Get("Location"))
	}
	v := authorizeQuery(oauthRedirect)
	v.Set("code_challenge_method", "plain")
	rec := serveOAuth(h, oauthReq("GET", surface.OAuthAuthorize+"?"+v.Encode(), "", e.Owner, nil))
	if loc, _ := url.Parse(rec.Header().Get("Location")); rec.Code != http.StatusSeeOther || loc.Query().Get("error") != "invalid_request" {
		t.Errorf("plain PKCE = %d %q, want invalid_request back to the client", rec.Code, rec.Header().Get("Location"))
	}

	if rec := serveOAuth(h, oauthReq("GET", "/api/v1/repos", "", nil, map[string]string{"Authorization": "Bearer " + e.Other.Value})); rec.Code != 401 {
		t.Errorf("another login's session as a bearer = %d, want 401", rec.Code)
	}
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthToken, "grant_type=refresh_token", nil, map[string]string{"Content-Type": "application/x-www-form-urlencoded"})); rec.Code != 400 || !strings.Contains(rec.Body.String(), "unsupported_grant_type") {
		t.Errorf("refresh grant = %d %s", rec.Code, rec.Body.String())
	}
}

// Without a static token the bearer is refused and OAuth stays the way in.
func TestOAuthWithoutStaticToken(t *testing.T) {
	e := uitest.NewSvc(t)
	h := uitest.NewServer(zerolog.Nop(), e.St,
		server.WithGitHubAPI(uitest.GitHub{Account: uitest.Octocat}),
		server.WithAuth(auth.Config{ClientID: apptest.ClientID, ClientSecret: apptest.ClientSecret, CallbackURL: uitest.SvcPublic + "/auth/github/callback"}),
		server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Owner: uitest.SvcOwner}))
	g := uitest.Guard(t, zerolog.Nop(), h, e.Listen, server.WithPublicURL(uitest.SvcPublic), server.WithService(auth.ServiceConfig{Owner: uitest.SvcOwner}))
	if rec := serveOAuth(g, oauthReq("GET", "/api/v1/repos", "", nil, map[string]string{"Authorization": "Bearer " + uitest.SvcToken})); rec.Code != 401 {
		t.Fatalf("static token with none configured = %d, want 401", rec.Code)
	}
	code := approve(t, g, e.Owner, "approve").Query().Get("code")
	rec := exchange(g, code, oauthVerifier)
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tok) != nil {
		t.Fatalf("token = %d %s", rec.Code, rec.Body.String())
	}
	if rec := serveOAuth(g, oauthReq("GET", "/skill/", "", nil, map[string]string{"Authorization": "Bearer " + tok.AccessToken})); rec.Code != 200 || strings.Contains(rec.Body.String(), "CARDOUT_TOKEN") {
		t.Fatalf("skill index without a static token = %d, want 200 without bearer commands", rec.Code)
	}
}

func TestOAuthSkillInstallOverMCP(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	code := approve(t, h, e.Owner, "approve").Query().Get("code")
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if rec := exchange(h, code, oauthVerifier); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &tok) != nil {
		t.Fatalf("token = %d %s", rec.Code, rec.Body.String())
	}
	header := map[string]string{
		"Authorization": "Bearer " + tok.AccessToken, "Accept": "application/json, text/event-stream",
		"Content-Type": "application/json",
	}
	rec := serveOAuth(h, oauthReq("POST", "/mcp", uitest.InitBody, nil, header))
	session := rec.Header().Get("Mcp-Session-Id")
	if rec.Code != 200 || session == "" {
		t.Fatalf("initialize = %d %s", rec.Code, rec.Body.String())
	}
	header["Mcp-Session-Id"] = session
	serveOAuth(h, oauthReq("POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil, header))
	rec = serveOAuth(h, oauthReq("POST", "/mcp", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"skill_install","arguments":{}}}`, nil, header))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `\"version\":\"`+skill.Default().Version()+`\"`) || !strings.Contains(body, "CARDOUT_EOF") {
		t.Fatalf("skill_install over OAuth = %d %s", rec.Code, body)
	}
	for _, secret := range []string{tok.AccessToken, uitest.SvcToken, "CARDOUT_TOKEN", "Authorization"} {
		if strings.Contains(body, secret) {
			t.Errorf("skill_install output names %q", secret)
		}
	}
}

// TestOAuthRegisterLogsClientNameSafely: the client_name a registration chose is logged with
// only [A-Za-z0-9_.-], at most 64 of them; the registration answer keeps it as sent.
func TestOAuthRegisterLogsClientNameSafely(t *testing.T) {
	e := uitest.NewSvc(t)
	h := e.Wrapped(t, e.Listen)
	body := `{"redirect_uris":["http://localhost:53682/callback"],"client_name":"Claude\n{\"level\":\"error\"} ` + strings.Repeat("z", 80) + `"}`
	if rec := serveOAuth(h, oauthReq("POST", surface.OAuthRegister, body, nil, map[string]string{"Content-Type": "application/json"})); rec.Code != 201 {
		t.Fatalf("register = %d %s", rec.Code, rec.Body)
	}
	logs := e.Logs.String()
	if strings.Contains(logs, `\n`) || strings.Contains(logs, strings.Repeat("z", 80)) || !strings.Contains(logs, `"client_name":"Claudelevelerror`) {
		t.Fatalf("client_name logged raw: %s", logs)
	}
}
