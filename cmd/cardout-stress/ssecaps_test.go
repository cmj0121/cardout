package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// smallCaps shrinks the event-stream caps, kept in cardout's proportions, for an in-process fake
// board: a member fills two repos, a workspace two members, the server two workspaces more.
func smallCaps(t *testing.T) {
	t.Helper()
	r, m, w, s, settle := repoStreams, memberStreams, workspaceStreams, serverStreams, settleTimeout
	repoStreams, memberStreams, workspaceStreams, serverStreams, settleTimeout = 2, 4, 8, 16, 200*time.Millisecond
	t.Cleanup(func() {
		repoStreams, memberStreams, workspaceStreams, serverStreams, settleTimeout = r, m, w, s, settle
	})
}

func TestRunSSECapsPasses(t *testing.T) {
	cli := fakeCLI(t, "ok")
	cli.Rounds, cli.Scenario = 1, []string{sseCapsName}
	code, stdout, stderr := runFake(t, cli)
	if code != 0 {
		t.Fatalf("run = %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
	}
	s := readReport(t, cli.Out).Scenarios[0]
	if s.Name != sseCapsName || s.Params["serverCap"] != false || s.Requests != workspaceStreams+1 ||
		s.Metrics["workspace_refused"] != 1 || s.Metrics["server_refused"] != 0 || len(s.Checks) != 9 {
		t.Fatalf("sse_caps = %+v", s)
	}
}

func TestSSECapsServerCap(t *testing.T) {
	smallCaps(t)
	s, err := runSSECaps(context.Background(), capsTarget(t, "ok", "postgres"), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Failures) != 0 || s.Errors != 0 || s.Params["workspaces"] != 4 || s.Requests != 2*(serverStreams+2) ||
		s.Metrics["workspace_refused"] != 2 || s.Metrics["server_refused"] != 2 || s.Metrics["reopen_refused"] != 0 {
		t.Fatalf("sse_caps = %+v", s)
	}
}

func TestSSECapsFailsWithoutTheCaps(t *testing.T) {
	smallCaps(t)
	s, err := runSSECaps(context.Background(), capsTarget(t, "nocap", "postgres"), 1)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(s.Failures, "\n")
	if s.Metrics["workspace_overflow_accepted"] != 1 || s.Metrics["server_overflow_accepted"] != 1 ||
		!strings.Contains(all, "stream 9 was accepted") || !strings.Contains(all, "stream 17 was accepted") ||
		!strings.Contains(all, "a closed stream was not given back") {
		t.Fatalf("sse_caps = %+v", s)
	}
}

func TestSSECapsSetupErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := runSSECaps(ctx, &target{}, 1); err == nil || !strings.Contains(err.Error(), "service-mode") {
		t.Fatalf("without the service cardout = %v", err)
	}
	old := workspacesPerUser
	workspacesPerUser = 1
	t.Cleanup(func() { workspacesPerUser = old })
	if _, err := runSSECaps(ctx, capsTarget(t, "ok", "postgres"), 1); err == nil || !strings.Contains(err.Error(), "one login may own") {
		t.Fatalf("too few workspaces per login = %v", err)
	}
	tg := capsTarget(t, "ok", "sqlite")
	tg.svc.base += "/nowhere"
	if _, err := runSSECaps(ctx, tg, 1); err == nil || !strings.Contains(err.Error(), "want a redirect") {
		t.Fatalf("no sign-in page = %v", err)
	}
}
