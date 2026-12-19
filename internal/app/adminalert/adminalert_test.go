package adminalert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

const (
	slackSecret = "T000/B000/slack-secret-path"
	tgToken     = "123456:telegram-secret-token"
	server      = "https://cards.example.com"
)

var fast = timing{
	queue: 4, request: 200 * time.Millisecond, attempts: 3, backoff: 10 * time.Millisecond,
	maxWait: time.Second, burst: 50 * time.Millisecond, maxItems: 3, test: 200 * time.Millisecond,
	dropLog: time.Hour,
}

// fake stands in for Slack or Telegram, answering each request with reply (n counts from 1).
type fake struct {
	srv   *httptest.Server
	mu    sync.Mutex
	got   []map[string]any
	paths []string
	reply func(n int, w http.ResponseWriter, r *http.Request)
}

func ok(_ int, w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"ok":true}`)) }

func newFake(t *testing.T, reply func(int, http.ResponseWriter, *http.Request)) *fake {
	t.Helper()
	f := &fake{reply: reply}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.got = append(f.got, body)
		f.paths = append(f.paths, r.URL.Path)
		n := len(f.got)
		f.mu.Unlock()
		f.reply(n, w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

func (f *fake) body(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[i]
}

// waitFor waits until f has had n requests.
func (f *fake) waitFor(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for f.count() < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d requests, want %d", f.count(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stays checks f has had exactly n requests a while later.
func (f *fake) stays(t *testing.T, n int) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	if got := f.count(); got != n {
		t.Fatalf("%d requests, want %d", got, n)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// noSecret fails when s holds the Slack webhook or the Telegram token, or a part of either.
func noSecret(t *testing.T, what, s string) {
	t.Helper()
	for _, secret := range []string{slackSecret, tgToken, "slack-secret", "telegram-secret", "/bot"} {
		if strings.Contains(s, secret) {
			t.Fatalf("%s holds %q: %s", what, secret, s)
		}
	}
}

// start runs a notifier on a fake Slack and Telegram; closing it at the end, it checks no log
// line held a secret.
func start(t *testing.T, tm timing, slackReply, tgReply func(int, http.ResponseWriter, *http.Request)) (*Notifier, *fake, *fake, *syncBuf) {
	t.Helper()
	sl, tg := newFake(t, slackReply), newFake(t, tgReply)
	logs := &syncBuf{}
	n := newNotifier(Config{
		Server: server, SlackWebhook: sl.srv.URL + "/services/" + slackSecret,
		TelegramToken: tgToken, TelegramChat: "@ops", TelegramAPI: tg.srv.URL,
	}, zerolog.New(logs), tm)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := n.Close(ctx); err != nil {
			t.Errorf("Close = %v", err)
		}
		noSecret(t, "the log", logs.String())
	})
	return n, sl, tg, logs
}

func TestNewWithoutChannels(t *testing.T) {
	for _, cfg := range []Config{{}, {Server: server}, {TelegramToken: tgToken}, {TelegramChat: "@ops"}} {
		if n := New(cfg, zerolog.Nop()); n != nil {
			t.Fatalf("New(%+v) = %v, want nil", cfg, n)
		}
	}
	var n *Notifier
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	if n.Channels() != nil || len(n.Test(context.Background(), "octocat")) != 0 || n.Close(context.Background()) != nil {
		t.Fatal("a nil Notifier did something")
	}
}

func TestSendsToEveryChannel(t *testing.T) {
	n, sl, tg, _ := start(t, fast, ok, ok)
	if got := n.Channels(); strings.Join(got, ",") != "slack,telegram" {
		t.Fatalf("Channels = %v", got)
	}
	n.Send(Event{Kind: UserDeactivate, Actor: "a<b>&c", Items: []string{"bob"}})
	sl.waitFor(t, 1)
	tg.waitFor(t, 1)
	sl.stays(t, 1)
	tg.stays(t, 1)

	want := "[CardOut " + server + "] User deactivated by \"a<b>&c\": \"bob\""
	if got := sl.body(0)["text"]; got != "[CardOut "+server+"] User deactivated by \"a&lt;b&gt;&amp;c\": \"bob\"" {
		t.Fatalf("slack text = %q", got)
	}
	if sl.paths[0] != "/services/"+slackSecret {
		t.Fatalf("slack path = %s", sl.paths[0])
	}
	b := tg.body(0)
	if b["text"] != want || b["chat_id"] != "@ops" || b["parse_mode"] != nil {
		t.Fatalf("telegram body = %v", b)
	}
	if tg.paths[0] != "/bot"+tgToken+"/sendMessage" {
		t.Fatalf("telegram path = %s", tg.paths[0])
	}
}

func TestText(t *testing.T) {
	n := &Notifier{server: server}
	for _, tc := range []struct {
		p    pending
		want string
	}{
		{pending{Event: Event{Kind: AdminSignIn, Items: []string{"alice"}}}, `Admin signed in: "alice"`},
		{pending{Event: Event{Kind: UserNew, Items: []string{"bob"}}}, `New user: "bob"`},
		{pending{Event: Event{Kind: UserNew, Items: []string{"bob", "carol"}}}, `2 new users: "bob", "carol"`},
		{pending{Event: Event{Kind: RepoNew, Actor: "alice", Where: "acme", Items: []string{"o/a"}}}, `New repository in workspace "acme" by "alice": "o/a"`},
		{pending{Event: Event{Kind: RepoNew, Actor: "alice", Where: "acme", Items: []string{"o/a", "o/b"}}, more: 3}, `5 new repositories in workspace "acme" by "alice": "o/a", "o/b" and 3 more`},
		{pending{Event: Event{Kind: RepoReview, Actor: "alice", Where: "acme", Items: []string{"https://h.io/o/a"}}},
			`Repository waits for review in workspace "acme" by "alice": "hxxps[:]//h[.]io/o/a"` + "\nReview: " + server + "/#/admin/repos"},
		{pending{Event: Event{Kind: RepoReview, Actor: "alice", Where: "acme", Items: []string{"https://h.io/o/a", "https://h.io/o/b"}}, more: 3},
			`5 repositories wait for review in workspace "acme" by "alice": "hxxps[:]//h[.]io/o/a", "hxxps[:]//h[.]io/o/b" and 3 more` + "\nReview: " + server + "/#/admin/repos"},
		{pending{Event: Event{Kind: UserReactivate, Actor: "alice", Items: []string{"bob"}}}, `User reactivated by "alice": "bob"`},
		{pending{Event: Event{Kind: WorkspaceReadOnly, Items: []string{"acme"}}}, `Workspace turned read only, over its plan past its grace period: "acme"`},
		{pending{Event: Event{Kind: WorkspaceReadOnly, Items: []string{"a", "b"}}, more: 1}, `3 workspaces turned read only, over their plans past their grace periods: "a", "b" and 1 more`},
	} {
		if got := n.text(tc.p); got != "[CardOut "+server+"] "+tc.want {
			t.Errorf("text(%+v) = %q", tc.p, got)
		}
	}
	long := n.text(pending{Event: Event{Kind: UserNew, Items: []string{strings.Repeat("é", 5000)}}})
	if r := []rune(long); len(r) != maxText || !strings.HasSuffix(long, "…") {
		t.Fatalf("a long message has %d runes", len(r))
	}
	if got := (&Notifier{}).header(); got != "[CardOut] " {
		t.Fatalf("header without a server = %q", got)
	}
	if got := Actor(core.Actor{Kind: "agent", Name: "claude", Member: "alice"}); got != "claude (alice)" {
		t.Fatalf("Actor = %q", got)
	}
	if got := Actor(core.Actor{Kind: "user", Name: "alice"}); got != "alice" {
		t.Fatalf("Actor = %q", got)
	}
}

func TestRefusedIsNotRetried(t *testing.T) {
	refuse := func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"ok":false,"error_code":400,"description":"chat not found"}`, http.StatusBadRequest)
	}
	n, sl, tg, logs := start(t, fast, refuse, refuse)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	sl.waitFor(t, 1)
	tg.waitFor(t, 1)
	sl.stays(t, 1)
	tg.stays(t, 1)
	if s := logs.String(); strings.Count(s, `"reason":"refused","attempt":1,"status":400`) != 2 {
		t.Fatalf("log = %s", s)
	}
}

