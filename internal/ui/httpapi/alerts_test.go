package httpapi_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/adminalert"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/httpapi"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// TestAlertsOfUsers: deactivating and reactivating a user each tell the admins once; a refused
// deactivation tells them nothing.
func TestAlertsOfUsers(t *testing.T) {
	a := uitest.NewAlerts(t)
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	uitest.Decode[core.User](t, e.Board(t, e.Owner, "POST", adminPath("hubot", "deactivate"), ""), http.StatusOK)
	uitest.Decode[core.User](t, e.Board(t, e.Owner, "POST", adminPath("hubot", "reactivate"), ""), http.StatusOK)
	uitest.WantError(t, e.Board(t, e.Owner, "POST", adminPath("octocat", "deactivate"), ""), http.StatusConflict, "conflict")
	want := []string{`User deactivated by "octocat": "hubot"`, `User reactivated by "octocat": "hubot"`}
	if got := a.Sent(t); !slices.Equal(got, want) {
		t.Fatalf("alerts = %q, want %q", got, want)
	}
}

// TestAlertsOfNewRepos: a repository added over the API and those a GitHub import creates tell
// the admins once, in one message as they come within a burst; a linked or failed one is not new.
func TestAlertsOfNewRepos(t *testing.T) {
	a := uitest.NewAlerts(t)
	api := newPickerAPI()
	api.Emails = uitest.OwnerEmails
	e := uitest.NewServiceAuth(t, api, server.WithAlerts(a.N))
	cookie := e.SignIn(t)
	if _, err := e.St.CreateRepo(context.Background(), core.NewRepo{URL: "https://github.com/octo/old"}); err != nil {
		t.Fatal(err)
	}
	post := func(path string, body any) {
		t.Helper()
		data, _ := json.Marshal(body)
		rec := e.Do(t, uitest.Req{Method: "POST", Path: path, Origin: uitest.SvcPublic, Body: string(data), Cookies: []*http.Cookie{uitest.SecureCookie(cookie)}})
		if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	post("/api/v1/repos", map[string]string{"url": "https://example.invalid/o/added"})
	post("/api/v1/github/import", map[string][]string{"repos": {"octo/a", "octo/b", "octo/gone", "octo/old"}})
	got := a.Sent(t)
	want := []string{
		`3 new repositories in workspace "default" by "octocat": "o/added", "octo/a", "octo/b"`,
		`Admin signed in: "octocat"`,
		`New user: "octocat"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("alerts = %q, want %q", got, want)
	}
}

// TestAlertsOfWorkspaceImport: an import tells the admins of the repositories it added, in one
// message; a dry run tells them nothing.
func TestAlertsOfWorkspaceImport(t *testing.T) {
	a := uitest.NewAlerts(t)
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	moved := strings.NewReplacer(e.R1, "0000F00D", e.R2, "0000BEEF", "https://example.invalid/", "https://github.com/").Replace(e.Board(t, e.Owner, "GET", "/api/v1/export", "").Body.String())
	preview(t, e.Board(t, e.Hubot, "POST", "/api/v1/w/acme/import?dry_run=true", moved))
	preview(t, e.Board(t, e.Hubot, "POST", "/api/v1/w/acme/import", moved))
	got := a.Sent(t)
	if len(got) != 1 || !strings.HasPrefix(got[0], `2 new repositories in workspace "acme" by "hubot": `) {
		t.Fatalf("alerts = %q", got)
	}
}

// TestAlertsServiceOnly: outside service mode nothing is sent.
func TestAlertsServiceOnly(t *testing.T) {
	a := uitest.NewAlerts(t)
	e := uitest.NewWS(t, server.WithAlerts(a.N))
	if rec := e.As(t, e.Owner, "POST", "/api/v1/repos", `{"url":"https://example.invalid/o/added"}`); rec.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	if got := a.Sent(t); len(got) != 0 {
		t.Fatalf("alerts = %q", got)
	}
}

// twoAdmins is a Tok whose CardOut admins are octocat and hubot, telling the admins through a.
func twoAdmins(t *testing.T, a *uitest.Alerts) *uitest.Tok {
	t.Helper()
	gh := uitest.GitHub{Accounts: map[string]gitsrc.GitHubUser{}}
	for _, login := range []string{"octocat", "hubot"} {
		gh.Accounts[login] = gitsrc.GitHubUser{ID: uitest.GhID(login), Login: login}
	}
	return uitest.NewTok(t, server.WithAlerts(a.N), server.WithAdmins(uitest.Admins(t, gh, "octocat", "hubot")))
}

// fakeClock sets the alert test's clock to a time the test moves, until the test ends.
func fakeClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	old := httpapi.SetAlertNow(func() time.Time { return now })
	t.Cleanup(func() { httpapi.SetAlertNow(old) })
	return &now
}

type alertResults struct {
	Results []adminalert.Result `json:"results"`
}

// TestAlertChannelsAndTest: an admin reads which channels are on, never their settings, and a
// test sends each one a message naming them, answers each one's result and is audited; a repeat
// within 10 s, by any admin, answers 429 with Retry-After.
func TestAlertChannelsAndTest(t *testing.T) {
	now := fakeClock(t)
	a := uitest.NewAlertsOn(t, func(http.ResponseWriter, *http.Request) {}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	e := twoAdmins(t, a)
	rec := e.Board(t, e.Owner, "GET", "/api/v1/admin/alerts", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"channels":["slack","telegram"]}` {
		t.Fatalf("channels = %d %s", rec.Code, rec.Body)
	}

	rec = e.Board(t, e.Owner, "POST", "/api/v1/admin/alerts/test", "")
	got := uitest.Decode[alertResults](t, rec, http.StatusOK)
	want := []adminalert.Result{{Channel: "slack", OK: true}, {Channel: "telegram", Reason: adminalert.ReasonRefused}}
	if !slices.Equal(got.Results, want) {
		t.Fatalf("results = %+v, want %+v", got.Results, want)
	}
	for _, s := range uitest.AlertSecrets {
		if strings.Contains(rec.Body.String(), s) {
			t.Fatalf("the answer holds a secret: %s", rec.Body)
		}
	}

	// within 10 s of the last, by either admin, a test is refused and sends nothing
	*now = now.Add(4 * time.Second)
	for _, who := range []*http.Cookie{e.Owner, e.Hubot} {
		rec = e.Board(t, who, "POST", "/api/v1/admin/alerts/test", "")
		uitest.WantError(t, rec, http.StatusTooManyRequests, "rate_limited")
		if rec.Header().Get("Retry-After") != "6" {
			t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
		}
	}
	*now = now.Add(6 * time.Second)
	uitest.Decode[alertResults](t, e.Board(t, e.Hubot, "POST", "/api/v1/admin/alerts/test", ""), http.StatusOK)

	rec = e.Board(t, e.Owner, "GET", "/api/v1/admin/audit", "")
	rows := auditPageOf(t, rec).Entries
	if len(rows) != 2 || rows[0].Action != core.AuditAlertsTest || rows[0].Actor.Name != "hubot" || rows[1].Actor.Name != "octocat" ||
		string(rows[1].Detail) != `{"results":[{"channel":"slack","ok":true,"reason":""},{"channel":"telegram","ok":false,"reason":"refused"}]}` {
		t.Fatalf("audit = %+v", rows)
	}
	for _, s := range uitest.AlertSecrets {
		if strings.Contains(rec.Body.String(), s) {
			t.Fatalf("the audit holds a secret: %s", rec.Body)
		}
	}
	sent := a.Sent(t)
	wantSent := []string{
		`Test notification from the CardOut admin panel, sent by "hubot".`, `Test notification from the CardOut admin panel, sent by "hubot".`,
		`Test notification from the CardOut admin panel, sent by "octocat".`, `Test notification from the CardOut admin panel, sent by "octocat".`,
	}
	if !slices.Equal(sent, wantSent) {
		t.Fatalf("sent = %q", sent)
	}
}

// TestAlertTestReasons: a channel that answers 429 or a server error reports rate_limited or
// unreachable.
func TestAlertTestReasons(t *testing.T) {
	fakeClock(t)
	a := uitest.NewAlertsOn(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) },
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	got := uitest.Decode[alertResults](t, e.Board(t, e.Owner, "POST", "/api/v1/admin/alerts/test", ""), http.StatusOK)
	want := []adminalert.Result{{Channel: "slack", Reason: adminalert.ReasonRateLimited}, {Channel: "telegram", Reason: adminalert.ReasonUnreachable}}
	if !slices.Equal(got.Results, want) {
		t.Fatalf("results = %+v, want %+v", got.Results, want)
	}
}

// TestAlertsWithoutChannels: with no channel on, the list is empty and a test is a conflict that
// names the settings, sends nothing, counts against no limit and is not audited.
func TestAlertsWithoutChannels(t *testing.T) {
	fakeClock(t)
	e := uitest.NewTok(t)
	if rec := e.Board(t, e.Owner, "GET", "/api/v1/admin/alerts", ""); rec.Code != http.StatusOK || rec.Body.String() != `{"channels":[]}` {
		t.Fatalf("channels = %d %s", rec.Code, rec.Body)
	}
	for range 2 {
		rec := e.Board(t, e.Owner, "POST", "/api/v1/admin/alerts/test", "")
		uitest.WantError(t, rec, http.StatusConflict, "conflict")
		if !strings.Contains(rec.Body.String(), "CARDOUT_ALERT_SLACK_WEBHOOK") {
			t.Fatalf("no channel = %s", rec.Body)
		}
	}
	if got := serverActions(t, e); len(got) != 0 {
		t.Fatalf("audit = %q", got)
	}
}

// alertTestReq is the owner's POST /admin/alerts/test from a browser, under ctx.
func alertTestReq(ctx context.Context, e *uitest.Tok) uitest.Req {
	return uitest.Req{Method: "POST", Path: "/api/v1/admin/alerts/test", Remote: uitest.SvcRemote, Host: uitest.SvcHost,
		Origin: uitest.SvcPublic, Cookies: []*http.Cookie{uitest.SecureCookie(e.Owner)}, Ctx: ctx}
}

// TestAlertTestOutlivesItsCaller: an admin who leaves while the test is sending stops neither
// the send nor its audit row.
func TestAlertTestOutlivesItsCaller(t *testing.T) {
	fakeClock(t)
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	a := uitest.NewAlertsOn(t, func(http.ResponseWriter, *http.Request) { leave() }, nil)
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	got := uitest.Decode[alertResults](t, uitest.Do(e.H, alertTestReq(ctx, e)), http.StatusOK)
	if want := []adminalert.Result{{Channel: "slack", OK: true}}; !slices.Equal(got.Results, want) {
		t.Fatalf("results = %+v, want %+v", got.Results, want)
	}
	if got := serverActions(t, e); !slices.Equal(got, []string{core.AuditAlertsTest}) {
		t.Fatalf("audit = %q", got)
	}
}

// TestAlertTestAnswersWithoutItsRow: a row that cannot be written is logged, without a secret,
// and the results are still answered.
func TestAlertTestAnswersWithoutItsRow(t *testing.T) {
	fakeClock(t)
	a := uitest.NewAlertsOn(t, func(http.ResponseWriter, *http.Request) {}, uitest.TelegramOK)
	e := uitest.NewTok(t, server.WithAlerts(a.N))
	db, err := sql.Open("sqlite", e.Path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TRIGGER no_alert_rows BEFORE INSERT ON audit_log WHEN NEW.action = 'alerts.test'
		BEGIN SELECT RAISE(ABORT, 'audit refused'); END`); err != nil {
		t.Fatal(err)
	}
	got := uitest.Decode[alertResults](t, uitest.Do(e.H, alertTestReq(t.Context(), e)), http.StatusOK)
	if want := []adminalert.Result{{Channel: "slack", OK: true}, {Channel: "telegram", OK: true}}; !slices.Equal(got.Results, want) {
		t.Fatalf("results = %+v, want %+v", got.Results, want)
	}
	logs := e.Logs.String()
	if !strings.Contains(logs, "alert test not audited") {
		t.Fatalf("logs = %s", logs)
	}
	for _, s := range uitest.AlertSecrets {
		if strings.Contains(logs, s) {
			t.Fatalf("the log holds a secret: %s", logs)
		}
	}
}
