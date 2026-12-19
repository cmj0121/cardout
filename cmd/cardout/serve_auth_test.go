package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/rs/zerolog"
)

func setAuthEnv(t *testing.T, id, secret, callback string) {
	t.Helper()
	t.Setenv(githubClientIDEnv, id)
	t.Setenv(githubClientSecretEnv, secret)
	t.Setenv(githubCallbackEnv, callback)
}

func TestAuthConfigDisabled(t *testing.T) {
	setAuthEnv(t, "", "", "")
	if cfg, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", false, ""); cfg != nil || err != nil {
		t.Fatalf("authConfig() = %+v, %v", cfg, err)
	}
}

func TestAuthConfigDefaultCallback(t *testing.T) {
	for listen, want := range map[string]string{
		"127.0.0.1:8080": "http://127.0.0.1:8080/auth/github/callback",
		"localhost:9000": "http://127.0.0.1:9000/auth/github/callback",
		"[::1]:8080":     "http://[::1]:8080/auth/github/callback",
		"127.0.0.1:80":   "http://127.0.0.1/auth/github/callback",
	} {
		setAuthEnv(t, "id", "client-secret-xyz", "")
		cfg, err := authConfig(zerolog.Nop(), listen, true, "")
		if err != nil || cfg.ClientID != "id" || cfg.ClientSecret != "client-secret-xyz" || cfg.CallbackURL != want {
			t.Errorf("authConfig(%q) = %+v, %v; want callback %s", listen, cfg, err, want)
		}
		if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
			t.Fatal(githubClientSecretEnv + " is still set")
		}
	}
}

func TestAuthConfigCallbackURL(t *testing.T) {
	for _, cb := range []string{"http://localhost:8080/auth/github/callback", "http://[::1]:8080/auth/github/callback"} {
		setAuthEnv(t, "id", "s", cb)
		if cfg, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", true, ""); err != nil || cfg.CallbackURL != cb {
			t.Errorf("callback %s: %+v, %v", cb, cfg, err)
		}
	}
}

func TestAuthConfigErrors(t *testing.T) {
	for _, tc := range []struct{ id, secret, callback, listen, want string }{
		{"id", "", "", "127.0.0.1:8080", "must be set together"},
		{"", "client-secret-xyz", "", "127.0.0.1:8080", "must be set together"},
		{"id", "client-secret-xyz", "", "127.0.0.1:0", "fixed --listen port"},
		{"id", "client-secret-xyz", "127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "ftp://127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "http://127.0.0.1:8080/callback", "127.0.0.1:8080", githubCallbackEnv},
		{"id", "client-secret-xyz", "http://127.0.0.1:9090/auth/github/callback", "127.0.0.1:8080", "local-only"},
		{"id", "client-secret-xyz", "http://cards.example.com:8080/auth/github/callback", "127.0.0.1:8080", "local-only"},
		{"id", "client-secret-xyz", "https://127.0.0.1:8080/auth/github/callback", "127.0.0.1:8080", "http://"},
		{"id", "client-secret-xyz", "https://127.0.0.1/auth/github/callback", "127.0.0.1:443", "http://"},
	} {
		setAuthEnv(t, tc.id, tc.secret, tc.callback)
		_, err := authConfig(zerolog.Nop(), tc.listen, true, "")
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "client-secret-xyz") {
			t.Errorf("%+v: err = %v", tc, err)
		}
	}
	setAuthEnv(t, "id", "client-secret-xyz", "")
	if _, err := authConfig(zerolog.Nop(), "127.0.0.1:8080", false, ""); err == nil || err.Error() != "GitHub sign-in needs CARDOUT_SECRET" {
		t.Fatalf("no secret: err = %v", err)
	}
	if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
		t.Fatal(githubClientSecretEnv + " is still set after an error")
	}
}