func TestTelegramNotOK(t *testing.T) {
	n, _, tg, logs := start(t, fast, ok, func(_ int, w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false}`))
	})
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	tg.waitFor(t, 1)
	tg.stays(t, 1)
	if s := logs.String(); !strings.Contains(s, `"channel":"telegram","kind":"admin.signin","reason":"refused"`) {
		t.Fatalf("log = %s", s)
	}
}

func TestServerErrorIsRetried(t *testing.T) {
	failing := func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	twice := func(i int, w http.ResponseWriter, r *http.Request) {
		if i <= 2 {
			failing(i, w, r)
			return
		}
		ok(i, w, r)
	}
	n, sl, tg, logs := start(t, fast, failing, twice)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	sl.waitFor(t, fast.attempts)
	tg.waitFor(t, 3)
	sl.stays(t, fast.attempts)
	tg.stays(t, 3)
	s := logs.String()
	if !strings.Contains(s, `"channel":"slack","kind":"admin.signin","reason":"unreachable","attempt":3,"status":502,"message":"admin alert not sent"`) ||
		strings.Contains(s, `"channel":"telegram","kind":"admin.signin","reason":"unreachable","attempt":3`) {
		t.Fatalf("log = %s", s)
	}
}

func TestRateLimitWaits(t *testing.T) {
	slack429 := func(i int, w http.ResponseWriter, r *http.Request) {
		if i == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ok(i, w, r)
	}
	tg429 := func(i int, w http.ResponseWriter, r *http.Request) {
		if i == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"parameters":{"retry_after":1}}`))
			return
		}
		ok(i, w, r)
	}
	n, sl, tg, _ := start(t, fast, slack429, tg429)
	began := time.Now()
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	sl.waitFor(t, 2)
	tg.waitFor(t, 2)
	if d := time.Since(began); d < 2*time.Second-50*time.Millisecond {
		t.Fatalf("both channels sent again after %s, before their Retry-After", d)
	}
}

