package gitsrc

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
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
	g := newGitCLI(filepath.Join(t.TempDir(), "cache"), false, zerolog.Nop())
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
	g := newGitCLI(t.TempDir(), false, zerolog.Nop())
	for _, u := range []string{r.url, "ssh://example.com/a/b", "git://example.com/a/b", "https://user:pw@example.com/a/b", "-uhttps://x/a/b", "/tmp/a/b"} {
		_, err := g.Probe(context.Background(), Source{URL: u})
		wantReason(t, err, ReasonUnsupported)
	}
	_, _, err := testCLI(t).Commits(context.Background(), Source{URL: r.url}, "trunk", "Card,Out)", time.Time{}, Cursor{})
	wantReason(t, err, ReasonUnsupported)
}

// stubResolve answers addrs for every host, recording the hosts asked; nil addrs answers a lookup
// failure.
func stubResolve(asked *[]string, addrs ...string) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		*asked = append(*asked, host)
		if len(addrs) == 0 {
			return nil, errors.New("no such host")
		}
		out := make([]netip.Addr, len(addrs))
		for i, a := range addrs {
			out[i] = netip.MustParseAddr(a)
		}
		return out, nil
	}
}

// TestGitCLIRefusesLocalAddresses: a host whose name resolves to this machine, a link-local or a
// cloud metadata address (any one of its addresses) is refused as unsupported by every read
// before git runs, whether or not the reader allows private addresses, and one that does not
// resolve as network.
func TestGitCLIRefusesLocalAddresses(t *testing.T) {
	const u = "https://127.0.0.1.nip.io/a/b"
	ran := filepath.Join(t.TempDir(), "ran")
	reads := map[string]func(g *gitCLI) error{
		"Probe": func(g *gitCLI) error { _, err := g.Probe(context.Background(), Source{URL: u}); return err },
		"Head":  func(g *gitCLI) error { _, err := g.Head(context.Background(), Source{URL: u}, "main"); return err },
		"ReadFile": func(g *gitCLI) error {
			_, err := g.ReadFile(context.Background(), Source{URL: u}, "main", ".cardout.yaml")
			return err
		},
		"Commits": func(g *gitCLI) error {
			_, _, err := g.Commits(context.Background(), Source{URL: u}, "main", "CardOut", time.Time{}, Cursor{})
			return err
		},
		"Range": func(g *gitCLI) error {
			_, err := g.Range(context.Background(), Source{URL: u}, "main", strings.Repeat("a", 40), "CardOut")
			return err
		},
	}
	for name, tc := range map[string]struct {
		addrs  []string
		reason string
	}{
		"loopback":         {[]string{"127.0.0.1"}, ReasonUnsupported},
		"loopback v6":      {[]string{"::1"}, ReasonUnsupported},
		"mapped loopback":  {[]string{"::ffff:127.0.0.1"}, ReasonUnsupported},
		"unspecified":      {[]string{"0.0.0.0"}, ReasonUnsupported},
		"this network":     {[]string{"0.1.2.3"}, ReasonUnsupported},
		"link-local":       {[]string{"169.254.10.1"}, ReasonUnsupported},
		"metadata":         {[]string{"169.254.169.254"}, ReasonUnsupported},
		"metadata v6":      {[]string{"fd00:ec2::254"}, ReasonUnsupported},
		"link-local v6":    {[]string{"fe80::1"}, ReasonUnsupported},
		"one of several":   {[]string{"93.184.216.34", "127.0.0.1"}, ReasonUnsupported},
		"does not resolve": {nil, ReasonNetwork},
	} {
		for read, fn := range reads {
			for _, private := range []bool{false, true} {
				var asked []string
				g := testCLI(t)
				g.private = private
				g.bin = fakeGit(t, "touch "+ran+"; exit 1")
				g.resolve = stubResolve(&asked, tc.addrs...)
				err := fn(g)
				if e, ok := errors.AsType[*ReadError](err); !ok || e.Reason != tc.reason || e.Detail != "" {
					t.Fatalf("%s %s private=%v: err = %v, want %s", name, read, private, err, tc.reason)
				}
				if !slices.Equal(asked, []string{"127.0.0.1.nip.io"}) {
					t.Fatalf("%s %s: resolved %v", name, read, asked)
				}
				if _, err := os.Stat(ran); err == nil {
					t.Fatalf("%s %s: git ran for a refused host", name, read)
				}
			}
		}
	}
}

