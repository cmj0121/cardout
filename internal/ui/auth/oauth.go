// The OAuth authorization server agents sign in through: its metadata and client registration.

package auth

// OAuth sign-in for MCP clients in service mode, after the MCP authorization spec: CardOut is
// both the protected resource (/mcp) and its authorization server. A client finds the server
// from the 401's resource_metadata (RFC 9728) and its metadata (RFC 8414), registers a loopback
// redirect (RFC 7591), sends a member through /oauth/authorize (GitHub sign-in when there is no
// session, then a consent page) with PKCE S256, and trades the code at /oauth/token for an
// access token. On the consent page the member chooses one of their workspaces, every repository
// they reach there or some of them, and read or write access; the token is an agent token of
// theirs with that scope, never a session, so the database keeps only its hash.
//
// Registration is stateless: every client is public and may only redirect to loopback, so the
// code can reach only a program on the member's own machine, and PKCE binds it to the client that
// asked. Codes live in memory for oauthCodeTTL and are used once.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

const (
	oauthCodeTTL  = 5 * time.Minute
	oauthTokenTTL = 30 * 24 * time.Hour
	oauthCodeCap  = 256
	// oauthCodesPerUser is how many unused codes one member holds at a time.
	oauthCodesPerUser = 8
	oauthFormMax      = 16 << 10
)

// oauthGrant is what an authorization code stands for until it is traded: the client, the member
// who consented and the scope they chose.
type oauthGrant struct {
	clientID, redirectURI, challenge string
	login                            string
	user                             int64
	owner                            bool // the server's owner, who owns the default workspace
	workspace                        int64
	access                           string
	allRepos                         bool
	repos                            []string
	at                               time.Time
}

type oauthServer struct {
	au     *SignIn
	scheme func(*http.Request) string // the scheme a trusted proxy reports
	logger zerolog.Logger

	mu    sync.Mutex
	codes map[string]oauthGrant // hex SHA-256 of the code -> grant
}

// RegisterOAuth serves the OAuth routes for the accounts au signs in; scheme is the scheme a
// trusted proxy reports for a request.
func RegisterOAuth(r *gin.Engine, au *SignIn, scheme func(*http.Request) string, logger zerolog.Logger) {
	o := &oauthServer{au: au, scheme: scheme, logger: logger, codes: map[string]oauthGrant{}}
	r.GET(surface.OAuthResource, o.protectedResource)
	r.GET(surface.OAuthResource+"/mcp", o.protectedResource)
	r.GET(surface.OAuthMetadata, o.metadata)
	r.POST(surface.OAuthRegister, o.register)
	r.GET(surface.OAuthAuthorize, o.authorize)
	r.POST(surface.OAuthAuthorize, o.decide)
	r.POST(surface.OAuthToken, o.token)
}

// resourceMetadataURL is where a client reached on r's host reads the protected-resource metadata.
func resourceMetadataURL(scheme, host string) string {
	return origin(scheme, host) + surface.OAuthResource
}

// protectedResource names /mcp on the host the client used, and the canonical origin as its
// authorization server, so the browser part of sign-in runs where the session cookie lives.
func (o *oauthServer) protectedResource(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"resource":                 origin(o.scheme(c.Request), c.Request.Host) + "/mcp",
		"authorization_servers":    []string{o.au.origin},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "CardOut",
	})
}

func (o *oauthServer) metadata(c *gin.Context) {
	iss := o.au.origin
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + surface.OAuthAuthorize,
		"token_endpoint":                                 iss + surface.OAuthToken,
		"registration_endpoint":                          iss + surface.OAuthRegister,
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// oauthError answers an RFC 6749 error object.
func oauthError(c *gin.Context, status int, code, desc string) {
	c.Header("Cache-Control", "no-store")
	c.AbortWithStatusJSON(status, gin.H{"error": code, "error_description": desc})
}

// loopbackRedirect reports whether raw is an http redirect to this machine: localhost,
// 127.0.0.1 or [::1] on any port, without credentials or a fragment.
func loopbackRedirect(raw string) bool {
	if len(raw) > 512 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// register is dynamic client registration for public clients with loopback redirects.
func (o *oauthServer) register(c *gin.Context) {
	b, err := reqctx.ReadBody(c)
	if err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "unreadable request body")
		return
	}
	var in struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "the body must be a JSON object")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 8 {
		oauthError(c, http.StatusBadRequest, "invalid_redirect_uri", "name one to eight redirect URIs")
		return
	}
	for _, u := range in.RedirectURIs {
		if !loopbackRedirect(u) {
			oauthError(c, http.StatusBadRequest, "invalid_redirect_uri", "only http loopback redirect URIs are allowed")
			return
		}
	}
	if m := in.TokenEndpointAuthMethod; m != "" && m != "none" {
		oauthError(c, http.StatusBadRequest, "invalid_client_metadata", "only public clients (token_endpoint_auth_method none) are supported")
		return
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // crypto/rand.Read never returns an error
	name := in.ClientName
	if len(name) > 128 {
		name = name[:128]
	}
	reqctx.Log(c.Request.Context(), &o.logger).Info().Str("client_name", logSafe(name)).Msg("oauth client registered")
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{
		"client_id":                  "cardout-" + hex.EncodeToString(id),
		"client_id_issued_at":        authNow().Unix(),
		"client_name":                name,
		"redirect_uris":              in.RedirectURIs,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code"},
		"response_types":             []string{"code"},
	})
}
