package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/mergecheck"
	"github.com/cmj0121/cardout/internal/app/notify"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

const hookSecret = "whsec_test"

// hookEnv is the webhook handler over an apptest.Installed store, whose two workspaces both
// register apptest.HookURL.
type hookEnv struct {
	st     store.Store
	rd     *apptest.InstallReader
	mc     *mergecheck.Checker
	tokens *repocreds.AppTokens // the installations' tokens the merge check and the webhook share
	hook   *webhooks
	app    *apptest.App // both the merge check's and the webhook's App
	h      http.Handler
	acme   int64
	repo   map[int64]string // workspace -> its repo of apptest.HookURL

	dbPath string
}

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	in := apptest.NewInstalled(t)
	b := notify.NewBroker(zerolog.Nop(), notify.DefaultCaps)
	e := &hookEnv{st: notify.Wrap(in.Store, b, nil), acme: in.Acme, repo: map[int64]string{}, dbPath: in.Path, rd: in.Reader,
		app: in.App, tokens: repocreds.NewAppTokens(in.App)}
	creds := repocreds.New(e.st, e.tokens, nil)
	e.mc = mergecheck.New(e.st, e.rd, creds, zerolog.Nop())
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	e.hook = register(r, e.st, e.mc, creds, e.tokens, e.app, hookSecret, nil, zerolog.Nop())
	e.h = r
	for _, ws := range []int64{core.DefaultWorkspace, in.Acme} {
		repo, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: apptest.HookURL, Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		e.repo[ws] = repo.Hash
	}
	e.rd.Push(apptest.HookURL, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now().Add(-time.Hour)})
	return e
}

