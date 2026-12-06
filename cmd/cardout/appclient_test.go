package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
)

// fakeAppAPI is a fake GitHub API whose GET /app answers status with the App's clientID.
func fakeAppAPI(t *testing.T, status int, clientID string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"slug":"cardout-test","client_id":"`+clientID+`"}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckAppClientID(t *testing.T) {
	key, err := gitsrc.ParseAppKey([]byte(testAppPEM(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		status     int
		appClient  string
		verified   bool
		errWant    []string
		logWant    string
		logRefused string
	}{
		{name: "match", status: http.StatusOK, appClient: "Iv23liAPPCLIENT", verified: true,
			logWant: `"level":"info","app_id":42,"message":"GitHub sign-in uses the GitHub App's client ID"`},
		{name: "mismatch", status: http.StatusOK, appClient: "Iv23liOTHERAPP",
			errWant: []string{githubClientIDEnv + "=Iv23liAP…", "Iv23liOT…", appClientIDDoc}},
		{name: "GitHub down", status: http.StatusBadGateway, appClient: "Iv23liAPPCLIENT",
			logWant: `"level":"warn"`, logRefused: `"level":"error"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeAppAPI(t, tc.status, tc.appClient)
			var logs bytes.Buffer
			logger := zerolog.New(&logs)
			app := gitsrc.NewApp(srv.Client(), srv.URL, 42, key, logger)
			verified, err := checkAppClientID(app, 42, "Iv23liAPPCLIENT", logger)
			if verified != tc.verified {
				t.Fatalf("verified = %v", verified)
			}
			if (err != nil) != (tc.errWant != nil) {
				t.Fatalf("err = %v", err)
			}
			for _, w := range tc.errWant {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want %q", err, w)
				}
			}
			if !strings.Contains(logs.String(), tc.logWant) || (tc.logRefused != "" && strings.Contains(logs.String(), tc.logRefused)) {
				t.Fatalf("logs = %s", logs.String())
			}
			if strings.Count(logs.String(), `"level":"warn"`) > 1 {
				t.Fatalf("more than one warning: %s", logs.String())
			}
		})
	}
}

// TestServeRefusesAnotherClientID: serve stops before it starts when GitHub sign-in uses a
// client ID other than the GitHub App's.
func TestServeRefusesAnotherClientID(t *testing.T) {
	srv := fakeAppAPI(t, http.StatusOK, "Iv23liAPPCLIENT")
	serviceEnv(t, "", "", "Ov23liOAUTHAPP", "")
	setAppEnv(t, "42", testAppPEM(t), "whsec_xyz")
	t.Setenv(githubAPIEnv, srv.URL)
	err := startAborted(t, ServeCmd{Listen: "127.0.0.1:18080"}, zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "Ov23liOA…") || !strings.Contains(err.Error(), "Iv23liAP…") ||
		!strings.Contains(err.Error(), appClientIDDoc) {
		t.Fatalf("run = %v", err)
	}
}