func TestAuthConfigSkippedOnNonLoopbackListen(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:8080", "[::]:8080", "192.0.2.1:8080"} {
		setAuthEnv(t, "id", "client-secret-xyz", "http://127.0.0.1:8081/auth/github/callback")
		var logs bytes.Buffer
		cfg, err := authConfig(zerolog.New(&logs), listen, true, "")
		if cfg != nil || err != nil {
			t.Fatalf("authConfig(%q) = %+v, %v; want sign-in skipped", listen, cfg, err)
		}
		if s := logs.String(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, "GitHub sign-in skipped") || strings.Contains(s, "client-secret-xyz") {
			t.Fatalf("log = %s", s)
		}
		if _, ok := os.LookupEnv(githubClientSecretEnv); ok {
			t.Fatal(githubClientSecretEnv + " is still set")
		}
	}
}

func TestPublicModeContainerSkipsSignIn(t *testing.T) {
	serviceEnv(t, "", "", "id", "http://127.0.0.1:8081/auth/github/callback")
	var logs bytes.Buffer
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080"}
	if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	if s := logs.String(); !strings.Contains(s, "GitHub sign-in skipped") || strings.Contains(s, "GitHub sign-in enabled") {
		t.Fatalf("log = %s", s)
	}
}

var testToken = strings.Repeat("t", minTokenLen)

// serviceEnv sets the environment run reads, with sign-in on when id is not empty.
func serviceEnv(t *testing.T, token, owner, id, callback string) {
	t.Helper()
	t.Setenv(secretEnv, "")
	if id != "" {
		t.Setenv(secretEnv, strings.Repeat("k", 32))
		setAuthEnv(t, id, "client-secret-xyz", callback)
	} else {
		setAuthEnv(t, "", "", "")
	}
	t.Setenv(tokenEnv, token)
	t.Setenv(ownerEnv, owner)
	t.Setenv(trustedProxyEnv, "")
	// service mode reviews new repositories unless told not to, which takes a CardOut admin
	t.Setenv(adminsEnv, "octocat")
	t.Setenv(repoReviewEnv, "")
	t.Setenv(workspacesEnv, "")
	t.Setenv(dbDriverEnv, "")
	t.Setenv(dbDSNEnv, filepath.Join(t.TempDir(), "cardout.db"))
}

func TestServiceModeValidation(t *testing.T) {
	const pub = "https://cards.example.com"
	for _, tc := range []struct {
		name                       string
		mode, publicURL            string
		proxies                    []string
		token, owner, id, callback string
		want                       string
	}{
		{"neither token nor sign-in", "service", pub, nil, "", "", "", "", tokenEnv},
		{"short token with sign-in", "service", pub, []string{"10.0.0.0/8"}, "short-token", "alice@example.com", "id", "", "at least 32 bytes"},
		{"short token", "service", pub, nil, "short-token", "", "", "", "at least 32 bytes"},
		{"missing public URL", "service", "", nil, testToken, "", "", "", "--public-url"},
		{"sign-in without owner", "service", pub, []string{"10.0.0.0/8"}, testToken, "", "id", "", ownerEnv},
		{"owner is a login", "service", pub, []string{"10.0.0.0/8"}, testToken, "alice", "id", "", "email"},
		{"owner with a display name", "service", pub, []string{"10.0.0.0/8"}, testToken, "Alice <alice@example.com>", "id", "", "email"},
		{"http public URL", "service", "http://cards.example.com", nil, testToken, "", "", "", "https://"},
		{"http public URL on a LAN IP", "service", "http://192.168.1.5:8080", nil, testToken, "", "", "", "https://"},
		{"http callback on the public host", "service", "https://cards.example.com", []string{"10.0.0.0/8"}, testToken, "alice@example.com", "id", "http://cards.example.com:443/auth/github/callback", "https://"},
		{"https sign-in without a trusted proxy", "service", pub, nil, testToken, "alice@example.com", "id", "", "--trusted-proxy"},
		{"bad CIDR", "service", pub, []string{"10.0.0.0/33"}, testToken, "", "", "", "--trusted-proxy"},
		{"bare IP", "service", pub, []string{"10.0.0.1"}, testToken, "", "", "", "not a CIDR"},
		{"callback off the public host", "service", pub, nil, testToken, "alice@example.com", "id", "https://evil.example.com/auth/github/callback", "public host"},
		{"callback on another port", "service", pub, nil, testToken, "alice@example.com", "id", "https://cards.example.com:8443/auth/github/callback", "public host"},
		{"callback bad path", "service", pub, nil, testToken, "alice@example.com", "id", "https://cards.example.com/callback", githubCallbackEnv},
		{"trusted proxy outside service", "standalone", pub, []string{"10.0.0.0/8"}, "", "", "", "", "--mode service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serviceEnv(t, tc.token, tc.owner, tc.id, tc.callback)
			c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: tc.publicURL, Mode: tc.mode, TrustedProxy: tc.proxies}
			err := startAborted(t, c, zerolog.Nop())
			if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if tc.token != "" && strings.Contains(err.Error(), tc.token) {
				t.Fatalf("err %q leaks the token", err)
			}
		})
	}
}

