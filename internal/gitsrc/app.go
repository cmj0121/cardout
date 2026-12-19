// The GitHub App: its JWT, installation tokens and the installations a user may link.

package gitsrc

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
)

// App is a GitHub App: it signs its own JWT with the App's private key and trades it for
// short-lived installation tokens. Neither the key, the JWT nor a token is ever logged.
type App struct {
	gh  *github
	id  int64
	key *rsa.PrivateKey
}

// ParseAppKey reads a GitHub App's PEM private key (PKCS#1 or PKCS#8 RSA).
func ParseAppKey(pem []byte) (*rsa.PrivateKey, error) {
	return jwt.ParseRSAPrivateKeyFromPEM(pem)
}

// NewApp returns GitHub App id, signing with key, on the API at base ("" for api.github.com)
// through hc (nil uses a client with a 60 s timeout).
func NewApp(hc *http.Client, base string, id int64, key *rsa.PrivateKey, logger zerolog.Logger, opts ...Option) *App {
	if base == "" {
		base = defaultAPI
	}
	return &App{gh: newGitHub(orDefaultClient(hc), base, logger, opts...), id: id, key: key}
}

// appJWTLife is how long one App JWT lives; GitHub accepts at most ten minutes.
const appJWTLife = 9 * time.Minute

// jwt returns a fresh App JWT, issued a minute in the past against clock drift.
func (a *App) jwt() (string, error) {
	now := a.gh.now()
	return jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    strconv.FormatInt(a.id, 10),
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
		ExpiresAt: jwt.NewNumericDate(now.Add(appJWTLife)),
	}).SignedString(a.key)
}

// Slug returns the App's slug (GET /app), which names its install page.
func (a *App) Slug(ctx context.Context) (string, error) {
	m, err := a.meta(ctx)
	if err != nil {
		return "", err
	}
	if m.Slug == "" {
		return "", readErr(ReasonNotFound)
	}
	return m.Slug, nil
}

// ClientID returns the App's OAuth client ID (GET /app), the one its user sign-in uses.
func (a *App) ClientID(ctx context.Context) (string, error) {
	m, err := a.meta(ctx)
	if err != nil {
		return "", err
	}
	if m.ClientID == "" {
		return "", readErr(ReasonNotFound)
	}
	return m.ClientID, nil
}

type appMeta struct {
	Slug     string `json:"slug"`
	ClientID string `json:"client_id"`
}

// meta reads the authenticated App (GET /app) with its JWT.
func (a *App) meta(ctx context.Context) (appMeta, error) {
	tok, err := a.jwt()
	if err != nil {
		return appMeta{}, readErr(ReasonUnsupported)
	}
	body, _, found, err := a.gh.fetch(ctx, Source{Token: tok}, a.gh.api+"/app", "application/vnd.github+json", false)
	if err != nil {
		return appMeta{}, err
	}
	var m appMeta
	if !found || json.Unmarshal(body, &m) != nil {
		return appMeta{}, readErr(ReasonNotFound)
	}
	return m, nil
}

// InstallationToken is a short-lived token of one installation; it is never stored.
type InstallationToken struct {
	Token     string
	ExpiresAt time.Time
}

