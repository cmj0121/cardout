// The mark, carried in a context, that binds the writes of a remote read to the repository it read.

package store

import (
	"context"

	"github.com/cmj0121/cardout/internal/core"
)

// ErrReplaced answers a write under ReadOf whose repository has another URL by now.
var ErrReplaced error = &core.Error{Code: core.Conflict, Message: "the repository was replaced while it was read; try again"}

// readOfKey carries, in a context, the repository a remote read is made of.
type readOfKey struct{}

// readOf is a repository's hash and the URL it had when the read began.
type readOf struct {
	hash string
	url  *string
}

// ReadOf binds ctx's writes to repo, as loaded before its remote is read: each write holding repo's
// lock first checks, in its own transaction, that repo is still approved and still has the URL that
// was read. Otherwise it writes nothing and answers not_approved, ErrReplaced for another URL, or
// NotFound for a deleted repository.
// Whatever reads a remote marks its context before it reads, so every write the read leads to is
// bound without asking for it.
func ReadOf(ctx context.Context, repo core.Repo) context.Context {
	return context.WithValue(ctx, readOfKey{}, readOf{repo.Hash, repo.URL})
}

// ReadURL returns the URL repository hash was read at; ok is false when ctx carries no ReadOf of it.
func ReadURL(ctx context.Context, hash string) (url *string, ok bool) {
	r, ok := ctx.Value(readOfKey{}).(readOf)
	return r.url, ok && r.hash == hash
}
