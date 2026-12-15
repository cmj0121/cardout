// Package webhook takes the GitHub App's webhooks: a push starts a merge check, a pull request
// gets its guard status.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

// maxWebhookBody bounds a webhook's body; a larger one is refused before its signature is checked.
const maxWebhookBody = 1 << 20

// webhookUnsignedPerMinute bounds the webhooks with a bad signature from one address, and
// webhookUnsignedAllPerMinute those from every address together: past either they answer 429.
// A signed delivery is never limited.
var (
	webhookUnsignedPerMinute    = 600
	webhookUnsignedAllPerMinute = 3000
)

// Store is what handling a delivery needs of the store: the record of deliveries, and
// finding the repository and workspace an event is about.
type Store interface {
	store.Webhooks
	InstallationWorkspace(ctx context.Context, id int64) (int64, error)
	RepoWorkspace(ctx context.Context, hash string) (int64, error)
	ListReadable(ctx context.Context) ([]core.Repo, error)
	GetRules(ctx context.Context, repo string) (core.Rules, error)
}

// webhooks takes the GitHub App's webhooks. A webhook is only a signal: a push to a repository's
// default branch starts its merge check, which reads the commits from GitHub itself with the
// installation's token, and a pull request opened or updated gets its cardout/guard status from
// the files GitHub lists for it, so nothing in the payload is trusted beyond which repository
// and pull request to check.
type webhooks struct {
	st          Store
	mc          *mergecheck.Checker
	creds       *repocreds.Picker    // pauses an installation GitHub rate-limits
	tokens      *repocreds.AppTokens // the installations' tokens the guard reads and writes with
	app         repocreds.GitHubApp
	secret      []byte
	unsigned    *ops.Limiter // its ip limit counts the unsigned webhooks per address
	unsignedAll *ops.Keyed   // counts the unsigned webhooks from every address
	logger      zerolog.Logger
}

// Register serves POST /webhooks/github when the GitHub App is configured (app and secret set).
// trusted, nil outside service mode, reports the trusted proxies an unsigned sender's address is
// read behind.
func Register(r *gin.Engine, st Store, mc *mergecheck.Checker, creds *repocreds.Picker, tokens *repocreds.AppTokens,
	app repocreds.GitHubApp, secret string, trusted func(*http.Request) bool, logger zerolog.Logger) {
	register(r, st, mc, creds, tokens, app, secret, trusted, logger)
}