func signBody(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func pushBody(ref string, installation int64) string { return pushBodyAfter(ref, installation, 2) }

// pushBodyAfter is pushBody of a push whose new head is apptest.SHA(after): bodies with another
// after are other events, not replays of one.
func pushBodyAfter(ref string, installation int64, after int) string {
	return `{"ref":"` + ref + `","after":"` + apptest.SHA(after) + `","repository":{"full_name":"Octo/Private","default_branch":"main"},"installation":{"id":` +
		jsonInt(installation) + `}}`
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

// send posts body as webhook event with delivery id, signed with sig ("" sends no signature).
func (e *hookEnv) send(t *testing.T, event, delivery, body, sig string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	if delivery != "" {
		req.Header.Set("X-GitHub-Delivery", delivery)
	}
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *hookEnv) push(t *testing.T, delivery string) *httptest.ResponseRecorder {
	t.Helper()
	body := pushBody("refs/heads/main", 7)
	return e.send(t, "push", delivery, body, signBody(hookSecret, body))
}

// reads is how many reads reached the reader; the pool has finished every check first.
func (e *hookEnv) reads() int {
	e.mc.Wait()
	e.rd.Mu.Lock()
	defer e.rd.Mu.Unlock()
	return len(e.rd.Tokens)
}

func (e *hookEnv) status(t *testing.T, key string) string {
	t.Helper()
	c, err := e.st.GetCard(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return c.Status
}

// TestWebhookPushMergesWithinItsWorkspace: a signed push to the default branch merges, at once,
// the card of the installation's workspace whose trailer landed, reading with the installation
// token; the copy of the URL in the default workspace is not checked.
func TestWebhookPushMergesWithinItsWorkspace(t *testing.T) {
	e := newHookEnv(t)
	acmeKey := apptest.PassedIn(t, e.st, e.repo[e.acme])
	defKey := apptest.PassedIn(t, e.st, e.repo[core.DefaultWorkspace])
	e.rd.Push(apptest.HookURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{acmeKey, defKey}, At: time.Now()})

	start := time.Now()
	rec := e.push(t, "d-1")
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":1`) {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	e.mc.Wait()
	if got := e.status(t, acmeKey); got != "merged" || time.Since(start) > time.Minute {
		t.Fatalf("acme card = %s after %v; want merged within a minute", got, time.Since(start))
	}
	if got := e.status(t, defKey); got != "verifying" {
		t.Fatalf("default workspace card = %s; another installation's push must not check it", got)
	}
	e.rd.Mu.Lock()
	defer e.rd.Mu.Unlock()
	for _, tok := range e.rd.Tokens {
		if tok != apptest.InstToken {
			t.Fatalf("read with %q, want the installation token", tok)
		}
	}
}

// TestWebhookTriggersNothingUnsigned: a missing, wrong or SHA-1-only signature answers 401,
// starts no read and does not record the delivery; nor does a body over 1 MiB, a replay or a
// request past the rate limit start anything.
func TestWebhookTriggersNothingUnsigned(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	body := pushBody("refs/heads/main", 7)
	for name, sig := range map[string]string{
		"missing":       "",
		"wrong secret":  signBody("other", body),
		"other body":    signBody(hookSecret, body+" "),
		"not hex":       "sha256=zz",
		"sha1 prefix":   "sha1=" + strings.TrimPrefix(signBody(hookSecret, body), "sha256="),
		"empty sha256=": "sha256=",
	} {
		if rec := e.send(t, "push", "d-1", body, sig); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// the legacy SHA-1 header alone is not accepted
	req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-GitHub-Delivery", "d-1")
	req.Header.Set("X-Hub-Signature", "sha1=0000")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("X-Hub-Signature only = %d", rec.Code)
	}

	big := `{"pad":"` + strings.Repeat("x", maxWebhookBody) + `"}`
	if rec := e.send(t, "push", "d-1", big, signBody(hookSecret, big)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body over 1 MiB = %d", rec.Code)
	}
	if n := e.reads(); n != 0 {
		t.Fatalf("reads after refused webhooks = %d, want 0", n)
	}

	// none of them recorded d-1: signed, it is taken; replayed, it is not
	if rec := e.push(t, "d-1"); rec.Code != http.StatusAccepted {
		t.Fatalf("signed push = %d %s", rec.Code, rec.Body)
	}
	n := e.reads()
	if n == 0 {
		t.Fatal("the signed push read nothing")
	}
	if rec := e.push(t, "d-1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("replay = %d %s", rec.Code, rec.Body)
	}
	if got := e.reads(); got != n {
		t.Fatalf("reads after the replay = %d, want %d", got, n)
	}
	if rec := e.push(t, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("no delivery id = %d", rec.Code)
	}
}

// TestWebhookBodyReplay: X-GitHub-Delivery is not signed, so a captured signed body sent again
// under a fresh delivery id is a duplicate that starts nothing; another body is taken.
func TestWebhookBodyReplay(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	if rec := e.push(t, "d-1"); rec.Code != http.StatusAccepted {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	n := e.reads()
	if rec := e.push(t, "d-2"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("the same body under a fresh delivery id = %d %s", rec.Code, rec.Body)
	}
	if got := e.reads(); got != n {
		t.Fatalf("reads after the replayed body = %d, want %d", got, n)
	}
	body := pushBodyAfter("refs/heads/main", 7, 3)
	if rec := e.send(t, "push", "d-3", body, signBody(hookSecret, body)); rec.Code != http.StatusAccepted {
		t.Fatalf("another push = %d %s", rec.Code, rec.Body)
	}
}

// TestWebhookEventShape: X-GitHub-Event is not signed, so a signed body whose shape is not the
// event it claims (a pull request sent as a push, a push as a pull request) answers 400, starts
// nothing and is not recorded, so the same body under its own event is still taken.
func TestWebhookEventShape(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	e.app.Files = []gitsrc.PullFile{{Filename: ".cardout.yaml"}}
	pull, push := pullBody("opened", 7, "Octo/Private"), pushBody("refs/heads/main", 7)
	for i, tc := range []struct{ event, body string }{
		{"push", pull},
		{"pull_request", push},
		{"push", `{"ref":"refs/heads/main","after":null}`},
		{"push", `[]`},
		{"pull_request", `{"action":"opened","pull_request":null}`},
	} {
		rec := e.send(t, tc.event, "m-"+jsonInt(int64(i)), tc.body, signBody(hookSecret, tc.body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%d: %s as %s = %d %s", i, tc.body, tc.event, rec.Code, rec.Body)
		}
	}
	if n := e.reads(); n != 0 {
		t.Fatalf("reads after mismatched events = %d, want 0", n)
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses after mismatched events = %+v, want none", got)
	}
	if rec := e.pull(t, "ok-1", pull); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":1`) {
		t.Fatalf("the pull request as itself = %d %s", rec.Code, rec.Body)
	}
	if rec := e.send(t, "push", "ok-2", push, signBody(hookSecret, push)); rec.Code != http.StatusAccepted {
		t.Fatalf("the push as itself = %d %s", rec.Code, rec.Body)
	}
}

// TestWebhookUnsignedFloodSparesSigned: unsigned webhooks past their address's limit answer
// 429, while a signed delivery from that address and an unsigned one from another go on.
func TestWebhookUnsignedFloodSparesSigned(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	e.hook.unsigned = ops.NewLimiter(ops.RateLimits{IP: 2}, nil, nil)
	body := pushBody("refs/heads/main", 7)
	from := func(remote, sig, delivery string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", delivery)
		req.Header.Set("X-Hub-Signature-256", sig)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	const flood = "203.0.113.9:4000"
	for i := range 2 {
		if rec := from(flood, "sha256=00", "u"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unsigned %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := from(flood, "sha256=00", "u"); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("unsigned past the limit = %d %s", rec.Code, rec.Body)
	}
	if rec := from("198.51.100.7:4000", "sha256=00", "u"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned from another address = %d %s", rec.Code, rec.Body)
	}
	for i := range 3 {
		body = pushBodyAfter("refs/heads/main", 7, 10+i)
		if rec := from(flood, signBody(hookSecret, body), "s-"+jsonInt(int64(i))); rec.Code != http.StatusAccepted {
			t.Fatalf("signed delivery %d during the flood = %d %s", i, rec.Code, rec.Body)
		}
	}
	if n := e.reads(); n == 0 {
		t.Fatal("the signed deliveries read nothing")
	}
}

// TestWebhookUnsignedGlobalCap: unsigned webhooks spread over many addresses, each under its own
// limit, answer 429 once together they pass the global cap, while a signed delivery goes on.
func TestWebhookUnsignedGlobalCap(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	e.hook.unsigned = ops.NewLimiter(ops.RateLimits{IP: 100}, nil, nil)
	e.hook.unsignedAll = ops.NewKeyed(3)
	body := pushBody("refs/heads/main", 7)
	from := func(remote, sig, delivery string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", delivery)
		req.Header.Set("X-Hub-Signature-256", sig)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	for i := range 3 {
		if rec := from("203.0.113."+jsonInt(int64(i+1))+":4000", "sha256=00", "u"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unsigned %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := from("198.51.100.7:4000", "sha256=00", "u")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("unsigned from a new address past the global cap = %d %s", rec.Code, rec.Body)
	}
	if rec := from("198.51.100.7:4000", signBody(hookSecret, body), "s-1"); rec.Code != http.StatusAccepted {
		t.Fatalf("signed delivery past the global cap = %d %s", rec.Code, rec.Body)
	}
}

// TestWebhookUnsignedBehindProxy: behind a trusted proxy each unsigned sender has its own bucket,
// read from X-Forwarded-For, so one sender's flood does not refuse another's.
func TestWebhookUnsignedBehindProxy(t *testing.T) {
	e := newHookEnv(t)
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	e.hook.unsigned = ops.NewLimiter(ops.RateLimits{IP: 1}, func(r *http.Request) bool { return surface.PeerIn(r, proxies) }, nil)
	from := func(client string) int {
		req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(`{}`))
		req.RemoteAddr = "10.0.0.2:4000"
		req.Header.Set("X-Forwarded-For", client)
		req.Header.Set("X-GitHub-Event", "push")
		req.Header.Set("X-GitHub-Delivery", "u")
		req.Header.Set("X-Hub-Signature-256", "sha256=00")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := from("203.0.113.9"); got != http.StatusUnauthorized {
		t.Fatalf("first sender = %d", got)
	}
	if got := from("203.0.113.9"); got != http.StatusTooManyRequests {
		t.Fatalf("first sender past its limit = %d", got)
	}
	if got := from("198.51.100.7"); got != http.StatusUnauthorized {
		t.Fatalf("second sender behind the same proxy = %d; want its own bucket", got)
	}
}

// flakyStore fails InstallationWorkspace while fail is set.
type flakyStore struct {
	store.Store
	fail atomic.Bool
}

func (f *flakyStore) InstallationWorkspace(ctx context.Context, id int64) (int64, error) {
	if f.fail.Load() {
		return 0, errors.New("database is locked")
	}
	return f.Store.InstallationWorkspace(ctx, id)
}

// TestWebhookRedeliveryAfterError: a delivery whose handling failed answers 500 and is not
// recorded, so its redelivery is handled; a redelivery of a handled one is a duplicate.
func TestWebhookRedeliveryAfterError(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	flaky := &flakyStore{Store: e.st}
	flaky.fail.Store(true)
	e.hook.st = flaky
	if rec := e.push(t, "d-1"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("push while the store fails = %d %s", rec.Code, rec.Body)
	}
	if n := e.reads(); n != 0 {
		t.Fatalf("reads after the failed push = %d, want 0", n)
	}
	flaky.fail.Store(false)
	if rec := e.push(t, "d-1"); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":1`) {
		t.Fatalf("redelivery after the error = %d %s", rec.Code, rec.Body)
	}
	n := e.reads()
	if n == 0 {
		t.Fatal("the redelivery read nothing")
	}
	if rec := e.push(t, "d-1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("redelivery of a handled delivery = %d %s", rec.Code, rec.Body)
	}
	if got := e.reads(); got != n {
		t.Fatalf("reads after the duplicate = %d, want %d", got, n)
	}
}

// TestWebhookIgnores: a ping, another event, a push to another branch, by an unlinked
// installation or without one starts nothing.
func TestWebhookIgnores(t *testing.T) {
	e := newHookEnv(t)
	apptest.PassedIn(t, e.st, e.repo[e.acme])
	if rec := e.send(t, "ping", "p-1", `{}`, signBody(hookSecret, `{}`)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "pong") {
		t.Fatalf("ping = %d %s", rec.Code, rec.Body)
	}
	if rec := e.send(t, "issues", "i-1", `{"action":"opened"}`, signBody(hookSecret, `{"action":"opened"}`)); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("issues = %d %s", rec.Code, rec.Body)
	}
	for i, body := range []string{
		pushBody("refs/heads/feature", 7),
		pushBody("refs/tags/v1", 7),
		pushBody("refs/heads/main", 8),
		`{"ref":"refs/heads/main","after":"` + apptest.SHA(2) + `","repository":{"full_name":"octo/private"}}`,
		strings.Replace(pushBody("refs/heads/main", 7), "Octo/Private", "octo/other", 1),
	} {
		rec := e.send(t, "push", "x-"+jsonInt(int64(i)), body, signBody(hookSecret, body))
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":0`) {
			t.Fatalf("push %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := e.send(t, "push", "bad-json", `{`, signBody(hookSecret, `{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON = %d", rec.Code)
	}
	if n := e.reads(); n != 0 {
		t.Fatalf("reads = %d, want 0", n)
	}
}

func pullBody(action string, installation int64, fullName string) string {
	return `{"action":"` + action + `","number":5,"pull_request":{"head":{"sha":"` + apptest.SHA(1) + `"}},` +
		`"repository":{"full_name":"` + fullName + `"},"installation":{"id":` + jsonInt(installation) + `}}`
}

func (e *hookEnv) pull(t *testing.T, delivery, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.send(t, "pull_request", delivery, body, signBody(hookSecret, body))
}

// guarded returns the statuses e's App was asked to set and forgets them.
func (e *hookEnv) guarded() []apptest.SetStatus {
	e.app.Mu.Lock()
	defer e.app.Mu.Unlock()
	got := e.app.Statuses
	e.app.Statuses = nil
	return got
}

func manyFiles(n int) []gitsrc.PullFile {
	files := make([]gitsrc.PullFile, n)
	for i := range files {
		files[i] = gitsrc.PullFile{Filename: "src/f" + jsonInt(int64(i)) + ".go"}
	}
	return files
}

// TestWebhookPullRequestGuard: an opened, synchronized or reopened pull request of a linked
// repository gets cardout/guard on the head GitHub names (not the payload's), judged on the files
// GitHub lists: a failure naming the rules file when one changes, is renamed or renamed away, in
// any directory and case, or when there are too many files to tell; a success otherwise.
func TestWebhookPullRequestGuard(t *testing.T) {
	long := strings.Repeat("deep/", 40) + ".cardout.yml"
	for name, tc := range map[string]struct {
		files   []gitsrc.PullFile
		changed int
		state   string
		desc    []string // substrings of the description
	}{
		"none":         {files: []gitsrc.PullFile{{Filename: "README.md"}, {Filename: "cardout.yaml"}, {Filename: ".cardout.yaml.bak"}}, state: "success"},
		"no files":     {state: "success"},
		"root":         {files: []gitsrc.PullFile{{Filename: "main.go"}, {Filename: ".cardout.yaml"}}, state: "failure", desc: []string{".cardout.yaml changes", "human must review"}},
		"nested case":  {files: []gitsrc.PullFile{{Filename: "svc/api/.CardOut.YML"}}, state: "failure", desc: []string{"svc/api/.CardOut.YML changes"}},
		"renamed to":   {files: []gitsrc.PullFile{{Filename: "a/.cardout.yaml", PreviousFilename: "a/rules.txt"}}, state: "failure", desc: []string{"a/.cardout.yaml changes"}},
		"renamed away": {files: []gitsrc.PullFile{{Filename: "old.yaml", PreviousFilename: ".cardout.yml"}}, state: "failure", desc: []string{".cardout.yml changes"}},
		"several":      {files: []gitsrc.PullFile{{Filename: "x/.cardout.yml"}, {Filename: "ok.go"}, {Filename: ".cardout.yaml"}, {Filename: "y/.Cardout.yaml"}}, state: "failure", desc: []string{"x/.cardout.yml +2 changes"}},
		"long path":    {files: []gitsrc.PullFile{{Filename: long}}, state: "failure", desc: []string{"…", "deep/.cardout.yml changes", "human must review"}},
		"over 3000":    {files: manyFiles(10), changed: gitsrc.MaxPullFiles + 1, state: "failure", desc: []string{"Over 3000 files", "human must review"}},
		"list too big": {files: manyFiles(gitsrc.MaxPullFiles + 1), changed: gitsrc.MaxPullFiles, state: "failure", desc: []string{"Over 3000 files"}},
	} {
		for _, action := range []string{"opened", "synchronize", "reopened"} {
			e := newHookEnv(t)
			e.app.Files, e.app.Changed = tc.files, tc.changed
			rec := e.pull(t, "d-"+action, pullBody(action, 7, "Octo/Private"))
			if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":1`) {
				t.Fatalf("%s %s = %d %s", name, action, rec.Code, rec.Body)
			}
			got := e.guarded()
			if len(got) != 1 {
				t.Fatalf("%s %s: statuses = %+v", name, action, got)
			}
			st := got[0]
			if st.SHA != apptest.SHA(9) || st.Token != apptest.InstToken || st.Repo != "octo/private" || st.Context != "cardout/guard" || st.State != tc.state {
				t.Fatalf("%s %s: status = %+v", name, action, st)
			}
			if n := utf8.RuneCountInString(st.Description); n == 0 || n > 140 {
				t.Fatalf("%s %s: description of %d characters: %q", name, action, n, st.Description)
			}
			for _, want := range tc.desc {
				if !strings.Contains(st.Description, want) {
					t.Fatalf("%s %s: description %q lacks %q", name, action, st.Description, want)
				}
			}
			if n := e.reads(); n != 0 {
				t.Fatalf("%s %s: a pull request started %d merge check reads", name, action, n)
			}
		}
	}
}

// TestWebhookPullRequestRetargetGuard: a pull request whose base changed (action edited with
// changes.base) gets cardout/guard again on its head, judged on the files GitHub now lists against
// the new base; an edit of only its title or body sets nothing.
func TestWebhookPullRequestRetargetGuard(t *testing.T) {
	e := newHookEnv(t)
	e.app.Files = []gitsrc.PullFile{{Filename: ".cardout.yaml"}}
	retarget := strings.Replace(pullBody("edited", 7, "Octo/Private"), `"number":5,`,
		`"number":5,"changes":{"base":{"ref":{"from":"feature"},"sha":{"from":"`+apptest.SHA(3)+`"}}},`, 1)
	rec := e.pull(t, "r-1", retarget)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":1`) {
		t.Fatalf("retarget = %d %s", rec.Code, rec.Body)
	}
	if got := e.guarded(); len(got) != 1 || got[0].State != "failure" || got[0].SHA != apptest.SHA(9) {
		t.Fatalf("statuses after the retarget = %+v", got)
	}
	for i, body := range []string{
		strings.Replace(pullBody("edited", 7, "Octo/Private"), `"number":5,`, `"number":5,"changes":{"title":{"from":"old"}},`, 1),
		strings.Replace(pullBody("edited", 7, "Octo/Private"), `"number":5,`, `"number":5,"changes":{"base":null},`, 1),
	} {
		rec := e.pull(t, "t-"+jsonInt(int64(i)), body)
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"status":"ignored"`) {
			t.Fatalf("edit %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses after a title edit = %+v, want none", got)
	}
}

// TestWebhookPullRequestIgnores: another action, an unlinked installation, a repository the
// workspace does not register or the installation does not cover, or no installation sets nothing.
func TestWebhookPullRequestIgnores(t *testing.T) {
	e := newHookEnv(t)
	e.app.Files = []gitsrc.PullFile{{Filename: ".cardout.yaml"}}
	for i, tc := range []struct{ body, want string }{
		{pullBody("closed", 7, "Octo/Private"), `"status":"ignored"`},
		{pullBody("edited", 7, "Octo/Private"), `"status":"ignored"`},
		{pullBody("opened", 8, "Octo/Private"), `"guards":0`},
		{pullBody("opened", 7, "octo/other"), `"guards":0`},
		{pullBody("opened", 7, "octo/issues"), `"guards":0`}, // covered, but not registered
		{`{"action":"opened","number":5,"pull_request":{},"repository":{"full_name":"octo/private"}}`, `"guards":0`},
		{strings.Replace(pullBody("opened", 7, "Octo/Private"), `"number":5`, `"number":0`, 1), `"guards":0`},
	} {
		rec := e.pull(t, "x-"+jsonInt(int64(i)), tc.body)
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%d = %d %s, want %s", i, rec.Code, rec.Body, tc.want)
		}
	}
	if rec := e.send(t, "pull_request", "bad-json", `{`, signBody(hookSecret, `{`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON = %d", rec.Code)
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses = %+v, want none", got)
	}

	// a repository the installation does not cover reads nothing either
	const uncovered = "https://github.com/octo/elsewhere"
	if _, err := e.st.CreateRepo(context.Background(), core.NewRepo{URL: uncovered, Workspace: e.acme}); err != nil {
		t.Fatal(err)
	}
	if rec := e.pull(t, "y-1", pullBody("opened", 7, "octo/elsewhere")); !strings.Contains(rec.Body.String(), `"guards":0`) {
		t.Fatalf("uncovered repository = %d %s", rec.Code, rec.Body)
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses = %+v, want none", got)
	}
}

// TestWebhookPullRequestGitHubFails: a failed GitHub call answers 500 and leaves the delivery
// unrecorded, so its redelivery sets the status; a rate limit pauses the installation, and a
// redelivery during the pause answers 500 without calling GitHub.
func TestWebhookPullRequestGitHubFails(t *testing.T) {
	e := newHookEnv(t)
	body := pullBody("synchronize", 7, "Octo/Private")
	e.app.Err = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if rec := e.pull(t, "d-1", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("pull request while GitHub fails = %d %s", rec.Code, rec.Body)
	}
	e.app.Err = nil
	if rec := e.pull(t, "d-1", body); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":1`) {
		t.Fatalf("redelivery = %d %s", rec.Code, rec.Body)
	}
	if got := e.guarded(); len(got) != 1 || got[0].State != "success" {
		t.Fatalf("statuses after the redelivery = %+v", got)
	}
	if rec := e.pull(t, "d-1", body); !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("replay of the handled delivery = %d %s", rec.Code, rec.Body)
	}

	until := time.Now().Add(time.Hour)
	e.app.Err = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
	body = pullBody("opened", 7, "Octo/Private") // another event, not a replay of the handled body
	if rec := e.pull(t, "d-2", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("rate-limited pull request = %d %s", rec.Code, rec.Body)
	}
	if got := e.tokens.PausedUntil(7); !got.Equal(until) {
		t.Fatalf("installation paused until %v, want %v", got, until)
	}
	e.app.Err = nil
	if rec := e.pull(t, "d-2", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("redelivery during the pause = %d %s", rec.Code, rec.Body)
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses during the pause = %+v", got)
	}
}

// TestWebhookInReadOnly: a push webhook to a read-only workspace still runs its merge check,
// which marks the landed card merged, while the workspace refuses other writes.
func TestWebhookInReadOnly(t *testing.T) {
	e := newHookEnv(t)
	key := apptest.PassedIn(t, e.st, e.repo[e.acme])
	e.rd.Push(apptest.HookURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{key}, At: time.Now()})
	apptest.ExecAt(t, e.dbPath, "UPDATE workspaces SET state = 'read_only' WHERE slug = 'acme'")
	acme := store.InWorkspace(context.Background(), e.acme)
	if _, err := e.st.Comment(acme, key, "hi", apptest.Worker); core.CodeOf(err) != core.ReadOnly {
		t.Fatalf("comment = %v, want read_only", err)
	}

	if rec := e.push(t, "ro-1"); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":1`) {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	e.mc.Wait()
	if got := e.status(t, key); got != "merged" {
		t.Fatalf("card = %s, want merged", got)
	}
}

// TestWebhookSkipsClosedRepo: a push to, or a pull request of, a repository no admin approved
// starts no read, asks GitHub for no token and sets no status.
func TestWebhookSkipsClosedRepo(t *testing.T) {
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		t.Run(state, func(t *testing.T) {
			e := newHookEnv(t)
			apptest.PassedIn(t, e.st, e.repo[e.acme])
			apptest.Review(t, e.dbPath, e.repo[e.acme], state)
			if rec := e.push(t, "d-1"); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":0`) {
				t.Errorf("push = %d %s", rec.Code, rec.Body)
			}
			if rec := e.pull(t, "d-2", pullBody("opened", 7, "Octo/Private")); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":0`) {
				t.Errorf("pull request = %d %s", rec.Code, rec.Body)
			}
			if n, set := e.reads(), e.guarded(); n != 0 || len(set) != 0 || e.app.Mints != 0 {
				t.Errorf("reads = %d, statuses = %v, tokens = %d, want none", n, set, e.app.Mints)
			}
		})
	}
}
