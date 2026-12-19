// The PostgreSQL connection pool, sized from the environment.

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// dbMaxOpenEnv caps the PostgreSQL connections one process opens, dbMaxIdleEnv how many of
// them it keeps idle, and dbConnLifetimeEnv how old one grows before it is replaced.
const (
	dbMaxOpenEnv      = "CARDOUT_DB_MAX_OPEN"
	dbMaxIdleEnv      = "CARDOUT_DB_MAX_IDLE"
	dbConnLifetimeEnv = "CARDOUT_DB_CONN_LIFETIME"
)

// dbPool is the store option holding the pool settings of the environment.
func dbPool(driver string, logger zerolog.Logger) (sqlstore.Option, error) {
	maxOpen, maxIdle, lifetime, err := poolSettings(driver, logger)
	if err != nil {
		return nil, err
	}
	return sqlstore.WithPool(maxOpen, maxIdle, lifetime), nil
}

// poolSettings reads the pool settings: unset, they are 10 open, 5 idle and 30m, and an idle
// count left unset never exceeds the open one. SQLite keeps its single connection, so a
// setting made on it is checked, then warned about and ignored.
func poolSettings(driver string, logger zerolog.Logger) (maxOpen, maxIdle int, lifetime time.Duration, err error) {
	maxOpen, openSet, err := poolCount(dbMaxOpenEnv, sqlstore.DefaultMaxOpen, 1)
	if err != nil {
		return 0, 0, 0, err
	}
	maxIdle, idleSet, err := poolCount(dbMaxIdleEnv, min(sqlstore.DefaultMaxIdle, maxOpen), 0)
	if err != nil {
		return 0, 0, 0, err
	}
	if maxIdle > maxOpen {
		return 0, 0, 0, fmt.Errorf("%s=%d is more than %s=%d", dbMaxIdleEnv, maxIdle, dbMaxOpenEnv, maxOpen)
	}
	lifetime, lifetimeSet := sqlstore.DefaultConnLifetime, false
	if v := strings.TrimSpace(os.Getenv(dbConnLifetimeEnv)); v != "" {
		if lifetime, err = time.ParseDuration(v); err != nil || lifetime < 0 {
			return 0, 0, 0, fmt.Errorf("%s=%q is not a duration of 0 or more, such as 30m", dbConnLifetimeEnv, v)
		}
		lifetimeSet = true
	}
	if driver == "sqlite" && (openSet || idleSet || lifetimeSet) {
		logger.Warn().Msg(dbMaxOpenEnv + ", " + dbMaxIdleEnv + " and " + dbConnLifetimeEnv +
			" size the PostgreSQL pool; SQLite keeps its single connection and ignores them")
	}
	return maxOpen, maxIdle, lifetime, nil
}

// poolCount reads the whole number env holds, at least least; unset, it is def.
func poolCount(env string, def, least int) (n int, set bool, err error) {
	v := strings.TrimSpace(os.Getenv(env))
	if v == "" {
		return def, false, nil
	}
	if n, err = strconv.Atoi(v); err != nil || n < least {
		return 0, false, fmt.Errorf("%s=%q is not a whole number of %d or more", env, v, least)
	}
	return n, true, nil
}
