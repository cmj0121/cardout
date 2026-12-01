package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"golang.org/x/time/rate"

	"github.com/cmj0121/cardout/internal/store"
)

// webhookPath is where the GitHub App sends its webhooks.
const webhookPath = "/webhooks/github"

// maxWebhookBody bounds a webhook's body; a larger one is refused before its signature is checked.
const maxWebhookBody = 1 << 20

// webhookRate and webhookBurst bound the webhooks taken, from every sender together: a flood
// past them is refused, and the polling merge check makes up for any delivery it drops.
var (
	webhookRate  = rate.Limit(10) // per second
	webhookBurst = 100
)

// webhooks takes the GitHub App's webhooks. A webhook is only a signal: a push to a repository's
// default branch starts its merge check, which reads the commits from GitHub itself with the
// installation's token, so nothing in the payload is trusted beyond which repository to check.
type webhooks struct {
	st     store.Store
	mc     *MergeChecker
	secret []byte
	limit  *rate.Limiter
	logger zerolog.Logger
}

// registerWebhook serves POST /webhooks/github when the GitHub App is configured; nil when not.
func registerWebhook(r *gin.Engine, st store.Store, mc *MergeChecker, app GitHubApp, secret string, logger zerolog.Logger) *webhooks {
	if app == nil || secret == "" {
		return nil
	}
	w := &webhooks{st: st, mc: mc, secret: []byte(secret), limit: rate.NewLimiter(webhookRate, webhookBurst), logger: logger}
	r.POST(webhookPath, w.serve)
	return w
}

// signed reports whether sig, an X-Hub-Signature-256 value, is the HMAC-SHA256 of body under the
// webhook secret, compared in constant time.
func (w *webhooks) signed(sig string, body []byte) bool {
	hexSum, ok := strings.CutPrefix(sig, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexSum)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, w.secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// pushEvent is the part of a push webhook the server reads.
type pushEvent struct {
	Ref        string `json:"ref"`
	Repository struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	Installation *struct {
		ID int64 `json:"id"`
	} `json:"installation"`
}

func (w *webhooks) serve(c *gin.Context) {
	if !w.limit.Allow() {
		c.Header("Retry-After", "1")
		errorJSON(c, http.StatusTooManyRequests, "rate_limited", "too many webhooks: retry later")
		return
	}
	if c.Request.ContentLength > maxWebhookBody {
		errorJSON(c, http.StatusRequestEntityTooLarge, "too_large", "the webhook body is over 1 MiB")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			errorJSON(c, http.StatusRequestEntityTooLarge, "too_large", "the webhook body is over 1 MiB")
			return
		}
		errorJSON(c, http.StatusBadRequest, string(store.Invalid), "the webhook body could not be read")
		return
	}
	// only X-Hub-Signature-256: the SHA-1 X-Hub-Signature is not accepted
	if !w.signed(c.GetHeader("X-Hub-Signature-256"), body) {
		w.logger.Warn().Str("remote", c.Request.RemoteAddr).Msg("github webhook: bad signature")
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "the webhook signature does not match")
		return
	}
	ctx := c.Request.Context()
	delivery := c.GetHeader("X-GitHub-Delivery")
	fresh, err := w.st.WebhookDelivery(ctx, delivery)
	switch {
	case store.CodeOf(err) == store.Invalid:
		errorJSON(c, http.StatusBadRequest, string(store.Invalid), "X-GitHub-Delivery is missing or too long")
		return
	case err != nil:
		w.logger.Error().Err(err).Msg("github webhook: record delivery")
		errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	case !fresh:
		c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
		return
	}
	switch c.GetHeader("X-GitHub-Event") {
	case "ping":
		c.JSON(http.StatusOK, gin.H{"status": "pong"})
	case "push":
		var ev pushEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			errorJSON(c, http.StatusBadRequest, string(store.Invalid), "the push payload is not JSON")
			return
		}
		n := w.push(c, ev)
		c.JSON(http.StatusAccepted, gin.H{"status": "accepted", "checks": n})
	default:
		c.JSON(http.StatusAccepted, gin.H{"status": "ignored"})
	}
}

// push starts the merge check of every repository of the workspace linked to ev's installation
// that is ev's repository and whose scan branch ev pushed to; it returns how many it started.
// A copy of the same URL in another workspace is left to that workspace's own installation or
// to polling.
func (w *webhooks) push(c *gin.Context, ev pushEvent) int {
	branch, ok := strings.CutPrefix(ev.Ref, "refs/heads/")
	if !ok || ev.Installation == nil || ev.Repository.FullName == "" {
		return 0
	}
	ctx := c.Request.Context()
	ws, err := w.st.InstallationWorkspace(ctx, ev.Installation.ID)
	if err != nil {
		if store.CodeOf(err) != store.NotFound {
			w.logger.Error().Err(err).Msg("github webhook: installation")
		}
		return 0
	}
	ctx = store.InWorkspace(ctx, ws)
	repos, err := w.st.ListReadable(ctx)
	if err != nil {
		w.logger.Error().Err(err).Msg("github webhook: list repositories")
		return 0
	}
	n := 0
	for _, repo := range repos {
		u, err := store.ParseRepoURL(deref(repo.URL))
		if err != nil || !u.GitHub || !strings.EqualFold(u.Owner+"/"+u.Name, ev.Repository.FullName) {
			continue
		}
		if home, err := w.st.RepoWorkspace(ctx, repo.Hash); err != nil || home != ws {
			continue
		}
		rules, err := w.st.GetRules(ctx, repo.Hash)
		if err != nil {
			continue
		}
		discovered := deref(repo.DefaultBranch)
		if discovered == "" {
			discovered = ev.Repository.DefaultBranch
		}
		if branch != scanBranch(rules, discovered) {
			continue
		}
		if w.mc.trigger(ws, repo.Hash) {
			n++
		}
	}
	w.logger.Info().Int64("installation", ev.Installation.ID).Str("repo", ev.Repository.FullName).
		Str("branch", branch).Int("checks", n).Msg("github webhook: push")
	return n
}
