package server

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/store"
)

// settleTick is how often the server moves workspaces over their plan along ok, grace and
// read only; a change that brings one back within its plan settles it at once.
var settleTick = time.Minute

// settleLoop settles every workspace once per tick until ctx is done.
func settleLoop(ctx context.Context, st store.Store, logger zerolog.Logger) {
	t := time.NewTicker(settleTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			safego.Do(logger, "settle workspaces", func() { settle(ctx, st, logger) })
		}
	}
}

// settle settles every workspace once, logging each change of state.
func settle(ctx context.Context, st store.Store, logger zerolog.Logger) {
	changed, err := st.SettleWorkspaces(ctx)
	if err != nil && ctx.Err() == nil {
		logger.Error().Err(err).Msg("settle workspaces")
	}
	for _, wp := range changed {
		ev := logger.Info().Str("workspace", wp.Workspace).Str("plan", wp.Plan.Name).Str("state", wp.State)
		if wp.GraceUntil != nil {
			ev = ev.Str("grace_until", *wp.GraceUntil)
		}
		ev.Msg("workspace state changed")
	}
}
