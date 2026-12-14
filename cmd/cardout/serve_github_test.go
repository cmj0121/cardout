package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/gitsrc"
)

func setAppEnv(t *testing.T, id, key, secret string) {
	t.Helper()
	t.Setenv(githubAppIDEnv, id)
	t.Setenv(githubAppKeyEnv, key)
	t.Setenv(githubWebhookSecretEnv, secret)
}

func testAppPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestGitHubAppConfig(t *testing.T) {
	setAppEnv(t, "", "", "")
	if app, err := githubAppConfig(zerolog.Nop()); app != nil || err != nil {
		t.Fatalf("none set = %+v, %v", app, err)
	}
	key := testAppPEM(t)
	for _, k := range []string{key, strings.ReplaceAll(key, "\n", `\n`)} {
		setAppEnv(t, "42", k, "whsec_xyz")
		app, err := githubAppConfig(zerolog.Nop())
		if err != nil || app.id != 42 || app.key == nil || app.webhookSecret != "whsec_xyz" {
			t.Fatalf("githubAppConfig = %+v, %v", app, err)
		}
		for _, name := range []string{githubAppKeyEnv, githubWebhookSecretEnv} {
			if _, ok := os.LookupEnv(name); ok {
				t.Fatalf("%s is still set", name)
			}
		}
	}
}

func TestGitHubAppConfigErrors(t *testing.T) {
	key := testAppPEM(t)
	for _, tc := range []struct{ id, key, secret, want string }{
		{"42", "", "", "missing CARDOUT_GITHUB_APP_KEY, CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"", key, "", "missing CARDOUT_GITHUB_APP_ID, CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"", "", "whsec_xyz", "missing CARDOUT_GITHUB_APP_ID, CARDOUT_GITHUB_APP_KEY"},
		{"42", key, " ", "missing CARDOUT_GITHUB_WEBHOOK_SECRET"},
		{"abc", key, "whsec_xyz", "not a GitHub App id"},
		{"-1", key, "whsec_xyz", "not a GitHub App id"},
		{"42", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("nope")})), "whsec_xyz", "not a PEM RSA private key"},
	} {
		setAppEnv(t, tc.id, tc.key, tc.secret)
		_, err := githubAppConfig(zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "whsec_xyz") || strings.Contains(err.Error(), "BEGIN") {
			t.Errorf("%s/%q: err = %v, want %q", tc.id, tc.secret, err, tc.want)
		}
	}
}

func TestGitHubAppConfigKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.pem")
	if err := os.WriteFile(path, []byte(testAppPEM(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	setAppEnv(t, "42", "", "whsec_xyz")
	t.Setenv(githubAppKeyFileEnv, " "+path+" ")
	app, err := githubAppConfig(zerolog.Nop())
	if err != nil || app.id != 42 || app.key == nil || app.webhookSecret != "whsec_xyz" {
		t.Fatalf("githubAppConfig = %+v, %v", app, err)
	}
	for _, name := range []string{githubAppKeyEnv, githubAppKeyFileEnv, githubWebhookSecretEnv} {
		if _, ok := os.LookupEnv(name); ok {
			t.Fatalf("%s is still set", name)
		}
	}

	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, file, want string }{
		{testAppPEM(t), path, "not both"},
		{"", filepath.Join(dir, "missing.pem"), "CARDOUT_GITHUB_APP_KEY_FILE: open"},
		{"", bad, "CARDOUT_GITHUB_APP_KEY_FILE: " + bad + " is not a PEM RSA private key"},
		{"", empty, "missing CARDOUT_GITHUB_APP_KEY"},
	} {
		setAppEnv(t, "42", tc.key, "whsec_xyz")
		t.Setenv(githubAppKeyFileEnv, tc.file)
		_, err := githubAppConfig(zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "BEGIN") {
			t.Errorf("%s: err = %v, want %q", tc.file, err, tc.want)
		}
	}
}

func TestGitHubAppConfigKeyFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, []byte(testAppPEM(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode os.FileMode
		warn bool
	}{{0o600, false}, {0o400, false}, {0o640, true}, {0o604, true}} {
		if err := os.Chmod(path, tc.mode); err != nil {
			t.Fatal(err)
		}
		setAppEnv(t, "42", "", "whsec_xyz")
		t.Setenv(githubAppKeyFileEnv, path)
		var logs bytes.Buffer
		if _, err := githubAppConfig(zerolog.New(&logs)); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(logs.String(), "chmod 600"); got != tc.warn {
			t.Errorf("mode %v: warned = %v, want %v (%s)", tc.mode, got, tc.warn, logs.String())
		}
	}
}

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

func TestGitHubAPIBase(t *testing.T) {
	for _, tc := range []struct {
		env, want string
		bad       bool
	}{
		{"", "https://api.github.com", false},
		{" http://127.0.0.1:9000/ ", "http://127.0.0.1:9000", false},
		{"https://ghe.example.com/api/v3/", "https://ghe.example.com/api/v3", false},
		{"ghe.example.com", "", true},
		{"ftp://ghe.example.com", "", true},
		{"https://ghe.example.com/?x=1", "", true},
	} {
		t.Setenv(githubAPIEnv, tc.env)
		got, err := githubAPIBase()
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("%q = %q, %v; want %q, bad %v", tc.env, got, err, tc.want, tc.bad)
		}
		if err != nil && !strings.Contains(err.Error(), githubAPIEnv) {
			t.Errorf("%q: error %v does not name %s", tc.env, err, githubAPIEnv)
		}
	}
}

func TestGitHubOAuthEndpoint(t *testing.T) {
	for _, tc := range []struct {
		env, auth, token string
		bad              bool
	}{
		{"", "", "", false},
		{" https://ghe.example.com/ ", "https://ghe.example.com/login/oauth/authorize", "https://ghe.example.com/login/oauth/access_token", false},
		{"http://127.0.0.1:9000", "http://127.0.0.1:9000/login/oauth/authorize", "http://127.0.0.1:9000/login/oauth/access_token", false},
		{"ghe.example.com", "", "", true},
		{"https://u:p@ghe.example.com", "", "", true},
	} {
		t.Setenv(githubWebEnv, tc.env)
		got, err := githubOAuthEndpoint()
		if (err != nil) != tc.bad || got.AuthURL != tc.auth || got.TokenURL != tc.token {
			t.Errorf("%q = %+v, %v; want %s %s, bad %v", tc.env, got, err, tc.auth, tc.token, tc.bad)
		}
		if err != nil && !strings.Contains(err.Error(), githubWebEnv) {
			t.Errorf("%q: error %v does not name %s", tc.env, err, githubWebEnv)
		}
	}
}
