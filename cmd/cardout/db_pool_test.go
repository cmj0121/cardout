package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// poolEnv sets the three pool settings; an empty one reads as unset.
func poolEnv(t *testing.T, maxOpen, maxIdle, lifetime string) {
	t.Helper()
	t.Setenv(dbMaxOpenEnv, maxOpen)
	t.Setenv(dbMaxIdleEnv, maxIdle)
	t.Setenv(dbConnLifetimeEnv, lifetime)
}

func TestDBPool(t *testing.T) {
	for _, tc := range []struct{ name, maxOpen, maxIdle, lifetime, want string }{
		{"defaults", "", "", "", "10/5/30m0s"},
		{"all set", "40", "20", "1h", "40/20/1h0m0s"},
		{"spaces", " 8 ", " 2 ", " 90s ", "8/2/1m30s"},
		{"unset idle is clamped to max open", "3", "", "", "3/3/30m0s"},
		{"unset idle below max open keeps its default", "7", "", "", "7/5/30m0s"},
		{"idle equal to max open", "4", "4", "", "4/4/30m0s"},
		{"no idle connections", "", "0", "", "10/0/30m0s"},
		{"unlimited lifetime", "", "", "0", "10/5/0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			poolEnv(t, tc.maxOpen, tc.maxIdle, tc.lifetime)
			maxOpen, maxIdle, lifetime, err := poolSettings("postgres", zerolog.Nop())
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%d/%d/%s", maxOpen, maxIdle, lifetime); got != tc.want {
				t.Fatalf("pool = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDBPoolErrorsNameTheEnv(t *testing.T) {
	for _, tc := range []struct{ name, maxOpen, maxIdle, lifetime, want string }{
		{"max open zero", "0", "", "", dbMaxOpenEnv + `="0"`},
		{"max open negative", "-1", "", "", dbMaxOpenEnv + `="-1"`},
		{"max open not a number", "many", "", "", dbMaxOpenEnv + `="many"`},
		{"max idle negative", "", "-1", "", dbMaxIdleEnv + `="-1"`},
		{"max idle not a number", "", "1.5", "", dbMaxIdleEnv + `="1.5"`},
		{"max idle above max open", "3", "4", "", dbMaxIdleEnv + "=4 is more than " + dbMaxOpenEnv + "=3"},
		{"max idle above the default max open", "", "11", "", dbMaxIdleEnv + "=11 is more than " + dbMaxOpenEnv + "=10"},
		{"lifetime negative", "", "", "-1m", dbConnLifetimeEnv + `="-1m"`},
		{"lifetime without a unit", "", "", "30", dbConnLifetimeEnv + `="30"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			poolEnv(t, tc.maxOpen, tc.maxIdle, tc.lifetime)
			for _, driver := range []string{"postgres", "sqlite"} {
				if _, err := dbPool(driver, zerolog.Nop()); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
					t.Fatalf("dbPool(%s) = %v, want an error starting %q", driver, err, tc.want)
				}
			}
		})
	}
}

func TestDBPoolWarnsOnSQLite(t *testing.T) {
	for _, tc := range []struct {
		name, driver, maxOpen, maxIdle, lifetime string
		warn                                     bool
	}{
		{"sqlite unset", "sqlite", "", "", "", false},
		{"sqlite max open", "sqlite", "20", "", "", true},
		{"sqlite max idle", "sqlite", "", "2", "", true},
		{"sqlite lifetime", "sqlite", "", "", "1h", true},
		{"postgres set", "postgres", "20", "2", "1h", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			poolEnv(t, tc.maxOpen, tc.maxIdle, tc.lifetime)
			var logs bytes.Buffer
			if _, err := dbPool(tc.driver, zerolog.New(&logs)); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(logs.String(), `"level":"warn"`) && strings.Contains(logs.String(), dbMaxOpenEnv); got != tc.warn {
				t.Fatalf("warned = %v, want %v; log = %s", got, tc.warn, logs.String())
			}
		})
	}
}

// openDB is the path serve and the board commands share: it applies the pool settings and
// fails on a bad one before it touches the database.
func TestOpenDBReadsPool(t *testing.T) {
	cfg := sqlstore.Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "cardout.db")}
	poolEnv(t, "0", "", "")
	if _, err := openDB(context.Background(), cfg, nil, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), dbMaxOpenEnv) {
		t.Fatalf("openDB = %v, want an error naming %s", err, dbMaxOpenEnv)
	}
	poolEnv(t, "6", "", "2m")
	st, err := openDB(context.Background(), cfg, nil, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}
