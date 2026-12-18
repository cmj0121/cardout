package kit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
)

// newTestGitHub starts a fake GitHub whose commits are dated a minute apart from t0.
func newTestGitHub(t *testing.T, t0 time.Time) *GitHub {
	t.Helper()
	ctx := context.Background()
	g, err := NewGitHub(ctx, t.TempDir(), "acme", "widget")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	at := t0
	g.now = func() time.Time { at = at.Add(time.Minute); return at }
	return g
}

// gitOut runs git against the bare repository and returns its trimmed output.
func gitOut(t *testing.T, g *GitHub, args ...string) string {
	t.Helper()
	out, err := g.git(context.Background(), g.Bare, nil, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func isReason(err error, reason string) bool {
	var re *gitsrc.ReadError
	return errors.As(err, &re) && re.Reason == reason
}

func TestGitHubReader(t *testing.T) {
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Second)
	g := newTestGitHub(t, t0)
	first, err := g.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	yaml := "trailer: Cardout\n"
	if _, err := g.Commit(ctx, "chore: rules", map[string]string{".cardout.yaml": yaml, "docs/a b.md": "spaced\n"}); err != nil {
		t.Fatal(err)
	}
	mid, _, err := g.PushTrailer(ctx, "http://127.0.0.1:1", "feat: one", "Cardout", "CO-1A2B3C4D-1")
	if err == nil {
		t.Fatal("PushTrailer to a closed port = nil error")
	}
	if mid == "" || mid != gitOut(t, g, "rev-parse", "main") {
		t.Fatalf("PushTrailer sha on a failed send = %q, want the pushed head", mid)
	}
	if _, err := g.Commit(ctx, "feat: two\n\nRefs: #3\nCardout: CO-1A2B3C4D-2\ncardout: CO-1A2B3C4D-3", nil); err != nil {
		t.Fatal(err)
	}

	r := gitsrc.New(t.TempDir(), nil, g.URL, false, zerolog.Nop())
	src := gitsrc.Source{URL: g.RepoURL(), GitHub: true}
	if b, err := r.Probe(ctx, src); err != nil || b != "main" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
	head, err := r.Head(ctx, src, "main")
	if err != nil || head != gitOut(t, g, "rev-parse", "main") {
		t.Fatalf("Head = %q, %v, want git rev-parse main", head, err)
	}
	if _, err := r.Head(ctx, src, "nope"); !isReason(err, gitsrc.ReasonNotFound) {
		t.Fatalf("Head of a missing branch = %v", err)
	}
	for _, p := range []string{".cardout.yaml", "docs/a b.md"} {
		b, err := r.ReadFile(ctx, src, "main", p)
		if err != nil || string(b) != gitOut(t, g, "show", "main:"+p)+"\n" {
			t.Fatalf("ReadFile %s = %q, %v", p, b, err)
		}
	}
	for _, p := range []string{"missing.yaml", "docs"} {
		if b, err := r.ReadFile(ctx, src, "main", p); b != nil || err != nil {
			t.Fatalf("ReadFile %s = %q, %v, want nil, nil", p, b, err)
		}
	}

	// every commit on main, newest first, as git log lists them
	want := strings.Fields(gitOut(t, g, "log", "--format=%H", "main"))
	cs, cur, err := r.Commits(ctx, src, "main", "Cardout", time.Time{}, gitsrc.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cs {
		got = append(got, c.SHA)
		date := gitOut(t, g, "log", "-1", "--format=%cI", c.SHA)
		if c.At.Format(time.RFC3339) != date {
			t.Errorf("commit %s at %v, git says %s", c.SHA, c.At, date)
		}
	}
	if !slices.Equal(got, want) || cur.SHA != want[0] {
		t.Fatalf("Commits = %v (cursor %s), want %v", got, cur.SHA, want)
	}
	trailers := map[string][]string{}
	for _, line := range strings.Split(gitOut(t, g, "log", "--format=%H %(trailers:key=Cardout,valueonly,separator=%x2C)", "main"), "\n") {
		sha, v, _ := strings.Cut(line, " ")
		if v != "" {
			trailers[sha] = strings.Split(v, ",")
		}
	}
	for _, c := range cs {
		if !slices.Equal(c.Trailers, trailers[c.SHA]) {
			t.Errorf("commit %s trailers %q, git says %q", c.SHA, c.Trailers, trailers[c.SHA])
		}
	}
	if len(trailers) != 2 {
		t.Fatalf("git found trailers on %d commits, want 2", len(trailers))
	}

	// since keeps the commits dated at or after it
	since := cs[1].At
	sinceCs, _, err := r.Commits(ctx, src, "main", "Cardout", since, gitsrc.Cursor{})
	if err != nil || len(sinceCs) != 2 || sinceCs[0].SHA != want[0] || sinceCs[1].SHA != want[1] {
		t.Fatalf("Commits since %v = %v, %v", since, sinceCs, err)
	}
	if more, next, err := r.Commits(ctx, src, "main", "Cardout", time.Time{}, cur); err != nil || len(more) != 0 || next != cur {
		t.Fatalf("Commits after the head = %v, %v, %v", more, next, err)
	}

	rng, err := r.Range(ctx, src, first, "main", "Cardout")
	if err != nil {
		t.Fatal(err)
	}
	var rangeSHAs []string
	for _, c := range rng {
		rangeSHAs = append(rangeSHAs, c.SHA)
	}
	if wantRange := strings.Fields(gitOut(t, g, "log", "--format=%H", first+"..main")); !slices.Equal(rangeSHAs, wantRange) {
		t.Fatalf("Range = %v, want %v", rangeSHAs, wantRange)
	}
	if _, err := r.Range(ctx, src, strings.Repeat("0", 40), "main", "Cardout"); !isReason(err, gitsrc.ReasonNotFound) {
		t.Fatalf("Range from an unknown base = %v", err)
	}
	if _, err := r.Probe(ctx, gitsrc.Source{URL: "https://github.com/acme/other", GitHub: true}); !isReason(err, gitsrc.ReasonNotFound) {
		t.Fatalf("Probe of another repository = %v", err)
	}
}

// getJSON GETs path on g and decodes the answer into out, returning the response.
func getJSON(t *testing.T, g *GitHub, path, accept string, out any) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, g.URL+path, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("GET %s: %v in %s", path, err, b)
		}
	}
	return resp
}

