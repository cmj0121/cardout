// How the API reads a repository before it stores anything of it, and the reader of a server given none.

package server

import (
	"context"
	"errors"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// probeRepo checks through rd that the repository at u is readable with token before anything
// is stored. A missing, private or unsupported repository is Invalid; a network failure, rate
// limit or timeout is an unavailableError.
func probeRepo(ctx context.Context, rd gitsrc.Reader, u core.RepoURL, token string) error {
	_, err := rd.Probe(ctx, gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token})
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
