// A notifier for the CardOut admins whose Slack and Telegram are fakes, for the tests of what
// sends alerts.

package uitest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/adminalert"
)

// The secrets of the fake channels, which no answer, log or error may hold.
const (
	AlertSlackSecret   = "T000-B000-slacksecret"
	AlertTelegramToken = "123456:telegram-secret-token"
)

// AlertSecrets lists the fake channels' secrets.
var AlertSecrets = []string{AlertSlackSecret, AlertTelegramToken}

// TelegramOK answers a Telegram sendMessage as sent.
func TelegramOK(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"ok":true}`)) }

// Alerts is a notifier posting to a fake Slack, and with NewAlertsOn a fake Telegram.
type Alerts struct {
	N     *adminalert.Notifier
	mu    sync.Mutex
	texts []string
}

// NewAlerts starts a notifier for SvcPublic whose Slack webhook is a fake that keeps each text.
func NewAlerts(t *testing.T) *Alerts {
	t.Helper()
	return NewAlertsOn(t, func(http.ResponseWriter, *http.Request) {}, nil)
}

// NewAlertsOn starts a notifier for SvcPublic on a fake Slack webhook that answers with slack
// and a fake Telegram bot that answers with telegram; a nil one is off. Both keep each text.
func NewAlertsOn(t *testing.T, slack, telegram http.HandlerFunc) *Alerts {
	t.Helper()
	a := &Alerts{}
	fake := func(answer http.HandlerFunc) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			a.mu.Lock()
			a.texts = append(a.texts, body.Text)
			a.mu.Unlock()
			answer(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	cfg := adminalert.Config{Server: SvcPublic}
	if slack != nil {
		cfg.SlackWebhook = fake(slack).URL + "/services/" + AlertSlackSecret
	}
	if telegram != nil {
		cfg.TelegramAPI, cfg.TelegramToken, cfg.TelegramChat = fake(telegram).URL, AlertTelegramToken, "@ops"
	}
	a.N = adminalert.New(cfg, zerolog.Nop())
	t.Cleanup(func() { _ = a.N.Close(context.Background()) })
	return a
}

// Sent stops the notifier, which sends what it holds, and returns every text it sent, sorted,
// without the server's name.
func (a *Alerts) Sent(t *testing.T) []string {
	t.Helper()
	if err := a.N.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, s := range a.texts {
		out = append(out, strings.TrimPrefix(s, "[CardOut "+SvcPublic+"] "))
	}
	slices.Sort(out)
	return out
}