// register is Register, answering the handler it serves; nil when the App is not configured.
func register(r *gin.Engine, st Store, mc *mergecheck.Checker, creds *repocreds.Picker, tokens *repocreds.AppTokens,
	app repocreds.GitHubApp, secret string, trusted func(*http.Request) bool, logger zerolog.Logger) *webhooks {
	if app == nil || secret == "" {
		return nil
	}
	w := &webhooks{st: st, mc: mc, creds: creds, tokens: tokens, app: app, secret: []byte(secret), logger: logger,
		unsigned:    ops.NewLimiter(ops.RateLimits{IP: webhookUnsignedPerMinute}, trusted, nil),
		unsignedAll: ops.NewKeyed(webhookUnsignedAllPerMinute)}
	r.POST(surface.Webhook, w.serve)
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

// bodyKey is the key a signed body is recorded under next to the delivery ids, in the same record:
// "sha256:" and the body's SHA-256 in hex, 71 characters, never a GitHub delivery id (a UUID).
func bodyKey(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// eventShapes are the top-level fields a payload of each event the server acts on must carry. The
// X-GitHub-Event header is not covered by the signature, so a signed body of one event sent as
// another is refused instead of being read as that other event.
var eventShapes = map[string][]string{
	"push":         {"ref", "after"},
	"pull_request": {"action", "pull_request"},
}

// shaped reports whether body, a JSON object, carries every field event's payload has, each not
// null; an event with no shape listed always passes.
func shaped(event string, body []byte) bool {
	fields, ok := eventShapes[event]
	if !ok {
		return true
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return false
	}
	for _, f := range fields {
		if v := strings.TrimSpace(string(top[f])); v == "" || v == "null" {
			return false
		}
	}
	return true
}

// serve verifies a webhook before anything else, so only unsigned ones count against their
// address, and records its delivery id only once the event was handled, so GitHub's redelivery
// of one that failed is handled again. X-GitHub-Delivery is not signed either, so the signed body
// itself is recorded too: the same body under a fresh delivery id is a duplicate, not a new event
// (GitHub's own deliveries differ in their body, and a redelivery keeps its id).
func (w *webhooks) serve(c *gin.Context) {
	if c.Request.ContentLength > maxWebhookBody {
		reqctx.ErrorJSON(c, http.StatusRequestEntityTooLarge, "too_large", "the webhook body is over 1 MiB")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			reqctx.ErrorJSON(c, http.StatusRequestEntityTooLarge, "too_large", "the webhook body is over 1 MiB")
			return
		}
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "the webhook body could not be read")
		return
	}
	// only X-Hub-Signature-256: the SHA-1 X-Hub-Signature is not accepted
	if !w.signed(c.GetHeader("X-Hub-Signature-256"), body) {
		if !w.unsigned.ByAddress(c) {
			return
		}
		if wait, ok := w.unsignedAll.Allow("unsigned"); !ok {
			ops.TooMany(c, wait, "webhook endpoint")
			return
		}
		reqctx.Log(c.Request.Context(), &w.logger).Warn().Str("remote", w.unsigned.ClientIP(c.Request)).Msg("github webhook: bad signature")
		reqctx.ErrorJSON(c, http.StatusUnauthorized, "unauthorized", "the webhook signature does not match")
		return
	}
	ctx := c.Request.Context()
	delivery, key := c.GetHeader("X-GitHub-Delivery"), bodyKey(body)
	seen, err := w.st.WebhookDeliverySeen(ctx, delivery)
	if err == nil && !seen {
		seen, err = w.st.WebhookDeliverySeen(ctx, key)
	}
	switch {
	case core.CodeOf(err) == core.Invalid:
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "X-GitHub-Delivery is missing or too long")
		return
	case err != nil:
		reqctx.Log(c.Request.Context(), &w.logger).Error().Err(err).Msg("github webhook: look up delivery")
		reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
		return
	case seen:
		c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
		return
	}
	event := c.GetHeader("X-GitHub-Event")
	if !shaped(event, body) {
		reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "the payload is not a "+event+" event")
		return
	}
	code, res := http.StatusAccepted, gin.H{"status": "ignored"}
	switch event {
	case "ping":
		code, res = http.StatusOK, gin.H{"status": "pong"}
	case "push":
		var ev pushEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "the push payload is not JSON")
			return
		}
		n, err := w.push(c, ev)
		if err != nil {
			reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		res = gin.H{"status": "accepted", "checks": n}
	case "pull_request":
		var ev pullEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			reqctx.ErrorJSON(c, http.StatusBadRequest, string(core.Invalid), "the pull_request payload is not JSON")
			return
		}
		if ev.guarded() {
			n, err := w.guard(c, ev)
			if err != nil {
				reqctx.ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
				return
			}
			res = gin.H{"status": "accepted", "guards": n}
		}
	}
	for _, id := range []string{delivery, key} {
		if _, err := w.st.WebhookDelivery(ctx, id); err != nil {
			reqctx.Log(c.Request.Context(), &w.logger).Error().Err(err).Msg("github webhook: record delivery")
		}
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
	ctx, ws, repos, err := w.linkedRepos(c, ev.Installation.ID, ev.Repository.FullName)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, repo := range repos {
		rules, err := w.st.GetRules(ctx, repo.Hash)
		if err != nil {
			continue
		}
		discovered := core.Deref(repo.DefaultBranch)
		if discovered == "" {
			discovered = ev.Repository.DefaultBranch
		}
		if branch != mergecheck.ScanBranch(rules, discovered) {
			continue
		}
		if w.mc.Trigger(ws, repo.Hash) {
			n++
		}
	}
	reqctx.Log(c.Request.Context(), &w.logger).Info().Int64("installation", ev.Installation.ID).Str("repo", ev.Repository.FullName).
		Str("branch", branch).Int("checks", n).Msg("github webhook: push")
	return n, nil
}

