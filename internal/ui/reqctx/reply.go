// The replies routes share: the JSON error, a domain error by its status, and a redirect.

package reqctx

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

// ErrorJSON aborts c with status and {"error": {"code", "message"}}.
func ErrorJSON(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

var codeStatus = map[core.Code]int{
	core.Invalid:     http.StatusBadRequest,
	core.CrossRepo:   http.StatusBadRequest,
	core.NotFound:    http.StatusNotFound,
	core.Forbidden:   http.StatusConflict,
	core.Conflict:    http.StatusConflict,
	core.Busy:        http.StatusServiceUnavailable,
	core.Quota:       http.StatusConflict,
	core.ReadOnly:    http.StatusLocked,
	core.NotApproved: http.StatusLocked,
}

// UnavailableError is a failure of something the server reads from, a remote repository or
// GitHub: Fail answers it 502 unavailable with Msg, which is safe to show.
type UnavailableError struct{ Msg string }

func (e *UnavailableError) Error() string { return e.Msg }

// Invalid is the domain error of a request that is malformed.
func Invalid(message string) error {
	return &core.Error{Code: core.Invalid, Message: message}
}

// Fail answers err: an UnavailableError as 502, a domain error by its code, and anything else as
// a 500 that hides it and logs it with logger.
func Fail(c *gin.Context, logger *zerolog.Logger, err error) {
	if e, ok := errors.AsType[*UnavailableError](err); ok {
		ErrorJSON(c, http.StatusBadGateway, "unavailable", e.Msg)
		return
	}
	if e, ok := errors.AsType[*core.Error](err); ok {
		if status, known := codeStatus[e.Code]; known {
			ErrorJSON(c, status, string(e.Code), e.Message)
			return
		}
	}
	Log(c.Request.Context(), logger).Error().Err(err).
		Str("method", c.Request.Method).
		Str("path", c.Request.URL.Path).
		Msg("request failed")
	ErrorJSON(c, http.StatusInternalServerError, "internal", "internal error")
}

// Redirect answers 302 to location.
func Redirect(c *gin.Context, location string) {
	c.Header("Location", location)
	c.Status(http.StatusFound)
}