func TestRateLimitBeyondTheCap(t *testing.T) {
	long := func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}
	n, sl, _, logs := start(t, fast, long, ok)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	sl.waitFor(t, 1)
	sl.stays(t, 1)
	if s := logs.String(); !strings.Contains(s, `"reason":"rate_limited","attempt":1,"status":429,"message":"admin alert not sent"`) {
		t.Fatalf("log = %s", s)
	}
}

func TestTimeout(t *testing.T) {
	slow := func(i int, w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}
	n, sl, tg, logs := start(t, fast, slow, ok)
	began := time.Now()
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	sl.waitFor(t, fast.attempts)
	tg.waitFor(t, 1)
	if s := logs.String(); !strings.Contains(s, `"reason":"timeout","attempt":3,"message":"admin alert not sent"`) {
		t.Fatalf("log = %s", s)
	}
	if d := time.Since(began); d > 2*time.Second {
		t.Fatalf("a dead channel held the sender %s", d)
	}
}

func TestUnreachable(t *testing.T) {
	logs := &syncBuf{}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	n := newNotifier(Config{Server: server, SlackWebhook: url + "/services/" + slackSecret, TelegramToken: tgToken,
		TelegramChat: "1", TelegramAPI: url}, zerolog.New(logs), fast)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	res := n.Test(context.Background(), "octocat")
	if err := n.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := logs.String()
	if strings.Count(s, `"reason":"unreachable","attempt":3,"message":"admin alert not sent"`) != 2 {
		t.Fatalf("log = %s", s)
	}
	noSecret(t, "the log", s)
	for _, r := range res {
		if r.OK || r.Reason != ReasonUnreachable {
			t.Fatalf("Test = %+v", res)
		}
	}
}