// linkedRepos returns the repositories of the workspace linked to installation id that are
// fullName ("owner/name") and live in that workspace, with a context in it; none when no
// workspace is linked, and an error when the store failed before it could tell.
func (w *webhooks) linkedRepos(c *gin.Context, id int64, fullName string) (context.Context, int64, []core.Repo, error) {
	ctx := c.Request.Context()
	ws, err := w.st.InstallationWorkspace(ctx, id)
	if core.CodeOf(err) == core.NotFound {
		return ctx, 0, nil, nil
	}
	if err != nil {
		reqctx.Log(c.Request.Context(), &w.logger).Error().Err(err).Msg("github webhook: installation")
		return ctx, 0, nil, err
	}
	ctx = store.InWorkspace(ctx, ws)
	all, err := w.st.ListReadable(ctx)
	if err != nil {
		reqctx.Log(c.Request.Context(), &w.logger).Error().Err(err).Msg("github webhook: list repositories")
		return ctx, ws, nil, err
	}
	var repos []core.Repo
	for _, repo := range all {
		u, err := core.ParseRepoURL(core.Deref(repo.URL))
		if err != nil || !u.GitHub || !strings.EqualFold(u.Owner+"/"+u.Name, fullName) {
			continue
		}
		if home, err := w.st.RepoWorkspace(ctx, repo.Hash); err != nil || home != ws {
			continue
		}
		repos = append(repos, repo)
	}
	return ctx, ws, repos, nil
}

// guardContext is the commit status context the server sets on every pull request.
const guardContext = "cardout/guard"

// maxStatusDescription is the longest commit status description GitHub keeps.
const maxStatusDescription = 140

// guardedActions are the pull_request actions that set a new head to guard. An edited pull
// request is guarded too when its base changed (see pullEvent.guarded).
var guardedActions = map[string]bool{"opened": true, "synchronize": true, "reopened": true}

