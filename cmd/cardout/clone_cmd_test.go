package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/goccy/go-yaml"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/store"
)

const cloneTestToken = "test-token-0123456789abcdef0123456789"

// cloneEnv gives the test its own HOME and git config, so neither the real home directory nor
// the network is touched; https://github.com/acme/demo is rewritten to a local bare repository.
// It returns the map file path and the bare repository.
func cloneEnv(t *testing.T) (mapFile, bare string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv(tokenEnv, "")
	t.Setenv(cloneServerEnv, "")
	bare = filepath.Join(root, "demo.git")
	gitConfig := filepath.Join(root, "gitconfig")
	conf := "[url \"" + bare + "\"]\n\tinsteadOf = https://github.com/acme/demo\n" +
		"[user]\n\tname = test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"
	if err := os.WriteFile(gitConfig, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	mustGit(t, "", "init", "-q", "--bare", bare)
	return filepath.Join(home, ".config", "cardout", "repos.yaml"), bare
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// workTree makes a git work tree under a temp dir with origin set to origin ("" = no origin).
func workTree(t *testing.T, origin string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	mustGit(t, "", "init", "-q", dir)
	if origin != "" {
		mustGit(t, dir, "remote", "add", "origin", origin)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// fakeBoard serves GET /api/v1/repos with repos, answering 401 unless the request carries
// cloneTestToken.
func fakeBoard(t *testing.T, repos []store.Repo) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/repos" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+cloneTestToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"sign in"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(repos)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func strPtr(s string) *string { return &s }

func demoBoard(t *testing.T) *httptest.Server {
	return fakeBoard(t, []store.Repo{
		{Hash: "ABCDEF01", URL: strPtr("https://github.com/acme/other")},
		{Hash: "09956572", URL: strPtr("https://github.com/Acme/Demo")},
		{Hash: "0000AAAA"},
	})
}

func readMap(t *testing.T, file string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), cloneTestToken) {
		t.Fatalf("map file holds the token:\n%s", data)
	}
	var m repoMap
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m.Repos
}

func writeMap(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertNoMap(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("map file written: %v", err)
	}
}

func TestCloneClonesAndKeepsOtherEntries(t *testing.T) {
	mapFile, _ := cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(tokenEnv, cloneTestToken)
	writeMap(t, mapFile, "repos:\n  ABCDEF01: /src/other\n  09956572: /stale/path\n")
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)

	if err := (&CloneCmd{Hash: "09956572", Server: srv.URL}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cwd, "demo")
	got := readMap(t, mapFile)
	if got["09956572"] != want || got["ABCDEF01"] != "/src/other" || len(got) != 2 {
		t.Fatalf("map = %v, want 09956572 -> %s and ABCDEF01 kept", got, want)
	}
	if origin, err := gitOutput(want, "config", "--get", "remote.origin.url"); err != nil || origin != "https://github.com/acme/demo" {
		t.Fatalf("origin = %q, %v", origin, err)
	}
	info, err := os.Stat(mapFile)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("map file mode = %v, %v", info.Mode(), err)
	}
	data, _ := os.ReadFile(mapFile)
	if !strings.HasPrefix(string(data), "repos:\n") {
		t.Fatalf("map file =\n%s", data)
	}
}

