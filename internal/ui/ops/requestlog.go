// The request log: one line per request, at a level set by its status.

package ops

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// RequestLog logs every request once it is answered, with the request's own logger.
func RequestLog(logger zerolog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		defer func() {
			logRequest(*reqctx.Log(c.Request.Context(), &logger), c.Request, c.Writer.Status(), start, reqctx.MarkedDraining(c))
		}()
		c.Next()
	}
}

// logRequest logs r at a level set by status; draining marks a 503 the drain caused, logged at info.
func logRequest(logger zerolog.Logger, r *http.Request, status int, start time.Time, draining bool) {
	var ev *zerolog.Event
	switch {
	case draining:
		ev = logger.Info()
	case status >= 500:
		ev = logger.Error()
	case status >= 400:
		ev = logger.Warn()
	default:
		ev = logger.Debug()
	}
	ev.Str("method", r.Method).
		Str("path", r.URL.Path).
		Str("remote", r.RemoteAddr).
		Int("status", status).
		Dur("latency", time.Since(start)).
		Msg("request")
}