func TestGitHubPagesAndShapes(t *testing.T) {
	ctx := context.Background()
	g := newTestGitHub(t, time.Now().Truncate(time.Second))
	first, _ := g.Head(ctx)
	for i := range 4 {
		if _, err := g.Commit(ctx, "chore: "+strconv.Itoa(i), map[string]string{"n.txt": strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	want := strings.Fields(gitOut(t, g, "log", "--format=%H", "main"))

	var got []string
	u := "/repos/acme/widget/commits?per_page=2&sha=main"
	for pages := 0; u != ""; pages++ {
		if pages > 3 {
			t.Fatal("commits pages never end")
		}
		var page []apiCommit
		resp := getJSON(t, g, u, "", &page)
		for _, c := range page {
			got = append(got, c.SHA)
		}
		u = ""
		if link := resp.Header.Get("Link"); link != "" {
			u = strings.TrimPrefix(strings.SplitN(strings.TrimPrefix(link, "<"), ">", 2)[0], g.URL)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("paged commits = %v, want %v", got, want)
	}

	var cmp struct {
		Total   int         `json:"total_commits"`
		Commits []apiCommit `json:"commits"`
	}
	resp := getJSON(t, g, "/repos/ACME/Widget/compare/"+first+"...main?per_page=3", "", &cmp)
	if resp.StatusCode != 200 || cmp.Total != 4 || len(cmp.Commits) != 3 || cmp.Commits[0].SHA != want[3] || resp.Header.Get("Link") == "" {
		t.Fatalf("compare = %d %+v link %q", resp.StatusCode, cmp, resp.Header.Get("Link"))
	}

	var one apiCommit
	if resp := getJSON(t, g, "/repos/acme/widget/commits/main", "application/vnd.github+json", &one); resp.StatusCode != 200 || one.SHA != want[0] || one.Commit.Message != "chore: 3" {
		t.Fatalf("commit main as JSON = %d %+v", resp.StatusCode, one)
	}
	var file struct {
		Type, Encoding, Content string
	}
	if resp := getJSON(t, g, "/repos/acme/widget/contents/n.txt?ref="+want[1], "application/vnd.github+json", &file); resp.StatusCode != 200 || file.Encoding != "base64" {
		t.Fatalf("contents as JSON = %d %+v", resp.StatusCode, file)
	}
	if b, _ := base64.StdEncoding.DecodeString(file.Content); string(b) != "2" {
		t.Fatalf("contents of n.txt at the second newest commit = %q", b)
	}

	for path, code := range map[string]int{
		"/repos/acme/widget/commits?since=yesterday":     http.StatusUnprocessableEntity,
		"/repos/acme/widget/commits?sha=nope":            http.StatusNotFound,
		"/repos/acme/widget/commits/--all":               http.StatusNotFound,
		"/repos/acme/widget/compare/main":                http.StatusNotFound,
		"/repos/acme/widget/contents/README.md?ref=nope": http.StatusNotFound,
		"/repos/acme/widget/pulls/1":                     http.StatusNotFound,
		"/repos/acme/other":                              http.StatusNotFound,
		"/user":                                          http.StatusNotFound,
	} {
		if resp := getJSON(t, g, path, "", nil); resp.StatusCode != code {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, code)
		}
	}
	var sinceNone []apiCommit
	if resp := getJSON(t, g, "/repos/acme/widget/commits?since=2030-01-01T00:00:00Z", "", &sinceNone); resp.StatusCode != 200 || len(sinceNone) != 0 {
		t.Fatalf("commits since 2030 = %d %v", resp.StatusCode, sinceNone)
	}
	if resp := getJSON(t, g, "/repos/acme/widget/commits", "", nil); resp.StatusCode != 200 {
		t.Fatalf("commits without sha = %d", resp.StatusCode)
	}
}

func TestGitHubApp(t *testing.T) {
	ctx := context.Background()
	g := newTestGitHub(t, time.Now())
	g.now = time.Now
	key, err := gitsrc.ParseAppKey([]byte(g.AppKey))
	if err != nil {
		t.Fatal(err)
	}
	app := gitsrc.NewApp(nil, g.URL, FakeAppID, key, zerolog.Nop())
	tok, err := app.InstallationToken(ctx, FakeInstallation)
	if err != nil || tok.Token == "" || !tok.ExpiresAt.After(time.Now()) {
		t.Fatalf("InstallationToken = %+v, %v", tok, err)
	}
	repos, err := app.InstallationRepos(ctx, tok.Token)
	if err != nil || !slices.Equal(repos, []string{"acme/widget"}) {
		t.Fatalf("InstallationRepos = %v, %v", repos, err)
	}
	if _, err := app.InstallationRepos(ctx, "ghs_wrong"); !isReason(err, gitsrc.ReasonAuth) {
		t.Fatalf("InstallationRepos with a wrong token = %v", err)
	}
	if _, err := app.InstallationToken(ctx, 1); !isReason(err, gitsrc.ReasonNotFound) {
		t.Fatalf("InstallationToken of another installation = %v", err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := gitsrc.NewApp(nil, g.URL, FakeAppID, other, zerolog.Nop()).InstallationToken(ctx, FakeInstallation); !isReason(err, gitsrc.ReasonAuth) {
		t.Fatalf("InstallationToken signed by another key = %v", err)
	}
	if _, err := gitsrc.NewApp(nil, g.URL, 1, key, zerolog.Nop()).InstallationToken(ctx, FakeInstallation); !isReason(err, gitsrc.ReasonAuth) {
		t.Fatalf("InstallationToken of another App = %v", err)
	}
	noExp, _ := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{Issuer: strconv.Itoa(FakeAppID)}).SignedString(key)
	req, _ := http.NewRequest(http.MethodPost, g.URL+"/app/installations/"+strconv.Itoa(FakeInstallation)+"/access_tokens", nil)
	req.Header.Set("Authorization", "Bearer "+noExp)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a JWT without expiry = %v, %v", resp, err)
	}

	env := g.Env()
	for _, kv := range []string{"CARDOUT_GITHUB_API_URL=" + g.URL, "CARDOUT_GITHUB_APP_ID=4141", "CARDOUT_GITHUB_APP_KEY=" + g.AppKey, "CARDOUT_GITHUB_WEBHOOK_SECRET=" + g.Secret} {
		if !slices.Contains(env, kv) {
			t.Errorf("Env() lacks %q", strings.SplitN(kv, "=", 2)[0])
		}
	}
}

func TestPushTrailerSignsTheWebhook(t *testing.T) {
	ctx := context.Background()
	g := newTestGitHub(t, time.Now())
	type got struct {
		header http.Header
		body   []byte
	}
	hooks := make(chan got, 1)
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhooks/github" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		hooks <- got{r.Header, b}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"accepted"}`))
	}))
	defer recv.Close()

	before, _ := g.Head(ctx)
	sha, a, err := g.PushTrailer(ctx, recv.URL+"/", "feat: ship it", "Cardout", "CO-1A2B3C4D-9")
	if err != nil || a.Code != http.StatusAccepted || string(a.Body) != `{"status":"accepted"}` {
		t.Fatalf("PushTrailer = %q, %+v, %v", sha, a, err)
	}
	if head := gitOut(t, g, "rev-parse", "main"); sha != head {
		t.Fatalf("PushTrailer sha %s, bare main at %s", sha, head)
	}
	if tr := gitOut(t, g, "log", "-1", "--format=%(trailers:key=Cardout,valueonly)", sha); tr != "CO-1A2B3C4D-9" {
		t.Fatalf("pushed commit trailer = %q", tr)
	}
	h := <-hooks
	mac := hmac.New(sha256.New, []byte(g.Secret))
	mac.Write(h.body)
	if sig := h.header.Get("X-Hub-Signature-256"); sig != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("signature %q does not match the body under the secret", sig)
	}
	if h.header.Get("X-GitHub-Event") != "push" || h.header.Get("X-GitHub-Delivery") == "" {
		t.Fatalf("webhook headers = %v", h.header)
	}
	var ev struct {
		Ref, Before, After string
		Repository         struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
		}
		Installation struct{ ID int64 }
	}
	if err := json.Unmarshal(h.body, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Ref != "refs/heads/main" || ev.Before != before || ev.After != sha || ev.Repository.FullName != "acme/widget" ||
		ev.Repository.DefaultBranch != "main" || ev.Installation.ID != FakeInstallation {
		t.Fatalf("push payload = %+v", ev)
	}
	if _, err := g.SendPush(ctx, "http://[::1", "a", "b"); err == nil {
		t.Fatal("SendPush to a bad URL = nil error")
	}
}

