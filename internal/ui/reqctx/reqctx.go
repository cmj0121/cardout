// Package reqctx holds what every handler shares about the request it serves: who sent it, the
// logger that carries its request id, the JSON error reply, and the server's drain and stop signals.
package reqctx

import (
	"context"

	"github.com/rs/zerolog"
)

type idKey struct{}

// WithID returns ctx carrying the request id and logger with a request_id field, for Log.
func WithID(ctx context.Context, id string, logger zerolog.Logger) context.Context {
	l := logger.With().Str("request_id", id).Logger()
	return context.WithValue(l.WithContext(ctx), idKey{}, id)
}

// ID is the id WithID gave ctx's request, empty outside one.
func ID(ctx context.Context) string {
	id, _ := ctx.Value(idKey{}).(string)
	return id
}

// Log is the logger of ctx's request, carrying its request_id; outside a request (a
// background loop, a handler called without a request id) it is fallback.
func Log(ctx context.Context, fallback *zerolog.Logger) *zerolog.Logger {
	if ID(ctx) == "" {
		return fallback
	}
	return zerolog.Ctx(ctx)
}
