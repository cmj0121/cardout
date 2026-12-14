// A fake GitHub over a local bare repository: the REST API cardout reads and the webhooks it receives.

package kit

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	_ "modernc.org/sqlite"
)

// The GitHub App a fake GitHub plays, and the installation that covers its repository.
const (
	FakeAppID        = 4141
	FakeInstallation = 4242
)

// GitHub is a fake GitHub for one repository, backed by a local bare git repository: it
// answers the REST API calls cardout's merge check and GitHub App make, through
// CARDOUT_GITHUB_API_URL, by running git on that repository, so a real cardout reads it
// without the network. It pushes commits to the repository and sends cardout the signed push
// webhooks GitHub would.
type GitHub struct {
	URL         string // the API base, CARDOUT_GITHUB_API_URL
	Owner, Name string // the repository, https://github.com/<Owner>/<Name>
	Branch      string // its default branch
	Bare        string // the bare repository the API reads
	AppKey      string // the App's PEM private key
	Secret      string // the webhook secret
	work        string // the clone commits are made and pushed from
	key         *rsa.PrivateKey
	token       string // the one installation token the App hands out
	srv         *httptest.Server
	mu          sync.Mutex // one commit and push at a time
	now         func() time.Time
}

// NewGitHub creates a bare repository under dir with one commit on main, and starts a fake
// GitHub serving it as owner/name.
func NewGitHub(ctx context.Context, dir, owner, name string) (*GitHub, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	g := &GitHub{
		Owner: owner, Name: name, Branch: "main",
		Bare: filepath.Join(dir, "remote.git"), work: filepath.Join(dir, "work"),
		AppKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		Secret: randomHex(16), key: key, token: "ghs_" + randomHex(16),
		now: time.Now,
	}
	if _, err := g.git(ctx, "", nil, "init", "--quiet", "--bare", "--initial-branch="+g.Branch, g.Bare); err != nil {
		return nil, err
	}
	if _, err := g.git(ctx, "", nil, "clone", "--quiet", g.Bare, g.work); err != nil {
		return nil, err
	}
	if _, err := g.git(ctx, g.work, nil, "checkout", "--quiet", "-b", g.Branch); err != nil {
		return nil, err
	}
	if _, err := g.Commit(ctx, "chore: start", map[string]string{"README.md": "# " + name + "\n"}); err != nil {
		return nil, err
	}
	g.srv = httptest.NewServer(g)
	g.URL = g.srv.URL
	return g, nil
}

// Close stops the server; the repository stays.
func (g *GitHub) Close() { g.srv.Close() }

// FullName is owner/name.
func (g *GitHub) FullName() string { return g.Owner + "/" + g.Name }

// RepoURL is the github.com URL cardout registers the repository by.
func (g *GitHub) RepoURL() string { return "https://github.com/" + g.FullName() }

// Env returns the variables that point cardout's GitHub reads and GitHub App at g.
func (g *GitHub) Env() []string {
	return []string{
		"CARDOUT_GITHUB_API_URL=" + g.URL,
		"CARDOUT_GITHUB_APP_ID=" + strconv.Itoa(FakeAppID),
		"CARDOUT_GITHUB_APP_KEY=" + g.AppKey,
		"CARDOUT_GITHUB_WEBHOOK_SECRET=" + g.Secret,
	}
}

// Head returns the SHA of the default branch.
func (g *GitHub) Head(ctx context.Context) (string, error) {
	out, err := g.git(ctx, g.Bare, nil, "rev-parse", "--verify", "refs/heads/"+g.Branch)
	return strings.TrimSpace(string(out)), err
}

// Commit writes files (paths relative to the repository root) in a commit with message on the
// default branch, pushes it and returns its SHA.
func (g *GitHub) Commit(ctx context.Context, message string, files map[string]string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for p, content := range files {
		if !filepath.IsLocal(p) {
			return "", fmt.Errorf("commit: %q is not a path inside the repository", p)
		}
		full := filepath.Join(g.work, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return "", err
		}
	}
	if _, err := g.git(ctx, g.work, nil, "add", "--all"); err != nil {
		return "", err
	}
	if _, err := g.git(ctx, g.work, []byte(message), "commit", "--quiet", "--allow-empty", "--cleanup=strip", "--file=-"); err != nil {
		return "", err
	}
	if _, err := g.git(ctx, g.work, nil, "push", "--quiet", "origin", "HEAD:refs/heads/"+g.Branch); err != nil {
		return "", err
	}
	return g.Head(ctx)
}

// WebhookAnswer is cardout's answer to one webhook.
type WebhookAnswer struct {
	Code int
	Body []byte
}

// PushTrailer commits subject with the trailer "<trailer>: <key>" on the default branch,
// pushes it and sends cardout at base the push webhook for it.
func (g *GitHub) PushTrailer(ctx context.Context, base, subject, trailer, key string) (string, WebhookAnswer, error) {
	before, err := g.Head(ctx)
	if err != nil {
		return "", WebhookAnswer{}, err
	}
	sha, err := g.Commit(ctx, subject+"\n\n"+trailer+": "+key+"\n", nil)
	if err != nil {
		return "", WebhookAnswer{}, err
	}
	a, err := g.SendPush(ctx, base, before, sha)
	return sha, a, err
}

