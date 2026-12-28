// The default-branch head, carried in a context, that a move to verifying stores as the card's verify base.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

// verifyBaseKey carries, in a context, a default-branch head read before a move to verifying.
type verifyBaseKey struct{}

// verifyBase is a default-branch head and the repository it was read of.
type verifyBase struct {
	of  readOf
	sha string
}

// WithVerifyBase makes a move of a task or bug of repo into verifying under ctx store sha, the
// default-branch head read of repo as loaded, as its verify base, in the move's own transaction. A card
// that has one keeps it. Unlike ReadOf it binds no write: when repo was closed or replaced since,
// the move goes through without a base.
func WithVerifyBase(ctx context.Context, repo core.Repo, sha string) context.Context {
	return context.WithValue(ctx, verifyBaseKey{}, verifyBase{readOf{repo.Hash, repo.URL}, sha})
}

// VerifyBase returns the head ctx carries for repository hash and the URL it was read at; ok is
// false when it carries none.
func VerifyBase(ctx context.Context, hash string) (sha string, url *string, ok bool) {
	b, ok := ctx.Value(verifyBaseKey{}).(verifyBase)
	return b.sha, b.of.url, ok && b.of.hash == hash
}
