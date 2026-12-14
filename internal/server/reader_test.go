package server

import (
	"net/http"

	"github.com/cmj0121/cardout/internal/app/apptest"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/web"
)

// newTestServer is New over st with a fresh apptest.Reader (later opts may replace it).
func newTestServer(logger zerolog.Logger, st store.Store, opts ...Option) http.Handler {
	return New(logger, web.Assets(), st, append([]Option{WithReader(apptest.NewReader())}, opts...)...)
}
