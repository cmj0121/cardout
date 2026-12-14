package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
)

func TestServerRunsTheIssueSync(t *testing.T) {
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	st := apptest.OpenStoreAt(t, filepath.Join(t.TempDir(), "cardout.db"), sqlstore.WithSecret(box))
	bg := context.Background()
	token := apptest.OwnToken
	repo, err := st.CreateRepo(bg, core.NewRepo{URL: "https://github.com/octo/issues", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	out, err := st.ImportIssues(bg, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 4, URL: "https://github.com/octo/issues/issues/4"}, Type: "task", Subject: "crash"}}, apptest.Ada)
	if err != nil {
		t.Fatal(err)
	}
	key := out.Imported[0].Key
	api := apptest.NewIssueAPI()
	ctx, cancel := context.WithCancel(bg)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	h := newTestServer(zerolog.Nop(), st, WithGitHubAPI(api), WithMergeCheck(ctx, &wg))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cards/"+key+"/comments", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("comment = %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		api.Mu.Lock()
		n := len(api.Calls)
		api.Mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not sync the comment")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := api.Take(); len(got) != 1 || !strings.HasPrefix(got[0], "comment #4 ") || !strings.HasSuffix(got[0], "\n\nhello") {
		t.Fatalf("calls = %q", got)
	}
}

func TestWithMergeCheckJoinsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithMergeCheck(ctx, &wg))
	cancel()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("merge check loop not joined after cancel")
	}
}

// TestStatusRecordsVerifyBase: the move to verifying records the default-branch head, and a card
// that comes back to verifying, by its holder or an unblock, keeps the base it first recorded.
func TestStatusRecordsVerifyBase(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1)})
	srv := mcpServerWith(t, rd)
	sess := mcpSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", a("url", apptest.RepoURL))
	key := call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
	k := func(kv ...any) map[string]any { return a(append([]any{"key", key}, kv...)...) }
	call[cardsOut](t, sess, "card_queue", k())
	tok := call[pickOut](t, sess, "card_pick", k()).PickToken
	h := func(kv ...any) map[string]any { return k(append([]any{"pick_token", tok}, kv...)...) }
	var c core.Card
	for _, to := range []string{"planning", "processing", "verifying"} {
		c = call[core.Card](t, sess, "card_status", h("to", to, "text", "to "+to))
		if to != "verifying" && c.VerifyBase != nil {
			t.Fatalf("%s: verify base %v", to, *c.VerifyBase)
		}
	}
	if c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("verify base = %v", c.VerifyBase)
	}

	call[core.Card](t, sess, "card_fail", h("text", "red"))
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(2)})
	if c = call[core.Card](t, sess, "card_status", h("to", "verifying", "text", "again")); c.VerifyBase == nil || *c.VerifyBase != apptest.SHA(1) {
		t.Fatalf("re-entered verify base = %v", c.VerifyBase)
	}

	call[core.Card](t, sess, "card_block", h("text", "stuck"))
	rd.SetErr(apptest.RepoURL, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(`{"to":"verifying","text":"retry"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("unblock = %d", res.StatusCode)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": key}); got.Status != "verifying" || got.VerifyBase == nil || *got.VerifyBase != apptest.SHA(1) {
		t.Fatalf("unblocked card = %s, base %v", got.Status, got.VerifyBase)
	}
}

func TestWithMergeCheckNilWaitGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	newTestServer(zerolog.Nop(), apptest.OpenStore(t), WithMergeCheck(ctx, nil))
}

// TestUnblockLandedBaseToClosed: a blocked base unblocked to closed through the API once its
// trailer landed leaves the cards stacked on it as they are.
func TestUnblockLandedBaseToClosed(t *testing.T) {
	rd := apptest.NewReader()
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(1), At: time.Now()})
	srv := mcpServerWith(t, rd)
	sess := mcpSession(t, srv.URL)
	a := func(kv ...any) map[string]any {
		m := map[string]any{"agent": apptest.Worker.Name}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	call[core.Repo](t, sess, "repo_register", a("url", apptest.RepoURL))
	toks := map[string]string{}
	var keys []string
	for range 2 {
		key := call[core.Card](t, sess, "card_file", a("repo", apptest.RepoA, "type", "task", "subject", "t", "ac", []string{"done"})).Key
		call[cardsOut](t, sess, "card_queue", a("key", key))
		toks[key] = call[pickOut](t, sess, "card_pick", a("key", key)).PickToken
		keys = append(keys, key)
	}
	base, top := keys[0], keys[1]
	h := func(key string, kv ...any) map[string]any {
		return a(append([]any{"key", key, "pick_token", toks[key]}, kv...)...)
	}
	for _, to := range []string{"planning", "processing", "verifying"} {
		call[core.Card](t, sess, "card_status", h(top, "to", to, "text", "to "+to))
	}
	call[core.Card](t, sess, "card_pass", h(top, "text", "green"))
	call[core.Card](t, sess, "card_link", h(top, "stacked_on", base))
	call[core.Card](t, sess, "card_block", h(base, "text", "stuck"))
	rd.Push(apptest.RepoURL, gitsrc.Commit{SHA: apptest.SHA(2), Trailers: []string{base}, At: time.Now()})

	post := func(key, body string) {
		req, err := http.NewRequest("POST", srv.URL+"/api/v1/cards/"+key+"/unblock", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("unblock %s = %d", key, res.StatusCode)
		}
	}
	post(base, `{"to":"closed","text":"PR merged"}`)
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": base}); got.Status != "closed" {
		t.Fatalf("base = %s", got.Status)
	}
	if got := call[core.Card](t, sess, "card_get", map[string]any{"key": top}); got.Status != "verifying" || got.PassedAt == nil {
		t.Fatalf("stacked card = %s, passed %v", got.Status, got.PassedAt)
	}
}
