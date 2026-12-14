// The mark, carried in a context, that lets a write through while its workspace is read only.

package store

import "context"

// allowReadOnlyKey marks, in a context, writes a read-only workspace still takes.
type allowReadOnlyKey struct{}

// AllowReadOnly lets ctx's writes through while their workspace is read only. Only the
// server's own jobs that keep a read-only board current use it: the merge check (and the
// webhooks that start it) and the issue sync.
func AllowReadOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, allowReadOnlyKey{}, true)
}

// ReadOnlyAllowed reports whether ctx carries AllowReadOnly.
func ReadOnlyAllowed(ctx context.Context) bool {
	ok, _ := ctx.Value(allowReadOnlyKey{}).(bool)
	return ok
}
