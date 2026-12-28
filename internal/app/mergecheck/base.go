// What a card takes from the default branch as it moves: its verify base, and whether a closed base landed.

package mergecheck

import (
	"context"
	"regexp"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// headTimeout caps the default-branch head read when a card enters verifying.
const headTimeout = 10 * time.Second

// headPattern is a full commit SHA.
var headPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ReadBase reads the default-branch head for the move of key from status from to verifying: the
// remote head, else the repo's scan cursor. It is called before the move, which stores what the context
// it returns carries as the card's verify base, so nothing that lands once the card is verifying is
// missed. It returns ctx unchanged, without a read, when key is not a task or bug in from, or has a
// verify base: it keeps that, so a trailer that landed after its first move to verifying still counts once
// it comes back (a routine round clears it). So it does when there is no head; a failure is
// logged, unless its repository is closed or was replaced meanwhile.
func (m *Checker) ReadBase(ctx context.Context, key, from string) context.Context {
	card, err := m.st.GetCard(ctx, key)
	if err != nil || core.IsGoal(card) || card.Status != from || card.VerifyBase != nil {
		return ctx // the move answers for a card that is missing or cannot make it
	}
	rctx := store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(rctx, m.st, card.Repo)
	if err == nil {
		var base *string
		base, err = m.head(store.ReadOf(rctx, repo), repo)
		if err == nil && base != nil && !headPattern.MatchString(*base) {
			err = core.Errorf(core.Invalid, "verify base must be a 40 or 64 hex digit commit SHA")
		}
		if err == nil && base != nil {
			return store.WithVerifyBase(ctx, repo, *base)
		}
	}
	if err != nil && !moot(err) {
		m.log.Of(ctx, &m.logger).Error().Err(err).Str("card", key).Msg("verify base not read")
	}
	return ctx
}

// CloseCard closes key for by. A task or bug that has not merged, with open cards stacked on it,
// closes through CloseLanded when its trailer is on the default branch, so they go on; otherwise,
// or when the branch cannot be read, through CloseCard, which blocks them.
func (m *Checker) CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	if closed, ok, err := m.CloseLanded(ctx, key, text, by); ok {
		return closed, err
	}
	return m.st.CloseCard(ctx, key, text, by)
}

// CloseLanded closes key for by through the store's CloseLanded when baseLanded finds it landed; ok is
// false, with nothing written, when it does not or its repository was replaced since.
func (m *Checker) CloseLanded(ctx context.Context, key, text string, by core.Actor) (closed core.Closed, ok bool, err error) {
	ctx, landed := m.baseLanded(ctx, key)
	if !landed {
		return core.Closed{}, false, nil
	}
	closed, err = m.st.CloseLanded(ctx, key, text, by)
	return closed, !moot(err), err
}

// baseLanded reports whether key is a task or bug, neither merged nor closed, that has open cards
// stacked on it and whose trailer the default branch carries, scanning the window from its
// creation whatever its verify base. A failed read reports false. The context it returns is ctx bound
// to the repository read, for the write that relies on the answer.
func (m *Checker) baseLanded(parent context.Context, key string) (context.Context, bool) {
	ctx := parent
	c, err := m.st.GetCard(ctx, key)
	if err != nil || (c.Type != "task" && c.Type != "bug") || (!slices.Contains(core.OpenStatuses, c.Status) && c.Status != "blocked") {
		return parent, false
	}
	cards, err := m.st.ListCards(ctx, core.CardFilter{Repo: c.Repo, Status: core.OpenStatuses})
	if err != nil || !slices.ContainsFunc(cards, func(d core.Card) bool { return d.StackedOn != nil && *d.StackedOn == key }) {
		return parent, false
	}
	ctx = store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(ctx, m.st, c.Repo)
	parent = store.ReadOf(parent, repo)
	if err != nil || repo.URL == nil {
		return parent, false
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return parent, false
	}
	src, inst, err := m.source(ctx, c.Repo, u)
	if err != nil {
		return parent, false
	}
	rules, err := m.st.GetRules(ctx, c.Repo)
	if err != nil {
		return parent, false
	}
	rctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	c.VerifyBase = nil
	sc, _, err := m.landed(rctx, src, ScanBranch(rules, discovered(repo)), rules.Trailer, []core.Card{c})
	m.creds.RateLimited(inst, err)
	if err != nil {
		m.log.Of(ctx, &m.logger).Warn().Err(err).Str("card", key).Msg("closed base's landing unreadable; blocking the cards stacked on it")
		return parent, false
	}
	return parent, len(sc.Landed) > 0
}

// head returns the default-branch head of repo for a verify base; nil when unknown.
func (m *Checker) head(ctx context.Context, repo core.Repo) (*string, error) {
	fallback := func() (*string, error) {
		if repo.CursorSHA == "" {
			return nil, nil
		}
		return &repo.CursorSHA, nil
	}
	if repo.URL == nil {
		return fallback()
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return nil, err
	}
	src, inst, err := m.source(ctx, repo.Hash, u)
	if err != nil {
		return fallback()
	}
	rules, err := m.st.GetRules(ctx, repo.Hash)
	if err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, headTimeout)
	defer cancel()
	sha, err := m.rd.Head(hctx, src, ScanBranch(rules, discovered(repo)))
	m.creds.RateLimited(inst, err)
	if err != nil {
		m.log.Of(ctx, &m.logger).Warn().Err(err).Str("repo", repo.Hash).Msg("default-branch head unreadable; using the scan cursor")
		return fallback()
	}
	return &sha, nil
}

// discovered is the default branch the last read of repo found; "" before any.
func discovered(repo core.Repo) string {
	if repo.DefaultBranch == nil {
		return ""
	}
	return *repo.DefaultBranch
}
