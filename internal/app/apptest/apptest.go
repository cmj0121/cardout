// Package apptest holds the fixtures the app packages and the server share in their tests: a
// SQLite store with known repository hashes, and in-memory fakes of the repository reader, the
// GitHub App, the issue API and the token endpoint. Only tests import it.
package apptest

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// The hashes a store from OpenStoreAt gives its first three repositories.
const (
	RepoA = "3F9A1B2C"
	RepoB = "A7C04E91"
	RepoC = "C0FFEE00"
)

// RepoURL is the repository most fixtures register first, so it is RepoA.
const RepoURL = "https://github.com/cmj/cardout"

// What the fake GitHub knows: the client the sign-in and the App use, a signed-in member's
// token, a repository's own token and the token of installation 7.
const (
	ClientID     = "Iv1.testclient"
	ClientSecret = "client-secret-xyz789"
	AccessToken  = "gho_accesstoken456"
	OwnToken     = "ghp_ownREPOtoken456"
	InstToken    = "ghs_installationSECRET42"
)

// Worker is the agent, and Ada the person, the fixtures act as.
var (
	Worker = core.Actor{Kind: "agent", Name: "claude"}
	Ada    = core.Actor{Kind: "human", Name: "ada"}
)

// KeyA is the key of card id of the repository RepoA.
func KeyA(id int) string { return "CO-" + RepoA + "-" + strconv.Itoa(id) }

// SHA is a commit hash that reads as the number n.
func SHA(n int) string { return fmt.Sprintf("%040x", n) }

// OpenStoreAt opens the SQLite store at path, closed when the test ends; its first three
// repositories get the hashes RepoA, RepoB and RepoC.
func OpenStoreAt(t *testing.T, path string, opts ...sqlstore.Option) store.Store {
	t.Helper()
	st, err := sqlstore.OpenSQLite(context.Background(), path, append([]sqlstore.Option{sqlstore.WithRand(hashes())}, opts...)...)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// hashes makes a store generate RepoA, RepoB and RepoC for its first three repos, then random hashes.
func hashes() io.Reader {
	b, err := hex.DecodeString(RepoA + RepoB + RepoC)
	if err != nil {
		panic(err)
	}
	return io.MultiReader(bytes.NewReader(b), rand.Reader)
}

// OpenStore is OpenStoreAt on a database of the test's own.
func OpenStore(t *testing.T) store.Store {
	t.Helper()
	return OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"))
}

// ExecAt runs SQL on the SQLite database at path, as the store creates no workspace on SQLite.
func ExecAt(t *testing.T, path, q string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// PassedIn files a task in repo, moves it to verifying on base SHA(1) and passes it; it returns
// the card's key.
func PassedIn(t *testing.T, st store.Store, repo string) string {
	t.Helper()
	ctx := context.Background()
	c, err := st.CreateCard(ctx, core.NewCard{Repo: repo, Type: "task", Subject: "task", AC: []string{"done"}}, Worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.QueueCard(ctx, c.Key, "", Worker); err != nil {
		t.Fatal(err)
	}
	c, err = st.PickCard(ctx, c.Key, nil, Worker)
	if err != nil {
		t.Fatal(err)
	}
	by := Worker
	by.Token = c.PickToken
	r, err := store.FindRepo(ctx, st, repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		if _, err := st.SetStatus(store.WithVerifyBase(ctx, r, SHA(1)), c.Key, to, "to "+to, by); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.PassCard(ctx, c.Key, "green", by); err != nil {
		t.Fatal(err)
	}
	return c.Key
}

// Recv returns the value waiting on ch; the test fails when there is none.
func Recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case c := <-ch:
		return c
	default:
		t.Fatal("no change delivered")
		var zero T
		return zero
	}
}

// AssertEmpty fails the test when a value waits on ch.
func AssertEmpty[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case c := <-ch:
		t.Fatalf("unexpected change %+v", c)
	default:
	}
}

// LogBuf is a concurrency-safe zerolog sink.
type LogBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

// Write appends p; zerolog calls it from any goroutine.
func (l *LogBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// String is everything written so far.
func (l *LogBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// WaitLog waits until logs holds want.
func WaitLog(t *testing.T, logs *LogBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("logs never held %q: %s", want, logs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// HookURL is the private repository of an Installed store: only the installation token reads it.
const HookURL = "https://github.com/octo/private"

// Installed is a store, sealing its tokens, that holds the default workspace and acme, to which
// installation 7 of App is linked; Reader serves HookURL only to that installation's token.
type Installed struct {
	Store  store.Store
	Path   string // the SQLite database, for ExecAt
	Acme   int64  // the id of the workspace acme
	Reader *InstallReader
	App    *App
}

// NewInstalled returns an Installed over a database of the test's own.
func NewInstalled(t *testing.T) *Installed {
	t.Helper()
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	st := OpenStoreAt(t, path, sqlstore.WithSecret(box))
	ExecAt(t, path, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	acme, err := st.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkInstallation(ctx, acme, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	return &Installed{Store: st, Path: path, Acme: acme, App: &App{},
		Reader: &InstallReader{Reader: NewReader(), Private: map[string]bool{HookURL: true}}}
}

// Review puts repository hash, in the SQLite database at path, in a review state, whatever state
// it has: a test files and picks its cards while the repository is approved, then closes it.
func Review(t *testing.T, path, hash, state string) {
	t.Helper()
	ExecAt(t, path, "UPDATE repos SET review = ? WHERE hash = ?", state, hash)
}
