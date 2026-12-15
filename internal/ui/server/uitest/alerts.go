// A notifier for the CardOut admins whose Slack is a fake, for the tests of what sends alerts.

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

// Alerts is a notifier posting to a fake Slack.
type Alerts struct {
	N     *adminalert.Notifier
	mu    sync.Mutex
	texts []string
}

// NewAlerts starts a notifier for SvcPublic whose Slack webhook is a fake that keeps each text.
func NewAlerts(t *testing.T) *Alerts {
	t.Helper()
	a := &Alerts{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		a.texts = append(a.texts, body.Text)
		a.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	a.N = adminalert.New(adminalert.Config{Server: SvcPublic, SlackWebhook: srv.URL}, zerolog.Nop())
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
