// The server's drain and stop signals as a request sees them, and its write deadlines.

package reqctx

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// Drain is the flag a graceful stop sets when it begins: from then on /readyz answers
// 503 draining, new event and MCP streams are refused and card_wait returns at once,
// while other routes keep serving.
type Drain struct {
	on   atomic.Bool
	once sync.Once
	done chan struct{}
}

func (d *Drain) init() { d.once.Do(func() { d.done = make(chan struct{}) }) }

// Start begins the drain; it cannot be undone.
func (d *Drain) Start() {
	d.init()
	if d.on.CompareAndSwap(false, true) {
		close(d.done)
	}
}

// Draining reports whether the drain has begun; a nil Drain never drains.
func (d *Drain) Draining() bool { return d != nil && d.on.Load() }

// Done is closed once the drain begins; a nil Drain's is never closed.
func (d *Drain) Done() <-chan struct{} {
	if d == nil {
		return nil
	}
	d.init()
	return d.done
}

// drainingKey marks, in a gin context, a 503 the drain is expected to cause, so it is not logged as an error.
const drainingKey = "cardout.draining"

// MarkDraining records that c's 503 is the drain's doing.
func MarkDraining(c *gin.Context) { c.Set(drainingKey, true) }

// MarkedDraining reports whether MarkDraining was called on c.
func MarkedDraining(c *gin.Context) bool { return c.GetBool(drainingKey) }

// RefuseDraining answers a stream asked for while the server drains.
func RefuseDraining(c *gin.Context) {
	MarkDraining(c)
	ErrorJSON(c, http.StatusServiceUnavailable, "unavailable", "server is draining")
}

// stopKey carries, in a request context, the context whose end starts server shutdown.
type stopKey struct{}

// WithStop returns ctx carrying stop, the context whose end starts server shutdown.
func WithStop(ctx, stop context.Context) context.Context {
	return context.WithValue(ctx, stopKey{}, stop)
}

// StopDone is the Done channel of the shutdown context ctx carries, or nil without one.
func StopDone(ctx context.Context) <-chan struct{} {
	if s, ok := ctx.Value(stopKey{}).(context.Context); ok {
		return s.Done()
	}
	return nil
}

// UntilStop returns a child of ctx that is also cancelled when server shutdown starts.
func UntilStop(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if stop, ok := ctx.Value(stopKey{}).(context.Context); ok {
		unhook := context.AfterFunc(stop, cancel)
		return ctx, func() { unhook(); cancel() }
	}
	return ctx, cancel
}

// WriteDeadline gives a request d to answer in. A writer that cannot take a deadline answers
// ErrNotSupported and the request runs without it.
func WriteDeadline(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}

// LiftDeadlines clears the server's read and write deadlines for a long-lived stream. A
// writer that cannot take deadlines answers ErrNotSupported and has none to lift.
func LiftDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}
