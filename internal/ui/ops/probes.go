// The health and readiness probes.

package ops

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

var readyTimeout = 2 * time.Second

// readyTTL is how long a /readyz result is reused, so a flood of the public,
// unauthenticated probe costs at most about one database check per readyTTL.
var readyTTL = time.Second

// readiness runs Store.Ready at most once per ttl: concurrent callers wait for the
// check in flight and share its result, ok or not.
type readiness struct {
	st  store.Health
	ttl time.Duration
	now func() time.Time

	mu  sync.Mutex
	at  time.Time // when err was checked; zero before the first check
	err error
}

func (r *readiness) check(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && r.now().Sub(r.at) < r.ttl {
		return r.err
	}
	// Detached from the caller, so one client giving up does not fail the
	// result every waiter shares.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readyTimeout)
	defer cancel()
	r.err = r.st.Ready(ctx)
	r.at = r.now()
	return r.err
}

// RegisterProbes serves /healthz, which never touches the store, and /readyz,
// which reports Store.Ready, or draining once d has begun; the reason it is not
// ready is logged, never returned.
func RegisterProbes(r *gin.Engine, logger zerolog.Logger, st store.Health, d *reqctx.Drain) {
	rd := &readiness{st: st, ttl: readyTTL, now: time.Now}
	health := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) }
	ready := func(c *gin.Context) {
		if d.Draining() {
			reqctx.MarkDraining(c)
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
			return
		}
		if err := rd.check(c.Request.Context()); err != nil {
			reqctx.Log(c.Request.Context(), &logger).Warn().Err(err).Msg("not ready")
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "checks": gin.H{"db": "fail"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready", "checks": gin.H{"db": "ok"}})
	}
	r.GET("/healthz", health)
	r.HEAD("/healthz", health)
	r.GET("/readyz", ready)
	r.HEAD("/readyz", ready)
}