// pullEvent is the part of a pull_request webhook the server reads.
type pullEvent struct {
	Action  string `json:"action"`
	Number  int    `json:"number"`
	Changes struct {
		Base json.RawMessage `json:"base"`
	} `json:"changes"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation *struct {
		ID int64 `json:"id"`
	} `json:"installation"`
}

// guarded reports whether ev changes the diff cardout/guard judges: a new head, or, for an
// edited pull request, a new base. A retargeted pull request keeps its head SHA, so without this
// the status set against the old base would stand while the files it changes against the new one
// (main, say) include a rules file.
func (ev pullEvent) guarded() bool {
	if guardedActions[ev.Action] {
		return true
	}
	base := strings.TrimSpace(string(ev.Changes.Base))
	return ev.Action == "edited" && base != "" && base != "null"
}

// guard sets the cardout/guard status on the head of pull request ev.Number when ev's repository
// is one of the workspace linked to ev's installation and that installation's token covers it;
// it returns how many statuses it set (0 or 1). The head and its files are read from GitHub with
// the installation token. Any failure is returned, pausing the installation on a rate limit.
func (w *webhooks) guard(c *gin.Context, ev pullEvent) (int, error) {
	tokens := w.tokens
	if tokens == nil || ev.Installation == nil || ev.Number <= 0 || ev.Repository.FullName == "" {
		return 0, nil
	}
	ctx, _, repos, err := w.linkedRepos(c, ev.Installation.ID, ev.Repository.FullName)
	if err != nil || len(repos) == 0 {
		return 0, err
	}
	u, err := core.ParseRepoURL(core.Deref(repos[0].URL))
	if err != nil {
		return 0, nil
	}
	inst, fullName := ev.Installation.ID, u.Owner+"/"+u.Name
	log := reqctx.Log(c.Request.Context(), &w.logger).With().Int64("installation", inst).Str("repo", fullName).Int("pull", ev.Number).Logger()
	if until := tokens.PausedUntil(inst); !until.IsZero() {
		log.Warn().Time("until", until).Msg("github webhook: pull request guard paused by a rate limit")
		return 0, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
	}
	token, covered, err := tokens.ForRepo(ctx, inst, fullName)
	if err == nil && !covered {
		return 0, nil
	}
	var sha string
	var st gitsrc.CommitStatus
	if err == nil {
		sha, st, err = guardStatus(ctx, w.app, token, fullName, ev.Number)
	}
	if err == nil {
		err = w.app.SetCommitStatus(ctx, token, fullName, sha, st)
	}
	if err != nil {
		w.creds.RateLimited(inst, err)
		log.Error().Err(err).Msg("github webhook: pull request guard")
		return 0, err
	}
	log.Info().Str("sha", sha).Str("state", st.State).Msg("github webhook: pull request guard")
	return 1, nil
}

// guardStatus reads pull request number's head and files and judges them: a failure when a file
// it changes, renames or renames away is a rules file, or when it changes more files than GitHub
// lists; a success otherwise.
func guardStatus(ctx context.Context, app repocreds.GitHubApp, token, fullName string, number int) (string, gitsrc.CommitStatus, error) {
	pr, err := app.PullRequest(ctx, token, fullName, number)
	if err != nil {
		return "", gitsrc.CommitStatus{}, err
	}
	tooMany := gitsrc.CommitStatus{State: gitsrc.StatusFailure, Context: guardContext,
		Description: "Over 3000 files changed, so a .cardout.yaml change cannot be ruled out: a human must review"}
	if pr.ChangedFiles > gitsrc.MaxPullFiles {
		return pr.HeadSHA, tooMany, nil
	}
	files, err := app.PullFiles(ctx, token, fullName, number)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonTooLarge {
		return pr.HeadSHA, tooMany, nil
	}
	if err != nil {
		return "", gitsrc.CommitStatus{}, err
	}
	var hits []string
	for _, f := range files {
		for _, name := range []string{f.Filename, f.PreviousFilename} {
			if isRulesFile(name) {
				hits = append(hits, name)
				break
			}
		}
	}
	if len(hits) == 0 {
		return pr.HeadSHA, gitsrc.CommitStatus{State: gitsrc.StatusSuccess, Context: guardContext,
			Description: "No .cardout.yaml changed"}, nil
	}
	return pr.HeadSHA, gitsrc.CommitStatus{State: gitsrc.StatusFailure, Context: guardContext,
		Description: rulesChangedDescription(hits)}, nil
}

// isRulesFile reports whether name, a repository path, is a .cardout.yaml or .cardout.yml in any
// directory, in any case.
func isRulesFile(name string) bool {
	base := strings.ToLower(path.Base(name))
	return name != "" && (base == ".cardout.yaml" || base == ".cardout.yml")
}

// rulesChangedDescription names the first of hits, with +N for the rest, and asks for a human
// review, within maxStatusDescription characters: a long path keeps its end.
func rulesChangedDescription(hits []string) string {
	suffix := " changes the CardOut rules: a human must review"
	if len(hits) > 1 {
		suffix = " +" + strconv.Itoa(len(hits)-1) + suffix
	}
	name := hits[0]
	if budget := maxStatusDescription - utf8.RuneCountInString(suffix); utf8.RuneCountInString(name) > budget {
		r := []rune(name)
		name = "…" + string(r[len(r)-(budget-1):])
	}
	return name + suffix
}
