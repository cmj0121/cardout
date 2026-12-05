package gitsrc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// The git CLI reader allows only https in production. These tests read a local bare
// repository offline, so they build the reader with protocols {"https", "file"}.

type testRepo struct {
	t    *testing.T
	work string
	url  string // file:// URL of the bare repository
}

func testGit(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(gitEnv(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	bare := filepath.Join(root, "origin.git")
	testGit(t, root, nil, "init", "--quiet", "-b", "trunk", work)
	testGit(t, root, nil, "init", "--quiet", "--bare", "-b", "trunk", bare)
	testGit(t, bare, nil, "config", "uploadpack.allowFilter", "true")
	testGit(t, work, nil, "remote", "add", "origin", bare)
	return &testRepo{t: t, work: work, url: "file://" + bare}
}

// commit records a commit with the given committer date and pushes it; it returns the SHA.
func (r *testRepo) commit(at time.Time, msg string, files map[string]string) string {
	r.t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(r.work, name), []byte(body), 0o600); err != nil {
			r.t.Fatal(err)
		}
		testGit(r.t, r.work, nil, "add", name)
	}
	date := at.UTC().Format(time.RFC3339)
	env := []string{"GIT_COMMITTER_DATE=" + date, "GIT_AUTHOR_DATE=" + date}
	testGit(r.t, r.work, env, "commit", "--quiet", "--allow-empty", "-m", msg)
	testGit(r.t, r.work, nil, "push", "--quiet", "origin", "trunk")
	return testGit(r.t, r.work, nil, "rev-parse", "HEAD")
}

func testCLI(t *testing.T) *gitCLI {
	g := newGitCLI(filepath.Join(t.TempDir(), "cache"), zerolog.Nop())
	g.protocols = []string{"https", "file"}
	return g
}

func day(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, time.UTC) }

func TestGitCLIProbe(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", nil)
	b, err := testCLI(t).Probe(context.Background(), Source{URL: r.url})
	if err != nil || b != "trunk" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
}

func TestGitCLIHead(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", nil)
	c2 := r.commit(day(2), "second", nil)
	g := testCLI(t)
	src := Source{URL: r.url}

	sha, err := g.Head(context.Background(), src, "trunk")
	if err != nil || sha != c2 {
		t.Fatalf("Head = %q, %v; want %q", sha, err, c2)
	}
	_, err = g.Head(context.Background(), src, "nope")
	wantReason(t, err, ReasonNotFound)
	if out := testGit(t, "", nil, "--git-dir="+repoPath(g, r.url), "for-each-ref"); out != "" {
		t.Fatalf("Head fetched refs into the cache: %q", out)
	}
}

func TestGitCLIReadFile(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", map[string]string{".cardout.yaml": "version: 1\n"})
	g := testCLI(t)
	src := Source{URL: r.url}

	got, err := g.ReadFile(context.Background(), src, "trunk", ".cardout.yaml")
	if err != nil || string(got) != "version: 1\n" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	got, err = g.ReadFile(context.Background(), src, "trunk", "missing.yaml")
	if err != nil || got != nil {
		t.Fatalf("missing file = %q, %v; want nil, nil", got, err)
	}
	_, err = g.ReadFile(context.Background(), src, "nope", ".cardout.yaml")
	wantReason(t, err, ReasonNotFound)
}

func TestGitCLICommitsWindowAndCursor(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "old\n\nCardOut: CO-AB-0", nil)
	c2 := r.commit(day(10), "feat: b\n\nbody\n\nCardOut: CO-AB-1\nSigned-off-by: t <t@example.com>\nCardOut: CO-AB-2", nil)
	c3 := r.commit(day(12), "fix: no trailer", nil)
	g := testCLI(t)
	src := Source{URL: r.url}

	cs, next, err := g.Commits(context.Background(), src, "trunk", "CardOut", day(5), Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Commit{
		{SHA: c3, At: day(12)},
		{SHA: c2, Trailers: []string{"CO-AB-1", "CO-AB-2"}, At: day(10)},
	}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("commits = %+v\nwant %+v", cs, want)
	}
	if next != (Cursor{SHA: c3, At: day(12)}) {
		t.Fatalf("next = %+v", next)
	}
	if out := testGit(t, "", nil, "--git-dir="+repoPath(g, r.url), "config", "remote.origin.promisor"); out != "true" {
		t.Fatalf("cache is not a partial clone: promisor = %q", out)
	}

	c4 := r.commit(day(13), "feat: d\n\ncardout: CO-AB-3", nil)
	cs, next, err = g.Commits(context.Background(), src, "trunk", "CardOut", day(5), next)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].SHA != c4 || !reflect.DeepEqual(cs[0].Trailers, []string{"CO-AB-3"}) || next.SHA != c4 {
		t.Fatalf("after cursor: %+v, next %+v", cs, next)
	}

	cs, again, err := g.Commits(context.Background(), src, "trunk", "CardOut", day(5), next)
	if err != nil || len(cs) != 0 || again != next {
		t.Fatalf("nothing new: %+v, %+v, %v", cs, again, err)
	}
}