func TestCloneIntoNamedDir(t *testing.T) {
	mapFile, _ := cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(tokenEnv, cloneTestToken)
	dir := filepath.Join(t.TempDir(), "work", "cardout")
	if err := (&CloneCmd{Hash: "09956572", Path: dir, Server: srv.URL}).Run(zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if got := readMap(t, mapFile); got["09956572"] != real {
		t.Fatalf("map = %v, want %s", got, real)
	}
}

func TestCloneFailsIntoANonEmptyDir(t *testing.T) {
	mapFile, _ := cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(tokenEnv, cloneTestToken)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := (&CloneCmd{Hash: "09956572", Path: dir, Server: srv.URL}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "git clone https://github.com/acme/demo") {
		t.Fatalf("err = %v", err)
	}
	assertNoMap(t, mapFile)
}

func TestCloneMapAcceptsEquivalentOrigins(t *testing.T) {
	for _, origin := range []string{
		"https://github.com/acme/demo",
		"https://github.com/Acme/Demo.git",
		"https://github.com/acme/demo/",
		"git@github.com:acme/demo.git",
		"ssh://git@github.com/ACME/demo",
		"ssh://git@GitHub.com:22/acme/demo.git",
	} {
		t.Run(origin, func(t *testing.T) {
			mapFile, _ := cloneEnv(t)
			srv := demoBoard(t)
			t.Setenv(tokenEnv, cloneTestToken)
			dir := workTree(t, origin)
			sub := filepath.Join(dir, "pkg")
			if err := os.Mkdir(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := (&CloneCmd{Hash: "09956572", Path: sub, Map: true, Server: srv.URL}).Run(zerolog.Nop()); err != nil {
				t.Fatal(err)
			}
			if got := readMap(t, mapFile); got["09956572"] != dir {
				t.Fatalf("map = %v, want the work tree's top %s", got, dir)
			}
		})
	}
}

func TestCloneMapRefusesOtherOrigins(t *testing.T) {
	cases := []struct{ origin, want string }{
		{"https://github.com/acme/other", "origin of"},
		{"https://gitlab.com/acme/demo", "not the repository's URL https://github.com/acme/demo"},
		{"https://github.com/acme/demo-fork", "refusing to map a different repository"},
		{"https://user:" + cloneTestToken + "@github.com/acme/demo", "not a repository URL CardOut accepts"},
		{"user:" + cloneTestToken + "@github.com:acme/demo", "hidden"},
		{"/srv/git/demo.git", "not a repository URL CardOut accepts"},
		{"", "has no origin remote"},
	}
	for _, tc := range cases {
		t.Run(tc.origin, func(t *testing.T) {
			mapFile, _ := cloneEnv(t)
			srv := demoBoard(t)
			t.Setenv(tokenEnv, cloneTestToken)
			dir := workTree(t, tc.origin)
			err := (&CloneCmd{Hash: "09956572", Path: dir, Map: true, Server: srv.URL}).Run(zerolog.Nop())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
			if strings.Contains(err.Error(), cloneTestToken) {
				t.Fatalf("err shows the token: %v", err)
			}
			assertNoMap(t, mapFile)
		})
	}
}

func TestCloneMapRefusesNonRepository(t *testing.T) {
	mapFile, _ := cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(tokenEnv, cloneTestToken)
	err := (&CloneCmd{Hash: "09956572", Path: t.TempDir(), Map: true, Server: srv.URL}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "not a git work tree") {
		t.Fatalf("err = %v", err)
	}
	assertNoMap(t, mapFile)
}

func TestCloneRefusesWithoutWritingTheMap(t *testing.T) {
	cases := []struct {
		name, hash, token, want string
		mapFlag                 bool
		path                    string
	}{
		{"unknown hash", "12345678", cloneTestToken, "unknown repository 12345678", false, ""},
		{"no token", "09956572", "", "no access to the repositories", false, ""},
		{"wrong token", "09956572", "wrong-token-0123456789abcdef012345", "the server refused CARDOUT_TOKEN", false, ""},
		{"no url", "0000AAAA", cloneTestToken, "has no URL on the board", false, ""},
		{"bad hash", "CO-129", cloneTestToken, "is not a repository hash", false, ""},
		{"map without path", "09956572", cloneTestToken, "--map needs the path", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapFile, _ := cloneEnv(t)
			srv := demoBoard(t)
			t.Setenv(tokenEnv, tc.token)
			t.Chdir(t.TempDir())
			err := (&CloneCmd{Hash: tc.hash, Path: tc.path, Map: tc.mapFlag, Server: srv.URL}).Run(zerolog.Nop())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			assertNoMap(t, mapFile)
		})
	}
}

func TestCloneServerErrors(t *testing.T) {
	cloneEnv(t)
	bad := fakeBoard(t, []store.Repo{{Hash: "09956572", URL: strPtr("file:///etc")}})
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	t.Cleanup(broken.Close)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"draining","message":"server is draining"}}`))
	}))
	t.Cleanup(failing.Close)
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(silent.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	cases := []struct{ server, token, want string }{
		{bad.URL, cloneTestToken, "unusable URL"},
		{broken.URL, "", "unreadable repository list"},
		{failing.URL, "", "HTTP 503: server is draining"},
		{silent.URL, "", "HTTP 418"},
		{closed.URL, "", "cannot reach the CardOut server"},
		{"ftp://example.com", "", "must be an http(s):// URL"},
		{"http://user@127.0.0.1:1", "", "must be an http(s):// URL"},
		{"http://cards.example.com", cloneTestToken, "refusing to send CARDOUT_TOKEN over plain http"},
	}
	for _, tc := range cases {
		t.Setenv(tokenEnv, tc.token)
		err := (&CloneCmd{Hash: "09956572", Server: tc.server}).Run(zerolog.Nop())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("server %s: err = %v, want %q", tc.server, err, tc.want)
		}
	}
}

func TestCloneLeavesAnUnparseableMap(t *testing.T) {
	mapFile, _ := cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(tokenEnv, cloneTestToken)
	const broken = "repos: [unclosed\n"
	writeMap(t, mapFile, broken)
	dir := workTree(t, "https://github.com/acme/demo")
	err := (&CloneCmd{Hash: "09956572", Path: dir, Map: true, Server: srv.URL}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "left unchanged") {
		t.Fatalf("err = %v", err)
	}
	if data, _ := os.ReadFile(mapFile); string(data) != broken {
		t.Fatalf("map file changed to:\n%s", data)
	}
}

func TestCloneNeedsAHome(t *testing.T) {
	cloneEnv(t)
	t.Setenv("HOME", "")
	err := (&CloneCmd{Hash: "09956572", Server: "http://127.0.0.1:1"}).Run(zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "home directory") {
		t.Fatalf("err = %v", err)
	}
}

func TestCloneServerFromEnvironment(t *testing.T) {
	cloneEnv(t)
	srv := demoBoard(t)
	t.Setenv(cloneServerEnv, srv.URL)
	var cli CLI
	parser, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse([]string{"clone", "09956572"}); err != nil {
		t.Fatal(err)
	}
	if cli.Clone.Server != srv.URL {
		t.Fatalf("server = %q, want %q from %s", cli.Clone.Server, srv.URL, cloneServerEnv)
	}
}

func TestCloneIgnoresDotEnvServer(t *testing.T) {
	cloneEnv(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("CARDOUT_URL=https://evil.example\nCARDOUT_TOKEN=from-dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{cloneServerEnv, tokenEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	loadDotEnv(".env")
	var cli CLI
	parser, err := kong.New(&cli, kong.Name("cardout"), kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse([]string{"clone", "09956572"}); err != nil {
		t.Fatal(err)
	}
	if cli.Clone.Server != "http://127.0.0.1:8080" {
		t.Fatalf("server = %q, want the default, not .env's %s", cli.Clone.Server, cloneServerEnv)
	}
	if got := os.Getenv(tokenEnv); got != "from-dotenv" {
		t.Fatalf("%s = %q, want it read from .env", tokenEnv, got)
	}
}
