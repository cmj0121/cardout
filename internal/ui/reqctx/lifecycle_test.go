package reqctx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDrainNilNeverDrains(t *testing.T) {
	var d *Drain
	if d.Draining() {
		t.Fatal("a nil Drain is draining")
	}
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestDrain(t *testing.T) {
	var none *Drain
	if none.Done() != nil {
		t.Error("a nil Drain has a Done channel")
	}
	var d Drain
	done := d.Done()
	if d.Draining() || closed(done) {
		t.Fatal("a new Drain is draining")
	}
	d.Start()
	d.Start() // a second start changes nothing
	if !d.Draining() || !closed(done) || !closed(d.Done()) {
		t.Errorf("after Start: draining %v, done closed %v", d.Draining(), closed(done))
	}
	var late Drain
	late.Start()
	if !closed(late.Done()) {
		t.Error("Done asked after Start is open")
	}
}

func TestRefuseDraining(t *testing.T) {
	c, rec := newContext(http.MethodGet, "")
	if MarkedDraining(c) {
		t.Fatal("a new request is marked draining")
	}
	RefuseDraining(c)
	code, message := errorOf(t, rec)
	if rec.Code != http.StatusServiceUnavailable || code != "unavailable" || message != "server is draining" || !MarkedDraining(c) {
		t.Errorf("RefuseDraining = %d %s %q (marked %v)", rec.Code, code, message, MarkedDraining(c))
	}
}

func TestStop(t *testing.T) {
	if StopDone(context.Background()) != nil {
		t.Error("StopDone without a stop context is not nil")
	}
	plain, cancelPlain := UntilStop(context.Background())
	if plain.Err() != nil {
		t.Fatal("UntilStop without a stop context is cancelled")
	}
	cancelPlain()
	if plain.Err() == nil {
		t.Error("its cancel did not cancel it")
	}

	stop, shutdown := context.WithCancel(context.Background())
	ctx := WithStop(context.Background(), stop)
	child, cancel := UntilStop(ctx)
	defer cancel()
	other, cancelOther := UntilStop(ctx)
	cancelOther()
	if other.Err() == nil || child.Err() != nil || closed(StopDone(ctx)) {
		t.Fatalf("before shutdown: other %v, child %v, stop closed %v", other.Err(), child.Err(), closed(StopDone(ctx)))
	}
	shutdown()
	select {
	case <-child.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the child outlived the start of shutdown")
	}
	if !closed(StopDone(ctx)) || ctx.Err() != nil {
		t.Errorf("after shutdown: stop closed %v, request context %v", closed(StopDone(ctx)), ctx.Err())
	}
}

// deadlineWriter records the deadlines a response controller sets on it.
type deadlineWriter struct {
	http.ResponseWriter
	read, write time.Time
	sets        int
}

func (w *deadlineWriter) SetReadDeadline(t time.Time) error { w.read, w.sets = t, w.sets+1; return nil }
func (w *deadlineWriter) SetWriteDeadline(t time.Time) error {
	w.write, w.sets = t, w.sets+1
	return nil
}

func TestDeadlines(t *testing.T) {
	w := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	before := time.Now()
	WriteDeadline(w, time.Minute)
	if w.write.Before(before.Add(time.Minute)) || w.write.After(time.Now().Add(time.Minute)) || w.sets != 1 {
		t.Errorf("write deadline = %v after %d sets, want a minute from now", w.write, w.sets)
	}
	w.read = before
	LiftDeadlines(w)
	if !w.read.IsZero() || !w.write.IsZero() || w.sets != 3 {
		t.Errorf("after the lift: read %v, write %v, %d sets; want both cleared", w.read, w.write, w.sets)
	}
	// a writer that takes no deadline is left as it is
	rec := httptest.NewRecorder()
	WriteDeadline(rec, time.Minute)
	LiftDeadlines(rec)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("a writer without deadlines was written to: %d %q", rec.Code, rec.Body)
	}
}
