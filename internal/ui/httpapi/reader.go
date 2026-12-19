// How the API reads a repository before it stores anything of it.

package httpapi

import (
	"context"
	"errors"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// probeRepo checks through rd that the repository at u is readable with token before anything
// is stored. A missing, private or unsupported repository is Invalid; a network failure, rate
// limit or timeout is a reqctx.UnavailableError. The message carries the read error's Detail.
func probeRepo(ctx context.Context, rd gitsrc.Reader, u core.RepoURL, token string) error {
	_, err := rd.Probe(ctx, gitsrc.Source{URL: u.Canonical, GitHub: u.GitHub, Token: token})
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*gitsrc.ReadError](err); ok {
		msg := "unreadable: " + e.Reason
		if e.Detail != "" {
			msg += ": " + e.Detail
		}
		switch e.Reason {
		case gitsrc.ReasonNetwork, gitsrc.ReasonRateLimited:
			return &reqctx.UnavailableError{Msg: msg}
		}
		return reqctx.Invalid(msg)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &reqctx.UnavailableError{Msg: "unreadable: timed out"}
	}
	return err
}
