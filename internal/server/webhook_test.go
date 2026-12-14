package server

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
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

const (
	hookSecret = "whsec_test"
	hookURL    = "https://github.com/octo/private" // private: only the installation token reads it
)

// hookEnv is the webhook handler over a SQLite store holding the default workspace and acme,
// to which installation 7 is linked; both register hookURL.
type hookEnv struct {
	st   store.Store
	rd   *installReader
	mc   *MergeChecker
	hook *webhooks
	app  *fakeApp // both the merge check's and the webhook's App
	h    http.Handler
	acme int64
	repo map[int64]string // workspace -> its repo of hookURL

	dbPath string
}

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := openStoreAt(t, path, sqlstore.WithSecret(box))
	execAt(t, path, "INSERT INTO workspaces (slug, name, created_at) VALUES ('acme', 'Acme', 't')")
	acme, err := raw.WorkspaceID(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.LinkInstallation(ctx, acme, core.Installation{ID: 7, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	b := NewBroker(zerolog.Nop())
	e := &hookEnv{st: Notifying(raw, b), acme: acme, repo: map[int64]string{}, dbPath: path,
		rd: &installReader{fakeReader: newFakeReader(), private: map[string]bool{hookURL: true}}}
	e.mc = NewMergeChecker(e.st, e.rd, b, zerolog.Nop())
	e.app = &fakeApp{}
	e.mc.creds.app = newAppTokens(e.app)
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	e.hook = registerWebhook(r, e.st, e.mc, e.app, hookSecret, nil, zerolog.Nop())
	e.h = r
	for _, ws := range []int64{core.DefaultWorkspace, acme} {
		repo, err := e.st.CreateRepo(ctx, core.NewRepo{URL: hookURL, Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		e.repo[ws] = repo.Hash
	}
	e.rd.push(hookURL, gitsrc.Commit{SHA: sha(1), At: time.Now().Add(-time.Hour)})
	return e
}

// passed files a task in repo, moves it to verifying on base sha(1) and passes it.
func passedIn(t *testing.T, st store.Store, repo string) string {
	t.Helper()
	ctx := context.Background()
	c, err := st.CreateCard(ctx, core.NewCard{Repo: repo, Type: "task", Subject: "task", AC: []string{"done"}}, worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.QueueCard(ctx, c.Key, "", worker); err != nil {
		t.Fatal(err)
	}
	c, err = st.PickCard(ctx, c.Key, nil, worker)
	if err != nil {
		t.Fatal(err)
	}
	by := worker
	by.Token = c.PickToken
	for _, to := range []string{"planning", "processing", "verifying"} {
		if _, err := st.SetStatus(ctx, c.Key, to, "to "+to, by); err != nil {
			t.Fatal(err)
		}
	}
	base := sha(1)
	if err := st.SetVerifyBase(ctx, c.Key, &base); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PassCard(ctx, c.Key, "green", by); err != nil {
		t.Fatal(err)
	}
	return c.Key
}

func signBody(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func pushBody(ref string, installation int64) string {
	return `{"ref":"` + ref + `","repository":{"full_name":"Octo/Private","default_branch":"main"},"installation":{"id":` +
		jsonInt(installation) + `}}`
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

// send posts body as webhook event with delivery id, signed with sig ("" sends no signature).
func (e *hookEnv) send(t *testing.T, event, delivery, body, sig string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(body))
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
	e.mc.pool.wait()
	e.rd.mu.Lock()
	defer e.rd.mu.Unlock()
	return len(e.rd.tokens)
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
	acmeKey := passedIn(t, e.st, e.repo[e.acme])
	defKey := passedIn(t, e.st, e.repo[core.DefaultWorkspace])
	e.rd.push(hookURL, gitsrc.Commit{SHA: sha(2), Trailers: []string{acmeKey, defKey}, At: time.Now()})

	start := time.Now()
	rec := e.push(t, "d-1")
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"checks":1`) {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	e.mc.pool.wait()
	if got := e.status(t, acmeKey); got != "merged" || time.Since(start) > time.Minute {
		t.Fatalf("acme card = %s after %v; want merged within a minute", got, time.Since(start))
	}
	if got := e.status(t, defKey); got != "verifying" {
		t.Fatalf("default workspace card = %s; another installation's push must not check it", got)
	}
	e.rd.mu.Lock()
	defer e.rd.mu.Unlock()
	for _, tok := range e.rd.tokens {
		if tok != instToken {
			t.Fatalf("read with %q, want the installation token", tok)
		}
	}
}

// TestWebhookTriggersNothingUnsigned: a missing, wrong or SHA-1-only signature answers 401,
// starts no read and does not record the delivery; nor does a body over 1 MiB, a replay or a
// request past the rate limit start anything.
func TestWebhookTriggersNothingUnsigned(t *testing.T) {
	e := newHookEnv(t)
	passedIn(t, e.st, e.repo[e.acme])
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
	req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(body))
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

// TestWebhookUnsignedFloodSparesSigned: unsigned webhooks past their address's limit answer
// 429, while a signed delivery from that address and an unsigned one from another go on.
func TestWebhookUnsignedFloodSparesSigned(t *testing.T) {
	e := newHookEnv(t)
	passedIn(t, e.st, e.repo[e.acme])
	e.hook.unsigned = &limiter{ip: newKeyed(2)}
	body := pushBody("refs/heads/main", 7)
	from := func(remote, sig, delivery string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(body))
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
	passedIn(t, e.st, e.repo[e.acme])
	e.hook.unsigned = &limiter{ip: newKeyed(100)}
	e.hook.unsignedAll = newKeyed(3)
	body := pushBody("refs/heads/main", 7)
	from := func(remote, sig, delivery string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(body))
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
	svc := &service{cfg: ServiceConfig{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}}
	e.hook.unsigned = &limiter{ip: newKeyed(1), service: svc}
	from := func(client string) int {
		req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(`{}`))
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
	passedIn(t, e.st, e.repo[e.acme])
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
	passedIn(t, e.st, e.repo[e.acme])
	if rec := e.send(t, "ping", "p-1", `{}`, signBody(hookSecret, `{}`)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "pong") {
		t.Fatalf("ping = %d %s", rec.Code, rec.Body)
	}
	if rec := e.send(t, "issues", "i-1", `{}`, signBody(hookSecret, `{}`)); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "ignored") {
		t.Fatalf("issues = %d %s", rec.Code, rec.Body)
	}
	for i, body := range []string{
		pushBody("refs/heads/feature", 7),
		pushBody("refs/tags/v1", 7),
		pushBody("refs/heads/main", 8),
		`{"ref":"refs/heads/main","repository":{"full_name":"octo/private"}}`,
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

// TestMergeCheckCountsOnlyItsHash: with the same URL in two workspaces, a commit marks only the
// card whose key, with its repository's hash, is in the trailer.
func TestMergeCheckCountsOnlyItsHash(t *testing.T) {
	e := newHookEnv(t)
	token := ownToken
	ctx := context.Background()
	// the default workspace's copy reads with a token of its own, so polling checks both
	if _, err := e.st.UpdateRepo(ctx, e.repo[core.DefaultWorkspace], core.RepoPatch{SetToken: true, Token: &token}); err != nil {
		t.Fatal(err)
	}
	e.rd.private = map[string]bool{}
	acmeKey := passedIn(t, e.st, e.repo[e.acme])
	defKey := passedIn(t, e.st, e.repo[core.DefaultWorkspace])
	e.rd.push(hookURL, gitsrc.Commit{SHA: sha(2), Trailers: []string{acmeKey}, At: time.Now()})
	e.mc.checkAll(ctx)
	if got := e.status(t, acmeKey); got != "merged" {
		t.Fatalf("acme card = %s, want merged", got)
	}
	if got := e.status(t, defKey); got != "verifying" {
		t.Fatalf("default card = %s; a trailer of another hash must not merge it", got)
	}
}

// blockingReader blocks every Probe of the URLs in slow until release is closed, counting how
// many run at once.
type blockingReader struct {
	*fakeReader
	slow    map[string]bool
	release chan struct{}
	running atomic.Int32
	peak    atomic.Int32
}

func (b *blockingReader) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	if b.slow[src.URL] {
		n := b.running.Add(1)
		defer b.running.Add(-1)
		for {
			p := b.peak.Load()
			if n <= p || b.peak.CompareAndSwap(p, n) {
				break
			}
		}
		select {
		case <-b.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return b.fakeReader.Probe(ctx, src)
}

// TestWorkerShareKeepsWorkspacesApart: while every check of a workspace with many slow
// repositories hangs, at most its share run at once, and another workspace's check still runs
// and merges its card.
func TestWorkerShareKeepsWorkspacesApart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cardout.db")
	raw := openStoreAt(t, path)
	execAt(t, path, "INSERT INTO workspaces (slug, name, created_at) VALUES ('busy', 'Busy', 't')")
	busy, err := raw.WorkspaceID(ctx, "busy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.AssignPlan(ctx, "busy", "unlimited"); err != nil {
		t.Fatal(err)
	}
	b := NewBroker(zerolog.Nop())
	st := Notifying(raw, b)
	rd := &blockingReader{fakeReader: newFakeReader(), slow: map[string]bool{}, release: make(chan struct{})}
	mc := NewMergeChecker(st, rd, b, zerolog.Nop())
	const share = 3
	mc.pool = newFairPool(share)
	for i := range 10 {
		u := "https://github.com/busy/r" + jsonInt(int64(i))
		repo, err := st.CreateRepo(ctx, core.NewRepo{URL: u, Workspace: busy})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateCard(ctx, core.NewCard{Repo: repo.Hash, Type: "task", Subject: "open"}, worker); err != nil {
			t.Fatal(err)
		}
		rd.slow[u] = true
	}
	const calm = "https://github.com/calm/repo"
	repo, err := st.CreateRepo(ctx, core.NewRepo{URL: calm})
	if err != nil {
		t.Fatal(err)
	}
	rd.push(calm, gitsrc.Commit{SHA: sha(1), At: time.Now().Add(-time.Hour)})
	key := passedIn(t, st, repo.Hash)
	rd.push(calm, gitsrc.Commit{SHA: sha(2), Trailers: []string{key}, At: time.Now()})

	loop, stop := context.WithCancel(ctx)
	defer stop()
	mc.dispatchDue(loop)
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := st.GetCard(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if c.Status == "merged" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("calm card = %s while busy's checks hang; want merged", c.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := rd.running.Load(); got != share {
		t.Fatalf("busy checks running = %d, want its share %d", got, share)
	}
	// a second tick while they hang queues none of them again
	mc.dispatchDue(loop)
	close(rd.release)
	mc.pool.wait()
	if got := rd.peak.Load(); got != share {
		t.Fatalf("busy checks at once = %d, want at most %d", got, share)
	}
}

func TestFairPool(t *testing.T) {
	p := newFairPool(0)
	if p.share != DefaultWorkerShare {
		t.Fatalf("share = %d, want the default %d", p.share, DefaultWorkerShare)
	}
	ctx := context.Background()
	gate, started := make(chan struct{}), make(chan struct{}, 2)
	var mu sync.Mutex
	runs := 0
	job := func() {
		started <- struct{}{}
		<-gate
		mu.Lock()
		runs++
		mu.Unlock()
	}
	if !p.run(ctx, 1, "k", false, job) {
		t.Fatal("first run not started")
	}
	<-started // a rerun asked for before the job starts is the job itself
	if p.run(ctx, 1, "k", false, job) {
		t.Fatal("a busy key started again")
	}
	if p.run(ctx, 1, "k", true, job) {
		t.Fatal("a busy key with rerun started a second job")
	}
	close(gate)
	p.wait()
	if runs != 2 {
		t.Fatalf("runs = %d, want 2 (the job, then once more for the rerun)", runs)
	}

	// a job still waiting for a slot when ctx ends does not run
	cctx, cancel := context.WithCancel(ctx)
	hold, holding := make(chan struct{}), make(chan struct{})
	p = newFairPool(1)
	p.run(cctx, 1, "a", false, func() { close(holding); <-hold })
	<-holding // "a" has the only slot, so "b" can only wait for it
	var ran atomic.Bool
	p.run(cctx, 1, "b", false, func() { ran.Store(true) })
	cancel()
	close(hold)
	p.wait()
	if ran.Load() {
		t.Fatal("a job ran after its context ended")
	}
}

// TestRateLimitPausesOnlyItsInstallation: a rate limit on an installation's token pauses the
// reads of its repositories until it ends, without calling GitHub, while a repository reading
// with another token goes on.
func TestRateLimitPausesOnlyItsInstallation(t *testing.T) {
	e := newHookEnv(t)
	ctx := context.Background()
	token := ownToken
	def := e.repo[core.DefaultWorkspace]
	if _, err := e.st.UpdateRepo(ctx, def, core.RepoPatch{SetToken: true, Token: &token}); err != nil {
		t.Fatal(err)
	}
	e.rd.private = map[string]bool{}
	acme := e.repo[e.acme]
	actx := store.InWorkspace(ctx, e.acme)
	until := time.Now().Add(time.Hour)
	e.rd.setErr(hookURL, &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until})
	if err := e.mc.CheckRepo(actx, acme); err != nil {
		t.Fatal(err)
	}
	if got := e.mc.creds.app.pausedUntil(7); !got.Equal(until) {
		t.Fatalf("installation 7 paused until %v, want %v", got, until)
	}
	e.rd.setErr(hookURL, nil)
	before := len(e.rd.probed())
	if err := e.mc.CheckRepo(actx, acme); err != nil {
		t.Fatal(err)
	}
	r, err := store.FindRepo(actx, e.st, acme)
	if err != nil || r.ReadStatus != core.ReadUnreadable || !strings.Contains(deref(r.LastReadError), gitsrc.ReasonRateLimited) {
		t.Fatalf("paused repo = %s %q, %v", r.ReadStatus, deref(r.LastReadError), err)
	}
	if got := len(e.rd.probed()); got != before {
		t.Fatalf("probes while paused = %d, want %d", got, before)
	}
	// the repository of another credential reads on
	if err := e.mc.CheckRepo(ctx, def); err != nil {
		t.Fatal(err)
	}
	if got := len(e.rd.probed()); got != before+1 {
		t.Fatalf("probes of the other repo = %d, want %d", got, before+1)
	}
	// a pause ends on its own
	e.mc.creds.app.now = func() time.Time { return until.Add(time.Second) }
	if got := e.mc.creds.app.pausedUntil(7); !got.IsZero() {
		t.Fatalf("pause after its end = %v", got)
	}
	e.mc.creds.app.pause(9, time.Time{})
	if got := e.mc.creds.app.pausedUntil(9); !got.Equal(until.Add(time.Second + appPauseDefault)) {
		t.Fatalf("pause without an end = %v", got)
	}
}

// TestWebhookThroughTheGates: GitHub reaches the webhook without a credential in service mode
// and, with the App set, from a remote peer in public mode; without the App it stays closed.
func TestWebhookThroughTheGates(t *testing.T) {
	post := func(h http.Handler, host, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, webhookPath, strings.NewReader(`{}`))
		req.Host, req.RemoteAddr = host, remote
		req.Header.Set("X-GitHub-Event", "ping")
		req.Header.Set("X-GitHub-Delivery", "g-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	signatureRefused := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "signature")
	}

	// GitHub's deliveries come without a credential: the per-address cap does not count them
	svc := newTestServer(zerolog.Nop(), openStore(t), WithGitHubApp(&fakeApp{}, hookSecret), WithPublicURL(svcPublic),
		WithService(ServiceConfig{Token: svcToken, Owner: svcOwner}), WithRateLimits(RateLimits{IP: 1}))
	for i := range 3 {
		if rec := post(serviceGate(svc), svcHost, "203.0.113.9:4000"); !signatureRefused(rec) {
			t.Fatalf("service mode, delivery %d = %d %s; want the webhook's own signature check", i, rec.Code, rec.Body)
		}
	}

	const public = "https://cards.example.com"
	for _, app := range []bool{true, false} {
		opts := []Option{WithPublicURL(public)}
		if app {
			opts = append(opts, WithGitHubApp(&fakeApp{}, hookSecret))
		}
		h, err := remoteGate(newTestServer(zerolog.Nop(), openStore(t), opts...), public, app, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		rec := post(h, "cards.example.com", "203.0.113.9:4000")
		if app && !signatureRefused(rec) || !app && rec.Code != http.StatusNotFound {
			t.Fatalf("public mode, app %v = %d %s", app, rec.Code, rec.Body)
		}
	}
}

func pullBody(action string, installation int64, fullName string) string {
	return `{"action":"` + action + `","number":5,"pull_request":{"head":{"sha":"` + sha(1) + `"}},` +
		`"repository":{"full_name":"` + fullName + `"},"installation":{"id":` + jsonInt(installation) + `}}`
}

func (e *hookEnv) pull(t *testing.T, delivery, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.send(t, "pull_request", delivery, body, signBody(hookSecret, body))
}

// guarded returns the statuses e's App was asked to set and forgets them.
func (e *hookEnv) guarded() []setStatus {
	e.app.mu.Lock()
	defer e.app.mu.Unlock()
	got := e.app.statuses
	e.app.statuses = nil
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
			e.app.files, e.app.changed = tc.files, tc.changed
			rec := e.pull(t, "d-"+action, pullBody(action, 7, "Octo/Private"))
			if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"guards":1`) {
				t.Fatalf("%s %s = %d %s", name, action, rec.Code, rec.Body)
			}
			got := e.guarded()
			if len(got) != 1 {
				t.Fatalf("%s %s: statuses = %+v", name, action, got)
			}
			st := got[0]
			if st.sha != sha(9) || st.token != instToken || st.repo != "octo/private" || st.Context != "cardout/guard" || st.State != tc.state {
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

// TestWebhookPullRequestIgnores: another action, an unlinked installation, a repository the
// workspace does not register or the installation does not cover, or no installation sets nothing.
func TestWebhookPullRequestIgnores(t *testing.T) {
	e := newHookEnv(t)
	e.app.files = []gitsrc.PullFile{{Filename: ".cardout.yaml"}}
	for i, tc := range []struct{ body, want string }{
		{pullBody("closed", 7, "Octo/Private"), `"status":"ignored"`},
		{pullBody("edited", 7, "Octo/Private"), `"status":"ignored"`},
		{pullBody("opened", 8, "Octo/Private"), `"guards":0`},
		{pullBody("opened", 7, "octo/other"), `"guards":0`},
		{pullBody("opened", 7, "octo/issues"), `"guards":0`}, // covered, but not registered
		{`{"action":"opened","number":5,"repository":{"full_name":"octo/private"}}`, `"guards":0`},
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
	e.app.err = &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if rec := e.pull(t, "d-1", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("pull request while GitHub fails = %d %s", rec.Code, rec.Body)
	}
	e.app.err = nil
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
	e.app.err = &gitsrc.ReadError{Reason: gitsrc.ReasonRateLimited, Until: until}
	if rec := e.pull(t, "d-2", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("rate-limited pull request = %d %s", rec.Code, rec.Body)
	}
	if got := e.mc.creds.app.pausedUntil(7); !got.Equal(until) {
		t.Fatalf("installation paused until %v, want %v", got, until)
	}
	e.app.err = nil
	if rec := e.pull(t, "d-2", body); rec.Code != http.StatusInternalServerError {
		t.Fatalf("redelivery during the pause = %d %s", rec.Code, rec.Body)
	}
	if got := e.guarded(); len(got) != 0 {
		t.Fatalf("statuses during the pause = %+v", got)
	}
}
