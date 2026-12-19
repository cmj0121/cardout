package main

import (
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/ops"
)

func TestWorkspacesPerUser(t *testing.T) {
	for _, tc := range []struct {
		env     string
		service bool
		want    int
		bad     bool
	}{
		{"", false, 3, false}, {" 5 ", false, 5, false}, {"0", false, 0, false}, {"-1", false, 0, true}, {"many", false, 0, true},
		{"", true, 0, false}, {"3", true, 3, false}, {"0", true, 0, false}, {"-1", true, 0, true},
	} {
		t.Setenv(workspacesEnv, tc.env)
		got, err := workspacesPerUser(tc.service)
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q service=%v = %d, %v; want %d, bad %v", tc.env, tc.service, got, err, tc.want, tc.bad)
		}
		if err != nil && !strings.Contains(err.Error(), workspacesEnv) {
			t.Errorf("%q: error %v does not name %s", tc.env, err, workspacesEnv)
		}
	}
}

func TestWorkerShare(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		bad  bool
	}{{"", 2, false}, {" 4 ", 4, false}, {"1", 1, false}, {"0", 0, true}, {"-1", 0, true}, {"some", 0, true}} {
		t.Setenv(workerShareEnv, tc.env)
		got, err := workerShare()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %d, %v; want %d, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
	}
}

func TestGraceDays(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want int
		bad  bool
	}{{"", core.DefaultGraceDays, false}, {" 7 ", 7, false}, {"0", 0, false}, {"-1", 0, true}, {"soon", 0, true}} {
		t.Setenv(graceDaysEnv, tc.env)
		got, err := graceDays()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %d, %v; want %d, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
	}
}

func TestRateLimits(t *testing.T) {
	t.Setenv(rateTokenEnv, "")
	t.Setenv(rateWorkspaceEnv, " 0 ")
	t.Setenv(rateIPEnv, "30")
	got, err := rateLimits()
	if err != nil || got != (ops.RateLimits{Token: ops.DefaultRateLimits.Token, Workspace: 0, IP: 30}) {
		t.Fatalf("rateLimits = %+v, %v", got, err)
	}
	for _, v := range []string{"-1", "lots"} {
		t.Setenv(rateTokenEnv, v)
		if _, err := rateLimits(); err == nil || !strings.Contains(err.Error(), rateTokenEnv) {
			t.Errorf("%q = %v, want an error naming %s", v, err, rateTokenEnv)
		}
	}
}
