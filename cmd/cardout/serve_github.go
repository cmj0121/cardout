// The GitHub settings of serve: the GitHub App, its client ID check and the API and web bases.

package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// GitHub App settings; like the secret they are environment-only, and the three go together.
const (
	githubAppIDEnv         = "CARDOUT_GITHUB_APP_ID"
	githubAppKeyEnv        = "CARDOUT_GITHUB_APP_KEY"
	githubAppKeyFileEnv    = "CARDOUT_GITHUB_APP_KEY_FILE"
	githubWebhookSecretEnv = "CARDOUT_GITHUB_WEBHOOK_SECRET"
)

type githubApp struct {
	id            int64
	key           *rsa.PrivateKey
	webhookSecret string
}

// githubAppConfig reads the GitHub App settings and removes the key and the webhook secret
// from the environment; nil when none is set, and an error naming the missing ones when only
// some are. The key is the App's PEM private key; a literal \n in it reads as a newline. It may
// instead come from the file CARDOUT_GITHUB_APP_KEY_FILE names, such as a mounted .pem; the two
// together stop the server, and a file that its group or others may read logs a warning.
func githubAppConfig(logger zerolog.Logger) (*githubApp, error) {
	id, key, secret := os.Getenv(githubAppIDEnv), os.Getenv(githubAppKeyEnv), os.Getenv(githubWebhookSecretEnv)
	keyFile := strings.TrimSpace(os.Getenv(githubAppKeyFileEnv))
	for _, name := range []string{githubAppKeyEnv, githubAppKeyFileEnv, githubWebhookSecretEnv} {
		if err := os.Unsetenv(name); err != nil {
			return nil, err
		}
	}
	if keyFile != "" {
		if strings.TrimSpace(key) != "" {
			return nil, fmt.Errorf("set %s or %s, not both", githubAppKeyEnv, githubAppKeyFileEnv)
		}
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", githubAppKeyFileEnv, err)
		}
		key = string(b)
		if info, err := os.Stat(keyFile); err == nil && info.Mode().Perm()&0o077 != 0 {
			logger.Warn().Str("file", keyFile).Str("mode", info.Mode().Perm().String()).
				Msg(githubAppKeyFileEnv + " is readable by its group or others; chmod 600 it")
		}
	}
	var missing []string
	for name, v := range map[string]string{githubAppIDEnv: id, githubAppKeyEnv: key, githubWebhookSecretEnv: secret} {
		if strings.TrimSpace(v) == "" {
			missing = append(missing, name)
		}
	}
	switch len(missing) {
	case 3:
		return nil, nil
	case 0:
	default:
		slices.Sort(missing)
		return nil, fmt.Errorf("the GitHub App needs %s, %s and %s together; missing %s",
			githubAppIDEnv, githubAppKeyEnv, githubWebhookSecretEnv, strings.Join(missing, ", "))
	}
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || n <= 0 {
		return nil, fmt.Errorf("%s=%q is not a GitHub App id (a positive whole number)", githubAppIDEnv, id)
	}
	pk, err := gitsrc.ParseAppKey([]byte(strings.ReplaceAll(key, `\n`, "\n")))
	if err != nil {
		if keyFile != "" {
			return nil, fmt.Errorf("%s: %s is not a PEM RSA private key", githubAppKeyFileEnv, keyFile)
		}
		return nil, errors.New(githubAppKeyEnv + " is not a PEM RSA private key")
	}
	return &githubApp{id: n, key: pk, webhookSecret: secret}, nil
}

// appClientIDDoc is the docs section on GitHub sign-in with the GitHub App's own client ID.
const appClientIDDoc = "docs/modes.md#sign-in-with-the-apps-client-id"

// appClientTimeout bounds the start-up check of the GitHub App's client ID.
var appClientTimeout = 10 * time.Second

// checkAppClientID checks that GitHub sign-in's clientID is the GitHub App's own: an error,
// which stops the server, when it is another; true when it is; false with a warning when
// GitHub could not be asked, and the board asks again later.
func checkAppClientID(app repocreds.GitHubApp, appID int64, clientID string, logger zerolog.Logger) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), appClientTimeout)
	defer cancel()
	err := repocreds.CheckAppClientID(ctx, app, clientID)
	var mm *repocreds.ClientIDMismatch
	switch {
	case err == nil:
		logger.Info().Int64("app_id", appID).Msg("GitHub sign-in uses the GitHub App's client ID")
		return true, nil
	case errors.As(err, &mm):
		appPrefix, signIn := repocreds.ClientIDPrefixes(mm.App, mm.SignIn)
		return false, fmt.Errorf("%s=%s is not the client ID %s of the GitHub App %s=%d, so no workspace can link an installation: "+
			"set %s and %s to that App's own client ID and a client secret generated on its settings page; see %s",
			githubClientIDEnv, signIn, appPrefix, githubAppIDEnv, appID, githubClientIDEnv, githubClientSecretEnv, appClientIDDoc)
	default:
		logger.Warn().Err(err).Int64("app_id", appID).
			Msg("could not check that GitHub sign-in uses the GitHub App's client ID; the board checks again when it shows the GitHub App")
		return false, nil
	}
}

// githubAPIEnv names the GitHub REST API base every GitHub call goes to, for a fake GitHub in
// tests or a GitHub Enterprise Server; GitHub sign-in's pages follow CARDOUT_GITHUB_URL instead.
const githubAPIEnv = "CARDOUT_GITHUB_API_URL"

// githubAPIBase reads the GitHub REST API base: https://api.github.com when unset.
func githubAPIBase() (string, error) {
	base, err := gitsrc.ParseAPIBase(strings.TrimSpace(os.Getenv(githubAPIEnv)))
	if err != nil {
		return "", fmt.Errorf("%s: %w", githubAPIEnv, err)
	}
	return base, nil
}

// githubWebEnv names the GitHub web base GitHub sign-in sends people to and exchanges its code
// at, for a GitHub Enterprise Server or a fake GitHub in tests, next to CARDOUT_GITHUB_API_URL.
const githubWebEnv = "CARDOUT_GITHUB_URL"

// githubOAuthEndpoint reads GitHub sign-in's OAuth endpoint from CARDOUT_GITHUB_URL: the zero
// Endpoint, which is github.com's, when unset.
func githubOAuthEndpoint() (oauth2.Endpoint, error) {
	v := strings.TrimSpace(os.Getenv(githubWebEnv))
	if v == "" {
		return oauth2.Endpoint{}, nil
	}
	base, err := gitsrc.ParseAPIBase(v)
	if err != nil {
		return oauth2.Endpoint{}, fmt.Errorf("%s: %w", githubWebEnv, err)
	}
	return oauth2.Endpoint{AuthURL: base + "/login/oauth/authorize", TokenURL: base + "/login/oauth/access_token"}, nil
}
