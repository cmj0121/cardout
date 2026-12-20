//go:build e2e

// The scheduled backup and make restore on the compose PostgreSQL: a dump comes back on a new
// volume with its owner, row-level security and audit log protection, and a database in use is
// replaced only by the commands make restore and make rollback print.

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cmj0121/cardout/tests/kit"
)

// restoreProject is the compose project of the test, so its containers and volumes are its own.
const restoreProject = "cardout-e2e-restore"

// checkout is a copy of what make needs of the repository, with a .env and a
// compose.override.yaml of its own: compose.sh reads both from the repository root.
type checkout struct {
	dir string
	env []string
}

func newCheckout(t *testing.T) checkout {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	c := checkout{dir: filepath.Join(t.TempDir(), "checkout")}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(c.dir, "deploy"), os.DirFS(filepath.Join(root, "deploy"))); err != nil {
		t.Fatal(err)
	}
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	c.write(t, "Makefile", string(makefile))
	// The project name in the environment wins over any other; the settings of the make that runs
	// the tests are not for the one under test.
	for _, kv := range kit.WithoutCardout(os.Environ()) {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "COMPOSE_") || slices.Contains([]string{"MAKEFLAGS", "MFLAGS", "MAKELEVEL", "POSTGRES_PASSWORD"}, name) {
			continue
		}
		c.env = append(c.env, kv)
	}
	c.env = append(c.env, "COMPOSE_PROJECT_NAME="+restoreProject)
	return c
}

func (c checkout) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// run runs a command in the checkout and returns its standard output.
func (c checkout) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = c.dir, c.env
	cmd.WaitDelay = 5 * time.Second // docker outlives a script cut short and keeps its output open
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, errOut.String())
	}
	return out.Bytes(), nil
}

