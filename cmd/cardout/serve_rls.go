package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// allowRLSBypassEnv lets service mode start on a PostgreSQL role that skips row-level
// security: 1 allows it, 0 or unset refuses.
const allowRLSBypassEnv = "CARDOUT_ALLOW_RLS_BYPASS"

// rlsProbe asks the database whether its role skips row-level security; a test replaces it.
var rlsProbe = sqlstore.BypassesRLS

// allowRLSBypass reads allowRLSBypassEnv: 1 or 0 (unset is 0), in every mode.
func allowRLSBypass() (bool, error) {
	switch v := os.Getenv(allowRLSBypassEnv); v {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be 1 or 0, got %q", allowRLSBypassEnv, v)
	}
}

// checkRLS refuses to start service mode on a PostgreSQL role that skips row-level security,
// which is all that keeps one workspace's rows from another's queries there, unless
// allowRLSBypassEnv is 1. It asks through probe before anything migrates. A probe that fails
// refuses too: the role is not known to be bound. Other modes and SQLite are left to openDB,
// which only warns.
func checkRLS(ctx context.Context, cfg sqlstore.Config, service bool, probe func(context.Context, sqlstore.Config) (bool, error), logger zerolog.Logger) error {
	allowed, err := allowRLSBypass()
	if err != nil {
		return err
	}
	if !service || cfg.Driver != "postgres" {
		return nil
	}
	bypasses, err := probe(ctx, cfg)
	if err != nil {
		return fmt.Errorf("cannot tell whether the database role skips row-level security, which service mode must know before it starts: %w", err)
	}
	if !bypasses {
		return nil
	}
	if !allowed {
		return errors.New(rlsBypassWarning + "; refusing to start in service mode (" + allowRLSBypassEnv + "=1 overrides)")
	}
	logger.Warn().Msg(allowRLSBypassEnv + "=1: starting service mode on a database role that skips row-level security")
	return nil
}