// SendPush sends cardout at base a push webhook of the default branch from before to after,
// signed with the webhook secret.
func (g *GitHub) SendPush(ctx context.Context, base, before, after string) (WebhookAnswer, error) {
	payload, err := json.Marshal(map[string]any{
		"ref": "refs/heads/" + g.Branch, "before": before, "after": after,
		"repository": map[string]any{
			"full_name": g.FullName(), "name": g.Name, "default_branch": g.Branch, "html_url": g.RepoURL(),
			"owner": map[string]any{"login": g.Owner},
		},
		"installation": map[string]any{"id": FakeInstallation},
	})
	if err != nil {
		return WebhookAnswer{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/webhooks/github", bytes.NewReader(payload))
	if err != nil {
		return WebhookAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-GitHub-Delivery", randomHex(16))
	req.Header.Set("X-Hub-Signature-256", g.Sign(payload))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return WebhookAnswer{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return WebhookAnswer{Code: resp.StatusCode, Body: body}, err
}

// Sign returns the X-Hub-Signature-256 of payload under the webhook secret.
func (g *GitHub) Sign(payload []byte) string {
	mac := hmac.New(sha256.New, []byte(g.Secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// LinkInstallation links GitHub App installation id, on account, to the default workspace by
// writing its row into the database cardout runs on, once cardout has created the schema:
// linking one through cardout takes a GitHub sign-in, which a fake GitHub cannot stand in for.
func LinkInstallation(ctx context.Context, db Database, id int64, account string) error {
	const insert = "INSERT INTO installations (installation_id, workspace_id, account, created_at) VALUES (%s, 1, %s, %s)"
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var err error
	if db.Driver == "postgres" {
		var conn *pgx.Conn
		if conn, err = pgx.Connect(ctx, db.DSN); err == nil {
			defer conn.Close(ctx)
			_, err = conn.Exec(ctx, fmt.Sprintf(insert, "$1", "$2", "$3"), id, account, at)
		}
	} else {
		var conn *sql.DB
		if conn, err = sql.Open("sqlite", "file:"+db.DSN+"?_pragma=busy_timeout(5000)"); err == nil {
			defer conn.Close()
			_, err = conn.ExecContext(ctx, fmt.Sprintf(insert, "?", "?", "?"), id, account, at)
		}
	}
	if err != nil {
		return fmt.Errorf("link the GitHub App installation: %w", err)
	}
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// git runs git in dir ("" for the current directory) with stdin, apart from the user's and
// the system's git configuration, the clock g.now gives as both author and committer date.
func (g *GitHub) git(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	date := g.now().Format(time.RFC3339)
	env := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=e2ekit", "GIT_AUTHOR_EMAIL=e2ekit@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=e2ekit", "GIT_COMMITTER_EMAIL=e2ekit@example.com", "GIT_COMMITTER_DATE="+date)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// errNoRef is a ref or path the repository does not have: the API answers 404.
var errNoRef = errors.New("no such ref or path")

// resolve returns the commit SHA ref names.
func (g *GitHub) resolve(ctx context.Context, ref string) (string, error) {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", errNoRef
	}
	out, err := g.git(ctx, g.Bare, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", errNoRef
	}
	return strings.TrimSpace(string(out)), nil
}

// apiCommit is a commit as the GitHub REST API lists it.
type apiCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Message   string `json:"message"`
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

// log lists the commits of git log args, in git log's order.
func (g *GitHub) log(ctx context.Context, args ...string) ([]apiCommit, error) {
	out, err := g.git(ctx, g.Bare, nil, append([]string{"log", "--format=%H%x00%cI%x00%B%x1e"}, args...)...)
	if err != nil {
		return nil, err
	}
	var cs []apiCommit
	for rec := range strings.SplitSeq(string(out), "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(f) != 3 {
			continue
		}
		var c apiCommit
		c.SHA, c.Commit.Message = f[0], strings.TrimRight(f[2], "\n")
		if c.Commit.Committer.Date, err = time.Parse(time.RFC3339, f[1]); err != nil {
			return nil, err
		}
		cs = append(cs, c)
	}
	return cs, nil
}

func (g *GitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodPost && len(parts) == 4 && parts[0] == "app" && parts[1] == "installations" && parts[3] == "access_tokens":
		g.serveToken(w, r, parts[2])
	case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
		if r.Header.Get("Authorization") != "Bearer "+g.token {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"total_count": 1, "repositories": []any{map[string]string{"full_name": g.FullName()}}})
	case r.Method == http.MethodGet && len(parts) >= 3 && parts[0] == "repos" &&
		strings.EqualFold(parts[1], g.Owner) && strings.EqualFold(parts[2], g.Name):
		g.serveRepo(w, r, parts[3:])
	default:
		http.NotFound(w, r)
	}
}

// serveToken hands out the installation token for a request signed with the App's JWT.
func (g *GitHub) serveToken(w http.ResponseWriter, r *http.Request, id string) {
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	claims := &jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &g.key.PublicKey, nil },
		jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(strconv.Itoa(FakeAppID)), jwt.WithExpirationRequired())
	switch {
	case !ok || err != nil:
		http.Error(w, `{"message":"A JSON web token could not be decoded"}`, http.StatusUnauthorized)
	case id != strconv.Itoa(FakeInstallation):
		http.NotFound(w, r)
	default:
		writeJSON(w, http.StatusCreated, map[string]string{"token": g.token, "expires_at": g.now().Add(time.Hour).UTC().Format(time.RFC3339)})
	}
}

// serveRepo answers GET /repos/{owner}/{name}/<rest...>.
func (g *GitHub) serveRepo(w http.ResponseWriter, r *http.Request, rest []string) {
	ctx := r.Context()
	switch {
	case len(rest) == 0:
		writeJSON(w, http.StatusOK, map[string]any{
			"full_name": g.FullName(), "name": g.Name, "html_url": g.RepoURL(), "default_branch": g.Branch, "private": false,
			"description": nil, "pushed_at": g.now().UTC().Format(time.RFC3339),
		})
	case len(rest) == 1 && rest[0] == "commits":
		g.serveCommits(w, r)
	case len(rest) >= 2 && rest[0] == "commits":
		sha, err := g.resolve(ctx, strings.Join(rest[1:], "/"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "sha") {
			fmt.Fprint(w, sha)
			return
		}
		cs, err := g.log(ctx, "-1", sha)
		if err != nil || len(cs) != 1 {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, cs[0])
	case len(rest) >= 2 && rest[0] == "compare":
		base, head, ok := strings.Cut(strings.Join(rest[1:], "/"), "...")
		baseSHA, err1 := g.resolve(ctx, base)
		headSHA, err2 := g.resolve(ctx, head)
		if !ok || err1 != nil || err2 != nil {
			http.NotFound(w, r)
			return
		}
		cs, err := g.log(ctx, "--reverse", baseSHA+".."+headSHA)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		page := g.page(w, r, cs)
		writeJSON(w, http.StatusOK, map[string]any{"total_commits": len(cs), "commits": page})
	case len(rest) >= 2 && rest[0] == "contents":
		g.serveContents(w, r, strings.Join(rest[1:], "/"))
	default:
		http.NotFound(w, r)
	}
}

// serveCommits answers GET /commits?sha=&since=, newest first, a page at a time.
func (g *GitHub) serveCommits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ref := q.Get("sha")
	if ref == "" {
		ref = g.Branch
	}
	sha, err := g.resolve(r.Context(), ref)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var since time.Time
	if s := q.Get("since"); s != "" {
		if since, err = time.Parse(time.RFC3339, s); err != nil {
			http.Error(w, `{"message":"Invalid since"}`, http.StatusUnprocessableEntity)
			return
		}
	}
	all, err := g.log(r.Context(), sha)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cs := all[:0]
	for _, c := range all {
		if !c.Commit.Committer.Date.Before(since) {
			cs = append(cs, c)
		}
	}
	page := g.page(w, r, cs)
	writeJSON(w, http.StatusOK, page)
}

// page returns the page of cs that the request's page and per_page (30 by default, at most
// 100) name, setting the Link header to the next one unless it is the last.
func (g *GitHub) page(w http.ResponseWriter, r *http.Request, cs []apiCommit) []apiCommit {
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per <= 0 {
		per = 30
	}
	per = min(per, 100)
	n, _ := strconv.Atoi(q.Get("page"))
	n = max(n, 1)
	from := min((n-1)*per, len(cs))
	to := min(from+per, len(cs))
	if to < len(cs) {
		q.Set("page", strconv.Itoa(n+1))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, g.URL, r.URL.EscapedPath(), q.Encode()))
	}
	return cs[from:to]
}

// serveContents answers GET /contents/{path}?ref=, the raw bytes or GitHub's base64 JSON.
func (g *GitHub) serveContents(w http.ResponseWriter, r *http.Request, path string) {
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = g.Branch
	}
	sha, err := g.resolve(r.Context(), ref)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	obj := sha + ":" + path
	if kind, err := g.git(r.Context(), g.Bare, nil, "cat-file", "-t", obj); err != nil || strings.TrimSpace(string(kind)) != "blob" {
		http.NotFound(w, r)
		return
	}
	body, err := g.git(r.Context(), g.Bare, nil, "cat-file", "blob", obj)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "raw") {
		w.Header().Set("Content-Type", "application/vnd.github.raw")
		_, _ = w.Write(body)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"type": "file", "path": path, "name": filepath.Base(path), "size": len(body),
		"encoding": "base64", "content": base64.StdEncoding.EncodeToString(body),
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
