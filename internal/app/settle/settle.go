// Package settle moves the workspaces over their plan along ok, grace and read only, on a tick.
package settle

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/safego"
	"github.com/cmj0121/cardout/internal/store"
)

// tick is how often Loop settles the workspaces; a change that brings one back within its plan
// settles it at once, in the store.
var tick = time.Minute

// Loop settles every workspace once per tick until ctx is done.
func Loop(ctx context.Context, st store.Plans, logger zerolog.Logger) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			safego.Do(logger, "settle workspaces", func() { Once(ctx, st, logger) })
		}
	}
}

// Once settles every workspace once, logging each change of state.
func Once(ctx context.Context, st store.Plans, logger zerolog.Logger) {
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
