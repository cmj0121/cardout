// Bridges to the package's internals for its external tests.

package mcpapi

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// MaxBody is the cap on one MCP request body.
const MaxBody = mcpMaxBody

// ReadTools are the tools a read-only agent token may call.
var ReadTools = readTools

// The tools' answers the tests decode.
type (
	CardsOut        = cardsOut
	PickOut         = pickOut
	CardListOut     = cardListOut
	SkillVersionOut = skillVersionOut
	SkillInstallOut = skillInstallOut
	RepoSyncOut     = repoSyncOut
	RepoRulesOut    = repoRulesOut
)

// ListCursor is a card_list cursor continuing repo after the store cursor at.
func ListCursor(repo, at string) string { return encodeListCursor(repo, at) }

// FastWait makes card_wait re-read the store every millisecond for the test, changes or not.
func FastWait(t *testing.T) { fastWait(t) }

// WaitEvery sets card_wait's minimum interval and fallback tick for the test.
func WaitEvery(t *testing.T, minInterval, fallback time.Duration) {
	waitEvery(t, minInterval, fallback)
}

// MaxPages is the most pages one edit is shown in.
const MaxPages = maxPages

// EditPages are the pages an edit is shown in.
func EditPages(agent string, e core.CardEdit) []string { return editPages(agent, e) }

// MaxSessionAsks caps the open questions of one MCP session, MaxTokenAsks those of one agent token.
const (
	MaxSessionAsks = maxSessionAsks
	MaxTokenAsks   = maxTokenAsks
)

// SetAskTimeout bounds the wait for the user's answer for the test.
func SetAskTimeout(t *testing.T, d time.Duration) {
	old := askTimeout
	askTimeout = d
	t.Cleanup(func() { askTimeout = old })
}

// PastGate serves the tools over st to requests the service gate already let in with token t,
// whatever became of t since.
func PastGate(st store.Store, t core.TokenAuth) http.Handler {
	h := agentToken(newMCP(st, nil, nil, zerolog.Nop(), true, &reqctx.Drain{}, new(atomic.Int64), nil, false))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(reqctx.WithToken(r.Context(), &t)))
	})
}

// SetMaxWaiters caps the card_wait calls in progress server-wide for the test.
func SetMaxWaiters(t *testing.T, n int64) {
	old := maxWaiters
	maxWaiters = n
	t.Cleanup(func() { maxWaiters = old })
}
