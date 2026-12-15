package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

const (
	testSlack    = "https://hooks.slack.example/services/T0/B0/slack-secret"
	testTelegram = "123456:telegram-secret"
)

func setAlertEnv(t *testing.T, slack, token, chat string) {
	t.Helper()
	t.Setenv(alertSlackEnv, slack)
	t.Setenv(alertTelegramTokenEnv, token)
	t.Setenv(alertTelegramChatEnv, chat)
}

// wantSecretsGone fails when the secrets are still in the environment or s holds one.
func wantSecretsGone(t *testing.T, s string) {
	t.Helper()
	for _, k := range []string{alertSlackEnv, alertTelegramTokenEnv} {
		if _, ok := os.LookupEnv(k); ok {
			t.Fatalf("%s is still set", k)
		}
	}
	for _, secret := range []string{"slack-secret", "telegram-secret"} {
		if strings.Contains(s, secret) {
			t.Fatalf("%q holds a secret", s)
		}
	}
}

func TestAlertConfig(t *testing.T) {
	const pub = "https://cards.example.com"
	for _, tc := range []struct {
		name               string
		slack, token, chat string
		want               adminalert.Config
	}{
		{"slack", testSlack, "", "", adminalert.Config{Server: pub, SlackWebhook: testSlack}},
		{"telegram", "", testTelegram, "@ops", adminalert.Config{Server: pub, TelegramToken: testTelegram, TelegramChat: "@ops"}},
		{"both", " " + testSlack + " ", testTelegram, "-1001234", adminalert.Config{Server: pub, SlackWebhook: testSlack, TelegramToken: testTelegram, TelegramChat: "-1001234"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setAlertEnv(t, tc.slack, tc.token, tc.chat)
			cfg, err := alertConfig(zerolog.Nop(), true, pub)
			if err != nil || cfg == nil || *cfg != tc.want {
				t.Fatalf("alertConfig = %+v, %v", cfg, err)
			}
			wantSecretsGone(t, "")
		})
	}

	setAlertEnv(t, "", "", "")
	if cfg, err := alertConfig(zerolog.Nop(), true, pub); cfg != nil || err != nil {
		t.Fatalf("unset = %+v, %v", cfg, err)
	}

	// outside service mode they are off, said once, and gone all the same
	setAlertEnv(t, testSlack, testTelegram, "@ops")
	var logs bytes.Buffer
	if cfg, err := alertConfig(zerolog.New(&logs), false, ""); cfg != nil || err != nil {
		t.Fatalf("standalone = %+v, %v", cfg, err)
	}
	if !strings.Contains(logs.String(), "admin alerts are off") {
		t.Fatalf("log = %s", logs.String())
	}
	wantSecretsGone(t, logs.String())
}

func TestAlertConfigErrors(t *testing.T) {
	for _, tc := range []struct{ name, slack, token, chat, want string }{
		{"http webhook", "http://hooks.slack.example/services/slack-secret", "", "", alertSlackEnv},
		{"webhook without a host", "https:///services/slack-secret", "", "", alertSlackEnv},
		{"webhook with userinfo", "https://u:slack-secret@hooks.slack.example/x", "", "", alertSlackEnv},
		{"not a URL", "slack-secret", "", "", alertSlackEnv},
		{"token without chat", "", testTelegram, "", "set together"},
		{"chat without token", "", "", "@ops", "set together"},
		{"malformed token", "", "telegram-secret", "@ops", "not a bot token"},
		{"token with a path", "", "123:telegram-secret/../x", "@ops", "not a bot token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setAlertEnv(t, tc.slack, tc.token, tc.chat)
			_, err := alertConfig(zerolog.Nop(), true, "https://cards.example.com")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			wantSecretsGone(t, err.Error())
		})
	}
}

// TestServeStopsOnHalfSetTelegram: a Telegram token without its chat stops serve at start, and
// neither the error nor the log names the token.
func TestServeStopsOnHalfSetTelegram(t *testing.T) {
	serviceEnv(t, testToken, "", "", "")
	setAlertEnv(t, testSlack, testTelegram, "")
	var logs bytes.Buffer
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	err := startAborted(t, c, zerolog.New(&logs))
	if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), alertTelegramChatEnv) {
		t.Fatalf("run = %v", err)
	}
	wantSecretsGone(t, err.Error()+logs.String())
}

// TestServeStartsWithAlerts: with both channels set serve starts the alerts once it leads, and no
// log line names a secret.
func TestServeStartsWithAlerts(t *testing.T) {
	serviceEnv(t, testToken, "", "", "")
	setAlertEnv(t, testSlack, testTelegram, "@ops")
	var logs bytes.Buffer
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	if err := startAborted(t, c, zerolog.New(&logs)); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	if !strings.Contains(logs.String(), `"channels":["slack","telegram"],"message":"admin alerts on"`) {
		t.Fatalf("log = %s", logs.String())
	}
	wantSecretsGone(t, logs.String())
}

// TestServeDrainsAlertsAfterTheLock: the alerts are drained once the store is closed and the
// leader lock released, so a drain does not keep the next leader waiting.
func TestServeDrainsAlertsAfterTheLock(t *testing.T) {
	serviceEnv(t, testToken, "", "", "")
	setAlertEnv(t, testSlack, "", "")
	dsn := os.Getenv(dbDSNEnv)
	var lockErr error
	drained := false
	drainAlerts = func(n *adminalert.Notifier) {
		drained = true
		release, err := sqlstore.TryLeader(context.Background(), sqlstore.Config{Driver: "sqlite", DSN: dsn})
		if lockErr = err; err == nil {
			release()
		}
		stopAlerts(n)
	}
	t.Cleanup(func() { drainAlerts = stopAlerts })
	c := ServeCmd{Listen: "0.0.0.0:0", PublicURL: "https://cards.example.com", Mode: "service"}
	if err := startAborted(t, c, zerolog.Nop()); !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	if !drained || lockErr != nil {
		t.Fatalf("drained = %v, leader lock while draining: %v", drained, lockErr)
	}
}
