package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestRepoReviewEnv(t *testing.T) {
	for _, tc := range []struct {
		value        string
		service      bool
		want, warned bool
		err          string
	}{
		{"", true, true, false, ""},
		{"0", true, false, false, ""},
		{"1", true, true, false, ""},
		{"", false, false, false, ""},
		{"0", false, false, false, ""},
		{"1", false, false, true, ""},
		{"true", true, false, false, "must be 1 or 0"},
		{"2", false, false, false, "must be 1 or 0"},
	} {
		t.Setenv(adminsEnv, "octocat")
		t.Setenv(repoReviewEnv, tc.value)
		var logs bytes.Buffer
		got, err := repoReview(zerolog.New(&logs), tc.service)
		if got != tc.want || (tc.err == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q service=%v: repoReview() = %v, %v; want %v, %q", tc.value, tc.service, got, err, tc.want, tc.err)
		}
		if strings.Contains(logs.String(), "repository review is off") != tc.warned {
			t.Errorf("%q service=%v: log = %s", tc.value, tc.service, logs.String())
		}
	}
}

// TestServeRepoReview: serve says at start that the review is on, and a value it does not know stops it.
func TestServeRepoReview(t *testing.T) {
	serviceEnv(t, testToken, "", "", "")
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	for value, on := range map[string]bool{"1": true, "0": false, "": true} {
		t.Setenv(tokenEnv, testToken)
		t.Setenv(repoReviewEnv, value)
		var logs bytes.Buffer
		if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: run = %v, want context.Canceled", value, err)
		}
		if strings.Contains(logs.String(), "repository review on") != on {
			t.Errorf("%s: log = %s", value, logs.String())
		}
	}
	t.Setenv(tokenEnv, testToken)
	t.Setenv(repoReviewEnv, "yes")
	if err := startAborted(t, c, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), repoReviewEnv) {
		t.Errorf("yes: run = %v", err)
	}
}

// TestServeRepoReviewNeedsSignIn: serve warns that nobody can approve while GitHub sign-in is off.
func TestServeRepoReviewNeedsSignIn(t *testing.T) {
	for _, tc := range []struct {
		clientID, review string
		warned           bool
	}{{"", "1", true}, {"", "0", false}, {"id", "1", false}} {
		serviceEnv(t, testToken, "alice@example.com", tc.clientID, "")
		t.Setenv(repoReviewEnv, tc.review)
		var logs bytes.Buffer
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service", TrustedProxy: []string{"10.0.0.0/8"}}
		if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("%+v: run = %v, want context.Canceled", tc, err)
		}
		if got := strings.Contains(logs.String(), "no CardOut admin can sign in to approve"); got != tc.warned {
			t.Errorf("%+v: log = %s", tc, logs.String())
		}
	}
}

// noAdminReview is what serve refuses to start with when the review has nobody to approve.
const noAdminReview = "repository review is on but CARDOUT_ADMINS is empty: no one could approve a repository; set CARDOUT_ADMINS=<login> or CARDOUT_REPO_REVIEW=0"

// TestRepoReviewNeedsAdmin: in service mode the review, asked for or by default, is refused while
// CARDOUT_ADMINS names nobody; turned off, or outside service mode, it needs none.
func TestRepoReviewNeedsAdmin(t *testing.T) {
	for _, tc := range []struct {
		value, admins string
		service       bool
		refused       bool
	}{
		{"", "", true, true},
		{"1", "", true, true},
		{"1", " , ", true, true},
		{"0", "", true, false},
		{"", "octocat", true, false},
		{"", "", false, false},
		{"1", "", false, false},
	} {
		t.Setenv(repoReviewEnv, tc.value)
		t.Setenv(adminsEnv, tc.admins)
		_, err := repoReview(zerolog.Nop(), tc.service)
		if tc.refused != (err != nil) || err != nil && err.Error() != noAdminReview {
			t.Errorf("%+v: repoReview() = %v", tc, err)
		}
	}
}

// TestServeClosedDefaults: service mode with neither setting given starts closed, with no
// workspace to create and each new repository reviewed, and says so at start; =3 and =0 open it
// again, standalone keeps its own defaults, and the review without an admin stops the start.
func TestServeClosedDefaults(t *testing.T) {
	svc := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	for _, tc := range []struct {
		name              string
		cmd               ServeCmd
		workspaces, value string
		want              string
	}{
		{"service, unset", svc, "", "", `"workspaces_per_user":0,"repo_review":true`},
		{"service, opened", svc, "3", "0", `"workspaces_per_user":3,"repo_review":false`},
		{"standalone, unset", ServeCmd{Listen: "127.0.0.1:0", Mode: "standalone"}, "", "", `"workspaces_per_user":3,"repo_review":false`},
	} {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(workspacesEnv, tc.workspaces)
		t.Setenv(repoReviewEnv, tc.value)
		var logs bytes.Buffer
		if err := startAborted(t, tc.cmd, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: run = %v, want context.Canceled", tc.name, err)
		}
		if !strings.Contains(logs.String(), tc.want) || !strings.Contains(logs.String(), `"admins":["octocat"]`) {
			t.Errorf("%s: log = %s, want %s", tc.name, logs.String(), tc.want)
		}
	}
	serviceEnv(t, testToken, "", "", "")
	t.Setenv(adminsEnv, "")
	if err := startAborted(t, svc, zerolog.Nop()); err == nil || err.Error() != noAdminReview {
		t.Errorf("no admin: run = %v, want %q", err, noAdminReview)
	}
	t.Setenv(tokenEnv, testToken)
	t.Setenv(repoReviewEnv, "0")
	if err := startAborted(t, svc, zerolog.Nop()); !errors.Is(err, context.Canceled) {
		t.Errorf("no admin, review off: run = %v, want context.Canceled", err)
	}
}
