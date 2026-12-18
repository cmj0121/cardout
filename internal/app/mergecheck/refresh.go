// One read of a repository: its default branch, its rules, and what the read is recorded as.

package mergecheck

import (
	"context"
	"errors"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// rulesFile is the repository file the server reads its rules from.
const rulesFile = ".cardout.yaml"

// CheckRepo reads the repository's default branch and .cardout.yaml, syncs its rules, merges
// the due passed cards whose trailer landed and records the read status. A read failure is
// recorded, not returned.
func (m *Checker) CheckRepo(ctx context.Context, hash string) error {
	_, _, err := m.Refresh(ctx, hash)
	return err
}

// Refresh does CheckRepo and returns the repo as stored afterwards and whether the read succeeded.
// It runs while the repository's workspace is read only too, whatever starts it: its schedule, a
// webhook or a person's refresh. A repository no CardOut admin approved answers not_approved: it
// is not read, and nothing is recorded; nor is anything once it is closed or replaced meanwhile.
func (m *Checker) Refresh(ctx context.Context, hash string) (_ core.Repo, readOK bool, err error) {
	defer func() { m.counted(readOK, err) }()
	ctx = store.AllowReadOnly(ctx)
	repo, err := store.FindRepo(ctx, m.st, hash)
	if err != nil {
		return core.Repo{}, false, err
	}
	if err := core.CheckReview(hash, repo.Review); err != nil {
		return core.Repo{}, false, err
	}
	ctx = store.ReadOf(ctx, repo)
	if repo.URL == nil {
		return core.Repo{}, false, &core.Error{Code: core.Invalid, Message: "repository " + hash + " has no URL"}
	}
	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		return core.Repo{}, false, err
	}
	var src gitsrc.Source
	var inst int64
	var read core.RepoRead
	cause, err := m.allowedHost(ctx, repo, u)
	if err != nil {
		return core.Repo{}, false, err
	}
	if cause != nil {
		read = core.RepoRead{Status: core.ReadUnreadable, Error: cause.Error()}
	} else {
		src, inst, read, cause = m.read(ctx, hash, u)
		if moot(cause) {
			return core.Repo{}, false, cause
		}
	}
	var scanErr error
	if read.Status == core.ReadOK {
		read, cause, scanErr = m.scan(ctx, repo, src, read)
	}
	m.creds.RateLimited(inst, cause)
	if err := m.st.SetRepoRead(ctx, hash, read); err != nil {
		return core.Repo{}, false, err
	}
	m.logRead(hash, repo.ReadStatus, read, cause)
	if scanErr != nil {
		return core.Repo{}, false, scanErr
	}
	repo, err = store.FindRepo(ctx, m.st, hash)
	return repo, read.Status == core.ReadOK, err
}

// allowedHost answers, as cause, why the server must not read a repository outside the default
// workspace whose host is not one of the allowed git hosts, such as one a board import wrote
// before it checked them; err is a failure to check. The default workspace's repositories are
// read as before, as they may predate a second workspace.
func (m *Checker) allowedHost(ctx context.Context, repo core.Repo, u core.RepoURL) (cause, err error) {
	if repo.Workspace == "" {
		return nil, nil
	}
	err = m.st.CheckGitHost(ctx, repo.Workspace, u.Host)
	if core.CodeOf(err) == core.Invalid {
		return err, nil
	}
	return nil, err
}

// logRead logs a change of the repo's read status from prev: Warn when it stops being readable
// or cause is a rate limit, Info when it becomes readable again. cause is the read failure, if any.
func (m *Checker) logRead(hash, prev string, read core.RepoRead, cause error) {
	e, _ := errors.AsType[*gitsrc.ReadError](cause)
	limited := e != nil && e.Reason == gitsrc.ReasonRateLimited
	switch {
	case read.Status == core.ReadUnreadable && (prev == core.ReadOK || limited):
		m.logger.Warn().Str("repo", hash).Str("reason", read.Error).Str("status", read.Status).Str("was", prev).
			Msg("repository unreadable")
	case read.Status == core.ReadOK && prev == core.ReadUnreadable:
		m.logger.Info().Str("repo", hash).Str("status", read.Status).Str("was", prev).Msg("repository readable again")
	}
}