// TestGitCLIRefusesPrivateAddresses: a host with an address in 10/8, 172.16/12, 192.168/16,
// 100.64/10, fc00::/7 or a special-purpose range that is not public (benchmarking, documentation,
// reserved, Teredo), or an IPv6 address carrying such an IPv4, is refused as unsupported before
// git runs, the error and a warn line naming CARDOUT_GIT_PRIVATE; a reader that allows private
// addresses runs git pinned to it. The addresses next to each range are read either way.
func TestGitCLIRefusesPrivateAddresses(t *testing.T) {
	const u = "https://git.corp.example/a/b"
	for _, addr := range []string{
		"10.0.0.7", "10.255.255.255", "172.16.0.1", "172.31.255.254", "192.168.1.1", "100.64.0.1",
		"100.127.255.254", "fc00::1", "fd12:3456::1", "::ffff:10.0.0.7", "fec0::1", "feff::1",
		"64:ff9b::a00:1", "2002:a00:1::1", "::10.0.0.1", "64:ff9b::c0a8:101", "2002:6440:1::",
		// special-purpose ranges that are not public
		"198.18.0.1", "198.19.255.255", "192.0.0.1", "192.0.2.1", "198.51.100.7", "203.0.113.5",
		"240.0.0.1", "255.255.255.255", "2001::1", "2001:0:ffff:ffff::1", "2001:db8::1", "2001:db8:ffff::1",
		"::ffff:198.18.0.1", "64:ff9b::c612:1", "2002:cb00:7105::1", "::203.0.113.5",
		// NAT64 local-use, IPv4-translated and ISATAP carrying a private IPv4
		"64:ff9b:1::a00:1", "64:ff9b:1:ffff:ffff:ffff:c0a8:101", "::ffff:0:10.0.0.1", "::ffff:0:198.18.0.1",
		"2606:2800:220:1:0:5efe:a00:1", "2606:2800:220:1:200:5efe:c0a8:101", "2606:2800:220:1:0:5efe:c000:201",
	} {
		ran := filepath.Join(t.TempDir(), "ran")
		var asked []string
		var logs bytes.Buffer
		g := testCLI(t)
		g.logger = zerolog.New(&logs)
		g.bin, g.resolve = fakeGit(t, "touch "+ran+"; exit 1"), stubResolve(&asked, "93.184.216.34", addr)
		_, err := g.Probe(context.Background(), Source{URL: u})
		if e, ok := errors.AsType[*ReadError](err); !ok || e.Reason != ReasonUnsupported || !strings.Contains(err.Error(), PrivateRefused) {
			t.Fatalf("%s: err = %v, want unsupported naming the env", addr, err)
		}
		if s := logs.String(); !strings.Contains(s, PrivateRefused) || !strings.Contains(s, `"level":"warn"`) {
			t.Fatalf("%s: log = %s", addr, s)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatalf("%s: git ran for a refused host", addr)
		}

		wrapper, log := wrapGit(t, "exit 1")
		logs.Reset()
		g.private, g.bin = true, wrapper
		_, _ = g.Probe(context.Background(), Source{URL: u})
		if raw, _ := os.ReadFile(log); !strings.Contains(string(raw), "|http.curloptResolve=git.corp.example:443:93.184.216.34,") {
			t.Fatalf("%s allowed: git calls = %s, want the host pinned", addr, raw)
		}
		if strings.Contains(logs.String(), PrivateRefused) {
			t.Fatalf("%s allowed: log = %s", addr, logs.String())
		}
	}

	// next to each range, and an IPv6 address carrying a public IPv4: read either way
	for _, addr := range []string{
		"9.255.255.255", "11.0.0.1", "172.15.255.255", "172.32.0.1", "192.169.0.1", "100.63.255.255",
		"100.128.0.1", "fbff::1", "64:ff9b::5db8:d822", "2002:5db8:d822::1", "::93.184.216.34",
		"198.17.255.255", "198.20.0.1", "192.0.1.1", "192.0.3.1", "198.51.99.1", "198.51.101.1", "203.0.112.1",
		"203.0.114.1", "223.255.255.1", "2001:1::1", "2001:db7::1", "2001:db9::1", "2606:2800:220:1::1",
		"64:ff9b:1::5db8:d822", "64:ff9b:2::a00:1", "::ffff:0:93.184.216.34", "::fffe:0:a00:1",
		"2606:2800:220:1:0:5efe:5db8:d822", "2606:2800:220:1:200:5efe:5db8:d822", "2606:2800:220:1:100:5efe:a00:1",
	} {
		for _, private := range []bool{false, true} {
			var asked []string
			var logs bytes.Buffer
			wrapper, log := wrapGit(t, "exit 1")
			g := testCLI(t)
			g.private, g.logger = private, zerolog.New(&logs)
			g.bin, g.resolve = wrapper, stubResolve(&asked, addr)
			_, err := g.Probe(context.Background(), Source{URL: u})
			// git ran and failed by the wrapper's rule: not a refusal, which never starts git
			if e, ok := errors.AsType[*ReadError](err); !ok || e.Detail != "" {
				t.Fatalf("%s private=%v: err = %v, want git's own failure", addr, private, err)
			}
			if raw, _ := os.ReadFile(log); !strings.Contains(string(raw), "|http.curloptResolve=git.corp.example:443:") {
				t.Fatalf("%s private=%v: git calls = %s, want git run for a public address", addr, private, raw)
			}
			if strings.Contains(logs.String(), PrivateRefused) || strings.Contains(logs.String(), "local address") {
				t.Fatalf("%s private=%v: log = %s", addr, private, logs.String())
			}
		}
	}
}