func TestGitCLICommitsEmptyWindow(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "old", nil)
	cs, next, err := testCLI(t).Commits(context.Background(), Source{URL: r.url}, "trunk", "CardOut", day(20), Cursor{})
	if err != nil || len(cs) != 0 || !next.IsZero() {
		t.Fatalf("empty window = %+v, %+v, %v", cs, next, err)
	}
}

func TestGitCLIRefusesNonHTTPS(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", nil)
	g := newGitCLI(t.TempDir(), zerolog.Nop())
	for _, u := range []string{r.url, "ssh://example.com/a/b", "git://example.com/a/b", "https://user:pw@example.com/a/b", "-uhttps://x/a/b", "/tmp/a/b"} {
		_, err := g.Probe(context.Background(), Source{URL: u})
		wantReason(t, err, ReasonUnsupported)
	}
	_, _, err := testCLI(t).Commits(context.Background(), Source{URL: r.url}, "trunk", "Card,Out)", time.Time{}, Cursor{})
	wantReason(t, err, ReasonUnsupported)
}

func TestGitCLINotFound(t *testing.T) {
	_, err := testCLI(t).Probe(context.Background(), Source{URL: "file://" + filepath.Join(t.TempDir(), "nope.git")})
	wantReason(t, err, ReasonNotFound)
}

const refuseFilter = `for a in "$@"; do
  case "$a" in --filter=*) echo "fatal: server does not support filter" >&2; exit 128;; esac
done`

// wrapGit writes a git wrapper that logs every call (args joined by "|", then the prompt and
// askpass env) and runs rule (a shell snippet) before the real git.
func wrapGit(t *testing.T, rule string) (bin, log string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "calls.log")
	bin = filepath.Join(dir, "git")
	script := `#!/bin/sh
printf '%s|' "$@" >> "` + log + `"
printf 'env:%s,%s\n' "$GIT_TERMINAL_PROMPT" "$GIT_ASKPASS" >> "` + log + `"
` + rule + `
exec "` + realGit + `" "$@"
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func TestGitCLIFilterFallbackKeepsDepth(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", map[string]string{".cardout.yaml": "version: 1\n"})
	wrapper, log := wrapGit(t, refuseFilter)
	g := testCLI(t)
	g.bin = wrapper

	got, err := g.ReadFile(context.Background(), Source{URL: r.url}, "trunk", ".cardout.yaml")
	if err != nil || string(got) != "version: 1\n" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	raw, _ := os.ReadFile(log)
	var retry string
	for call := range strings.SplitSeq(string(raw), "\n") {
		if strings.Contains(call, "|fetch|") && !strings.Contains(call, "--filter") {
			retry = call
		}
	}
	if !strings.Contains(retry, "|--depth=1|") || strings.Contains(retry, "--depth=200") {
		t.Fatalf("fallback fetch = %q, want --depth=1 kept", retry)
	}
}

func TestGitCLIOpenRecoversFromFailedInit(t *testing.T) {
	r := newTestRepo(t)
	c1 := r.commit(day(1), "init", nil)
	marker := filepath.Join(t.TempDir(), "fail-config")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper, _ := wrapGit(t, `for a in "$@"; do
  if [ "$a" = config ] && [ -e "`+marker+`" ]; then echo "error: could not lock config file" >&2; exit 255; fi