func TestServiceModeStarts(t *testing.T) {
	for _, tc := range []struct{ name, publicURL, owner, id, callback, wantCallback string }{
		{"bearer only", "https://cards.example.com", "", "", "", "none"},
		{"owner without sign-in", "https://cards.example.com", "alice", "", "", "none"},
		{"default callback", "https://cards.example.com", "alice@example.com", "id", "", "https://cards.example.com/auth/github/callback"},
		{"localhost", "http://localhost:8080", "alice@example.com", "id", "", "http://localhost:8080/auth/github/callback"},
		{"loopback IP", "http://127.0.0.1:8080", "alice@example.com", "id", "", "http://127.0.0.1:8080/auth/github/callback"},
		{"IPv6 loopback", "http://[::1]:8080", "alice@example.com", "id", "", "http://[::1]:8080/auth/github/callback"},
		{"override on the public host", "https://cards.example.com", "alice@example.com", "id", "https://Cards.example.com:443/auth/github/callback", "https://Cards.example.com:443/auth/github/callback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serviceEnv(t, testToken, tc.owner, tc.id, tc.callback)
			var logs bytes.Buffer
			c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: tc.publicURL, Mode: "service", TrustedProxy: []string{"10.0.0.0/8", "127.0.0.1/32"}}
			if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
				t.Fatalf("run = %v, want context.Canceled", err)
			}
			s := logs.String()
			if !strings.Contains(s, `"mode":"service","public_url":"`+tc.publicURL+`","callback":"`+tc.wantCallback) ||
				!strings.Contains(s, `"owner":"`+tc.owner+`"`) ||
				!strings.Contains(s, `"trusted_proxies":["10.0.0.0/8","127.0.0.1/32"]`) || strings.Contains(s, testToken) {
				t.Fatalf("log = %s", s)
			}
			if _, ok := os.LookupEnv(tokenEnv); ok {
				t.Fatal(tokenEnv + " is still set")
			}
		})
	}
}

func TestServiceModeStartsWithoutToken(t *testing.T) {
	serviceEnv(t, "", "alice@example.com", "id", "")
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service", TrustedProxy: []string{"10.0.0.0/8"}}
	if err := startAborted(t, c, zerolog.Nop()); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	t.Setenv(ownerEnv, "alice@example.com")
	cfg, err := serviceConfig(true, nil, true)
	if err != nil || cfg.Token != "" {
		t.Fatalf("serviceConfig() without a token = %+v, %v", cfg, err)
	}
}