// TestGitCLIRefusesForbiddenWhenPrivateAllowed: with private addresses allowed, an answer that
// mixes a private address with a forbidden one, or an IPv6 address carrying a forbidden IPv4
// (NAT64 and its local-use prefix, 6to4, IPv4-compatible, IPv4-translated, ISATAP), is still refused as a local address, not as a private one.
func TestGitCLIRefusesForbiddenWhenPrivateAllowed(t *testing.T) {
	const u = "https://git.corp.example/a/b"
	for name, addrs := range map[string][]string{
		"private then loopback":  {"10.0.0.7", "127.0.0.1"},
		"loopback then private":  {"127.0.0.1", "10.0.0.7"},
		"private then metadata":  {"192.168.1.1", "169.254.169.254"},
		"private then metadata6": {"fd12:3456::1", "fd00:ec2::254"},
		"nat64 loopback":         {"64:ff9b::7f00:1"},
		"nat64 metadata":         {"64:ff9b::a9fe:a9fe"},
		"6to4 loopback":          {"2002:7f00:1::1"},
		"6to4 metadata":          {"2002:a9fe:a9fe::1"},
		"compatible loopback":    {"::127.0.0.1"},
		"compatible metadata":    {"::169.254.169.254"},
		"nat64 local loopback":   {"64:ff9b:1::7f00:1"},
		"nat64 local metadata":   {"64:ff9b:1::a9fe:a9fe"},
		"translated loopback":    {"::ffff:0:127.0.0.1"},
		"translated link-local":  {"::ffff:0:169.254.10.1"},
		"isatap loopback":        {"2606:2800:220:1:0:5efe:7f00:1"},
		"isatap link-local":      {"2606:2800:220:1:200:5efe:a9fe:a01"},
		"isatap in 6to4":         {"2002:5db8:d822:1:0:5efe:7f00:1"},
		"special then loopback":  {"198.18.0.1", "127.0.0.1"},
	} {
		for _, private := range []bool{true, false} {
			if !private && privateAddr(netip.MustParseAddr(addrs[0])) {
				continue // refused as private first: the other test's case
			}
			ran := filepath.Join(t.TempDir(), "ran")
			var asked []string
			var logs bytes.Buffer
			g := testCLI(t)
			g.private, g.logger = private, zerolog.New(&logs)
			g.bin, g.resolve = fakeGit(t, "touch "+ran+"; exit 1"), stubResolve(&asked, addrs...)
			_, err := g.Probe(context.Background(), Source{URL: u})
			if e, ok := errors.AsType[*ReadError](err); !ok || e.Reason != ReasonUnsupported || e.Detail != "" {
				t.Fatalf("%s private=%v: err = %v, want unsupported without the private hint", name, private, err)
			}
			if s := logs.String(); !strings.Contains(s, "local address") || strings.Contains(s, PrivateRefused) {
				t.Fatalf("%s private=%v: log = %s", name, private, s)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatalf("%s private=%v: git ran for a refused host", name, private)
			}
		}
	}
}

