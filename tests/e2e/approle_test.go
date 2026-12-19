//go:build e2e

// The app role of the compose PostgreSQL: on a fresh volume the pg profile creates cardout_app,
// and service mode starts on it with row-level security binding it.

package e2e

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cmj0121/cardout/tests/kit"
)

// appRoleProject is the compose project the test runs postgres under, so its containers and
// volumes are its own.
const appRoleProject = "cardout-e2e-rls"

// composePG runs docker compose on deploy/compose.yaml for appRoleProject, with the pg profile,
// the override file that publishes postgres and only env as its settings: an empty env file
// keeps the checkout's .env out.
type composePG struct {
	root, override, envFile string
	env                     []string
}

func (c composePG) run(ctx context.Context, args ...string) (string, error) {
	base := []string{
		"compose", "-p", appRoleProject, "--project-directory", c.root, "--env-file", c.envFile,
		"-f", filepath.Join(c.root, "deploy", "compose.yaml"), "-f", c.override, "--profile", "pg",
	}
	cmd := exec.CommandContext(ctx, "docker", append(base, args...)...)
	cmd.Env = append(kit.WithoutCardout(os.Environ()), c.env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", &composeError{args: args, err: err, output: errOut.String()}
	}
	return strings.TrimSpace(out.String()), nil
}

type composeError struct {
	args   []string
	err    error
	output string
}

func (e *composeError) Error() string {
	return "docker compose " + strings.Join(e.args, " ") + ": " + e.err.Error() + "\n" + e.output
}

// TestComposeAppRole starts the pg profile on fresh volumes and checks what the init script
// leaves: cardout_app owns the database and skips no row-level security, service mode starts on
// it without CARDOUT_ALLOW_RLS_BYPASS and refuses the superuser, and the superuser still dumps
// the database as make up does.
func TestComposeAppRole(t *testing.T) {
	if dbName != "postgres" {
		t.Skip("runs on the PostgreSQL pass only")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	superPass, appPass := kit.RandomHex(16), kit.RandomHex(16)
	pg := composePG{
		root:     root,
		override: filepath.Join(dir, "publish.yaml"),
		envFile:  filepath.Join(dir, "empty.env"),
		env:      []string{"POSTGRES_PASSWORD=" + superPass, "CARDOUT_APP_DB_PASSWORD=" + appPass},
	}
	// postgres on a free loopback port of the host, where the cardout under test runs
	publish := "services:\n  postgres:\n    ports:\n      - \"127.0.0.1::5432\"\n"
	if err := os.WriteFile(pg.override, []byte(publish), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pg.envFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	down := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, err := pg.run(ctx, "down", "--volumes", "--remove-orphans")
		return err
	}
	// a run that was killed may have left its volume, and the init script runs on an empty one only
	if err := down(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := down(); err != nil {
			t.Errorf("remove the compose project: %v", err)
		}
	})
	if _, err := pg.run(ctx, "up", "-d", "--wait", "postgres"); err != nil {
		t.Fatal(err)
	}
	addr, err := pg.run(ctx, "port", "postgres", "5432")
	if err != nil {
		t.Fatal(err)
	}
	dsn := func(user, password string) string {
		u := url.URL{
			Scheme: "postgres", User: url.UserPassword(user, password), Host: addr, Path: "/cardout",
			RawQuery: "sslmode=disable",
		}
		return u.String()
	}
	appDSN, superDSN := dsn("cardout_app", appPass), dsn("cardout", superPass)

	// The healthcheck also passes on the server that runs the init scripts, which is gone again
	// before the real one listens on TCP.
	var conn *pgx.Conn
	for {
		if conn, err = pgx.Connect(ctx, appDSN); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("connect as cardout_app: %v", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
	defer conn.Close(context.Background())
	var bypasses bool
	var owner string
	err = conn.QueryRow(ctx, `SELECT r.rolsuper OR r.rolbypassrls, pg_get_userbyid(d.datdba)
		FROM pg_roles r, pg_database d WHERE r.rolname = current_user AND d.datname = current_database()`).
		Scan(&bypasses, &owner)
	if err != nil {
		t.Fatal(err)
	}
	if bypasses {
		t.Error("cardout_app is a superuser or has BYPASSRLS")
	}
	if owner != "cardout_app" {
		t.Errorf("the database is owned by %q, want cardout_app", owner)
	}

	serve := func(name, dsn string) (*kit.Server, string, error) {
		home := filepath.Join(dir, name)
		if err := os.Mkdir(home, 0o700); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(home, "cardout.log")
		srv, err := kit.Start(ctx, kit.Options{Bin: binPath, Dir: home, LogPath: log, Service: true, Env: []string{
			"CARDOUT_DB_DRIVER=postgres",
			"CARDOUT_DB_DSN=" + dsn,
			"CARDOUT_REPO_REVIEW=0",
			"CARDOUT_SECRET=" + kit.RandomHex(32),
			"CARDOUT_TOKEN=" + kit.RandomHex(32),
		}})
		return srv, log, err
	}
	readLog := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// The superuser first, on the empty database: the refusal comes before anything migrates.
	srv, log, err := serve("superuser", superDSN)
	if err == nil {
		srv.Stop()
		t.Fatal("service mode started on the superuser cardout")
	}
	if got := readLog(log); !strings.Contains(got, "refusing to start in service mode (CARDOUT_ALLOW_RLS_BYPASS=1 overrides)") {
		t.Errorf("the superuser was not refused for skipping row-level security:\n%s", got)
	}

	srv, log, err = serve("app", appDSN)
	if err != nil {
		t.Fatalf("service mode did not start on cardout_app: %v\n%s", err, readLog(log))
	}
	t.Cleanup(srv.Stop)
	if got := readLog(log); strings.Contains(got, "skips the row-level security") {
		t.Errorf("cardout serve warns that cardout_app skips row-level security:\n%s", got)
	}
	// A table's owner skips its policies unless they are forced, and cardout_app owns every table.
	rows, err := conn.Query(ctx, `SELECT c.relname FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relrowsecurity AND NOT c.relforcerowsecurity`)
	if err != nil {
		t.Fatal(err)
	}
	unforced, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(unforced) > 0 {
		t.Errorf("row-level security is not forced on the owner for: %v", unforced)
	}
	var secured int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_class c
		WHERE c.relnamespace = 'public'::regnamespace AND c.relrowsecurity`).Scan(&secured); err != nil {
		t.Fatal(err)
	}
	if secured == 0 {
		t.Error("no table has row-level security after the migration")
	}

	// make up reads readiness and takes its dump as the superuser inside the container.
	if _, err := pg.run(ctx, "exec", "-T", "postgres", "pg_isready", "-q", "-h", "127.0.0.1", "-U", "cardout", "-d", "cardout"); err != nil {
		t.Error(err)
	}
	dump, err := pg.run(ctx, "exec", "-T", "postgres", "pg_dump", "-U", "cardout", "-d", "cardout", "-Fc")
	if err != nil {
		t.Error(err)
	} else if !strings.HasPrefix(dump, "PGDMP") {
		t.Errorf("pg_dump as the superuser wrote no archive: %d bytes", len(dump))
	}
}
