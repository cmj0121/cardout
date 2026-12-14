// The graceful stop of serve: the drain a signal starts and the stop a lost leader lock forces.

package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

// drainTimeout is how long a graceful stop drains before the server shuts down.
var drainTimeout = 5 * time.Second

// lifecycle sequences a graceful stop: drain is done on the first signal, once flag has
// started; stop is done drainTimeout later or on a second signal, whichever comes first.
type lifecycle struct {
	flag  *reqctx.Drain
	drain context.Context
	stop  context.Context
}

// watchSignals drives a lifecycle from sigs until sigs is closed; signals after stop
// are only logged, so a third one never blocks or cuts the shutdown short.
func watchSignals(sigs <-chan os.Signal, logger zerolog.Logger) lifecycle {
	drain, startDrain := context.WithCancel(context.Background())
	stop, stopNow := context.WithCancel(context.Background())
	lc := lifecycle{flag: &reqctx.Drain{}, drain: drain, stop: stop}
	safego.Go(logger, "signal watch", func() {
		defer stopNow()
		sig, ok := <-sigs
		if !ok {
			return
		}
		lc.flag.Start()
		startDrain()
		logger.Info().Str("signal", sig.String()).Dur("timeout", drainTimeout).
			Msg("draining: /readyz reports 503, new streams are refused, the merge check has stopped (first reads of repositories imported now are dropped)")
		timer := time.NewTimer(drainTimeout)
		select {
		case <-timer.C:
		case sig, ok := <-sigs:
			timer.Stop()
			if !ok {
				return
			}
			logger.Info().Str("signal", sig.String()).Msg("second signal: skipping the rest of the drain")
		}
		stopNow()
		for sig := range sigs {
			logger.Info().Str("signal", sig.String()).Msg("already shutting down")
		}
	})
	return lc
}

// followLeader returns lc ended at once, without a drain, when lost fires: a process that
// is no longer the leader must stop serving and writing. done stops the watch and returns
// the loss, if any, so serve exits non-zero and the supervisor restarts it.
func followLeader(lc lifecycle, lost <-chan error, logger zerolog.Logger) (_ lifecycle, done func() error) {
	drain, endDrain := context.WithCancel(lc.drain)
	stop, endStop := context.WithCancel(lc.stop)
	quit, watched := make(chan struct{}), make(chan struct{})
	var lostErr error
	safego.Go(logger, "leader watch", func() {
		defer close(watched)
		select {
		case lostErr = <-lost:
			if p, ok := errors.AsType[*safego.PanicError](lostErr); ok {
				safego.Log(logger, p)
			}
			logger.Error().Err(lostErr).Msg("leader lock lost: stopping without a drain")
			lc.flag.Start()
			endDrain()
			endStop()
		case <-quit:
		}
	})
	return lifecycle{flag: lc.flag, drain: drain, stop: stop}, func() error {
		close(quit)
		<-watched
		endDrain()
		endStop()
		return lostErr
	}
}
