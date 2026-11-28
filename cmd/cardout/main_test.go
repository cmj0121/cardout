package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

func TestServeStartupErrorStopsMergeCheck(t *testing.T) {
	st, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "cardout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), "not-an-address", st, zerolog.Nop()) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("serve with a bad listen address returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after a startup error")
	}
}

// upgradeStore serves ListRepos and MergeDue from fixed data.
type upgradeStore struct {
	store.Store
	repos []store.Repo
	open  map[string][]string
}

func (s upgradeStore) ListRepos(context.Context) ([]store.Repo, error) { return s.repos, nil }
func (s upgradeStore) MergeDue(_ context.Context, hash string) ([]store.Card, []string, error) {
	return nil, s.open[hash], nil
}

func TestUpgradeWarnings(t *testing.T) {
	url := "https://github.com/a/b"
	st := upgradeStore{
		repos: []store.Repo{{Hash: "AAAAAAAA"}, {Hash: "BBBBBBBB"}, {Hash: "CCCCCCCC"}, {Hash: "DDDDDDDD", URL: &url, HasToken: true}},
		open:  map[string][]string{"AAAAAAAA": {"CO-AAAAAAAA-1"}, "BBBBBBBB": {"CO-BBBBBBBB-1"}, "DDDDDDDD": {"CO-DDDDDDDD-1"}},
	}
	var logs bytes.Buffer
	if err := upgradeWarnings(context.Background(), st, zerolog.New(&logs), false); err != nil {
		t.Fatal(err)
	}
	s := logs.String()
	if !strings.Contains(s, `"repos":2,"message":"repositories without a URL`) || !strings.Contains(s, `"repos":1,"message":"CARDOUT_SECRET is not set`) {
		t.Fatalf("log = %s", s)
	}

	logs.Reset()
	st.repos = st.repos[2:]
	if err := upgradeWarnings(context.Background(), st, zerolog.New(&logs), true); err != nil || logs.Len() != 0 {
		t.Fatalf("log = %s, %v", logs.String(), err)
	}
}

func TestSecretIsNotAFlag(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"serve", "--secret", "x"}); err == nil {
		t.Fatal("serve --secret was accepted")
	}
	var help bytes.Buffer
	p.Stdout = &help
	_, _ = p.Parse([]string{"serve", "--help"})
	if strings.Contains(help.String(), "--secret") || !strings.Contains(help.String(), "CARDOUT_SECRET") {
		t.Fatalf("help = %s", help.String())
	}
}
