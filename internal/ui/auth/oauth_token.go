// The OAuth authorization codes and their exchange for an agent token.

package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

func codeID(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (o *oauthServer) addCode(code string, g oauthGrant) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var oldest string
	for id, q := range o.codes {
		if g.at.Sub(q.at) >= oauthCodeTTL {
			delete(o.codes, id)
		} else if oldest == "" || q.at.Before(o.codes[oldest].at) {
			oldest = id
		}
	}
	if len(o.codes) >= oauthCodeCap {
		delete(o.codes, oldest)
	}
	o.codes[codeID(code)] = g
}

// takeCode consumes code; ok is false when it is unknown, used or expired.
func (o *oauthServer) takeCode(code string) (oauthGrant, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	id := codeID(code)
	g, ok := o.codes[id]
	delete(o.codes, id)
	return g, ok && authNow().Sub(g.at) < oauthCodeTTL
}

// pkceMatch reports whether verifier hashes (S256) to challenge.
func pkceMatch(verifier, challenge string) bool {
	if !validChallenge(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// token trades an authorization code for an access token: a new agent token of the member who
// consented, for the workspace, repositories and access they chose. CreateAgentToken checks again
// that they are a member of it and reach those repositories.
func (o *oauthServer) token(c *gin.Context) {
	r := c.Request
	r.Body = http.MaxBytesReader(c.Writer, r.Body, oauthFormMax)
	if err := r.ParseForm(); err != nil {
		oauthError(c, http.StatusBadRequest, "invalid_request", "unreadable form")
		return
	}
	v := r.PostForm
	if v.Get("grant_type") != "authorization_code" {
		oauthError(c, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	g, ok := o.takeCode(v.Get("code"))
	switch {
	case !ok:
		oauthError(c, http.StatusBadRequest, "invalid_grant", "unknown, used or expired code")
		return
	case v.Get("client_id") != g.clientID || v.Get("redirect_uri") != g.redirectURI:
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the code was issued to another client or redirect")
		return
	case !pkceMatch(v.Get("code_verifier"), g.challenge):
		oauthError(c, http.StatusBadRequest, "invalid_grant", "the code verifier does not match")
		return
	}
	if g.user <= 0 {
		oauthError(c, http.StatusBadRequest, "invalid_grant", "sign in again")
		return
	}
	ctx := store.AuditAs(r.Context(), core.Actor{Kind: "human", Name: g.login})
	// the owner owns the default workspace whatever its member rows say, as on the board
	if g.owner && g.workspace == core.DefaultWorkspace {
		if err := o.au.st.EnsureOwner(ctx, core.DefaultWorkspace, g.user, g.login); err != nil {
			reqctx.Log(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: owner not recorded as a member of the default workspace")
			oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
			return
		}
	}
	t, tok, err := o.au.st.CreateAgentToken(ctx, g.workspace, core.NewAgentToken{
		UserID: g.user, Name: oauthTokenName(g.clientID), Access: g.access, AllRepos: g.allRepos, Repos: g.repos, TTL: oauthTokenTTL,
		Via: "oauth",
	})
	if err != nil {
		switch core.CodeOf(err) {
		case core.Quota:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "you hold too many agent tokens: revoke one on the board")
			return
		case core.ReadOnly:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "the workspace is read only: it is over its plan")
			return
		case core.NotFound, core.Invalid:
			oauthError(c, http.StatusBadRequest, "invalid_grant", "you no longer reach the workspace or repositories chosen")
			return
		}
		reqctx.Log(c.Request.Context(), &o.logger).Error().Err(err).Msg("oauth: token not stored")
		oauthError(c, http.StatusInternalServerError, "server_error", "internal error")
		return
	}
	reqctx.Log(c.Request.Context(), &o.logger).Info().Str("login", g.login).Int64("token", t.ID).Msg("oauth: access token issued")
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, gin.H{
		"access_token": tok,
		"token_type":   "Bearer",
		"expires_in":   int(oauthTokenTTL / time.Second),
	})
}

// oauthTokenName names the agent token issued to client: by its id when that is short printable ASCII.
func oauthTokenName(client string) string {
	if len(client) > 64 || !printable(client) {
		return "OAuth client"
	}
	return "OAuth " + client
}
