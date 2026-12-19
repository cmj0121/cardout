//go:build e2e

// The review of new repositories in a browser: a member adds one, it waits, a CardOut admin
// approves it and the server reads it.

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/cmj0121/cardout/tests/kit"
)

// The people of the review test: the server's owner, who is its CardOut admin, and a member who
// is an admin of the default workspace, as adding a repository takes, but no CardOut admin.
// Each has one verified email, <login>@reviewDomain.
const (
	reviewAdmin  = "e2e-admin"
	reviewMember = "e2e-member"
	reviewDomain = "cardout-e2e.invalid"
	reviewToken  = "gho_cardout_e2e_"
)

// reviewHub is the GitHub a service-mode cardout signs people in through and reads one
// repository from: the sign-in pages and calls answer for the login set by signInAs, and
// every other call goes to the fake GitHub over a local bare repository, counted when it is
// about a repository.
type reviewHub struct {
	gh    *kit.GitHub
	mu    sync.Mutex
	login string // who the next sign-in is
	reads int    // calls about a repository
}

// signInAs makes the next sign-in that of login.
func (h *reviewHub) signInAs(login string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.login = login
}

// repoReads is how many calls about a repository cardout has made.
func (h *reviewHub) repoReads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads
}

// userID is login's GitHub user id, fixed per login.
func userID(login string) int64 {
	f := fnv.New32a()
	_, _ = f.Write([]byte(strings.ToLower(login)))
	return int64(f.Sum32()) + 1
}

func (h *reviewHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/login/oauth/authorize":
		// GitHub's sign-in page: it signs the login in at once and sends the browser back.
		h.mu.Lock()
		login := h.login
		h.mu.Unlock()
		q := r.URL.Query()
		back := url.Values{"code": {login}, "state": {q.Get("state")}}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	case r.Method == http.MethodPost && p == "/login/oauth/access_token":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","scope":"repo,read:user,user:email"}`, reviewToken+r.FormValue("code"))
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/users/"):
		login := strings.TrimPrefix(p, "/users/")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%d,"login":%q}`, userID(login), login)
	case r.Method == http.MethodGet && (p == "/user" || p == "/user/emails"):
		_, tok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		login, ok := strings.CutPrefix(tok, reviewToken)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case !ok || login == "":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"message":"Bad credentials"}`)
		case p == "/user/emails":
			fmt.Fprintf(w, `[{"email":%q,"verified":true,"primary":true}]`, login+"@"+reviewDomain)
		default:
			fmt.Fprintf(w, `{"id":%d,"login":%q}`, userID(login), login)
		}
	default:
		if strings.HasPrefix(p, "/repos/") {
			h.mu.Lock()
			h.reads++
			h.mu.Unlock()
		}
		h.gh.ServeHTTP(w, r)
	}
}

// reviewBoard is the service-mode cardout of the review test: the hub it signs in through, its
// address, its own bearer token and its log.
type reviewBoard struct {
	hub    *reviewHub
	url    string
	bearer string
	log    string
}

