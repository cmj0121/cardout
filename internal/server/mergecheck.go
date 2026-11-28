package server

import (
	"context"
	"errors"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
)

// rulesFile is the repository file the server reads its rules from.
const rulesFile = ".cardout.yaml"

// checkTimeout caps one synchronous remote read (import, PATCH, refresh, repo_sync).
var checkTimeout = 60 * time.Second

// MergeChecker reads repositories through a gitsrc.Reader and records what it read.
type MergeChecker struct {
	st     store.Store
	rd     gitsrc.Reader
	pub    *Broker
	logger zerolog.Logger
}

// NewMergeChecker returns a checker over st (which should publish its changes) reading through rd.
func NewMergeChecker(st store.Store, rd gitsrc.Reader, pub *Broker, logger zerolog.Logger) *MergeChecker {
	return &MergeChecker{st: st, rd: rd, pub: pub, logger: logger}
}

// CheckRepo reads the repository's default branch and .cardout.yaml, syncs its rules and
// records the read status. A read failure is recorded, not returned.
func (m *MergeChecker) CheckRepo(ctx context.Context, hash string, full bool) error {
	_, _, err := m.refresh(ctx, hash)
	return err
}

// refresh does CheckRepo and returns the repo as stored afterwards and whether the read succeeded.
func (m *MergeChecker) refresh(ctx context.Context, hash string) (store.Repo, bool, error) {
	repo, err := findRepo(ctx, m.st, hash)
	if err != nil {
		return store.Repo{}, false, err
	}
	if repo.URL == nil {
		return store.Repo{}, false, invalid("repository " + hash + " has no URL")
	}
	u, err := store.ParseRepoURL(*repo.URL)
	if err != nil {
		return store.Repo{}, false, err
	}
	read := m.read(ctx, hash, u)
	if err := m.st.SetRepoRead(ctx, hash, read); err != nil {
		return store.Repo{}, false, err
	}
	repo, err = findRepo(ctx, m.st, hash)
	return repo, read.Status == store.ReadOK, err
}

// read probes the repository and syncs its rules; the result is what SetRepoRead records.
func (m *MergeChecker) read(ctx context.Context, hash string, u store.RepoURL) store.RepoRead {
	unreadable := func(msg string) store.RepoRead {
		return store.RepoRead{Status: store.ReadUnreadable, Error: msg}
	}
	token, err := m.st.RepoToken(ctx, hash)
	if err != nil {
		m.logger.Warn().Err(err).Str("repo", hash).Msg("repository token unreadable")
		return unreadable("the stored token cannot be decrypted; enter it again")
	}
	src := gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token}
	branch, err := m.rd.Probe(ctx, src)
	if err != nil {
		return unreadable(err.Error())
	}
	text, err := m.rd.ReadFile(ctx, src, branch, rulesFile)
	if err != nil {
		return store.RepoRead{Status: store.ReadUnreadable, Error: err.Error(), DefaultBranch: branch}
	}
	if _, _, err := m.st.SyncRules(ctx, hash, text, store.SourceRemote, store.System); err != nil {
		msg := "rules sync failed"
		if e, ok := errors.AsType[*store.Error](err); ok {
			msg = rulesFile + ": " + e.Message
		} else {
			m.logger.Error().Err(err).Str("repo", hash).Msg("rules sync failed")
		}
		return store.RepoRead{Status: store.ReadUnreadable, Error: msg, DefaultBranch: branch}
	}
	return store.RepoRead{Status: store.ReadOK, DefaultBranch: branch}
}

// probe checks that the repository at u is readable with token before anything is stored.
// A missing, private or unsupported repository is Invalid; a network failure, rate limit or
// timeout is an unavailableError.
func (m *MergeChecker) probe(ctx context.Context, u store.RepoURL, token string) error {
	_, err := m.rd.Probe(ctx, gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token})
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		switch e.Reason {
		case gitsrc.ReasonNetwork, gitsrc.ReasonRateLimited:
			return &unavailableError{"unreadable: " + e.Reason}
		}
		return invalid("unreadable: " + e.Reason)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &unavailableError{"unreadable: timed out"}
	}
	return err
}

// unavailableError is a remote read that failed for a reason that may pass (502 unavailable).
type unavailableError struct{ msg string }

func (e *unavailableError) Error() string { return e.msg }

// offline is the Reader of a server built without WithReader: every read is unsupported.
type offline struct{}

func (offline) err() error { return &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported} }

func (o offline) Probe(context.Context, gitsrc.Source) (string, error) { return "", o.err() }
func (o offline) Head(context.Context, gitsrc.Source, string) (string, error) {
	return "", o.err()
}
func (o offline) ReadFile(context.Context, gitsrc.Source, string, string) ([]byte, error) {
	return nil, o.err()
}
func (o offline) Range(context.Context, gitsrc.Source, string, string, string) ([]gitsrc.Commit, error) {
	return nil, o.err()
}
func (o offline) Commits(context.Context, gitsrc.Source, string, string, time.Time, gitsrc.Cursor) ([]gitsrc.Commit, gitsrc.Cursor, error) {
	return nil, gitsrc.Cursor{}, o.err()
}
