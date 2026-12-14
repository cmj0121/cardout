package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// capsTarget is a target whose service-mode cardout is the fake board in mode.
func capsTarget(t *testing.T, mode, db string) *target {
	t.Helper()
	srv := httptest.NewServer(newFakeBoard(mode))
	t.Cleanup(srv.Close)
	c := &client{base: srv.URL, hc: srv.Client()}
	return &target{svc: c, owner: c.bearer("owner"), db: db}
}

func TestRunCardWaitCapsPasses(t *testing.T) {
	cli := fakeCLI(t, "ok")
	cli.Rounds, cli.Scenario = 1, []string{capsName}
	code, stdout, stderr := runFake(t, cli)
	if code != 0 {
		t.Fatalf("run = %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
	}
	s := readReport(t, cli.Out).Scenarios[0]
	if s.Name != capsName || s.Params["otherWorkspace"] != false || s.Requests != tokenWaiters+workspaceWaiters-tokenWaiters+2 ||
		s.Metrics["token_busy_rejected"] != 1 || s.Metrics["workspace_busy_rejected"] != 1 || len(s.Checks) != 9 {
		t.Fatalf("card_wait_caps = %+v", s)
	}
	if !strings.Contains(stderr, "service-mode cardout (sqlite) ready") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestCardWaitCapsOtherWorkspace(t *testing.T) {
	s, err := runCardWaitCaps(context.Background(), capsTarget(t, "ok", "postgres"), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Failures) != 0 || s.Params["otherWorkspace"] != true || s.Requests != 2*(workspaceWaiters+3) ||
		s.Metrics["other_workspace_refused"] != 0 || s.Metrics["workspace_busy_rejected"] != 2 {
		t.Fatalf("card_wait_caps = %+v", s)
	}
}

func TestCardWaitCapsFailsWithoutTheCaps(t *testing.T) {
	s, err := runCardWaitCaps(context.Background(), capsTarget(t, "nocap", "sqlite"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.Metrics["token_overflow_accepted"] != 1 || s.Metrics["workspace_overflow_accepted"] != 1 {
		t.Fatalf("card_wait_caps = %+v", s)
	}
}

func TestCardWaitCapsSetupErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := runCardWaitCaps(ctx, &target{}, 1); err == nil || !strings.Contains(err.Error(), "service-mode") {
		t.Fatalf("without the service cardout = %v", err)
	}
	if _, err := runCardWaitCaps(ctx, capsTarget(t, "notoken", "sqlite"), 1); err == nil || !strings.Contains(err.Error(), "no value") {
		t.Fatalf("a token without its value = %v", err)
	}
	tg := capsTarget(t, "ok", "sqlite")
	tg.svc.base += "/nowhere"
	if _, err := runCardWaitCaps(ctx, tg, 1); err == nil || !strings.Contains(err.Error(), "want a redirect") {
		t.Fatalf("no sign-in page = %v", err)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	closed := &client{base: srv.URL, hc: http.DefaultClient}
	if _, err := closed.signIn(ctx, "x"); err == nil {
		t.Fatal("signIn on a closed server = nil error")
	}
}

func TestSignInRefusals(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"elsewhere": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/#/board", http.StatusFound) },
		"error": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/auth/github/login" {
				http.Redirect(w, r, "http://gh/login/oauth/authorize?state=s", http.StatusFound)
				return
			}
			http.Redirect(w, r, "/#/signin?error=state", http.StatusFound)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			if _, err := (&client{base: srv.URL, hc: srv.Client()}).signIn(context.Background(), "x"); err == nil {
				t.Fatal("signIn = nil error")
			}
		})
	}
}

func TestMemberCalls(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path+" "+r.Header.Get("Origin"))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	m := &member{login: "x", c: (&client{base: srv.URL, hc: srv.Client()}).with(http.Header{"Origin": {srv.URL}}, nil)}
	ctx := context.Background()
	if err := m.createWorkspace(ctx, "ws"); err != nil {
		t.Fatal(err)
	}
	if err := m.addMember(ctx, "ws", "y", ""); err != nil {
		t.Fatal(err)
	}
	want := "POST /api/v1/workspaces " + srv.URL + "|POST /api/v1/w/ws/members " + srv.URL
	if got := strings.Join(paths, "|"); got != want {
		t.Fatalf("paths = %s, want %s", got, want)
	}
}

func TestServiceSetup(t *testing.T) {
	env, bearer := serviceSetup("http://gh")
	joined := strings.Join(env, " ")
	if len(bearer) != 64 || !strings.Contains(joined, "CARDOUT_GITHUB_URL=http://gh") ||
		!strings.Contains(joined, "CARDOUT_OWNER="+emailOf(stressOwner)) || !strings.Contains(joined, "CARDOUT_TOKEN="+bearer) ||
		!strings.Contains(joined, "CARDOUT_WORKSPACES_PER_USER=64") {
		t.Fatalf("serviceSetup = %v, %q", env, bearer)
	}
}
