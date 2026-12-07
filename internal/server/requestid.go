package server

import (
	"context"
	"crypto/rand"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

// requestIDHeader carries a request's ID: read from a trusted proxy, always written on the response.
const requestIDHeader = "X-Request-ID"

// validRequestID is the form a forwarded ID must have to be kept; anything else could forge or
// break a log line, so it is replaced.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

type requestIDKey struct{}

// withRequestID gives each request an ID: the X-Request-ID a trusted peer sent when it is well
// formed, else a new random one. It writes the ID on the response and puts it, and logger with a
// request_id field, in the request's context for reqLog. A request that already has an ID (an
// outer withRequestID ran) passes through unchanged. trusted may be nil: no peer is trusted.
func withRequestID(next http.Handler, logger zerolog.Logger, trusted func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, stampRequest(w, r, logger, trusted))
	})
}

// requestIDMiddleware is withRequestID for gin, so New's engine stamps requests that did not come
// through Run.
func requestIDMiddleware(logger zerolog.Logger, trusted func(*http.Request) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request = stampRequest(c.Writer, c.Request, logger, trusted)
		c.Next()
	}
}

// stampRequest returns r carrying its request ID, set on w too; r itself when it already has one.
func stampRequest(w http.ResponseWriter, r *http.Request, logger zerolog.Logger, trusted func(*http.Request) bool) *http.Request {
	if requestIDOf(r.Context()) != "" {
		return r
	}
	id := r.Header.Get(requestIDHeader)
	if id == "" || trusted == nil || !trusted(r) || !validRequestID.MatchString(id) {
		id = rand.Text()
	}
	w.Header().Set(requestIDHeader, id)
	l := logger.With().Str("request_id", id).Logger()
	return r.WithContext(context.WithValue(l.WithContext(r.Context()), requestIDKey{}, id))
}

// requestIDOf is the ID withRequestID gave ctx's request, empty outside one.
func requestIDOf(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// reqLog is the logger of ctx's request, carrying its request_id; outside a request (a
// background loop, a handler called without withRequestID) it is fallback.
func reqLog(ctx context.Context, fallback *zerolog.Logger) *zerolog.Logger {
	if requestIDOf(ctx) == "" {
		return fallback
	}
	return zerolog.Ctx(ctx)
}