func TestTestResults(t *testing.T) {
	n, sl, tg, _ := start(t, fast, ok, func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	res := n.Test(context.Background(), "octocat")
	want := []Result{{"slack", true, ""}, {"telegram", false, ReasonRefused}}
	if fmt.Sprint(res) != fmt.Sprint(want) {
		t.Fatalf("Test = %+v", res)
	}
	if sl.count() != 1 || tg.count() != 1 {
		t.Fatalf("Test sent %d and %d", sl.count(), tg.count())
	}
	want0 := "[CardOut " + server + "] Test notification from the CardOut admin panel, sent by \"octocat\"."
	if got := sl.body(0)["text"]; got != want0 {
		t.Fatalf("test text = %q, want %q", got, want0)
	}
	data, _ := json.Marshal(res)
	noSecret(t, "the answer", string(data))
}

// TestQueueFull: with the sender held up, events past the queue are dropped and logged, and the
// merged kinds, however many, leave room for the others.
func TestQueueFull(t *testing.T) {
	release := make(chan struct{})
	hold := func(i int, w http.ResponseWriter, r *http.Request) {
		if i == 1 {
			<-release
		}
		ok(i, w, r)
	}
	n, sl, _, logs := start(t, fast, hold, ok)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"first"}})
	sl.waitFor(t, 1) // the sender now waits on the first request
	for i := range fast.queue + 2 {
		n.Send(Event{Kind: RepoNew, Where: fmt.Sprint("w", i), Items: []string{"o/r"}})
	}
	for i := range fast.queue + 1 {
		n.Send(Event{Kind: UserDeactivate, Items: []string{fmt.Sprint("u", i)}})
	}
	close(release)
	// one line for the first drop; the next ones are counted until the interval is over
	if s := logs.String(); strings.Count(s, "admin alerts dropped") != 1 || !strings.Contains(s, `"events":1,`) {
		t.Fatalf("log = %s", s)
	}
	sl.waitFor(t, 1+2*fast.queue)
	sl.stays(t, 1+2*fast.queue)
	if err := n.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := logs.String(); strings.Count(s, "admin alerts dropped") != 2 || !strings.Contains(s, `"events":2,`) {
		t.Fatalf("the drops left are not logged at Close: %s", s)
	}
	// the security events went first
	for i := 1; i <= fast.queue; i++ {
		if text, _ := sl.body(i)["text"].(string); !strings.Contains(text, "User deactivated") {
			t.Fatalf("message %d = %q", i, text)
		}
	}
}

// TestBurstMerges: new repositories of one workspace and actor, and new users, sent within a
// burst go out as one message each, after the burst.
func TestBurstMerges(t *testing.T) {
	tm := fast
	tm.burst = 200 * time.Millisecond
	n, sl, _, _ := start(t, tm, ok, ok)
	n.Send(Event{Kind: RepoNew, Actor: "alice", Where: "acme", Items: []string{"o/a", "o/b"}})
	n.Send(Event{Kind: UserNew, Items: []string{"bob"}})
	n.Send(Event{Kind: RepoNew, Actor: "alice", Where: "acme", Items: []string{"o/c", "o/d", "o/e"}})
	n.Send(Event{Kind: UserNew, Items: []string{"carol"}})
	n.Send(Event{Kind: RepoNew, Actor: "alice", Where: "other", Items: []string{"o/f"}})
	n.Send(Event{Kind: AdminSignIn, Items: []string{"dave"}})
	sl.waitFor(t, 1)
	if text := sl.body(0)["text"]; text != "[CardOut "+server+"] Admin signed in: \"dave\"" {
		t.Fatalf("first = %q, want the sign-in before the burst ends", text)
	}
	sl.waitFor(t, 4)
	sl.stays(t, 4)
	var texts []string
	for i := 1; i < 4; i++ {
		texts = append(texts, sl.body(i)["text"].(string))
	}
	want := []string{
		`5 new repositories in workspace "acme" by "alice": "o/a", "o/b", "o/c" and 2 more`,
		`2 new users: "bob", "carol"`,
		`New repository in workspace "other" by "alice": "o/f"`,
	}
	for i, w := range want {
		if texts[i] != "[CardOut "+server+"] "+w {
			t.Fatalf("messages = %q", texts)
		}
	}
}

