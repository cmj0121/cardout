// Package kit runs a real cardout process for end-to-end and stress tests: it builds
// ./cmd/cardout, prepares a database of its own (a SQLite file, or a fresh PostgreSQL database
// it drops afterwards), starts cardout serve on a free loopback port with only the CARDOUT_*
// environment it is given, waits until it is ready and stops it.
package kit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// Package is the import path Build compiles; a full path builds from any directory in the module.
const Package = "github.com/cmj0121/cardout/cmd/cardout"

// PGEnv names the PostgreSQL server a postgres database is created on when AdminDSN is given no
// other variable.
const PGEnv = "CARDOUT_TEST_PG_DSN"

// ReadyTimeout bounds how long cardout may take to answer /readyz.
var ReadyTimeout = 60 * time.Second

// StopTimeout is how long cardout may take to drain and exit after SIGTERM before it is killed.
var StopTimeout = 20 * time.Second

// Build compiles cardout into bin, its compiler output in w.
func Build(ctx context.Context, bin string, w io.Writer) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, Package)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build cardout: %w", err)
	}
	return nil
}

// AdminDSN returns the first of the named environment variables that is set, PGEnv when none
// is named, or "" when none is set.
func AdminDSN(envs ...string) string {
	if len(envs) == 0 {
		envs = []string{PGEnv}
	}
	for _, n := range envs {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// Database is the database cardout runs on: its CARDOUT_DB_DRIVER and CARDOUT_DB_DSN.
type Database struct {
	Driver, DSN string
}

// Env returns the CARDOUT_DB_* variables that point cardout at d.
func (d Database) Env() []string {
	return []string{"CARDOUT_DB_DRIVER=" + d.Driver, "CARDOUT_DB_DSN=" + d.DSN}
}

// Prepare returns a database of its own for one cardout and a func that removes it. driver
// "sqlite" is the file cardout.db in dir; "postgres" is a fresh database
// cardout_<label>_<random> on the server admin (a postgres:// URL) reaches.
func Prepare(ctx context.Context, driver, dir, admin, label string) (Database, func() error, error) {
	switch driver {
	case "sqlite":
		db := Database{Driver: "sqlite", DSN: filepath.Join(dir, "cardout.db")}
		return db, func() error {
			var errs []error
			for _, suffix := range []string{"", "-wal", "-shm"} {
				if err := os.Remove(db.DSN + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			return errors.Join(errs...)
		}, nil
	case "postgres":
		if admin == "" {
			return Database{}, nil, fmt.Errorf("postgres needs a PostgreSQL server, e.g. %s=postgres://postgres@localhost:5432/postgres?sslmode=disable", PGEnv)
		}
		dsn, drop, err := CreatePostgres(ctx, admin, label)
		if err != nil {
			return Database{}, nil, err
		}
		return Database{Driver: "postgres", DSN: dsn}, drop, nil
	default:
		return Database{}, nil, fmt.Errorf("unknown database driver %q: want sqlite or postgres", driver)
	}
}

// RandomHex is n random bytes in hexadecimal.
func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var labelRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// CreatePostgres creates a database named cardout_<label>_<random> on the server admin (a
// postgres:// URL) reaches and returns its URL and a func that drops it, closing any
// connection still open to it.
func CreatePostgres(ctx context.Context, admin, label string) (dsn string, drop func() error, err error) {
	u, err := url.Parse(admin)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", nil, errors.New("the PostgreSQL DSN must be a postgres:// URL")
	}
	if !labelRe.MatchString(label) {
		return "", nil, fmt.Errorf("database label %q: want lowercase letters, digits and _", label)
	}
	name := "cardout_" + label + "_" + RandomHex(4)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		return "", nil, fmt.Errorf("create database %s: %w", name, err)
	}
	u.Path = "/" + name
	return u.String(), func() error { return dropPostgres(admin, name) }, nil
}

// dropPostgres drops database name on the server admin reaches, closing any connection still
// open to it.
func dropPostgres(admin, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return fmt.Errorf("drop database %s: %w", name, err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop database %s: %w", name, err)
	}
	return nil
}

// Options says how Start runs cardout serve.
type Options struct {
	Bin     string   // the cardout binary
	Dir     string   // its working directory; its data directory is Dir/data
	Env     []string // the CARDOUT_* (and other) variables added to the environment
	LogPath string   // where its output goes; kept after Stop
	Service bool     // service mode, its public URL the loopback address it listens on
}

// Server is a running cardout serve.
type Server struct {
	URL  string
	cmd  *exec.Cmd
	done chan error
	log  *os.File
}

// Start runs cardout serve as o says on a free loopback port and waits until it is ready.
// Inherited CARDOUT_* variables are dropped and Dir should hold no .env, so only o.Env
// configures it.
func Start(ctx context.Context, o Options) (*Server, error) {
	addr, err := FreeAddr()
	if err != nil {
		return nil, err
	}
	log, err := os.Create(o.LogPath)
	if err != nil {
		return nil, err
	}
	args := []string{"serve", "--listen", addr, "--data-dir", filepath.Join(o.Dir, "data")}
	if o.Service {
		args = append(args, "--mode", "service", "--public-url", "http://"+addr)
	}
	cmd := exec.Command(o.Bin, args...)
	cmd.Dir = o.Dir
	cmd.Env = append(WithoutCardout(os.Environ()), o.Env...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		log.Close()
		return nil, fmt.Errorf("start cardout: %w", err)
	}
	s := &Server{URL: "http://" + addr, cmd: cmd, done: make(chan error, 1), log: log}
	go func() { s.done <- cmd.Wait() }()
	if err := s.waitReady(ctx); err != nil {
		s.Stop()
		return nil, fmt.Errorf("%w (see %s)", err, o.LogPath)
	}
	return s, nil
}

func (s *Server) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ReadyTimeout)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/readyz", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case err := <-s.done:
			s.done <- err
			return fmt.Errorf("cardout exited before it was ready: %v", err)
		case <-ctx.Done():
			return errors.New("cardout was not ready in time")
		case <-tick.C:
		}
	}
}

// Stop ends cardout gracefully, killing it when it does not exit in StopTimeout.
func (s *Server) Stop() {
	defer s.log.Close()
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(StopTimeout):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

// FreeAddr returns a loopback address with a port free at the time of the call.
func FreeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

// WithoutCardout returns env without its CARDOUT_* variables.
func WithoutCardout(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, "CARDOUT_") {
			out = append(out, kv)
		}
	}
	return out
}
