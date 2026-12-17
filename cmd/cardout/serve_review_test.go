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
		{"", true, false, false, ""},
		{"0", true, false, false, ""},
		{"1", true, true, false, ""},
		{"", false, false, false, ""},
		{"0", false, false, false, ""},
		{"1", false, false, true, ""},
		{"true", true, false, false, "must be 1 or 0"},
		{"2", false, false, false, "must be 1 or 0"},
	} {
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
	for value, on := range map[string]bool{"1": true, "0": false} {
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