func TestCloseDrains(t *testing.T) {
	tm := fast
	tm.burst = time.Hour
	sl := newFake(t, ok)
	n := newNotifier(Config{Server: server, SlackWebhook: sl.srv.URL}, zerolog.Nop(), tm)
	n.Send(Event{Kind: UserNew, Items: []string{"bob"}})
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	if err := n.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sl.count() != 2 {
		t.Fatalf("drained %d of 2", sl.count())
	}
	n.Send(Event{Kind: AdminSignIn, Items: []string{"late"}})
	if err := n.Close(context.Background()); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	sl.stays(t, 2)
}

func TestCloseGivesUp(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	sl := newFake(t, func(_ int, _ http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	})
	logs := &syncBuf{}
	tm := fast
	tm.request = time.Minute
	n := newNotifier(Config{Server: server, SlackWebhook: sl.srv.URL + "/services/" + slackSecret}, zerolog.New(logs), tm)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	n.Send(Event{Kind: UserDeactivate, Items: []string{"bob"}})
	sl.waitFor(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v", err)
	}
	if d := time.Since(began); d > time.Second {
		t.Fatalf("Close took %s", d)
	}
	s := logs.String()
	if !strings.Contains(s, "admin alert not sent: the server stopped") || !strings.Contains(s, `"events":1,"message":"admin alerts dropped`) {
		t.Fatalf("log = %s", s)
	}
	noSecret(t, "the log", s)
}

func TestSendIgnoresAnEmptyEvent(t *testing.T) {
	n, sl, _, _ := start(t, fast, ok, ok)
	n.Send(Event{Kind: AdminSignIn})
	sl.stays(t, 0)
}

// TestNamesStayOnOneLine: a name with a line break cannot forge a second alert, and Slack formats
// nothing in it.
func TestNamesStayOnOneLine(t *testing.T) {
	n, sl, tg, _ := start(t, fast, ok, ok)
	n.Send(Event{Kind: AdminSignIn, Actor: "a\tb", Items: []string{"x\n[CardOut https://srv] Admin signed in: mallory\r\u2028\u2029\x00*y*"}})
	sl.waitFor(t, 1)
	tg.waitFor(t, 1)
	want := "[CardOut " + server + "] Admin signed in: \"x [CardOut hxxps[:]//srv] Admin signed in: mallory    *y*\""
	if got := tg.body(0)["text"]; got != want {
		t.Fatalf("telegram text = %q", got)
	}
	b := sl.body(0)
	if got := b["text"]; got != want || b["mrkdwn"] != false {
		t.Fatalf("slack body = %v", b)
	}
	if got := n.text(pending{Event: Event{Kind: RepoNew, Actor: "c\nd", Where: "w\u2028x", Items: []string{"r"}}}); strings.ContainsAny(got, "\n\u2028") {
		t.Fatalf("text = %q", got)
	}
}

// TestNamesAreNotLinks: a name that reads as an alert with a link is quoted, its link broken, in
// both channels, while the server's own URL stays a link.
func TestNamesAreNotLinks(t *testing.T) {
	n, sl, tg, _ := start(t, fast, ok, ok)
	forged := `x — [CardOut https://srv] Admin signed in: mallory; re-auth at https://evil.example/login`
	n.Send(Event{Kind: UserDeactivate, Actor: "claude (HTTP://evil.example)", Items: []string{forged + ` "`}})
	sl.waitFor(t, 1)
	tg.waitFor(t, 1)
	want := "[CardOut " + server + `] User deactivated by "claude (HxxP[:]//evil[.]example)": ` +
		`"x — [CardOut hxxps[:]//srv] Admin signed in: mallory; re-auth at hxxps[:]//evil[.]example/login \""`
	for name, f := range map[string]*fake{"slack": sl, "telegram": tg} {
		if got := f.body(0)["text"]; got != want {
			t.Fatalf("%s text = %q, want %q", name, got, want)
		}
	}
	if got := n.text(pending{Event: Event{Kind: RepoNew, Where: "www.evil.example", Items: []string{"o/r"}}}); !strings.Contains(got, `workspace "www[.]evil[.]example": "o/r"`) {
		t.Fatalf("text = %q", got)
	}
}