func TestGitHubErrors(t *testing.T) {
	ctx := context.Background()
	g := newTestGitHub(t, time.Now())
	if _, err := g.Commit(ctx, "x", map[string]string{"../escape": "x"}); err == nil {
		t.Fatal("Commit outside the repository = nil error")
	}
	if _, err := g.Commit(ctx, "x", map[string]string{"README.md/x": "x"}); err == nil {
		t.Fatal("Commit under a file = nil error")
	}
	if err := os.WriteFile(filepath.Join(g.work, "dir"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Commit(ctx, "x", map[string]string{"dir/x": "x"}); err == nil {
		t.Fatal("Commit with a file in the way of a directory = nil error")
	}
	dir := t.TempDir()
	fresh, err := NewGitHub(ctx, filepath.Join(dir, "f"), "a", "b")
	if err != nil {
		t.Fatalf("NewGitHub in a directory to create = %v", err)
	}
	fresh.Close()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewGitHub(ctx, filepath.Join(dir, "file"), "a", "b"); err == nil {
		t.Fatal("NewGitHub under a file = nil error")
	}
	t.Setenv("PATH", "")
	if _, err := exec.LookPath("git"); err == nil {
		t.Skip("git found without PATH")
	}
	if _, err := g.Head(ctx); err == nil {
		t.Fatal("Head without git = nil error")
	}
	if _, _, err := g.PushTrailer(ctx, "http://127.0.0.1:1", "x", "Cardout", "CO-1A2B3C4D-1"); err == nil {
		t.Fatal("PushTrailer without git = nil error")
	}
	if resp := getJSON(t, g, "/repos/acme/widget/compare/a...b", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("compare without git = %d", resp.StatusCode)
	}
}

func TestLinkInstallationWithoutSchema(t *testing.T) {
	ctx := context.Background()
	if err := LinkInstallation(ctx, Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "none.db")}, 1, "a"); err == nil {
		t.Fatal("LinkInstallation on a database without the schema = nil error")
	}
	if err := LinkInstallation(ctx, Database{Driver: "postgres", DSN: "postgres://127.0.0.1:1/none?connect_timeout=1"}, 1, "a"); err == nil {
		t.Fatal("LinkInstallation on an unreachable PostgreSQL = nil error")
	}
}