// startReview starts a service-mode cardout that reviews new repositories, on a database of its
// own. reviewAdmin owns it and reviewMember is an admin of its default workspace. Its log is
// kept, its path logged, when the test fails.
func startReview(t *testing.T) *reviewBoard {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	logDir, err := os.MkdirTemp("", "cardout-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(logDir, "cardout.log")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("cardout serve log: %s", log)
			return
		}
		_ = os.RemoveAll(logDir)
	})

	gh, err := kit.NewGitHub(ctx, dir, "e2e-owner", "e2e-review")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gh.Close)
	hub := &reviewHub{gh: gh}
	hubSrv := httptest.NewServer(hub)
	t.Cleanup(hubSrv.Close)
	db, drop, err := kit.Prepare(ctx, dbName, dir, kit.AdminDSN(), "e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Errorf("drop the database: %v", err)
		}
	})
	bearer := kit.RandomHex(32)
	env := slices.Concat([]string{
		"CARDOUT_REPO_REVIEW=1",
		"CARDOUT_ADMINS=" + reviewAdmin,
		"CARDOUT_GITHUB_URL=" + hubSrv.URL,
		"CARDOUT_GITHUB_API_URL=" + hubSrv.URL,
		"CARDOUT_GITHUB_CLIENT_ID=cardout-e2e",
		"CARDOUT_GITHUB_CLIENT_SECRET=cardout-e2e-client-secret",
		"CARDOUT_SECRET=" + kit.RandomHex(32),
		"CARDOUT_OWNER=" + reviewAdmin + "@" + reviewDomain,
		"CARDOUT_TOKEN=" + bearer,
		// the PostgreSQL run connects as the role that created the database, usually a superuser
		"CARDOUT_ALLOW_RLS_BYPASS=1",
	}, db.Env())
	srv, err := kit.Start(ctx, kit.Options{Bin: binPath, Dir: dir, Env: env, LogPath: log, Service: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)

	// The server's own token adds the member, as the owner would on the Members page.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/members",
		strings.NewReader(fmt.Sprintf(`{"login":%q,"role":"admin"}`, reviewMember)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("add the member: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("add the member: %d (cardout serve log: %s)", resp.StatusCode, log)
	}
	return &reviewBoard{hub: hub, url: srv.URL, bearer: bearer, log: log}
}

// do runs actions in tab, each wait bounded by waitTimeout, failing t with what and this
// cardout's own log: the shared do names the log of TestMain's server.
func (b *reviewBoard) do(t *testing.T, tab context.Context, what string, actions ...chromedp.Action[chromedp.Void]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, waitTimeout)
	defer cancel()
	if err := chromedp.Do(ctx, actions...); err != nil {
		t.Fatalf("%s: %v (cardout serve log: %s)", what, err, b.log)
	}
}

// repoRead is how the card API, asked with the server's own token, says repository hash was read.
type repoRead struct {
	Hash       string  `json:"hash"`
	Review     string  `json:"review"`
	ReadStatus string  `json:"readStatus"`
	LastReadAt *string `json:"lastReadAt"`
}

// repo reads repository hash from the card API.
func (b *reviewBoard) repo(t *testing.T, hash string) repoRead {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url+"/api/v1/repos", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+b.bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("list the repositories: %v (cardout serve log: %s)", err, b.log)
	}
	defer resp.Body.Close()
	var repos []repoRead
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list the repositories: %d (cardout serve log: %s)", resp.StatusCode, b.log)
	}
	if err := json.NewDecoder(resp.Body).Decode(&repos); err != nil {
		t.Fatalf("list the repositories: %v (cardout serve log: %s)", err, b.log)
	}
	i := slices.IndexFunc(repos, func(r repoRead) bool { return r.Hash == hash })
	if i < 0 {
		t.Fatalf("the card API lists no repository %s (cardout serve log: %s)", hash, b.log)
	}
	return repos[i]
}