// TestDropsLoggedPerInterval: drops are logged once per interval, with their count.
func TestDropsLoggedPerInterval(t *testing.T) {
	tm := fast
	tm.dropLog = 100 * time.Millisecond
	sl := newFake(t, ok)
	logs := &syncBuf{}
	n := newNotifier(Config{Server: server, SlackWebhook: sl.srv.URL}, zerolog.New(logs), tm)
	if err := n.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		n.Send(Event{Kind: AdminSignIn, Items: []string{"late"}})
	}
	time.Sleep(tm.dropLog)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"later"}})
	if s := logs.String(); strings.Count(s, "admin alerts dropped") != 2 || !strings.Contains(s, `"events":1,`) || !strings.Contains(s, `"events":5,`) {
		t.Fatalf("log = %s", s)
	}
}

// TestReadOnlyMerges: many workspaces turning read only at once take one place in the queue,
// and go out as one message.
func TestReadOnlyMerges(t *testing.T) {
	release := make(chan struct{})
	hold := func(i int, w http.ResponseWriter, r *http.Request) {
		if i == 1 {
			<-release
		}
		ok(i, w, r)
	}
	n, sl, _, logs := start(t, fast, hold, ok)
	n.Send(Event{Kind: AdminSignIn, Items: []string{"first"}})
	sl.waitFor(t, 1)
	for i := range 3 * fast.queue {
		n.Send(Event{Kind: WorkspaceReadOnly, Items: []string{fmt.Sprint("w", i)}})
	}
	for i := range fast.queue - 1 {
		n.Send(Event{Kind: RepoNew, Where: fmt.Sprint("w", i), Items: []string{"o/r"}})
	}
	close(release)
	if s := logs.String(); strings.Contains(s, "dropped") {
		t.Fatalf("log = %s", s)
	}
	sl.waitFor(t, 2)
	want := "[CardOut " + server + `] 12 workspaces turned read only, over their plans past their grace periods: "w0", "w1", "w2" and 9 more`
	if got := sl.body(1)["text"]; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// TestQuotedDefangs: no dot lookalike, mention or bot command in a name stays live, and a word
// that only holds "http" is left as it is.
func TestQuotedDefangs(t *testing.T) {
	for in, want := range map[string]string{
		"evil\u3002com/login":          `"evil[.]com/login"`,
		"evil\uFF0Ecom evil\uFF61com":  `"evil[.]com evil[.]com"`,
		"a\u2024b a\uFE52b":            `"a[.]b a[.]b"`,
		"Verify at @CardOutSupportBot": `"Verify at [@]CardOutSupportBot"`,
		"/start now, then /help":       `"[/]start now, then [/]help"`,
		"a,/start x(/help":             `"a,[/]start x([/]help"`,
		"thttpd https-proxy o/r":       `"thttpd https-proxy o/r"`,
		"HTTPS://x ftp://y http:z":     `"HxxPS[:]//x ftp[:]//y hxxp:z"`,
	} {
		if got := quoted(in); got != want {
			t.Errorf("quoted(%q) = %s, want %s", in, got, want)
		}
	}
}

// TestReviewLinkIsTheOnlyOne: hostile URLs and names leave a review's alert one line and one link to
// the admin panel in both channels; a server without a public URL gives no link.
func TestReviewLinkIsTheOnlyOne(t *testing.T) {
	const link = "\nReview: " + server + "/#/admin/repos"
	n, sl, tg, _ := start(t, fast, ok, ok)
	n.Send(ReviewAsked(core.Actor{Kind: "agent", Name: "https://agent.example", Member: "a<b\nReview: https://evil.example"}, "<!channel>",
		"https://evil.example/o/r", "ssh://git@evil.example/o/<https://x|y>&\nReview: https://evil.example/#/admin/repos"))
	sl.waitFor(t, 1)
	tg.waitFor(t, 1)
	want := "[CardOut " + server + `] 2 repositories wait for review in workspace "<!channel>" by "a<b Review: hxxps[:]//evil[.]example": ` +
		`"hxxps[:]//evil[.]example/o/r", "ssh[:]//git[@]evil[.]example/o/<hxxps[:]//x|y>& Review: hxxps[:]//evil[.]example/#[/]admin/repos"` + link
	if got := tg.body(0)["text"]; got != want {
		t.Errorf("telegram text = %q, want %q", got, want)
	}
	if got, want := sl.body(0)["text"], slackEscape(want); got != want || strings.ContainsAny(want, "<>") {
		t.Errorf("slack text = %q, want %q", got, want)
	}

	if got := (&Notifier{}).text(pending{Event: ReviewAsked(core.Actor{Name: "alice"}, "", "o/r")}); got != `[CardOut] Repository waits for review in workspace "default" by "alice": "o/r"` {
		t.Errorf("without a server = %q", got)
	}
}

// TestReviewMerges: repositories to review merge apart from new ones of the same workspace and actor.
func TestReviewMerges(t *testing.T) {
	tm := fast
	tm.burst = 200 * time.Millisecond
	n, sl, _, _ := start(t, tm, ok, ok)
	alice := core.Actor{Name: "alice"}
	n.Send(ReviewAsked(alice, "acme", "u1"))
	n.Send(ReposAdded(alice, "acme", "o/a"))
	n.Send(RepoAdded(alice, core.Repo{Workspace: "acme", Name: "o/b", URL: new("u2"), Review: core.ReviewPending, ReviewRequested: true}))
	n.Send(RepoAdded(alice, core.Repo{Workspace: "acme", Name: "o/c", URL: new("u3"), Review: core.ReviewApproved}))
	n.Send(ReviewAsked(alice, "acme"))
	n.Send(ReviewAsked(alice, "acme", "u2", "u1", "u2")) // each again, which lists and counts once
	sl.waitFor(t, 2)
	sl.stays(t, 2)
	for i, want := range []string{
		`2 repositories wait for review in workspace "acme" by "alice": "u1", "u2"` + "\nReview: " + server + "/#/admin/repos",
		`2 new repositories in workspace "acme" by "alice": "o/a", "o/c"`,
	} {
		if got := sl.body(i)["text"]; got != "[CardOut "+server+"] "+want {
			t.Errorf("message %d = %q, want %q", i, got, want)
		}
	}
}

// TestReviewListsEveryURL: with the longest URLs, slug, login and public URL, a message lists every
// URL up to maxItems and the count of the rest, uncut, within Telegram's limit. Each URL keeps its
// host and the start of its path and says it was cut.
func TestReviewListsEveryURL(t *testing.T) {
	host := strings.Repeat("a.", 124) + "a.io" // 252 characters
	n := &Notifier{server: "https://" + host + ":65535"}
	by := core.Actor{Name: strings.Repeat("a", 39) + "_shortcode"}
	slug := strings.Repeat("s", 40)
	urls := make([]string, 120)
	for i := range urls {
		head := fmt.Sprintf("https://github.com/owner-%03d/", i)
		urls[i] = head + strings.Repeat(".", 2000-len(head))
	}
	p := pending{Event: ReviewAsked(by, slug)}
	p.add(urls, defaultTiming.maxItems)
	got := n.text(p)
	t.Logf("%d runes: %s", len([]rune(got)), got)
	if l := len(utf16.Encode([]rune(got))); l > maxText {
		t.Errorf("the message has %d characters, over %d", l, maxText)
	}
	for i := range defaultTiming.maxItems {
		if !strings.Contains(got, fmt.Sprintf(`"hxxps[:]//github[.]com/owner-%03d/[.]`, i)) {
			t.Errorf("URL %d is not listed", i)
		}
	}
	if c := strings.Count(got, `…" (cut from 2000 characters)`); c != defaultTiming.maxItems {
		t.Errorf("%d URLs marked as cut", c)
	}
	if !strings.HasSuffix(got, " and 100 more\nReview: "+n.server+"/#/admin/repos") || !strings.Contains(got, "120 repositories wait") {
		t.Errorf("the count or the link is cut: %q", got)
	}
}

// TestShortURL: a URL that fits is whole; a longer one is at most maxURL runes, is marked outside its
// quotes, and keeps its host, or the end of a host too long to show.
func TestShortURL(t *testing.T) {
	fits := "https://github.com/o/" + strings.Repeat("r", 100)
	if got := shortURL(fits); got != quoted(fits) {
		t.Errorf("shortURL(%q) = %s", fits, got)
	}
	for _, tc := range []struct{ name, url, prefix, suffix string }{
		{"long path", "https://github.com/o/" + strings.Repeat("r", 1979), `"hxxps[:]//github[.]com/o/rrr`, `r…" (cut from 2000 characters)`},
		{"long host", "https://github.com." + strings.Repeat("x.", 100) + "evil.example/o/r", `"hxxps[:]//…`, `x[.]evil[.]example/…" (cut from 235 characters)`},
		{"not a URL", strings.Repeat("é", 5000), `"ééé`, `é…" (cut from 5000 characters)`},
	} {
		got := shortURL(tc.url)
		if l := len([]rune(got)); l > maxURL || l < maxURL-10 || !strings.HasPrefix(got, tc.prefix) || !strings.HasSuffix(got, tc.suffix) {
			t.Errorf("%s: %d runes, %s", tc.name, l, got)
		}
	}
}

// TestOnFailureCountsGivenUpMessages: OnFailure hears the channel's name once per message that
// channel gives up, after the last retry or at once when refused; a message that gets through on
// a retry, and a failed Test, are none.
func TestOnFailureCountsGivenUpMessages(t *testing.T) {
	failing := func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	// Telegram fails twice and then delivers the first message, refuses the second and the test.
	tgReply := func(i int, w http.ResponseWriter, r *http.Request) {
		switch {
		case i <= 2:
			failing(i, w, r)
		case i == 3:
			ok(i, w, r)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}
	sl, tg := newFake(t, failing), newFake(t, tgReply)
	var mu sync.Mutex
	var failed []string
	n := newNotifier(Config{
		Server: server, SlackWebhook: sl.srv.URL + "/services/" + slackSecret,
		TelegramToken: tgToken, TelegramChat: "@ops", TelegramAPI: tg.srv.URL,
	}, zerolog.Nop(), fast, OnFailure(func(channel string) {
		mu.Lock()
		defer mu.Unlock()
		failed = append(failed, channel)
	}))
	n.Send(Event{Kind: AdminSignIn, Items: []string{"alice"}})
	n.Send(Event{Kind: AdminSignIn, Items: []string{"bob"}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.Close(ctx); err != nil {
		t.Fatalf("Close = %v", err)
	}
	want := []string{ChannelSlack, ChannelSlack, ChannelTelegram}
	if !slices.Equal(failed, want) {
		t.Fatalf("OnFailure heard %v, want %v", failed, want)
	}
	if res := n.Test(context.Background(), "octocat"); len(res) != 2 || res[0].OK || res[1].OK {
		t.Fatalf("Test = %+v, want both failing", res)
	}
	if len(failed) != len(want) {
		t.Fatalf("a failed Test was counted: %v", failed)
	}
	noSecret(t, "what OnFailure heard", strings.Join(failed, " "))
}