func TestServiceConfig(t *testing.T) {
	t.Setenv(tokenEnv, testToken)
	t.Setenv(ownerEnv, "alice@example.com")
	cfg, err := serviceConfig(true, []string{"10.1.2.3/8"}, true)
	if err != nil || cfg.Token != testToken || cfg.Owner != "alice@example.com" || len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Fatalf("serviceConfig() = %+v, %v", cfg, err)
	}
	t.Setenv(tokenEnv, testToken)
	if cfg, err := serviceConfig(true, nil, false); err != nil || cfg.Owner != "alice@example.com" {
		t.Fatalf("owner without sign-in: %+v, %v", cfg, err)
	}
	t.Setenv(tokenEnv, testToken)
	if cfg, err := serviceConfig(false, nil, false); cfg != nil || err != nil {
		t.Fatalf("standalone: %+v, %v", cfg, err)
	}
	if _, ok := os.LookupEnv(tokenEnv); ok {
		t.Fatal(tokenEnv + " is still set in standalone mode")
	}
}

func TestModeFlag(t *testing.T) {
	var cli CLI
	p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Parse([]string{"serve", "--mode", "cluster"}); err == nil {
		t.Fatal("serve --mode cluster was accepted")
	}
	if _, err := p.Parse([]string{"serve", "--trusted-proxy", "10.0.0.0/8", "--trusted-proxy", "127.0.0.1/32"}); err != nil ||
		cli.Serve.Mode != "standalone" || len(cli.Serve.TrustedProxy) != 2 {
		t.Fatalf("parse = %+v, %v", cli.Serve, err)
	}
}

func TestTrustedProxyEnv(t *testing.T) {
	t.Run("service reads it", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, " 10.0.0.0/8 ,127.0.0.1/32")
		var logs bytes.Buffer
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service"}
		if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
		if s := logs.String(); !strings.Contains(s, `"trusted_proxies":["10.0.0.0/8","127.0.0.1/32"]`) {
			t.Fatalf("log = %s", s)
		}
	})
	t.Run("flag wins", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, "not-a-cidr")
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service", TrustedProxy: []string{"10.0.0.0/8"}}
		if err := startAborted(t, c, zerolog.Nop()); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
	})
	t.Run("bad entry", func(t *testing.T) {
		serviceEnv(t, testToken, "", "", "")
		t.Setenv(trustedProxyEnv, "10.0.0.0/8,10.0.0.1")
		c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "http://localhost:8080", Mode: "service"}
		if err := startAborted(t, c, zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "not a CIDR") {
			t.Fatalf("err = %v, want not a CIDR", err)
		}
	})
	t.Run("standalone ignores it", func(t *testing.T) {
		serviceEnv(t, "", "", "", "")
		t.Setenv(trustedProxyEnv, "10.0.0.0/8")
		var cli CLI
		p, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Parse([]string{"serve", "--listen", "0.0.0.0:0", "--public-url", "http://localhost:8080"}); err != nil ||
			len(cli.Serve.TrustedProxy) != 0 {
			t.Fatalf("parse = %+v, %v; want no trusted proxies from %s", cli.Serve, err, trustedProxyEnv)
		}
		if err := startAborted(t, cli.Serve, zerolog.Nop()); !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v, want context.Canceled", err)
		}
	})
}

func TestRequireSessionEnv(t *testing.T) {
	for _, tt := range []struct {
		value           string
		service, signIn bool
		want            bool
		err             string
	}{
		{"", false, true, false, ""},
		{"0", false, true, false, ""},
		{"1", false, true, true, ""},
		{"1", true, true, false, ""}, // service mode always needs a credential
		{"1", false, false, false, "needs GitHub sign-in"},
		{"yes", false, true, false, "must be 1 or 0"},
	} {
		t.Setenv(requireSessionEnv, tt.value)
		got, err := requireSession(tt.service, tt.signIn)
		if got != tt.want || (tt.err == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%q service=%v signIn=%v: requireSession() = %v, %v; want %v, %q", tt.value, tt.service, tt.signIn, got, err, tt.want, tt.err)
		}
	}
}
