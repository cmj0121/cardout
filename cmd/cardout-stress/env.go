package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// fakeSHA is the head every fake repository reports.
const fakeSHA = "0123456789abcdef0123456789abcdef01234567"

// fakeHub answers the GitHub REST API calls cardout makes, through CARDOUT_GITHUB_API_URL, so
// it can register github.com URLs and take the GitHub App's webhooks without touching GitHub:
// every repository exists on main, has no .cardout.yaml and no commits carrying a card trailer;
// installation stressInstallation covers the webhook repository, and each of its pull requests
// changes one README.md. Through CARDOUT_GITHUB_URL it also signs in any login (see signin.go).
// It counts the calls it answers.
type fakeHub struct {
	mu       sync.Mutex
	calls    map[string]int // "owner/name" or "app" -> calls
	statuses int            // commit statuses set
}

func fakeGitHub() *fakeHub { return &fakeHub{calls: map[string]int{}} }

// counts returns the calls about owner/name together with the App's own (tokens and the
// installation's repositories), and the commit statuses set so far.
func (h *fakeHub) counts(fullName string) (calls, statuses int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls[fullName] + h.calls["app"], h.statuses
}

func (h *fakeHub) count(key string, status bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls[key]++
	if status {
		h.statuses++
	}
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodPost && len(parts) == 4 && parts[0] == "app" && parts[1] == "installations" &&
		parts[2] == strconv.Itoa(stressInstallation) && parts[3] == "access_tokens":
		h.count("app", false)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"token":"ghs_cardout_stress","expires_at":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		return
	case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
		h.count("app", false)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"repositories":[{"full_name":%q}]}`, webhookOwner+"/"+webhookRepo)
		return
	case signInPath(r):
		h.count("signin", false)
		serveSignIn(w, r)
		return
	case len(parts) < 3 || parts[0] != "repos":
		http.NotFound(w, r)
		return
	}
	statusPost := r.Method == http.MethodPost && len(parts) == 5 && parts[3] == "statuses"
	h.count(parts[1]+"/"+parts[2], statusPost)
	if statusPost {
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{}`)
		return
	}
	if r.Method != http.MethodGet {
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
		fmt.Fprint(w, fakeSHA)
	case len(parts) == 5 && parts[3] == "pulls":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"changed_files":1,"head":{"sha":%q}}`, fakeSHA)
	case len(parts) == 6 && parts[3] == "pulls" && parts[5] == "files":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"filename":"README.md"}]`)
	default:
		http.NotFound(w, r)
	}
}

// createDatabase creates a database named cardout_stress_<random> on the server admin (a
// postgres:// URL) reaches and returns its URL and a func that drops it.
func createDatabase(ctx context.Context, admin string) (dsn string, drop func() error, err error) {
	u, err := url.Parse(admin)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", nil, fmt.Errorf("the PostgreSQL DSN must be a postgres:// URL")
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := "cardout_stress_" + hex.EncodeToString(b)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		return "", nil, fmt.Errorf("create database %s: %w", name, err)
	}
	u.Path = "/" + name
	return u.String(), func() error {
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
	}, nil
}