done`)
	g := testCLI(t)
	g.bin = wrapper
	src := Source{URL: r.url}

	if _, err := g.Head(context.Background(), src, "trunk"); err == nil {
		t.Fatal("Head succeeded although config failed")
	}
	entries, _ := os.ReadDir(g.dir)
	entries = slices.DeleteFunc(entries, func(e os.DirEntry) bool { return e.Name() == homeDir })
	if len(entries) != 0 {
		t.Fatalf("failed init left %v in the cache dir", entries)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if sha, err := g.Head(context.Background(), src, "trunk"); err != nil || sha != c1 {
		t.Fatalf("Head after recovery = %q, %v", sha, err)
	}
}

// TestGitCLIRangeMergeLanding lands a PR by merge commit: the PR commit is older than the
// base yet counted, while trailers reachable from the base are not.
func TestGitCLIRangeMergeLanding(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init\n\nCardOut: CO-AB-0", nil)
	testGit(t, r.work, nil, "branch", "feature")
	base := r.commit(day(5), "feat: base\n\nCardOut: CO-AB-5", nil)

	testGit(t, r.work, nil, "checkout", "--quiet", "feature")
	date := []string{"GIT_COMMITTER_DATE=" + day(3).Format(time.RFC3339), "GIT_AUTHOR_DATE=" + day(3).Format(time.RFC3339)}
	testGit(t, r.work, date, "commit", "--quiet", "--allow-empty", "-m", "feat: pr\n\nCardOut: CO-AB-1")
	pr := testGit(t, r.work, nil, "rev-parse", "HEAD")
	testGit(t, r.work, nil, "checkout", "--quiet", "trunk")
	date = []string{"GIT_COMMITTER_DATE=" + day(6).Format(time.RFC3339), "GIT_AUTHOR_DATE=" + day(6).Format(time.RFC3339)}
	testGit(t, r.work, date, "merge", "--quiet", "--no-ff", "-m", "Merge feature", "feature")
	merge := testGit(t, r.work, nil, "rev-parse", "HEAD")
	testGit(t, r.work, nil, "push", "--quiet", "origin", "trunk")

	cs, err := testCLI(t).Range(context.Background(), Source{URL: r.url}, base, "trunk", "CardOut")
	if err != nil {
		t.Fatal(err)
	}
	want := []Commit{
		{SHA: merge, At: day(6)},
		{SHA: pr, Trailers: []string{"CO-AB-1"}, At: day(3)},
	}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("Range = %+v\nwant %+v", cs, want)
	}
}

func TestGitCLIRangeDeepensToBase(t *testing.T) {
	r := newTestRepo(t)
	var shas []string
	for i := 1; i <= 6; i++ {
		shas = append(shas, r.commit(day(i), "c\n\nCardOut: CO-AB-"+strconv.Itoa(i), nil))
	}
	g := testCLI(t)
	g.deepenStep, g.deepenTries = 1, 3
	src := Source{URL: r.url}

	cs, err := g.Range(context.Background(), src, shas[2], "trunk", "CardOut")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 3 || cs[0].SHA != shas[5] || cs[2].SHA != shas[3] {
		t.Fatalf("Range = %+v", cs)
	}

	g = testCLI(t)
	g.deepenStep, g.deepenTries = 1, 3
	_, err = g.Range(context.Background(), src, shas[0], "trunk", "CardOut")
	wantReason(t, err, ReasonNotFound)
	_, err = g.Range(context.Background(), src, strings.Repeat("ab", 20), "trunk", "CardOut")
	wantReason(t, err, ReasonNotFound)
	_, err = g.Range(context.Background(), src, "HEAD~1", "trunk", "CardOut")
	wantReason(t, err, ReasonUnsupported)
}

// TestGitCLIHardeningAndFilterFallback runs git through a wrapper that logs every call and
// refuses --filter, as a host without partial-clone support does.
func TestGitCLIHardeningAndFilterFallback(t *testing.T) {
	r := newTestRepo(t)
	c1 := r.commit(day(10), "feat: a\n\nCardOut: CO-AB-1", nil)
	wrapper, log := wrapGit(t, refuseFilter)
	g := testCLI(t)
	g.bin = wrapper

	cs, _, err := g.Commits(context.Background(), Source{URL: r.url}, "trunk", "CardOut", day(5), Cursor{})
	if err != nil || len(cs) != 1 || cs[0].SHA != c1 {
		t.Fatalf("fallback commits = %+v, %v", cs, err)
	}
	if sha, err := g.Head(context.Background(), Source{URL: r.url}, "trunk"); err != nil || sha != c1 {
		t.Fatalf("Head = %q, %v", sha, err)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var fetches []string
	lsRemote := false
	for call := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		for _, want := range []string{"-c|credential.helper=|", "-c|http.followRedirects=false|", "-c|protocol.allow=never|", "-c|protocol.https.allow=always|", "env:0,true"} {
			if !strings.Contains(call, want) {
				t.Errorf("call %q lacks %q", call, want)
			}
		}
		if strings.Contains(call, "|ls-remote|--|origin|refs/heads/trunk|") {
			lsRemote = true
		}
		if strings.Contains(call, "|fetch|") {
			fetches = append(fetches, call)
			if !strings.Contains(call, "|--|origin|+refs/heads/trunk:refs/heads/trunk|") {
				t.Errorf("fetch %q does not put -- before the remote", call)
			}
		}
	}
	if len(fetches) != 2 || !strings.Contains(fetches[0], "|--filter=tree:0|--shallow-since=2026-11-05T12:00:00Z|") ||
		!strings.Contains(fetches[1], "|--depth=200|") || strings.Contains(fetches[1], "--filter") {
		t.Fatalf("fetches = %q", fetches)
	}
	if !lsRemote {
		t.Fatalf("Head did not run ls-remote -- origin refs/heads/trunk")
	}
	if out := testGit(t, "", nil, "--git-dir="+repoPath(g, r.url), "config", "remote.origin.url"); out != r.url {
		t.Fatalf("remote url = %q", out)
	}
}

func repoPath(g *gitCLI, url string) string {
	repo, unlock, err := g.open(context.Background(), url)
	if err != nil {
		panic(err)
	}
	unlock()
	return repo
}

func TestGitCLIReadFileTooLarge(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", map[string]string{".cardout.yaml": strings.Repeat("a", maxFileBytes+1)})
	_, err := testCLI(t).ReadFile(context.Background(), Source{URL: r.url}, "trunk", ".cardout.yaml")
	wantReason(t, err, ReasonTooLarge)
}

// fakeGit writes an executable shell script standing in for git.
func fakeGit(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGitCLIStdoutIsCapped(t *testing.T) {
	g := testCLI(t)
	g.bin = fakeGit(t, "head -c "+strconv.Itoa(maxStdoutBytes+1)+" /dev/zero")
	_, _, err := g.run(context.Background(), "", "log")
	wantReason(t, err, ReasonTooLarge)

	g.bin = fakeGit(t, "head -c "+strconv.Itoa(maxStdoutBytes)+" /dev/zero")
	if out, _, err := g.run(context.Background(), "", "log"); err != nil || len(out) != maxStdoutBytes {
		t.Fatalf("output at the limit = %d bytes, %v", len(out), err)
	}
}

func TestGitCLILogsStderrWithoutUserinfo(t *testing.T) {
	var logs bytes.Buffer
	g := testCLI(t)
	g.logger = zerolog.New(&logs).Level(zerolog.DebugLevel)
	g.bin = fakeGit(t, `echo "fatal: unable to access 'https://u:ghp_secret@git.example.com/a/b/': Could not resolve host" >&2; exit 128`)
	_, _, err := g.run(context.Background(), "", "ls-remote")
	wantReason(t, err, ReasonNetwork)
	if s := logs.String(); !strings.Contains(s, "Could not resolve host") || strings.Contains(s, "ghp_secret") || !strings.Contains(s, `"level":"debug"`) {
		t.Fatalf("log = %s", s)
	}
}

func TestNewSweepsStaleInitDirs(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, initPrefix+"123")
	keep := filepath.Join(dir, "0123456789abcdef.git")
	for _, d := range []string{filepath.Join(stale, "objects"), keep} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	New(dir, nil, "", zerolog.Nop())
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale init dir: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("cache removed: %v", err)
	}
}

func TestGitCLIReadFileBadSize(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", map[string]string{".cardout.yaml": "version: 1\n"})
	g := testCLI(t)
	g.bin = fakeGit(t, `case "$*" in *cat-file*) echo abc ;; *) exec git "$@" ;; esac`)
	_, err := g.ReadFile(context.Background(), Source{URL: r.url}, "trunk", ".cardout.yaml")
	wantReason(t, err, ReasonUnsupported)
}

func TestGitEnvDropsSecret(t *testing.T) {
	t.Setenv("CARDOUT_SECRET", strings.Repeat("x", 32))
	g := testCLI(t)
	g.bin = fakeGit(t, "env")
	out, _, err := g.run(context.Background(), "", "version")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "CARDOUT_SECRET") {
		t.Fatalf("git child env has CARDOUT_SECRET:\n%s", out)
	}
}

// TestGitCLIIgnoresEnclosingCheckout: git runs in its cache directory and looks for no
// repository above it, so neither the server's working directory nor a checkout around the
// cache rewrites the URL it reads with url.<base>.insteadOf.
func TestGitCLIIgnoresEnclosingCheckout(t *testing.T) {
	r := newTestRepo(t)
	r.commit(day(1), "init", nil)
	outer := t.TempDir()
	testGit(t, outer, nil, "init", "--quiet")
	testGit(t, outer, nil, "config", "url.file:///nonexistent/.insteadOf", r.url)
	t.Chdir(outer)

	for name, dir := range map[string]string{
		"working directory": filepath.Join(t.TempDir(), "cache"),
		"around the cache":  filepath.Join(outer, "cache"),
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitCLI(dir, zerolog.Nop())
			g.protocols = []string{"https", "file"}
			if b, err := g.Probe(context.Background(), Source{URL: r.url}); err != nil || b != "trunk" {
				t.Fatalf("Probe = %q, %v", b, err)
			}
			if _, err := g.Head(context.Background(), Source{URL: r.url}, "trunk"); err != nil {
				t.Fatalf("Head = %v", err)
			}
		})
	}
}

// TestGitCLIRelativeCacheDir: a relative cache dir (the default data dir) names the same
// caches from git's working directory as from the server's.
func TestGitCLIRelativeCacheDir(t *testing.T) {
	r := newTestRepo(t)
	c1 := r.commit(day(1), "init", nil)
	t.Chdir(t.TempDir())
	g := newGitCLI("cache", zerolog.Nop())
	g.protocols = []string{"https", "file"}
	for range 2 {
		if sha, err := g.Head(context.Background(), Source{URL: r.url}, "trunk"); err != nil || sha != c1 {
			t.Fatalf("Head = %q, %v", sha, err)
		}
	}
	if _, err := os.Stat(filepath.Join("cache", "cache")); !os.IsNotExist(err) {
		t.Fatalf("git wrote under cache/cache: %v", err)
	}
}

// TestGitCLIHomeIsEmpty:git sees an empty HOME, so no ~/.netrc or ~/.gitconfig of the
// server's user applies, and stops looking for a repository at the cache's parent.
func TestGitCLIHomeIsEmpty(t *testing.T) {
	g := testCLI(t)
	g.bin = fakeGit(t, `echo "HOME=$HOME"; echo "CEIL=$GIT_CEILING_DIRECTORIES"; echo "PWD=$(pwd -P)"; ls -A "$HOME"`)
	out, _, err := g.run(context.Background(), "", "version")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(g.dir)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 {
		t.Fatalf("HOME is not an empty directory:\n%s", out)
	}
	home, ceil, pwd := strings.TrimPrefix(lines[0], "HOME="), strings.TrimPrefix(lines[1], "CEIL="), strings.TrimPrefix(lines[2], "PWD=")
	if home == os.Getenv("HOME") || !strings.HasPrefix(home, g.dir) {
		t.Errorf("HOME = %q, want an empty directory under %s", home, g.dir)
	}
	if pwd != dir {
		t.Errorf("git ran in %q, want %q", pwd, dir)
	}
	if abs, _ := filepath.Abs(filepath.Dir(g.dir)); ceil != abs {
		t.Errorf("GIT_CEILING_DIRECTORIES = %q, want %q", ceil, abs)
	}
}
