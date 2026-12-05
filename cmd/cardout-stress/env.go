package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// fakeSHA is the head every fake repository reports.
const fakeSHA = "0123456789abcdef0123456789abcdef01234567"

// fakeGitHub answers the GitHub REST API reads cardout makes of a repository, through
// CARDOUT_GITHUB_API_URL, so it can register github.com URLs without touching GitHub: every
// repository exists on main, has no .cardout.yaml and no commits carrying a card trailer.
func fakeGitHub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			fmt.Fprint(w, fakeSHA)
		default:
			http.NotFound(w, r)
		}
	})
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
