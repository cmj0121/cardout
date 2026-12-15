// The sign-in settings of serve: GitHub sign-in's callback and the service mode's credentials.

package main

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/ui/auth"
)

// GitHub sign-in settings; like the secret they are environment-only.
const (
	githubClientIDEnv     = "CARDOUT_GITHUB_CLIENT_ID"
	githubClientSecretEnv = "CARDOUT_GITHUB_CLIENT_SECRET"
	githubCallbackEnv     = "CARDOUT_GITHUB_CALLBACK_URL"
	callbackPath          = "/auth/github/callback"
)

// authConfig reads the GitHub sign-in settings and removes the client secret from the
// environment; nil when sign-in is not configured. With servicePublic, the service mode's
// origin, the callback is on that host; without it the callback must be a loopback host on
// listen's port, and a non-loopback listen (a container's 0.0.0.0) leaves sign-in off with a warning.
func authConfig(logger zerolog.Logger, listen string, hasSecret bool, servicePublic string) (*auth.Config, error) {
	id, sec := os.Getenv(githubClientIDEnv), os.Getenv(githubClientSecretEnv)
	if err := os.Unsetenv(githubClientSecretEnv); err != nil {
		return nil, err
	}
	switch {
	case id == "" && sec == "":
		return nil, nil
	case id == "" || sec == "":
		return nil, errors.New(githubClientIDEnv + " and " + githubClientSecretEnv + " must be set together")
	case !hasSecret:
		return nil, errors.New("GitHub sign-in needs " + secretEnv)
	}
	if servicePublic != "" {
		return serviceCallback(id, sec, servicePublic)
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("invalid listen address %q: %w", listen, err)
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		logger.Warn().Str("listen", listen).
			Msg("GitHub sign-in skipped: " + githubClientIDEnv + " is set but --listen is not loopback; sign-in outside service mode is local-only")
		return nil, nil
	}
	if port == "0" {
		return nil, errors.New("GitHub sign-in needs a fixed --listen port")
	}
	callback := os.Getenv(githubCallbackEnv)
	if callback == "" {
		cbHost := "127.0.0.1"
		if ip != nil {
			cbHost = ip.String()
		}
		hostPort := net.JoinHostPort(cbHost, port)
		if port == "80" {
			hostPort = strings.TrimSuffix(hostPort, ":80")
		}
		return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: "http://" + hostPort + callbackPath}, nil
	}
	u, err := url.Parse(callback)
	if err != nil || u.Scheme != "http" || u.Path != callbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%s must be an http:// URL with path %s (cardout serves no TLS)", githubCallbackEnv, callbackPath)
	}
	cbPort := u.Port()
	if cbPort == "" {
		cbPort = "80"
	}
	h := strings.ToLower(u.Hostname())
	loopback := h == "localhost" || h == "127.0.0.1" || h == "::1" || (ip != nil && net.ParseIP(h).Equal(ip))
	if !loopback || cbPort != port {
		return nil, fmt.Errorf("%s must be on a loopback host at the --listen port %s (sign-in is local-only)", githubCallbackEnv, port)
	}
	return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: callback}, nil
}

// serviceCallback is the service-mode AuthConfig: the callback defaults to the public origin's,
// and an override must be on the public host, over https (http only on a loopback host).
func serviceCallback(id, sec, public string) (*auth.Config, error) {
	callback := os.Getenv(githubCallbackEnv)
	if callback == "" {
		return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: public + callbackPath}, nil
	}
	u, err := url.Parse(callback)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Path != callbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%s must be an http(s):// URL with path %s", githubCallbackEnv, callbackPath)
	}
	pu, err := url.Parse(public)
	if err != nil {
		return nil, err
	}
	if hostPort(u) != hostPort(pu) {
		return nil, fmt.Errorf("%s must be on the public host %s", githubCallbackEnv, pu.Host)
	}
	if !plainOK(callback) {
		return nil, fmt.Errorf("%s must be https:// (http:// only on a loopback host such as localhost)", githubCallbackEnv)
	}
	return &auth.Config{ClientID: id, ClientSecret: sec, CallbackURL: callback}, nil
}

// plainOK reports whether raw is https, or http on a loopback host (localhost, 127.0.0.1, [::1]).
func plainOK(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	h := strings.ToLower(u.Hostname())
	ip := net.ParseIP(h)
	return u.Scheme == "http" && (h == "localhost" || ip != nil && ip.IsLoopback())
}

// hostPort is u's lower-cased host with the scheme's default port filled in.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// Service-mode credentials; like the secret they are environment-only.
const (
	tokenEnv    = "CARDOUT_TOKEN"
	ownerEnv    = "CARDOUT_OWNER"
	minTokenLen = 32
	// trustedProxyEnv stands in for --trusted-proxy in service mode, so compose can pass it
	// without breaking standalone runs that leave it set.
	trustedProxyEnv = "CARDOUT_TRUSTED_PROXY"
)

// serviceConfig reads the service-mode credentials and removes the token from the environment;
// nil outside service mode. signIn tells whether GitHub sign-in is on, which needs the owner.
func serviceConfig(service bool, proxies []string, signIn bool) (*auth.ServiceConfig, error) {
	token, owner := os.Getenv(tokenEnv), os.Getenv(ownerEnv)
	if err := os.Unsetenv(tokenEnv); err != nil {
		return nil, err
	}
	if !service {
		return nil, nil
	}
	switch {
	case token == "" && !signIn:
		return nil, errors.New("--mode service needs GitHub sign-in (clients then sign in with OAuth) or " + tokenEnv + " (e.g. openssl rand -hex 32)")
	case token != "" && len(token) < minTokenLen:
		return nil, fmt.Errorf("%s must be at least %d bytes (e.g. openssl rand -hex 32)", tokenEnv, minTokenLen)
	case signIn && owner == "":
		return nil, errors.New("GitHub sign-in in service mode needs " + ownerEnv + " (the owner's email, verified on their GitHub account)")
	case signIn && !isEmail(owner):
		return nil, fmt.Errorf("%s must be the owner's email address (verified on their GitHub account), not a GitHub login", ownerEnv)
	}
	cfg := &auth.ServiceConfig{Token: token, Owner: owner}
	for _, p := range proxies {
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			return nil, fmt.Errorf("--trusted-proxy %q is not a CIDR (e.g. 10.0.0.0/8)", p)
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, prefix.Masked())
	}
	return cfg, nil
}

// requireSessionEnv, set to 1, makes standalone mode with GitHub sign-in take an /api/v1 request
// only with a board session: a local process without one no longer reads or writes as local.
const requireSessionEnv = "CARDOUT_REQUIRE_SESSION"

// requireSession reads requireSessionEnv: 1 or 0 (unset is 0). It needs GitHub sign-in, and
// service mode, which always needs a credential, ignores it.
func requireSession(service, signIn bool) (bool, error) {
	switch v := os.Getenv(requireSessionEnv); v {
	case "", "0":
		return false, nil
	case "1":
		if !signIn {
			return false, errors.New(requireSessionEnv + "=1 needs GitHub sign-in (" + githubClientIDEnv + " and " + githubClientSecretEnv + ")")
		}
		return !service, nil
	default:
		return false, fmt.Errorf("%s must be 1 or 0, got %q", requireSessionEnv, v)
	}
}

// isEmail reports whether s is a bare email address (local@domain, no display name).
func isEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}
