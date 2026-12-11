//go:build e2e

// Package e2e runs end-to-end tests against a real cardout serve: TestMain builds the binary,
// starts it on the database CARDOUT_E2E_DB names (sqlite, the default, or postgres on the
// server CARDOUT_TEST_PG_DSN reaches) and stops it after the tests. make e2e runs it once per
// database.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/e2ekit"
)

// DBEnv picks the database cardout runs on: sqlite (the default) or postgres.
const DBEnv = "CARDOUT_E2E_DB"

// The cardout under test, its log, the binary it runs and its database driver, set by
// TestMain.
var (
	server  *e2ekit.Server
	logPath string
	binPath string
	dbName  string
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	driver := os.Getenv(DBEnv)
	if driver == "" {
		driver = "sqlite"
	}
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "cardout-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	keep := true // the log stays for a failed run
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	bin := filepath.Join(dir, "cardout")
	binPath, dbName = bin, driver
	if err := e2ekit.Build(ctx, bin, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	db, drop, err := e2ekit.Prepare(ctx, driver, dir, e2ekit.AdminDSN(), "e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer func() {
		if err := drop(); err != nil {
			fmt.Fprintln(os.Stderr, "e2e:", err)
		}
	}()
	gh := httptest.NewServer(http.HandlerFunc(githubStub))
	defer gh.Close()
	logPath = filepath.Join(dir, "cardout.log")
	env := slices.Concat([]string{"CARDOUT_GITHUB_API_URL=" + gh.URL}, db.Env())
	server, err = e2ekit.Start(ctx, e2ekit.Options{Bin: bin, Dir: dir, Env: env, LogPath: logPath})
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	fmt.Printf("e2e: cardout on %s (%s), log %s\n", server.URL, driver, logPath)
	code := m.Run()
	server.Stop()
	if code != 0 {
		fmt.Fprintf(os.Stderr, "e2e: failed; cardout serve log: %s\n", logPath)
		return code
	}
	keep = false
	return code
}

// githubStub answers what registering a github.com repository reads: the repository with
// main as its default branch, no commits on it and no files.
func githubStub(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method != http.MethodGet || len(parts) < 3 || parts[0] != "repos" {
		http.NotFound(w, r)
		return
	}
	switch {
	case len(parts) == 3:
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"full_name":%q,"default_branch":"main"}`, parts[1]+"/"+parts[2])
	case len(parts) == 4 && parts[3] == "commits":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[]`)
	case len(parts) > 4 && parts[3] == "commits":
		fmt.Fprint(w, strings.Repeat("e", 40))
	default:
		http.NotFound(w, r)
	}
}

// card is the part of a card the tests read.
type card struct {
	Key     string `json:"key"`
	Repo    string `json:"repo"`
	Status  string `json:"status"`
	Subject string `json:"subject"`
}

// api sends body as JSON to the card API path and decodes the answer into out, failing t on
// a non-2xx answer.
func api(t *testing.T, method, path string, body, out any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api/v1"+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode/100 != 2 {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// newRepo registers github.com/e2e/<name>-<random>, a repository of the test's own, and
// returns its hash.
func newRepo(t *testing.T, name string) string {
	t.Helper()
	var repo struct {
		Hash string `json:"hash"`
	}
	url := "https://github.com/e2e/" + name + "-" + rand.Text()[:8]
	api(t, http.MethodPost, "/repos", map[string]string{"url": url}, &repo)
	return repo.Hash
}

// newCard files a task in repo through the card API.
func newCard(t *testing.T, repo, subject string) card {
	t.Helper()
	var c card
	api(t, http.MethodPost, "/repos/"+repo+"/cards", map[string]any{
		"type": "task", "subject": subject, "ac": []string{"done"},
	}, &c)
	return c
}
