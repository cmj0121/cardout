// The reads a person waits for nothing of: a first read after an import, a re-read after a sign-in.

package mergecheck

import (
	"context"

	"github.com/cmj0121/cardout/internal/safego"
)

// MaxBackgroundReads bounds the background first reads in flight.
const MaxBackgroundReads = 4

// ReadLater runs the first read of repository hash in the background on the merge loop's
// context, at most MaxBackgroundReads at a time; Drain waits for it.
// While a read of hash waits for a slot, asking again queues nothing more.
func (m *Checker) ReadLater(hash string) {
	m.bgMu.Lock()
	defer m.bgMu.Unlock()
	if m.stopped || m.loop.Err() != nil || m.queued[hash] {
		return
	}
	m.queued[hash] = true
	read := func() {
		select {
		case m.reads <- struct{}{}:
			m.unqueue(hash)
		case <-m.loop.Done():
			m.unqueue(hash)
			return
		}
		defer func() { <-m.reads }()
		ctx, cancel := context.WithTimeout(m.loop, Timeout)
		defer cancel()
		if _, _, err := m.Refresh(ctx, hash); err != nil && !m.deleted(ctx, hash) {
			m.logger.Error().Err(err).Str("repo", hash).Msg("first read failed")
		}
	}
	m.bg.Go(func() { safego.Do(m.logger, "first read", read) })
}

// unqueue lets ReadLater queue repository hash again: its read has started or been dropped.
func (m *Checker) unqueue(hash string) {
	m.bgMu.Lock()
	delete(m.queued, hash)
	m.bgMu.Unlock()
}

// RereadLogin reads again, in the background, every repository that borrows the GitHub
// account login's token, so a new sign-in's token, or the account's deactivation or
// reactivation, takes effect at once.
func (m *Checker) RereadLogin(ctx context.Context, login string) {
	repos, err := m.st.ListReadable(ctx)
	if err != nil {
		m.log.Of(ctx, &m.logger).Error().Err(err).Str("login", login).Msg("re-read for a sign-in: list repositories")
		return
	}
	n := 0
	for _, r := range repos {
		if r.TokenLogin == login {
			m.ReadLater(r.Hash)
			n++
		}
	}
	if n > 0 {
		m.log.Of(ctx, &m.logger).Info().Str("login", login).Int("repos", n).Msg("re-reading the repositories that borrow the sign-in")
	}
}

// Drain stops ReadLater and Trigger taking new work and waits for the background reads and
// checks in flight.
func (m *Checker) Drain() {
	m.bgMu.Lock()
	m.stopped = true
	m.bgMu.Unlock()
	m.bg.Wait()
	m.pool.Wait()
}
