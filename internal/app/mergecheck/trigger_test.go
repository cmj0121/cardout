package mergecheck

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/app/repocreds"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

// TestTrigger: a trigger checks the repository at once, whatever its merge interval, and merges
// the card whose trailer landed; a repository without an open card is not read, and nothing
// starts once the checker has drained.
func TestTrigger(t *testing.T) {
	e := newMCEnv(t, "version: 1\nmerge_check:\n  interval: 60m\n")
	e.rd.Push(apptest.RepoURL, e.commit(1))
	base := apptest.SHA(1)
	e.check(t) // the interval now holds back the schedule
	probes := len(e.rd.Probed())
	if !e.mc.Trigger(core.DefaultWorkspace, apptest.RepoA) {
		t.Fatal("a trigger was refused")
	}
	e.mc.Wait()
	if n := len(e.rd.Probed()); n != probes {
		t.Fatalf("a repository without an open card was read %d times", n-probes)
	}

	key := e.passed(t, &base)
	e.rd.Push(apptest.RepoURL, e.commit(2, key))
	e.mc.checkAll(e.ctx)
	if c := e.card(t, key); c.Status != "verifying" {
		t.Fatalf("within the interval the schedule left the card %s, want verifying", c.Status)
	}
	if !e.mc.Trigger(core.DefaultWorkspace, apptest.RepoA) {
		t.Fatal("a trigger was refused")
	}
	e.mc.Wait()
	if c := e.card(t, key); c.Status != "merged" {
		t.Fatalf("after the trigger the card is %s, want merged", c.Status)
	}

	e.mc.Drain()
	if e.mc.Trigger(core.DefaultWorkspace, apptest.RepoA) {
		t.Fatal("a drained checker took a trigger")
	}
}

// TestRecordBase: a card entering verifying takes the default-branch head as its verify base;
// when the head cannot be read it takes the scan cursor, and none when there is no cursor yet.
// A card in any other status is left as it is.
func TestRecordBase(t *testing.T) {
	e := newMCEnv(t, "")
	file := func() core.Card {
		t.Helper()
		c, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "task", AC: []string{"done"}}, apptest.Worker)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.QueueCard(e.ctx, c.Key, "", apptest.Worker); err != nil {
			t.Fatal(err)
		}
		return c
	}
	down := &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}

	queued := file()
	if c := e.mc.RecordBase(e.ctx, e.card(t, queued.Key)); c.VerifyBase != nil {
		t.Fatalf("a queued card took the verify base %s", *c.VerifyBase)
	}

	// no head to read and no cursor yet: no base
	first := file()
	e.pickToVerifying(t, first.Key)
	e.rd.SetErr(apptest.RepoURL, down)
	if c := e.mc.RecordBase(e.ctx, e.card(t, first.Key)); c.VerifyBase != nil {
		t.Fatalf("without a head or a cursor the verify base = %s", *c.VerifyBase)
	}
	e.rd.SetErr(apptest.RepoURL, nil)

	// the head of the default branch
	e.rd.Push(apptest.RepoURL, e.commit(1))
	if c := e.mc.RecordBase(e.ctx, e.card(t, first.Key)); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("verify base = %v, want the head %s", c.VerifyBase, apptest.SHA(1))
	}
	if c := e.card(t, first.Key); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("stored verify base = %v", c.VerifyBase)
	}

	// a scan leaves its cursor at commit 2; with the head unreadable the next card takes it
	e.passed(t, nil)
	e.rd.Push(apptest.RepoURL, e.commit(2))
	e.check(t)
	if r := e.repo(t); r.CursorSHA != apptest.SHA(2) {
		t.Fatalf("cursor = %q, want %s", r.CursorSHA, apptest.SHA(2))
	}
	e.rd.Push(apptest.RepoURL, e.commit(3))
	second := file()
	e.pickToVerifying(t, second.Key)
	e.rd.SetErr(apptest.RepoURL, down)
	if c := e.mc.RecordBase(e.ctx, e.card(t, second.Key)); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(2) {
		t.Fatalf("verify base with the head unreadable = %v, want the cursor %s", c.VerifyBase, apptest.SHA(2))
	}
}