// source returns the gitsrc source of the repository at u with the token it reads with, and the
// GitHub App installation that token is from (0 for none); a repository no CardOut admin approved
// answers not_approved.
func (m *Checker) source(ctx context.Context, hash string, u core.RepoURL) (gitsrc.Source, int64, error) {
	token, inst, err := m.creds.TokenOf(ctx, hash, u)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		m.log.Of(ctx, &m.logger).Warn().Str("repo", hash).Str("reason", e.Reason).Msg("repository token unavailable")
		return gitsrc.Source{}, inst, err
	}
	if core.CodeOf(err) == core.NotApproved {
		return gitsrc.Source{}, 0, err
	}
	if err != nil {
		m.log.Of(ctx, &m.logger).Warn().Err(err).Str("repo", hash).Msg("repository token unreadable")
		return gitsrc.Source{}, 0, errors.New("the stored token cannot be decrypted; enter it again")
	}
	return gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token}, inst, nil
}

// read probes the repository and syncs its rules; the result is what SetRepoRead records, with
// whether the default branch has .cardout.yaml, and cause the failure behind an unreadable result.
// inst is the GitHub App installation it read through, 0 for none.
func (m *Checker) read(ctx context.Context, hash string, u core.RepoURL) (src gitsrc.Source, inst int64, _ core.RepoRead, _ error) {
	src, inst, err := m.source(ctx, hash, u)
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error()}, err
	}
	branch, err := m.rd.Probe(ctx, src)
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok && e.Reason == gitsrc.ReasonAuth && inst == 0 {
		if token, ok := m.creds.RenewLogin(ctx, hash, src.Token); ok {
			src.Token = token
			branch, err = m.rd.Probe(ctx, src)
		}
	}
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error()}, err
	}
	text, err := m.rd.ReadFile(ctx, src, branch, rulesFile)
	if err != nil {
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: err.Error(), DefaultBranch: branch}, err
	}
	file := core.RulesFilePresent
	if text == nil {
		file = core.RulesFileMissing // not a read failure: rules an agent sent stay in force (SyncRules)
	}
	if _, _, err := m.st.SyncRules(ctx, hash, text, core.SourceRemote, core.System); err != nil {
		msg := "rules sync failed"
		if e, ok := errors.AsType[*core.Error](err); ok {
			msg = rulesFile + ": " + e.Message
		} else {
			m.log.Of(ctx, &m.logger).Error().Err(err).Str("repo", hash).Msg("rules sync failed")
		}
		return src, inst, core.RepoRead{Status: core.ReadUnreadable, Error: msg, DefaultBranch: branch, RulesFile: file}, err
	}
	return src, inst, core.RepoRead{Status: core.ReadOK, DefaultBranch: branch, RulesFile: file}, nil
}

// The results of a read, as WithCounter's count receives them.
const (
	ResultOK         = "ok"
	ResultUnreadable = "unreadable"
	ResultError      = "error"
)

// moot reports whether err says the repository is closed, or was replaced while it was read: the read
// then ends with nothing to record and no failure to log.
func moot(err error) bool {
	return core.CodeOf(err) == core.NotApproved || errors.Is(err, store.ErrReplaced)
}

// counted reports a Refresh outcome to the counter, if there is one; a moot read does not count.
func (m *Checker) counted(read bool, err error) {
	if m.count == nil || moot(err) {
		return
	}
	switch {
	case err != nil:
		m.count(ResultError)
	case read:
		m.count(ResultOK)
	default:
		m.count(ResultUnreadable)
	}
}
