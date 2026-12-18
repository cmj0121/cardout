// Signing in through the fake GitHub, so scenarios act as members and agents of a service-mode board.

package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/cmj0121/cardout/tests/kit"
)

// Sign-in on the service-mode cardout: the fake GitHub signs in any login as the GitHub account
// of that login, whose one verified email is <login>@emailDomain, so stressOwner's matches the
// server's CARDOUT_OWNER and makes it the owner, and every other login is a member.
const (
	stressOwner     = "stress-owner"
	emailDomain     = "cardout-stress.invalid"
	tokenPrefix     = "gho_cardout_stress_"
	stressClientID  = "cardout-stress"
	stressClientKey = "cardout-stress-client-secret"
)

// loginRE is a GitHub login, as cardout checks it.
var loginRE = regexp.MustCompile(`^[A-Za-z0-9](?:-?[A-Za-z0-9]){0,38}$`)

func emailOf(login string) string { return login + "@" + emailDomain }

// userID is login's GitHub user id: fixed per login, so signing in again is the same account.
func userID(login string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(login)))
	return int64(h.Sum32()) + 1
}

// signInPath reports whether r is one of the GitHub calls a sign-in makes: the code exchange,
// the profile and emails of the account signed in, and another account's profile.
func signInPath(r *http.Request) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost:
		return p == "/login/oauth/access_token"
	case r.Method != http.MethodGet:
		return false
	}
	return p == "/user" || p == "/user/emails" || strings.HasPrefix(p, "/users/")
}

// serveSignIn answers a signInPath call. The code a sign-in exchanges is the login itself, and
// the access token it gets names that login.
func serveSignIn(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	p := r.URL.Path
	if p == "/login/oauth/access_token" {
		code := r.FormValue("code")
		if !loginRE.MatchString(code) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"bad_verification_code"}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","scope":"repo,read:user,user:email"}`, tokenPrefix+code)
		return
	}
	if login, ok := strings.CutPrefix(p, "/users/"); ok {
		if !loginRE.MatchString(login) {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"id":%d,"login":%q}`, userID(login), login)
		return
	}
	_, tok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	login, ok := strings.CutPrefix(tok, tokenPrefix)
	if !ok || !loginRE.MatchString(login) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
		return
	}
	if p == "/user/emails" {
		fmt.Fprintf(w, `[{"email":%q,"verified":true,"primary":true}]`, emailOf(login))
		return
	}
	fmt.Fprintf(w, `{"id":%d,"login":%q}`, userID(login), login)
}

// serviceSetup is what a service-mode cardout signing in through the fake GitHub at gh needs:
// its environment and the static bearer token that acts as its owner.
func serviceSetup(gh string) (env []string, bearer string) {
	bearer, secret := kit.RandomHex(32), kit.RandomHex(32)
	return []string{
		"CARDOUT_GITHUB_URL=" + gh,
		"CARDOUT_GITHUB_CLIENT_ID=" + stressClientID,
		"CARDOUT_GITHUB_CLIENT_SECRET=" + stressClientKey,
		"CARDOUT_SECRET=" + secret,
		"CARDOUT_OWNER=" + emailOf(stressOwner),
		"CARDOUT_TOKEN=" + bearer,
		// the scenarios measure cardout's caps, not its rate limits
		"CARDOUT_RATE_LIMIT_TOKEN=0",
		"CARDOUT_RATE_LIMIT_WORKSPACE=0",
		"CARDOUT_RATE_LIMIT_IP=0",
		// sse_caps fills the server's event streams from one login's workspaces
		"CARDOUT_WORKSPACES_PER_USER=" + strconv.Itoa(workspacesPerUser),
		// and no scenario is about the review of new repositories, which would need a CardOut admin
		"CARDOUT_REPO_REVIEW=0",
		// and on PostgreSQL it connects as the role that created the database, usually a superuser
		"CARDOUT_ALLOW_RLS_BYPASS=1",
	}, bearer
}

// headers is a RoundTripper that sets its headers on every request it sends.
type headers struct {
	set  http.Header
	next http.RoundTripper
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.set {
		r.Header[k] = v
	}
	return h.next.RoundTrip(r)
}

// with returns a client to the same cardout that sends hdr on every request, and keeps cookies
// in jar when it is not nil.
func (c *client) with(hdr http.Header, jar http.CookieJar) *client {
	next := c.hc.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	hc := &http.Client{Timeout: c.hc.Timeout, Jar: jar, Transport: headers{set: hdr, next: next}}
	return &client{base: c.base, hc: hc, ws: c.ws}
}

// bearer returns a client that authenticates with tok: the static bearer or an agent token.
func (c *client) bearer(tok string) *client {
	return c.with(http.Header{"Authorization": {"Bearer " + tok}}, nil)
}

// member is a person signed in to the board, through the fake GitHub, with their session.
type member struct {
	login string
	c     *client // with the session cookie and the board's Origin
	root  *client // the cardout, without credentials
}

// signIn signs login in through cardout's own GitHub sign-in: /auth/github/login sends it to
// the fake GitHub, whose code /auth/github/callback exchanges for the session cookie. A login
// other than stressOwner must be admitted: on PostgreSQL anyone may sign in to create a
// workspace; on SQLite a member of the default workspace (see addMember).
func (c *client) signIn(ctx context.Context, login string) (*member, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	m := &member{login: login, c: c.with(http.Header{"Origin": {c.base}}, jar), root: c}
	hc := *m.c.hc
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(u string) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		resp, err := hc.Do(req)
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			return "", fmt.Errorf("sign in %s: GET %s: %d, want a redirect", login, req.URL.Path, resp.StatusCode)
		}
		return resp.Header.Get("Location"), nil
	}
	to, err := get(c.base + "/auth/github/login")
	if err != nil {
		return nil, err
	}
	authz, err := url.Parse(to)
	if err != nil || authz.Path != "/login/oauth/authorize" || authz.Query().Get("state") == "" {
		return nil, fmt.Errorf("sign in %s: cardout sent it to %q, not the fake GitHub's sign-in page", login, to)
	}
	q := url.Values{"code": {login}, "state": {authz.Query().Get("state")}}
	back, err := get(c.base + "/auth/github/callback?" + q.Encode())
	if err != nil {
		return nil, err
	}
	if strings.Contains(back, "error=") {
		return nil, fmt.Errorf("sign in %s: cardout answered %s", login, back)
	}
	return m, nil
}

// createWorkspace creates workspace slug, which the member then owns; it needs PostgreSQL.
func (m *member) createWorkspace(ctx context.Context, slug string) error {
	return m.c.api(ctx, http.MethodPost, "/workspaces", map[string]string{"slug": slug}, nil)
}

// addMember adds the GitHub account login to workspace slug ("" the default one) with role (""
// a member).
func (m *member) addMember(ctx context.Context, slug, login, role string) error {
	return m.c.in(slug).api(ctx, http.MethodPost, "/members", map[string]string{"login": login, "role": role}, nil)
}

// createToken creates the member's agent token name in workspace slug ("" the default one), with
// write access to every repository the member reaches, and returns its value.
func (m *member) createToken(ctx context.Context, slug, name string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	in := map[string]any{"name": name, "access": "write", "allRepos": true}
	if err := m.c.in(slug).api(ctx, http.MethodPost, "/tokens", in, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", fmt.Errorf("agent token %s: cardout answered no value", name)
	}
	return out.Token, nil
}

// agent returns a client that acts with the agent token tok in workspace slug, without the
// member's session.
func (m *member) agent(slug, tok string) *client {
	return m.root.bearer(tok).in(slug)
}
