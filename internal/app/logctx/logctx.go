// Package logctx lets the app layer log with the logger of the request it works for, without
// knowing how the ui marks a request: the ui passes down the function that picks it.
package logctx

import (
	"context"

	"github.com/rs/zerolog"
)

// Func picks the logger to log with under ctx: the request's own, carrying its request_id,
// when ctx is a request's, else fallback.
type Func func(ctx context.Context, fallback *zerolog.Logger) *zerolog.Logger

// Of is f(ctx, fallback); a nil Func, as in a background job no request reaches, answers fallback.
func (f Func) Of(ctx context.Context, fallback *zerolog.Logger) *zerolog.Logger {
	if f == nil {
		return fallback
	}
	return f(ctx, fallback)
}
