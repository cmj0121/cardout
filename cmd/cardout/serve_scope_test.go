package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestGitHubScopeEnv(t *testing.T) {
	for _, tc := range []struct {
		value, want, err string
	}{
		{"", "repo", ""},
		{"repo", "repo", ""},
		{"public_repo", "public_repo", ""},
		{"read:user", "", githubScopeEnv + " must be repo or public_repo"},
		{"repo public_repo", "", githubScopeEnv + " must be repo or public_repo"},
		{"Repo", "", githubScopeEnv + " must be repo or public_repo"},
	} {
		t.Setenv(githubScopeEnv, tc.value)
		got, err := githubScope()
		if got != tc.want || (tc.err == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q: githubScope() = %q, %v; want %q, %q", tc.value, got, err, tc.want, tc.err)
		}
	}
}

// TestServeGitHubScope: serve starts with the setting at repo, public_repo or unset, with
// sign-in on or off, and says the scope sign-in asks for; a value it does not know stops it,
// naming the setting.
func TestServeGitHubScope(t *testing.T) {
	c := ServeCmd{Listen: "127.0.0.1:18080"}
	for _, id := range []string{"", "client-id"} {
		for value, want := range map[string]string{"repo": "repo", "public_repo": "public_repo", "": "repo"} {
			serviceEnv(t, testToken, "", id, "")
			t.Setenv(githubScopeEnv, value)
			var logs bytes.Buffer
			if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
				t.Fatalf("sign-in %q, %q: run = %v, want context.Canceled", id, value, err)
			}
			if said := strings.Contains(logs.String(), `"scope":"`+want+`"`); said != (id != "") {
				t.Errorf("sign-in %q, %q: scope %q logged = %v; logs: %s", id, value, want, said, logs.String())
			}
		}
		serviceEnv(t, testToken, "", id, "")
		t.Setenv(githubScopeEnv, "admin:org")
		err := startAborted(t, c, zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), githubScopeEnv) {
			t.Fatalf("sign-in %q: run = %v, want an error naming %s", id, err, githubScopeEnv)
		}
	}
}
