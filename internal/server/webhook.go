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

	"github.com/cmj0121/cardout/internal/store"
)

// webhookPath is where the GitHub App sends its webhooks.
const webhookPath = "/webhooks/github"

// maxWebhookBody bounds a webhook's body; a larger one is refused before its signature is checked.
const maxWebhookBody = 1 << 20

// webhookUnsignedPerMinute bounds the webhooks with a bad signature from one address, and
// webhookUnsignedAllPerMinute those from every address together: past either they answer 429.
// A signed delivery is never limited.
var (
	webhookUnsignedPerMinute    = 600
	webhookUnsignedAllPerMinute = 3000
)

// webhooks takes the GitHub App's webhooks. A webhook is only a signal: a push to a repository's
// default branch starts its merge check, which reads the commits from GitHub itself with the
// installation's token, so nothing in the payload is trusted beyond which repository to check.
type webhooks struct {
	st          store.Store
	mc          *MergeChecker
	secret      []byte
	unsigned    *limiter // its ip limit counts the unsigned webhooks per address
	unsignedAll *keyed   // counts the unsigned webhooks from every address
	logger      zerolog.Logger
}

// registerWebhook serves POST /webhooks/github when the GitHub App is configured; nil when not.
// svc, nil outside service mode, names the trusted proxies an unsigned sender's address is read
// behind.
func registerWebhook(r *gin.Engine, st store.Store, mc *MergeChecker, app GitHubApp, secret string, svc *service, logger zerolog.Logger) *webhooks {
	if app == nil || secret == "" {
		return nil
	}
	w := &webhooks{st: st, mc: mc, secret: []byte(secret), logger: logger,
		unsigned:    &limiter{ip: newKeyed(webhookUnsignedPerMinute), service: svc},
		unsignedAll: newKeyed(webhookUnsignedAllPerMinute)}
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

// serve verifies a webhook before anything else, so only unsigned ones count against their
// address, and records its delivery id only once the event was handled, so GitHub's redelivery
// of one that failed is handled again.
func (w *webhooks) serve(c *gin.Context) {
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
		if !w.unsigned.byAddress(c) {
			return
		}
		if wait, ok := w.unsignedAll.allow("unsigned"); !ok {
			tooMany(c, wait, "webhook endpoint")
			return
		}
		w.logger.Warn().Str("remote", w.unsigned.clientIP(c.Request)).Msg("github webhook: bad signature")
		errorJSON(c, http.StatusUnauthorized, "unauthorized", "the webhook signature does not match")
		return
	}
	ctx := c.Request.Context()
	delivery := c.GetHeader("X-GitHub-Delivery")
	seen, err := w.st.WebhookDeliverySeen(ctx, delivery)
	switch {
	case store.CodeOf(err) == store.Invalid:
		errorJSON(c, http.StatusBadRequest, string(store.Invalid), "X-GitHub-Delivery is missing or too long")
		return
	case err != nil:
		w.logger.Error().Err(err).Msg("github webhook: look up delivery")
		errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	case seen:
		c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
		return
	}
	code, res := http.StatusAccepted, gin.H{"status": "ignored"}
	switch c.GetHeader("X-GitHub-Event") {
	case "ping":
		code, res = http.StatusOK, gin.H{"status": "pong"}
	case "push":
		var ev pushEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			errorJSON(c, http.StatusBadRequest, string(store.Invalid), "the push payload is not JSON")
			return
		}
		n, err := w.push(c, ev)
		if err != nil {
			errorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		res = gin.H{"status": "accepted", "checks": n}
	}
	if _, err := w.st.WebhookDelivery(ctx, delivery); err != nil {
		w.logger.Error().Err(err).Msg("github webhook: record delivery")
	}
	c.JSON(code, res)
}

// push starts the merge check of every repository of the workspace linked to ev's installation
// that is ev's repository and whose scan branch ev pushed to; it returns how many it started,
// and an error when the store failed before it could tell which. A copy of the same URL in
// another workspace is left to that workspace's own installation or to polling.
func (w *webhooks) push(c *gin.Context, ev pushEvent) (int, error) {
	branch, ok := strings.CutPrefix(ev.Ref, "refs/heads/")
	if !ok || ev.Installation == nil || ev.Repository.FullName == "" {
		return 0, nil
	}
	ctx := c.Request.Context()
	ws, err := w.st.InstallationWorkspace(ctx, ev.Installation.ID)
	if store.CodeOf(err) == store.NotFound {
		return 0, nil
	}
	if err != nil {
		w.logger.Error().Err(err).Msg("github webhook: installation")
		return 0, err
	}
	ctx = store.InWorkspace(ctx, ws)
	repos, err := w.st.ListReadable(ctx)
	if err != nil {
		w.logger.Error().Err(err).Msg("github webhook: list repositories")
		return 0, err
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
	return n, nil
}
