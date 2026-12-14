// The reader of a server given none: every remote read is unsupported.

package server

import (
	"context"
	"time"

	"github.com/cmj0121/cardout/internal/gitsrc"
)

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