// TestRealCardoutReadsTheFakeGitHub runs a real cardout serve on the fake GitHub's environment:
// it registers the repository, links the App installation and takes a signed push webhook.
func TestRealCardoutReadsTheFakeGitHub(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs cardout")
	}
	ctx := context.Background()
	g := newTestGitHub(t, time.Now())
	g.now = time.Now
	dir := t.TempDir()
	bin := filepath.Join(dir, "cardout")
	if err := Build(ctx, bin, io.Discard); err != nil {
		t.Fatal(err)
	}
	db, drop, err := Prepare(ctx, "sqlite", dir, "", "e2e")
	if err != nil {
		t.Fatal(err)
	}
	defer drop()
	logPath := filepath.Join(dir, "cardout.log")
	s, err := Start(ctx, Options{Bin: bin, Dir: dir, Env: append(g.Env(), db.Env()...), LogPath: logPath})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	body, _ := json.Marshal(map[string]string{"url": g.RepoURL()})
	resp, err := http.Post(s.URL+"/api/v1/repos", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var repo struct {
		Hash          string  `json:"hash"`
		DefaultBranch *string `json:"defaultBranch"`
	}
	if resp.StatusCode/100 != 2 || json.Unmarshal(b, &repo) != nil || repo.Hash == "" {
		t.Fatalf("register %s = %d %s", g.RepoURL(), resp.StatusCode, b)
	}
	if err := LinkInstallation(ctx, db, FakeInstallation, g.Owner); err != nil {
		t.Fatal(err)
	}
	_, a, err := g.PushTrailer(ctx, s.URL, "feat: e2e", "Cardout", "CO-"+repo.Hash+"-1")
	if err != nil {
		t.Fatal(err)
	}
	var ans struct {
		Status string `json:"status"`
		Checks int    `json:"checks"`
	}
	if a.Code != http.StatusAccepted || json.Unmarshal(a.Body, &ans) != nil || ans.Status != "accepted" || ans.Checks != 1 {
		log, _ := os.ReadFile(logPath)
		t.Fatalf("push webhook = %d %s\n%s", a.Code, a.Body, log)
	}
}