// TestPrivateRefusedText pins the words operators and the docs rely on.
func TestPrivateRefusedText(t *testing.T) {
	const want = "private address; set CARDOUT_GIT_PRIVATE=1 to read repositories on a private network"
	if PrivateRefused != want {
		t.Fatalf("PrivateRefused = %q", PrivateRefused)
	}
	if got := (&ReadError{Reason: ReasonUnsupported, Detail: PrivateRefused}).Error(); got != "repository unreadable: unsupported: "+want {
		t.Fatalf("Error() = %q", got)
	}
}

// TestGitCLIPinsCheckedAddresses: every git a read runs carries http.curloptResolve pinning the
// URL's host and port to all the addresses checked (IPv6 in brackets), so git does not look the
// name up again; a literal address is not pinned.
func TestGitCLIPinsCheckedAddresses(t *testing.T) {
	var asked []string
	wrapper, log := wrapGit(t, `case "$*" in *ls-remote*) exit 1;; esac`)
	g := testCLI(t)
	g.bin, g.resolve = wrapper, stubResolve(&asked, "93.184.216.34", "2606:2800:220:1::1")
	_, _ = g.Head(context.Background(), Source{URL: "https://git.example.com:8443/a/b"}, "main")
	raw, _ := os.ReadFile(log)
	calls := strings.Split(strings.TrimSpace(string(raw)), "\n")
	const pin = "|http.curloptResolve=git.example.com:8443:93.184.216.34,[2606:2800:220:1::1]|"
	n := 0
	for _, call := range calls {
		if strings.HasPrefix(call, "env:") {
			continue
		}
		n++
		if !strings.Contains(call, pin) {
			t.Fatalf("git call %q lacks %s", call, pin)
		}
	}
	if n < 3 { // init, config, ls-remote
		t.Fatalf("git calls = %q", calls)
	}

	wrapper, log = wrapGit(t, "exit 1")
	g = testCLI(t)
	g.bin, g.resolve = wrapper, stubResolve(&asked, "93.184.216.34")
	_, _ = g.Probe(context.Background(), Source{URL: "https://93.184.216.34/a/b"})
	if raw, _ := os.ReadFile(log); !strings.Contains(string(raw), "ls-remote") || strings.Contains(string(raw), "curloptResolve") {
		t.Fatalf("git calls for a literal address = %s", raw)
	}
}

// TestGitCLIPinReachesGit: the real git connects where the pin says, not where the name resolves
// (pinned.invalid resolves nowhere), so a DNS answer that changes after the check is not used.
func TestGitCLIPinReachesGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	for _, k := range []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"} {
		t.Setenv(k, "")
	}
	hosts := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hosts <- r.Host:
		default:
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	port := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	g := testCLI(t)
	g.protocols = []string{"http"}
	ctx := context.WithValue(context.Background(), pinKey{}, "pinned.invalid:"+port+":127.0.0.1")
	_, _, _ = g.run(ctx, "", "ls-remote", "--", "http://pinned.invalid:"+port+"/a/b")
	select {
	case h := <-hosts:
		if want := "pinned.invalid:" + port; h != want {
			t.Fatalf("git asked for host %q, want %q", h, want)
		}
	default:
		out, _ := exec.Command("git", "--version").Output()
		t.Skipf("git did not honour http.curloptResolve (%s): needs git 2.37 or later", strings.TrimSpace(string(out)))
	}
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
			g := newGitCLI(dir, false, zerolog.Nop())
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
	g := newGitCLI("cache", false, zerolog.Nop())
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