// must is run for a command that has to pass.
func (c checkout) must(ctx context.Context, t *testing.T, name string, args ...string) []byte {
	t.Helper()
	out, err := c.run(ctx, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestComposeRestore(t *testing.T) {
	if dbName != "postgres" {
		t.Skip("runs on the PostgreSQL pass only")
	}
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	c := newCheckout(t)
	superPass, appPass := kit.RandomHex(16), kit.RandomHex(16)
	backups := filepath.Join(t.TempDir(), "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backups, ".cardout-backup"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.write(t, ".env", strings.Join([]string{
		"CARDOUT_DB_DRIVER=postgres",
		"POSTGRES_PASSWORD=" + superPass,
		"CARDOUT_APP_DB_PASSWORD=" + appPass,
		"CARDOUT_DB_DSN=postgres://cardout_app:" + appPass + "@postgres:5432/cardout?sslmode=disable",
		"CARDOUT_BACKUP_DIR=" + backups,
	}, "\n")+"\n")
	c.write(t, "compose.override.yaml", "services:\n  postgres:\n    ports:\n      - \"127.0.0.1::5432\"\n")
	script := filepath.Join(c.dir, "deploy", "compose.sh")
	down := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, err := c.run(ctx, script, "dc", "--profile", "pg", "--profile", "green", "down", "--volumes", "--remove-orphans")
		return err
	}
	if err := down(); err != nil { // a killed run may have left its volume
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := down(); err != nil {
			t.Errorf("remove the compose project: %v", err)
		}
	})
	c.must(ctx, t, script, "dc", "up", "-d", "--wait", "postgres")
	// The published port changes with the container.
	addr := func() string {
		t.Helper()
		return strings.TrimSpace(string(c.must(ctx, t, script, "dc", "port", "postgres", "5432")))
	}
	dsn := func(user, password, db string) string {
		u := url.URL{
			Scheme: "postgres", User: url.UserPassword(user, password), Host: addr(), Path: "/" + db,
			RawQuery: "sslmode=disable",
		}
		return u.String()
	}
	appDSN := func() string { return dsn("cardout_app", appPass, "cardout") }
	superDSN := func() string { return dsn("cardout", superPass, "cardout") }
	connect := func(dsn string) *pgx.Conn {
		t.Helper()
		for {
			conn, err := pgx.Connect(ctx, dsn)
			if err == nil {
				return conn
			}
			select {
			case <-ctx.Done():
				t.Fatalf("connect: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	query := func(dsn, sql string) []string {
		t.Helper()
		conn := connect(dsn)
		defer conn.Close(context.Background())
		rows, err := conn.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	_ = connect(appDSN()).Close(ctx) // the server that ran the init scripts is gone

	gh := httptest.NewServer(http.HandlerFunc(githubStub))
	defer gh.Close()
	runs := 0
	serve := func(service bool, dsn string) *kit.Server {
		t.Helper()
		runs++
		home := filepath.Join(t.TempDir(), fmt.Sprintf("run-%d", runs))
		if err := os.Mkdir(home, 0o700); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(home, "cardout.log")
		env := []string{"CARDOUT_DB_DRIVER=postgres", "CARDOUT_DB_DSN=" + dsn, "CARDOUT_GITHUB_API_URL=" + gh.URL}
		if service {
			env = append(env, "CARDOUT_REPO_REVIEW=0", "CARDOUT_SECRET="+kit.RandomHex(32), "CARDOUT_TOKEN="+kit.RandomHex(32))
		}
		srv, err := kit.Start(ctx, kit.Options{Bin: binPath, Dir: home, LogPath: log, Service: service, Env: env})
		if err != nil {
			text, _ := os.ReadFile(log)
			t.Fatalf("cardout did not start: %v\n%s", err, text)
		}
		return srv
	}
	// file runs cardout long enough to register a repository, whose name is its data.
	file := func(name string) {
		t.Helper()
		srv := serve(false, appDSN())
		defer srv.Stop()
		body, err := json.Marshal(map[string]string{"url": "https://github.com/e2e/" + name})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Post(srv.URL+"/api/v1/repos", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("register %s: %s", name, resp.Status)
		}
	}
	const reposSQL = `SELECT substring(name from '[^/]+$') FROM repos ORDER BY 1`
	const relationsSQL = `SELECT relname::text FROM pg_class WHERE relnamespace = 'public'::regnamespace`
	// check fails unless the database holds repos and is cardout_app's throughout, protected as
	// the migrations left it, and service mode starts on it.
	check := func(repos ...string) {
		t.Helper()
		super := superDSN()
		if got := query(super, reposSQL); !slices.Equal(got, repos) {
			t.Errorf("repositories: %v, want %v", got, repos)
		}
		others := query(super, `SELECT 'table ' || relname FROM pg_class
			WHERE relnamespace = 'public'::regnamespace AND pg_get_userbyid(relowner) <> 'cardout_app'
			UNION ALL SELECT 'function ' || proname FROM pg_proc
			WHERE pronamespace = 'public'::regnamespace AND pg_get_userbyid(proowner) <> 'cardout_app'
			UNION ALL SELECT 'database' FROM pg_database
			WHERE datname = current_database() AND pg_get_userbyid(datdba) <> 'cardout_app'`)
		if len(others) > 0 {
			t.Errorf("not owned by cardout_app: %v", others)
		}
		secured := query(super, `SELECT relname || CASE WHEN relforcerowsecurity THEN '' ELSE ' unforced' END
			FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relrowsecurity ORDER BY 1`)
		if !slices.Contains(secured, "audit_log") || strings.Contains(strings.Join(secured, ","), "unforced") {
			t.Errorf("row-level security: %v", secured)
		}
		held := query(super, `SELECT p FROM unnest(ARRAY['DELETE', 'INSERT', 'SELECT', 'TRUNCATE', 'UPDATE']) p
			WHERE has_table_privilege('cardout_app', 'public.audit_log', p) ORDER BY p`)
		if !slices.Equal(held, []string{"DELETE", "INSERT", "SELECT"}) {
			t.Errorf("cardout_app holds %v on audit_log", held)
		}
		serve(true, appDSN()).Stop()
	}
	// printed returns the indented commands in err, the output of a failed run, of which there are want.
	printed := func(err error, want int) []string {
		t.Helper()
		var commands []string
		for line := range strings.Lines(err.Error()) {
			if command, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "  "); ok &&
				(strings.HasPrefix(command, "deploy/compose.sh ") || strings.HasPrefix(command, "make ")) {
				commands = append(commands, command)
			}
		}
		if len(commands) != want {
			t.Fatalf("want %d commands, got %q in:\n%v", want, commands, err)
		}
		return commands
	}
	// paste gives a shell the commands as one block on its input, which each of them could read.
	paste := func(commands ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "bash", "-s")
		cmd.Dir, cmd.Env = c.dir, c.env
		cmd.Stdin = strings.NewReader(strings.Join(commands, "\n") + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the printed commands: %v\n%s", err, out)
		}
	}

	// An install's nightly dump, on a new volume: make restore starts PostgreSQL itself.
	file("first")
	c.must(ctx, t, filepath.Join(c.dir, "deploy", "backup.sh"))
	dumps, err := filepath.Glob(filepath.Join(backups, "cardout-*.dump"))
	if err != nil || len(dumps) != 1 {
		t.Fatalf("want one dump from the job, got %v (%v)", dumps, err)
	}
	if err := down(); err != nil {
		t.Fatal(err)
	}
	c.must(ctx, t, "make", "restore", "FILE="+dumps[0])
	check("first")

	// A database in use is refused and left as it is.
	file("second")
	_, err = c.run(ctx, "make", "restore", "FILE="+dumps[0])
	if err == nil || !strings.Contains(err.Error(), "only into an empty one; nothing was changed") {
		t.Fatalf("a restore over a database in use: %v", err)
	}
	check("first", "second")

	psql := func(sql string) {
		t.Helper()
		c.must(ctx, t, script, "dc", "exec", "-T", "postgres", "psql", "-U", "cardout", "-d", "cardout", "-v", "ON_ERROR_STOP=1", "-c", sql)
	}
	// The first four printed commands set the database aside and restore into a new one; the fifth
	// undoes them, after the rename alone and after the new database is made.
	commands := printed(err, 5)
	for _, done := range []int{2, 3} {
		paste(append(slices.Clone(commands[:done]), commands[4])...)
		check("first", "second")
	}
	if _, err := c.run(ctx, "bash", "-c", commands[4]); err == nil || !strings.Contains(err.Error(), "there is no database cardout_aside_") {
		t.Errorf("put back twice: %v", err)
	}
	check("first", "second")

	// A dump with a statement only a superuser may run, which restoring as one would run.
	psql("CREATE FUNCTION planted() RETURNS event_trigger LANGUAGE plpgsql AS 'BEGIN END'")
	psql("CREATE EVENT TRIGGER planted ON ddl_command_end EXECUTE FUNCTION planted()")
	c.must(ctx, t, script, "backup", "planted.dump")
	psql("DROP EVENT TRIGGER planted; DROP FUNCTION planted()")

	// A migration would wait for the dump, so the dump does not wait long for a locked table. The
	// shim shortens the wait.
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	// with returns the checkout with a docker that runs the script first.
	with := func(fake string) checkout {
		t.Helper()
		shim := t.TempDir()
		if err := os.WriteFile(filepath.Join(shim, "docker"), []byte("#!/bin/bash\n"+fake), 0o755); err != nil {
			t.Fatal(err)
		}
		return checkout{dir: c.dir, env: append(slices.Clone(c.env), "PATH="+shim+":"+os.Getenv("PATH"))}
	}
	locker := connect(appDSN())
	if _, err := locker.Exec(ctx, "BEGIN; LOCK TABLE repos IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 30*time.Second)
	_, err = with(`exec "`+docker+`" "${@/--lock-wait-timeout=60s/--lock-wait-timeout=1s}"`+"\n").run(short, script, "backup", "locked.dump")
	if err == nil || short.Err() != nil || !strings.Contains(err.Error(), "could not dump the database") {
		t.Errorf("a dump of a locked table: %v", err)
	}
	stop()
	_ = locker.Close(ctx)

	// Counting the objects runs no code of cardout_app's as the superuser, whatever it left in the
	// database it owns.
	app := connect(appDSN())
	if _, err := app.Exec(ctx, `CREATE SCHEMA trap;
		CREATE TABLE trap.ran (who text);
		CREATE FUNCTION trap.spring() RETURNS oid LANGUAGE sql AS 'INSERT INTO trap.ran SELECT current_user; SELECT 0::oid';
		CREATE VIEW trap.pg_namespace AS SELECT trap.spring() AS oid, 'x'::name AS nspname;
		ALTER DATABASE cardout SET search_path = trap, pg_catalog`); err != nil {
		t.Fatal(err)
	}
	_, err = c.run(ctx, "make", "restore", "FILE="+dumps[0])
	if err == nil || !strings.Contains(err.Error(), "the database is not empty") {
		t.Errorf("a restore over a database with a trap: %v", err)
	}
	if got := query(superDSN(), "SELECT who FROM trap.ran"); len(got) > 0 {
		t.Errorf("counting the objects ran cardout_app's code as %v", got)
	}
	if _, err := app.Exec(ctx, "ALTER DATABASE cardout RESET search_path; DROP SCHEMA trap CASCADE"); err != nil {
		t.Fatal(err)
	}
	_ = app.Close(ctx)

	// A restore that fails half way leaves the database empty, as does a dump that stops coming,
	// which is what an interrupted client leaves pg_restore with.
	paste(commands[:3]...)
	_, err = c.run(ctx, "make", "restore", "FILE=planted.dump")
	if err == nil || !strings.Contains(err.Error(), "rolled back and the database is still empty") ||
		!strings.Contains(err.Error(), "event trigger") {
		t.Fatalf("a restore of a superuser's statement: %v", err)
	}
	if got := printed(err, 1); got[0] != commands[4] {
		t.Errorf("the failed restore prints %q, want %q", got, commands[4])
	}
	if got := query(superDSN(), relationsSQL); len(got) > 0 {
		t.Errorf("a failed restore left %v", got)
	}
	// An empty database is no backup.
	_, err = c.run(ctx, script, "backup", "empty.dump")
	if err == nil || !strings.Contains(err.Error(), "not a complete archive of a CardOut database") {
		t.Errorf("a dump of an empty database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.dir, "empty.dump")); err == nil {
		t.Error("a dump of an empty database was written")
	}
	half := "head -c $(($(wc -c <'" + dumps[0] + "') * 3 / 4)) '" + dumps[0] + "' | " +
		"deploy/compose.sh dc exec -T postgres pg_restore -U cardout_app --no-owner -d cardout --single-transaction --exit-on-error"
	if _, err := c.run(ctx, "bash", "-c", half); err == nil {
		t.Error("pg_restore passed on a dump cut short")
	}
	if got := query(superDSN(), relationsSQL); len(got) > 0 {
		t.Errorf("a restore cut short left %v", got)
	}
	// Anything of its own makes a database one in use, not its tables alone.
	for _, kind := range [][2]string{
		{"VIEW mine", "AS SELECT 1 AS one"},
		{"FUNCTION mine()", "RETURNS int LANGUAGE sql AS 'SELECT 1'"},
		{"SEQUENCE mine", ""},
		{"SCHEMA mine", ""},
	} {
		psql("CREATE " + kind[0] + " " + kind[1])
		_, err := c.run(ctx, "make", "restore", "FILE="+dumps[0])
		if err == nil || !strings.Contains(err.Error(), "the database is not empty") {
			t.Fatalf("a restore over a database with a %s: %v", kind[0], err)
		}
		psql("DROP " + kind[0]) // fails unless it is still there
	}
	paste(commands[3])
	check("first")
	aside := query(superDSN(), `SELECT datname::text FROM pg_database WHERE datname LIKE 'cardout_aside_%'`)
	if len(aside) != 1 {
		t.Fatalf("want one database set aside, got %v", aside)
	}
	if got := query(dsn("cardout", superPass, aside[0]), reposSQL); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("the database set aside holds %v", got)
	}

	// A failed down migration prints the same for the dump make up took. Only the image is faked.
	file("third")
	if err := os.MkdirAll(filepath.Join(c.dir, "cardout-data", "snapshots"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(c.dir, "cardout-data", "deploy"), 0o700); err != nil {
		t.Fatal(err)
	}
	dump, err := os.ReadFile(dumps[0])
	if err != nil {
		t.Fatal(err)
	}
	c.write(t, "cardout-data/snapshots/cardout-20260101T000000Z-schema5.dump", string(dump))
	c.write(t, "cardout-data/deploy/rollback", "current_image=cardout:bbb2222\ncurrent_schema=6\nprevious_image=cardout:abc1234\nprevious_schema=5\n")
	faked := with(`case "$*" in
"image inspect "*) exit 0 ;;
*" migrate version") echo 6 ;;
*" migrate down-to 5") exit 1 ;;
*) exec "` + docker + `" "$@" ;;
esac
`)
	_, err = faked.run(ctx, "make", "rollback", "CONFIRM=cardout:abc1234")
	if err == nil || !strings.Contains(err.Error(), "migrate down-to 5 failed") {
		t.Fatalf("a failed down migration: %v", err)
	}
	paste(printed(err, 5)[:4]...)
	check("first")

	// On a server without the role make restore prints the commands that create it.
	psql("ALTER ROLE cardout_app RENAME TO gone")
	_, err = c.run(ctx, "make", "restore", "FILE="+dumps[0])
	if err == nil || !strings.Contains(err.Error(), `no login role "cardout_app"`) {
		t.Fatalf("a restore without the role: %v", err)
	}
	paste(printed(err, 2)...)
	if got := query(appDSN(), "SELECT current_user::text WHERE NOT (SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user)"); len(got) != 1 {
		t.Errorf("the printed commands made %v", got)
	}
}
