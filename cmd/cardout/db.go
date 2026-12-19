// The database every command shares: its settings from the environment, opening it and what an upgrade logs.

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// dbDriverEnv and dbDSNEnv choose the database; like the secret they are environment-only, so
// a DSN password does not show in the process list.
const (
	dbDriverEnv = "CARDOUT_DB_DRIVER"
	dbDSNEnv    = "CARDOUT_DB_DSN"
)

// dbConfig reads the database settings from the environment and removes the DSN from it.
func dbConfig() (sqlstore.Config, error) {
	cfg := sqlstore.Config{Driver: os.Getenv(dbDriverEnv), DSN: os.Getenv(dbDSNEnv)}
	if err := os.Unsetenv(dbDSNEnv); err != nil {
		return sqlstore.Config{}, err
	}
	switch cfg.Driver {
	case "", "sqlite":
		cfg.Driver = "sqlite"
		if cfg.DSN == "" {
			cfg.DSN = "cardout.db"
		}
	case "postgres":
		if cfg.DSN == "" {
			return sqlstore.Config{}, errors.New(dbDSNEnv + " is required when " + dbDriverEnv + "=postgres")
		}
		if _, err := pgconn.ParseConfig(cfg.DSN); err != nil {
			return sqlstore.Config{}, errors.New(dbDSNEnv + " is not a valid PostgreSQL DSN") // pgx's error may quote the password
		}
	default:
		return sqlstore.Config{}, fmt.Errorf("%s=%q is not supported; use sqlite or postgres", dbDriverEnv, cfg.Driver)
	}
	return cfg, nil
}

// dbFlagHint points a removed --db flag at the variable that replaced it.
func dbFlagHint(err error) error {
	if err != nil && (err.Error() == "unknown flag --db" || strings.HasPrefix(err.Error(), "unknown flag --db,")) {
		return fmt.Errorf("%w (the database is now set with %s and %s, in the environment or .env)", err, dbDSNEnv, dbDriverEnv)
	}
	return err
}

// nonSuperuserRoleDoc is the docs section with the steps to give CardOut a PostgreSQL role
// that is no superuser and has no BYPASSRLS; productionChecklistDoc is the checklist naming it.
const (
	nonSuperuserRoleDoc    = "docs/modes.md#a-non-superuser-role"
	productionChecklistDoc = "docs/modes.md#production-checklist"
)

// rlsBypassWarning is logged at start when the database role skips row-level security.
const rlsBypassWarning = "the database role is a superuser or has BYPASSRLS, so PostgreSQL skips the row-level " +
	"security between workspaces; connect as a role without them, created as " + nonSuperuserRoleDoc +
	" shows (item 3 of " + productionChecklistDoc + ")"

// openDB opens the database cfg names, migrating it unless opts hold sqlstore.WithoutMigrate, and logs
// where it is, with any password redacted.
func openDB(ctx context.Context, cfg sqlstore.Config, box *secret.Box, logger zerolog.Logger, opts ...sqlstore.Option) (*sqlstore.SQL, error) {
	where := redactDSN(cfg.DSN)
	if cfg.Driver == "sqlite" {
		abs, err := filepath.Abs(cfg.DSN)
		if err != nil {
			return nil, err
		}
		where = abs
	}
	grace, err := graceDays()
	if err != nil {
		return nil, err
	}
	pool, err := dbPool(cfg.Driver, logger)
	if err != nil {
		return nil, err
	}
	opts = append([]sqlstore.Option{pool, sqlstore.WithSecret(box), sqlstore.WithGitHosts(envList(gitHostsEnv)), sqlstore.WithGraceDays(grace), sqlstore.WithLogger(logger)}, opts...)
	st, err := sqlstore.Open(ctx, cfg, opts...)
	if err != nil {
		return nil, fmt.Errorf("open %s database %s: %w", cfg.Driver, where, err)
	}
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return nil, errors.Join(err, st.Close())
	}
	logger.Info().Str("driver", cfg.Driver).Str("db", where).Int64("schema", schema).Bool("tokens", box != nil).Msg("database ready")
	if cfg.Driver == "postgres" {
		on, err := st.RowSecurity(ctx)
		if err != nil {
			return nil, errors.Join(err, st.Close())
		}
		if !on {
			logger.Warn().Msg(rlsBypassWarning)
		}
	}
	return st, nil
}

// redactDSN renders a PostgreSQL DSN (URL or keyword/value) as a URL with the password replaced
// by xxxxx; a DSN that does not parse is not shown at all.
func redactDSN(dsn string) string {
	c, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "(unparseable DSN)"
	}
	user := c.User
	if c.Password != "" {
		user += ":xxxxx"
	}
	return fmt.Sprintf("postgres://%s@%s/%s", user, net.JoinHostPort(c.Host, fmt.Sprint(c.Port)), c.Database)
}

// upgradeKeys brings the stored keys and tokens up to the current secret and logs how many it
// changed, never a key or a token.
func upgradeKeys(ctx context.Context, st *sqlstore.SQL, logger zerolog.Logger) error {
	up, err := st.UpgradeKeys(ctx)
	if err != nil {
		return fmt.Errorf("upgrade data keys: %w", err)
	}
	if up.Created+up.Rewrapped+up.Resealed > 0 {
		logger.Info().Int("created", up.Created).Int("rewrapped", up.Rewrapped).Int("resealed", up.Resealed).Msg("data keys upgraded")
	}
	if up.Unreadable > 0 {
		logger.Warn().Int("unreadable", up.Unreadable).
			Msg("some stored keys or tokens open with neither " + secretEnv + " nor " + secretPreviousEnv + "; they stay unreadable until the secret they were stored with is set")
	}
	return nil
}

// upgradeWarnings logs what an upgrade left for the operator: legacy repositories (no URL)
// with open cards, which the server-side merge check cannot read, and stored tokens that
// cannot be decrypted because no secret is set.
func upgradeWarnings(ctx context.Context, st interface {
	store.Repos
	store.Merges
}, logger zerolog.Logger, hasSecret bool) error {
	repos, err := st.ListRepos(ctx)
	if err != nil {
		return err
	}
	legacy, tokens := 0, 0
	for _, r := range repos {
		if r.HasToken {
			tokens++
		}
		if r.URL != nil {
			continue
		}
		_, open, err := st.MergeDue(ctx, r.Hash)
		if err != nil {
			return err
		}
		if len(open) > 0 {
			legacy++
		}
	}
	if legacy > 0 {
		logger.Warn().Int("repos", legacy).
			Msg("repositories without a URL have open cards; their merge check no longer runs until a URL is added on the board (Repo setup)")
	}
	if tokens > 0 && !hasSecret {
		logger.Warn().Int("repos", tokens).Msg(secretEnv + " is not set; stored repository tokens cannot be decrypted")
	}
	return nil
}
