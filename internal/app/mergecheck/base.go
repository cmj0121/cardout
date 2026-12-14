// What a card takes from the default branch as it moves: its verify base, and whether a closed base landed.

package mergecheck

import (
	"context"
	"slices"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// headTimeout caps the default-branch head read when a card enters verifying.
const headTimeout = 10 * time.Second

// RecordBase stores the default-branch head as the verify base of card, which has just moved
// to verifying: the remote head, else the repo's scan cursor, else none. A card that already has
// a verify base keeps it, so a trailer that landed after its first move to verifying still counts
// once it comes back to verifying (a routine round clears it). It returns the card as stored
// afterwards; a failure is logged and card returned unchanged.
func (m *Checker) RecordBase(ctx context.Context, card core.Card) core.Card {
	if card.Status != "verifying" || card.VerifyBase != nil {
		return card
	}
	ctx = store.AllowReadOnly(ctx)
	base, err := m.head(ctx, card.Repo)
	if err == nil {
		err = m.st.SetVerifyBase(ctx, card.Key, base)
	}
	if err == nil {
		card, err = m.st.GetCard(ctx, card.Key)
	}
	if err != nil {
		m.log.Of(ctx, &m.logger).Error().Err(err).Str("card", card.Key).Msg("verify base not recorded")
	}
	return card
}

// CloseCard closes key for by. A task or bug that has not merged, with open cards stacked on it,
// closes through CloseLanded when its trailer is on the default branch, so they go on; otherwise,
// or when the branch cannot be read, through CloseCard, which blocks them.
func (m *Checker) CloseCard(ctx context.Context, key, text string, by core.Actor) (core.Closed, error) {
	if m.BaseLanded(ctx, key) {
		return m.st.CloseLanded(ctx, key, text, by)
	}
	return m.st.CloseCard(ctx, key, text, by)
}

// BaseLanded reports whether key is a task or bug, neither merged nor closed, that has open cards
// stacked on it and whose trailer the default branch carries, scanning the window from its
// creation whatever its verify base. A failed read reports false.
func (m *Checker) BaseLanded(ctx context.Context, key string) bool {
	c, err := m.st.GetCard(ctx, key)
	if err != nil || (c.Type != "task" && c.Type != "bug") || (!slices.Contains(core.OpenStatuses, c.Status) && c.Status != "blocked") {
		return false
	}
	cards, err := m.st.ListCards(ctx, core.CardFilter{Repo: c.Repo, Status: core.OpenStatuses})
	if err != nil || !slices.ContainsFunc(cards, func(d core.Card) bool { return d.StackedOn != nil && *d.StackedOn == key }) {
		return false
	}
	ctx = store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(ctx, m.st, c.Repo)
	if err != nil || repo.URL == nil {
		return false
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return false
	}
	src, inst, err := m.source(ctx, c.Repo, u)
	if err != nil {
		return false
	}
	rules, err := m.st.GetRules(ctx, c.Repo)
	if err != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	c.VerifyBase = nil
	sc, _, err := m.landed(rctx, src, ScanBranch(rules, discovered(repo)), rules.Trailer, []core.Card{c})
	m.creds.RateLimited(inst, err)
	if err != nil {
		m.log.Of(ctx, &m.logger).Warn().Err(err).Str("card", key).Msg("closed base's landing unreadable; blocking the cards stacked on it")
		return false
	}
	return len(sc.Landed) > 0
}

// head returns the default-branch head of repo for a verify base; nil when unknown.
func (m *Checker) head(ctx context.Context, hash string) (*string, error) {
	repo, err := store.FindRepo(ctx, m.st, hash)
	if err != nil {
		return nil, err
	}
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
	src, inst, err := m.source(ctx, hash, u)
	if err != nil {
		return fallback()
	}
	rules, err := m.st.GetRules(ctx, hash)
	if err != nil {
		return nil, err
	}
	hctx, cancel := context.WithTimeout(ctx, headTimeout)
	defer cancel()
	sha, err := m.rd.Head(hctx, src, ScanBranch(rules, discovered(repo)))
	m.creds.RateLimited(inst, err)
	if err != nil {
		m.log.Of(ctx, &m.logger).Warn().Err(err).Str("repo", hash).Msg("default-branch head unreadable; using the scan cursor")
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