// InstallationToken creates a token for installation id
// (POST /app/installations/{id}/access_tokens); not_found when the App has no such installation.
func (a *App) InstallationToken(ctx context.Context, id int64) (InstallationToken, error) {
	if id <= 0 {
		return InstallationToken{}, readErr(ReasonUnsupported)
	}
	jwtTok, err := a.jwt()
	if err != nil {
		return InstallationToken{}, readErr(ReasonUnsupported)
	}
	u := a.gh.api + "/app/installations/" + strconv.FormatInt(id, 10) + "/access_tokens"
	req, err := newAPIRequest(ctx, http.MethodPost, u, "application/vnd.github+json", jwtTok, nil)
	if err != nil {
		return InstallationToken{}, readErr(ReasonUnsupported)
	}
	resp, err := a.gh.hc.Do(req)
	if err != nil {
		a.gh.logger.Debug().Err(err).Int64("installation", id).Msg("github installation token request failed")
		a.gh.obs.APIError(ClassNetwork)
		return InstallationToken{}, readErr(ReasonNetwork)
	}
	defer closeBody(resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		a.gh.failed(resp)
	}
	switch {
	case resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return InstallationToken{}, readErr(ReasonNotFound)
	case rateLimited(resp):
		return InstallationToken{}, a.gh.limit(resp, jwtTok)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		a.gh.logger.Debug().Int("status", resp.StatusCode).Int64("installation", id).Msg("github refused the installation token")
		return InstallationToken{}, readErr(ReasonAuth)
	default:
		a.gh.logger.Debug().Int("status", resp.StatusCode).Int64("installation", id).Msg("github installation token request failed")
		return InstallationToken{}, readErr(ReasonNetwork)
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out) != nil || out.Token == "" {
		return InstallationToken{}, readErr(ReasonUnsupported)
	}
	return InstallationToken{Token: out.Token, ExpiresAt: out.ExpiresAt}, nil
}

// maxInstallationPages bounds InstallationRepos and UserInstallations to 50 pages of 100.
const maxInstallationPages = 50

// InstallationRepos returns the full names ("owner/name") of the repositories installation
// token reaches (GET /installation/repositories); too_large past maxInstallationPages pages.
func (a *App) InstallationRepos(ctx context.Context, token string) ([]string, error) {
	var names []string
	u := a.gh.api + "/installation/repositories?per_page=100"
	for page := 0; u != ""; page++ {
		if page == maxInstallationPages {
			return nil, readErr(ReasonTooLarge)
		}
		body, next, found, err := a.gh.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, readErr(ReasonNotFound)
		}
		var list struct {
			Repositories []struct {
				FullName string `json:"full_name"`
			} `json:"repositories"`
		}
		if json.Unmarshal(body, &list) != nil {
			return nil, readErr(ReasonUnsupported)
		}
		for _, r := range list.Repositories {
			names = append(names, r.FullName)
		}
		u = next
	}
	return names, nil
}

// UserInstallation is an installation of the App that a user's token can reach.
type UserInstallation struct {
	ID          int64
	Account     string // the login of the user or organization it is installed on
	AccountID   int64  // that account's GitHub ID
	AccountType string // "User" or "Organization", as GitHub names it
}

func (g *github) UserInstallations(ctx context.Context, token string) ([]UserInstallation, error) {
	var out []UserInstallation
	u := g.api + "/user/installations?" + url.Values{"per_page": {"100"}}.Encode()
	for page := 0; u != ""; page++ {
		if page == maxInstallationPages {
			return nil, readErr(ReasonTooLarge)
		}
		body, next, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, readErr(ReasonNotFound)
		}
		var list struct {
			Installations []struct {
				ID      int64 `json:"id"`
				Account struct {
					Login string `json:"login"`
					ID    int64  `json:"id"`
					Type  string `json:"type"`
				} `json:"account"`
			} `json:"installations"`
		}
		if json.Unmarshal(body, &list) != nil {
			return nil, readErr(ReasonUnsupported)
		}
		for _, i := range list.Installations {
			out = append(out, UserInstallation{ID: i.ID, Account: i.Account.Login, AccountID: i.Account.ID, AccountType: i.Account.Type})
		}
		u = next
	}
	return out, nil
}

func (g *github) OrgAdmin(ctx context.Context, token, org string) (bool, error) {
	if org == "" {
		return false, nil
	}
	body, _, found, err := g.fetch(ctx, Source{Token: token}, g.api+"/user/memberships/orgs/"+url.PathEscape(org), "application/vnd.github+json", false)
	if err != nil || !found {
		return false, err
	}
	var m struct {
		State string `json:"state"`
		Role  string `json:"role"`
	}
	if json.Unmarshal(body, &m) != nil {
		return false, readErr(ReasonUnsupported)
	}
	return m.State == "active" && m.Role == "admin", nil
}