// TestRereadLogin: after a sign-in, every repository borrowing that account's token is read
// again in the background, and no other.
func TestRereadLogin(t *testing.T) {
	ctx := context.Background()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := published(apptest.OpenStoreAt(t, t.TempDir()+"/cardout.db", sqlstore.WithSecret(box)))
	if _, err := st.SignIn(ctx, core.GitHubAccount{UserID: 583231, Login: "octocat", Token: apptest.AccessToken}, time.Hour); err != nil {
		t.Fatal(err)
	}
	login := "octocat"
	for _, u := range []string{"https://github.com/octo/a", "https://github.com/octo/b"} {
		if _, err := st.CreateRepo(ctx, core.NewRepo{URL: u, TokenLogin: &login}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/octo/own"}); err != nil {
		t.Fatal(err)
	}
	rd := apptest.NewReader()
	logs := &apptest.LogBuf{}
	mc := New(st, rd, repocreds.New(st, nil, nil), zerolog.New(logs))
	mc.RereadLogin(ctx, "nobody")
	mc.RereadLogin(ctx, "octocat")
	mc.Drain()
	read := map[string]string{}
	for _, src := range rd.Probed() {
		read[src.URL] = src.Token
	}
	if len(read) != 2 || read["https://github.com/octo/a"] != apptest.AccessToken || read["https://github.com/octo/b"] != apptest.AccessToken {
		t.Fatalf("re-read = %v, want the two repositories borrowing octocat's token", read)
	}
	if l := logs.String(); !strings.Contains(l, `"login":"octocat"`) || !strings.Contains(l, `"repos":2`) || strings.Contains(l, "nobody") {
		t.Fatalf("logs = %s", l)
	}

	// a store that cannot list its repositories is logged, and nothing is read
	mc = New(brokenList{st}, rd, repocreds.New(st, nil, nil), zerolog.New(logs))
	mc.RereadLogin(ctx, "octocat")
	mc.dispatchDue(ctx)
	mc.Drain()
	if l := logs.String(); !strings.Contains(l, "re-read for a sign-in: list repositories") || !strings.Contains(l, "merge check: list repositories") {
		t.Fatalf("logs = %s", l)
	}
	if n := len(rd.Probed()); n != 2 {
		t.Fatalf("probes = %d, want none after the first two", n)
	}
}

// brokenList is a store that cannot list the readable repositories.
type brokenList struct{ store.Store }

func (brokenList) ListReadable(context.Context) ([]core.Repo, error) {
	return nil, &core.Error{Code: core.Busy, Message: "busy"}
}

type requestKey struct{}

// TestCounterAndRequestLog: each read reports ok, unreadable or error to the counter, and what
// a read logs for a request goes to that request's logger.
func TestCounterAndRequestLog(t *testing.T) {
	e := newMCEnv(t, "")
	var counted []string
	background, request := &apptest.LogBuf{}, &apptest.LogBuf{}
	reqLogger := zerolog.New(request)
	mc := New(e.st, e.rd, repocreds.New(e.st, nil, nil), zerolog.New(background),
		WithCounter(func(result string) { counted = append(counted, result) }),
		WithRequestLog(func(ctx context.Context, fallback *zerolog.Logger) *zerolog.Logger {
			if ctx.Value(requestKey{}) == nil {
				return fallback
			}
			return &reqLogger
		}))
	e.rd.Push(apptest.RepoURL, e.commit(1))
	base := apptest.SHA(1)
	key := e.passed(t, &base)
	e.rd.Push(apptest.RepoURL, e.commit(2, key))

	inRequest := context.WithValue(e.ctx, requestKey{}, true)
	if _, ok, err := mc.Refresh(inRequest, apptest.RepoA); err != nil || !ok {
		t.Fatalf("Refresh = %v, %v", ok, err)
	}
	if l := request.String(); !strings.Contains(l, `"message":"merge check"`) || !strings.Contains(l, key) {
		t.Fatalf("the request's log = %s", l)
	}
	if l := background.String(); strings.Contains(l, `"message":"merge check"`) {
		t.Fatalf("the background log took the request's line: %s", l)
	}
	e.rd.SetErr(apptest.RepoURL, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	if _, ok, err := mc.Refresh(e.ctx, apptest.RepoA); err != nil || ok {
		t.Fatalf("Refresh of an unreadable repository = %v, %v", ok, err)
	}
	if _, _, err := mc.Refresh(e.ctx, "NOPE0000"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("Refresh of an unknown repository = %v", err)
	}
	if got := strings.Join(counted, ","); got != ResultOK+","+ResultUnreadable+","+ResultError {
		t.Fatalf("counted = %s", got)
	}
}

// TestRecordBaseHandedOver: the card RecordBase returns still says its move handed it over, also when the next
// agent has picked it by then.
func TestRecordBaseHandedOver(t *testing.T) {
	e := newMCEnv(t, "")
	e.rd.Push(apptest.RepoURL, e.commit(1))
	c, err := e.st.CreateCard(e.ctx, core.NewCard{Repo: apptest.RepoA, Type: "task", Subject: "task", AC: []string{"done"},
		Steps: &core.Steps{Verify: &core.StepSetting{Agent: new("codex")}}}, apptest.Worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.QueueCard(e.ctx, c.Key, "", apptest.Worker); err != nil {
		t.Fatal(err)
	}
	by := core.Actor{Kind: "agent", Name: "claude"}
	picked, err := e.st.PickCard(e.ctx, c.Key, nil, by)
	if err != nil {
		t.Fatal(err)
	}
	by.Token = picked.PickToken
	if _, err := e.st.LinkCard(e.ctx, c.Key, new("feat/x"), nil, by); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		if c, err = e.st.SetStatus(e.ctx, c.Key, to, to, by); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.PickCard(e.ctx, c.Key, nil, core.Actor{Kind: "agent", Name: "codex"}); err != nil {
		t.Fatal(err)
	}
	c = e.mc.RecordBase(e.ctx, c)
	if !c.HandedOver || c.Pick == nil || c.Pick.Agent != "codex" || c.VerifyBase == nil {
		t.Fatalf("handedOver %v, pick %+v, base %v; want it handed over, held by codex, with a base", c.HandedOver, c.Pick, c.VerifyBase)
	}
	if e.card(t, c.Key).HandedOver {
		t.Fatal("handedOver was stored")
	}
}
