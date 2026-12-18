package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

const localOwnerWarning = "loopback requests are not the owner: "

func TestLocalOwnerEnv(t *testing.T) {
	const remote = "https://cards.example.com"
	for _, tc := range []struct {
		value, publicURL string
		service          bool
		want             bool
		log              string // a part of the one line logged; empty for none
		err              bool
	}{
		{"", "", false, true, "", false},
		{"", "http://localhost:8080", false, true, "", false},
		{"", "https://board.localhost", false, true, "", false},
		{"", "http://127.0.0.1:8080", false, true, "", false},
		{"", "http://[::1]:8080", false, true, "", false},
		{"", remote, false, false, localOwnerWarning + "the public URL is not loopback; set CARDOUT_LOCAL_OWNER=1 to trust this host's loopback, or run service mode with GitHub sign-in", false},
		{"", "https://localhost.example.com", false, false, localOwnerWarning, false},
		{"", "https://notlocalhost", false, false, localOwnerWarning, false},
		{"", "://", false, false, localOwnerWarning, false},
		{"1", remote, false, true, "", false},
		{"1", "", false, true, "", false},
		{"0", "http://localhost:8080", false, false, localOwnerWarning + "CARDOUT_LOCAL_OWNER is 0; unset it to trust this host's loopback, or run service mode with GitHub sign-in", false},
		{"0", "", false, false, localOwnerWarning + "CARDOUT_LOCAL_OWNER is 0; unset it to trust this host's loopback, or run service mode with GitHub sign-in", false},
		{"0", remote, false, false, localOwnerWarning + "the public URL is not loopback; set CARDOUT_LOCAL_OWNER=1 to trust this host's loopback, or run service mode with GitHub sign-in", false},
		{"yes", remote, false, false, "", true},
		{" 1", "", false, false, "", true},
		{"", remote, true, false, "", false},
		{"1", remote, true, false, "CARDOUT_LOCAL_OWNER is ignored", false},
		{"0", remote, true, false, "CARDOUT_LOCAL_OWNER is ignored", false},
		{"yes", remote, true, false, "", true},
	} {
		t.Setenv(localOwnerEnv, tc.value)
		var logs bytes.Buffer
		got, err := localOwner(zerolog.New(&logs), tc.service, tc.publicURL)
		if got != tc.want || (err != nil) != tc.err || err != nil && !strings.Contains(err.Error(), localOwnerEnv) {
			t.Errorf("%q public %q service=%v: localOwner() = %v, %v; want %v, error %v", tc.value, tc.publicURL, tc.service, got, err, tc.want, tc.err)
		}
		out := logs.String()
		if (tc.log == "") != (out == "") || !strings.Contains(out, tc.log) {
			t.Errorf("%q public %q service=%v: log = %q, want %q", tc.value, tc.publicURL, tc.service, out, tc.log)
		}
		if out != "" && !strings.Contains(out, `"level":"warn"`) {
			t.Errorf("%q public %q service=%v: log = %q, want warn level", tc.value, tc.publicURL, tc.service, out)
		}
	}
}

// TestServeLocalOwner: serve warns at start when a loopback request is not the owner, and a value
// it does not know stops it.
func TestServeLocalOwner(t *testing.T) {
	c := ServeCmd{Listen: "127.0.0.1:0", PublicURL: "https://cards.example.com", Mode: "standalone"}
	for value, warned := range map[string]bool{"": true, "0": true, "1": false} {
		t.Setenv(localOwnerEnv, value)
		var logs bytes.Buffer
		if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("%q: run = %v, want context.Canceled", value, err)
		}
		if strings.Contains(logs.String(), localOwnerWarning) != warned {
			t.Errorf("%q: log = %s", value, logs.String())
		}
	}
	t.Setenv(localOwnerEnv, "yes")
	if err := startAborted(t, c, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), localOwnerEnv) {
		t.Errorf("yes: run = %v", err)
	}
	serviceEnv(t, testToken, "", "", "")
	c = ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	if err := startAborted(t, c, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), localOwnerEnv) {
		t.Errorf("yes, service mode: run = %v", err)
	}
}
