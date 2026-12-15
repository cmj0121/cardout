// The admin alert settings of serve: a Slack incoming webhook and a Telegram bot, in service mode.

package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
)

// The alert settings; like the secret they are environment-only. The webhook URL and the bot
// token are secrets: they are removed from the environment and never logged or put in an error.
const (
	alertSlackEnv         = "CARDOUT_ALERT_SLACK_WEBHOOK"
	alertTelegramTokenEnv = "CARDOUT_ALERT_TELEGRAM_TOKEN"
	alertTelegramChatEnv  = "CARDOUT_ALERT_TELEGRAM_CHAT"
)

// alertDrain is how long the alerts still queued at stop may take, within compose's 15 s grace
// after the 10 s the drain and the shutdown take.
const alertDrain = 4 * time.Second

// telegramToken is a bot token's form: the bot's id, a colon and its secret.
var telegramToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

// alertConfig reads the alert settings and removes the two secrets from the environment; nil when
// none is set, and outside service mode, where set ones are off with a warning. publicURL names
// the server in each message.
func alertConfig(logger zerolog.Logger, service bool, publicURL string) (*adminalert.Config, error) {
	slack := strings.TrimSpace(os.Getenv(alertSlackEnv))
	token := strings.TrimSpace(os.Getenv(alertTelegramTokenEnv))
	chat := strings.TrimSpace(os.Getenv(alertTelegramChatEnv))
	for _, k := range []string{alertSlackEnv, alertTelegramTokenEnv} {
		if err := os.Unsetenv(k); err != nil {
			return nil, err
		}
	}
	if slack == "" && token == "" && chat == "" {
		return nil, nil
	}
	if !service {
		logger.Warn().Msg("admin alerts are off: " + alertSlackEnv + " and " + alertTelegramTokenEnv + " are read in service mode only")
		return nil, nil
	}
	if slack != "" {
		u, err := url.Parse(slack)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return nil, errors.New(alertSlackEnv + " must be an https:// URL, a Slack incoming webhook")
		}
	}
	switch {
	case (token == "") != (chat == ""):
		return nil, errors.New(alertTelegramTokenEnv + " and " + alertTelegramChatEnv + " must be set together")
	case token != "" && !telegramToken.MatchString(token):
		return nil, errors.New(alertTelegramTokenEnv + " is not a bot token (the bot's id, a colon and its secret, as @BotFather gives it)")
	}
	return &adminalert.Config{Server: publicURL, SlackWebhook: slack, TelegramToken: token, TelegramChat: chat}, nil
}

// drainAlerts is how serve stops the alerts: stopAlerts, a test's stand-in aside.
var drainAlerts = stopAlerts

// stopAlerts sends what the alerts still hold for at most alertDrain; Close logs what it drops.
func stopAlerts(n *adminalert.Notifier) {
	ctx, cancel := context.WithTimeout(context.Background(), alertDrain)
	defer cancel()
	_ = n.Close(ctx)
}
