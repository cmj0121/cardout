package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestGitPrivateEnv(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
		err   string
	}{
		{"", false, ""},
		{"0", false, ""},
		{"1", true, ""},
		{"true", false, gitPrivateEnv + " must be 1 or 0"},
		{"2", false, gitPrivateEnv + " must be 1 or 0"},
	} {
		t.Setenv(gitPrivateEnv, tc.value)
		got, err := gitPrivate()
		if got != tc.want || (tc.err == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q: gitPrivate() = %v, %v; want %v, %q", tc.value, got, err, tc.want, tc.err)
		}
	}
}

// TestServeGitPrivate: serve starts with the setting at 1 or 0 in either mode, and a value it
// does not know stops it, naming the setting.
func TestServeGitPrivate(t *testing.T) {
	serviceEnv(t, testToken, "", "", "")
	for _, c := range []ServeCmd{
		{Listen: "127.0.0.1:0"},
		{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"},
	} {
		for _, value := range []string{"1", "0", ""} {
			t.Setenv(tokenEnv, testToken)
			t.Setenv(gitPrivateEnv, value)
			if err := startAborted(t, c, zerolog.New(&bytes.Buffer{})); !errors.Is(err, context.Canceled) {
				t.Fatalf("mode %q %q: run = %v, want context.Canceled", c.Mode, value, err)
			}
		}
		t.Setenv(tokenEnv, testToken)
		t.Setenv(gitPrivateEnv, "yes")
		err := startAborted(t, c, zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), gitPrivateEnv) {
			t.Fatalf("mode %q: run = %v, want an error naming %s", c.Mode, err, gitPrivateEnv)
		}
	}
}