// signIn starts a browser of its own and signs login in to b through the hub's GitHub sign-in,
// as the Sign in button does.
func (b *reviewBoard) signIn(t *testing.T, login string) context.Context {
	t.Helper()
	tab := newBrowser(t)
	b.hub.signInAs(login)
	b.do(t, tab, "sign in as "+login,
		chromedp.Navigate(b.url+"/auth/github/login"),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelector(".account-menu")?.textContent.includes(%q) === true`, login)),
	)
	return tab
}

// waitJS waits until the JavaScript expression js is true in tab.
func (b *reviewBoard) waitJS(t *testing.T, tab context.Context, what, js string) {
	t.Helper()
	b.do(t, tab, what, chromedp.Poll[chromedp.Void](js))
}

// A repository a member adds waits, unread, until a CardOut admin approves it in the admin
// panel; the member's page then shows it read, without a reload.
func TestRepoReview(t *testing.T) {
	b := startReview(t)
	hub, base := b.hub, b.url
	repoURL := hub.gh.RepoURL()

	member := b.signIn(t, reviewMember)
	b.do(t, member, "open the Add repository dialog",
		chromedp.WaitVisible(chromedp.CSS(`.add-repo-open`)),
		chromedp.Click(chromedp.CSS(`.add-repo-open`)),
		chromedp.Click(chromedp.CSS(`#add-repo-tab-manual`)),
		chromedp.WaitVisible(chromedp.CSS(`#dialog .repo-form [name=url]`)),
		// The form says, before anything is added, that the repository will wait.
		chromedp.WaitVisible(chromedp.CSS(`#dialog .repo-form .review-warning`)),
	)
	b.do(t, member, "add the repository",
		chromedp.SendKeys(chromedp.CSS(`#dialog .repo-form [name=url]`), repoURL),
		chromedp.Click(chromedp.CSS(`#dialog .repo-form [type=submit]`)),
		chromedp.WaitNotVisible(chromedp.CSS(`#dialog .repo-form`)),
	)

	// The new repository's board opens, and says that it waits.
	b.do(t, member, "see the board say the repository waits",
		chromedp.WaitVisible(chromedp.CSS(`.review-notice-pending`)))
	ctx, cancel := context.WithTimeout(member, waitTimeout)
	defer cancel()
	hash, err := chromedp.Run(ctx, chromedp.Evaluate[string](
		`new URLSearchParams(location.hash.split("?")[1] ?? "").get("repo") ?? ""`))
	if err != nil || hash == "" {
		t.Fatalf("the board's address names no repository: %q, %v (cardout serve log: %s)", hash, err, b.log)
	}
	// Repo setup shows the state where a read repository shows how its last read went.
	b.do(t, member, "open Repo setup",
		chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := chromedp.Evaluate[bool](`(location.hash = location.hash.replace("/board?", "/repo/settings/source?"), true)`)(ctx, tg)
			return err
		}),
		chromedp.WaitVisible(chromedp.CSS(`[aria-labelledby=setup-source] .read-badge.read-warn`)),
		chromedp.WaitVisible(chromedp.CSS(`[aria-labelledby=setup-source] .review-notice-pending`)),
	)
	if n := hub.repoReads(); n != 0 {
		t.Fatalf("cardout asked GitHub %d times about a repository no admin approved, want 0", n)
	}

	admin := b.signIn(t, reviewAdmin)
	row := fmt.Sprintf(`.admin-row.admin-review-pending[data-repo=%q]`, hash)
	b.do(t, admin, "open the admin panel's repositories",
		chromedp.Navigate(base+"/#/admin/repos"),
		chromedp.WaitVisible(chromedp.CSS(row+` [data-action=approve]`)),
	)
	b.waitJS(t, admin, "see the URL that waits",
		fmt.Sprintf(`document.querySelector(%q)?.textContent === %q`, row+" .admin-url", repoURL))
	// What the server stored says the same as what GitHub was asked, whenever a read would land.
	if r := b.repo(t, hash); r.Review != "pending" || r.ReadStatus != "unknown" || r.LastReadAt != nil {
		t.Fatalf("before its approval the repository is %+v, want review pending, readStatus unknown and no lastReadAt", r)
	}
	if n := hub.repoReads(); n != 0 {
		t.Fatalf("cardout asked GitHub %d times about a repository before its approval, want 0", n)
	}
	// The question's action is off for a moment after it opens, so a double click approves nothing.
	approve := `#dialog .admin-confirm [type=submit]`
	b.do(t, admin, "approve the repository",
		chromedp.Click(chromedp.CSS(row+` [data-action=approve]`)),
		chromedp.WaitVisible(chromedp.CSS(approve)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`(() => {
			const b = document.querySelector(%q);
			return b && !b.disabled && b.getAttribute("aria-disabled") !== "true";
		})()`, approve)),
		chromedp.Click(chromedp.CSS(approve)),
		chromedp.WaitNotVisible(chromedp.CSS(`#dialog .admin-confirm`)),
	)
	b.waitJS(t, admin, "see the repository leave the waiting ones",
		fmt.Sprintf(`!document.querySelector(%q)`, row))

	b.do(t, member, "see the repository read",
		chromedp.WaitVisible(chromedp.CSS(`[aria-labelledby=setup-source] .read-badge.read-ok`)))
	b.waitJS(t, member, "see the waiting notice gone", `!document.querySelector(".review-notice")`)
	if hub.repoReads() == 0 {
		t.Fatal("the repository shows as read, but cardout never asked GitHub about it")
	}
}
