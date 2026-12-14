package gitsrc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

const testToken = "ghp_secretTOKEN123"

func newTestGitHub(t *testing.T, h http.HandlerFunc) (*github, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newGitHub(srv.Client(), srv.URL, zerolog.Nop()), srv
}

var ghSrc = Source{URL: "https://github.com/cmj0121/cardout", GitHub: true, Token: testToken}

func wantReason(t *testing.T, err error, reason string) {
	t.Helper()
	if re, ok := errors.AsType[*ReadError](err); !ok || re.Reason != reason {
		t.Fatalf("err = %v, want ReadError %q", err, reason)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("error leaks the token: %v", err)
	}
}

func TestGitHubProbe(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/cmj0121/cardout" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		fmt.Fprint(w, `{"default_branch":"trunk"}`)
	})
	b, err := g.Probe(context.Background(), ghSrc)
	if err != nil || b != "trunk" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
}

func TestGitHubAnonymousSendsNoAuthorization(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("anonymous request sent Authorization")
		}
		fmt.Fprint(w, `{"default_branch":"main"}`)
	})
	src := ghSrc
	src.Token = ""
	if _, err := g.Probe(context.Background(), src); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubHead(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github.sha" || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("headers = %v", r.Header)
		}
		switch r.URL.Path {
		case "/repos/cmj0121/cardout/commits/trunk":
			fmt.Fprint(w, "0123456789abcdef0123456789abcdef01234567")
		case "/repos/cmj0121/cardout/commits/limited":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
	})
	sha, err := g.Head(context.Background(), ghSrc, "trunk")
	if err != nil || sha != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("Head = %q, %v", sha, err)
	}
	_, err = g.Head(context.Background(), ghSrc, "nope")
	wantReason(t, err, ReasonNotFound)
	_, err = g.Head(context.Background(), ghSrc, "limited")
	wantReason(t, err, ReasonRateLimited)
	_, err = g.Head(context.Background(), ghSrc, "-x")
	wantReason(t, err, ReasonUnsupported)
}

func TestGitHubReadFile(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/cmj0121/cardout/contents/.cardout.yaml" && r.URL.Query().Get("ref") == "trunk":
			if !strings.Contains(r.Header.Get("Accept"), "raw") {
				t.Errorf("Accept = %q", r.Header.Get("Accept"))
			}
			fmt.Fprint(w, "version: 1\n")
		default:
			http.NotFound(w, r)
		}
	})
	got, err := g.ReadFile(context.Background(), ghSrc, "trunk", ".cardout.yaml")
	if err != nil || string(got) != "version: 1\n" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	got, err = g.ReadFile(context.Background(), ghSrc, "other", ".cardout.yaml")
	if err != nil || got != nil {
		t.Fatalf("missing file = %q, %v; want nil, nil", got, err)
	}
}

func commitJSON(sha, date, msg string) string {
	return fmt.Sprintf(`{"sha":%q,"commit":{"message":%q,"committer":{"date":%q}}}`, sha, msg, date)
}

func TestGitHubCommitsPaginatesAndParsesTrailers(t *testing.T) {
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	var srvURL string
	g, srv := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/repos/cmj0121/cardout/commits" || q.Get("sha") != "trunk" || q.Get("per_page") != "100" {
			http.NotFound(w, r)
			return
		}
		if q.Get("since") != "2026-11-01T00:00:00Z" {
			t.Errorf("since = %q", q.Get("since"))
		}
		if q.Get("page") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/cmj0121/cardout/commits?sha=trunk&per_page=100&since=2026-11-01T00:00:00Z&page=2>; rel="next", <x>; rel="last"`, srvURL))
			fmt.Fprint(w, "["+commitJSON("c3", "2026-11-20T00:00:00Z", "feat: c\n\nbody\n\nCardOut: CO-AB-3\nSigned-off-by: x")+","+
				commitJSON("c2", "2026-11-10T00:00:00Z", "fix: no trailer")+"]")
			return
		}
		fmt.Fprint(w, "["+commitJSON("c1", "2026-11-05T00:00:00Z", "feat: a\n\ncardout: CO-AB-1\nCardOut: CO-AB-2")+"]")
	})
	srvURL = srv.URL

	cs, next, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", since, Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Commit{
		{SHA: "c3", Trailers: []string{"CO-AB-3"}, At: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)},
		{SHA: "c2", At: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)},
		{SHA: "c1", Trailers: []string{"CO-AB-1", "CO-AB-2"}, At: time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("commits = %+v\nwant %+v", cs, want)
	}
	if next != (Cursor{SHA: "c3", At: want[0].At}) {
		t.Fatalf("next = %+v", next)
	}
}

func TestGitHubCommitsAfterCursor(t *testing.T) {
	curAt := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("since"); got != "2026-11-19T00:00:00Z" {
			t.Errorf("since = %q, want cursor time minus slack", got)
		}
		fmt.Fprint(w, "["+commitJSON("c4", "2026-11-21T00:00:00Z", "feat: d\n\nCardOut: CO-AB-4")+","+
			commitJSON("c3", "2026-11-20T00:00:00Z", "feat: c")+","+
			commitJSON("old", "2026-11-19T12:00:00Z", "feat: older than the cursor")+"]")
	})
	cur := Cursor{SHA: "c3", At: curAt}
	cs, next, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].SHA != "c4" || next.SHA != "c4" {
		t.Fatalf("commits = %+v, next = %+v", cs, next)
	}

	g2, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "["+commitJSON("c3", "2026-11-20T00:00:00Z", "feat: c")+"]")
	})
	cs, next, err = g2.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, cur)
	if err != nil || len(cs) != 0 || next != cur {
		t.Fatalf("no new commits: %+v, %+v, %v", cs, next, err)
	}
}

func TestGitHubRange(t *testing.T) {
	base := "1111111111111111111111111111111111111111"
	var srvURL string
	g, srv := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/cmj0121/cardout/compare/"+base+"...trunk" || r.URL.Query().Get("per_page") != "100" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?per_page=100&page=2>; rel="next"`, srvURL, r.URL.Path))
			fmt.Fprint(w, `{"commits":[`+commitJSON("pr", "2026-11-03T00:00:00Z", "feat: pr\n\nCardOut: CO-AB-1")+`]}`)
			return
		}
		fmt.Fprint(w, `{"commits":[`+commitJSON("merge", "2026-11-06T00:00:00Z", "Merge pull request #1")+`]}`)
	})
	srvURL = srv.URL

	cs, err := g.Range(context.Background(), ghSrc, base, "trunk", "CardOut")
	if err != nil {
		t.Fatal(err)
	}
	want := []Commit{
		{SHA: "merge", At: time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)},
		{SHA: "pr", Trailers: []string{"CO-AB-1"}, At: time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("Range = %+v\nwant %+v", cs, want)
	}
	_, err = g.Range(context.Background(), ghSrc, "2222222222222222222222222222222222222222", "trunk", "CardOut")
	wantReason(t, err, ReasonNotFound)
	_, err = g.Range(context.Background(), ghSrc, "main~1", "trunk", "CardOut")
	wantReason(t, err, ReasonUnsupported)
}

// endlessPages answers every request with one commit and a Link to another page.
func endlessPages(t *testing.T, compare bool) (*github, *atomic.Int32) {
	var requests atomic.Int32
	var srv *httptest.Server
	g, srv := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=%d>; rel="next"`, srv.URL, r.URL.Path, n+1))
		c := fmt.Sprintf(`{"sha":"%040d","commit":{"message":"m","committer":{"date":"2026-11-01T00:00:00Z"}}}`, n)
		if compare {
			fmt.Fprint(w, `{"commits":[`+c+`]}`)
			return
		}
		fmt.Fprint(w, "["+c+"]")
	})
	return g, &requests
}

func TestGitHubCommitsPagesAreCapped(t *testing.T) {
	g, requests := endlessPages(t, false)
	_, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, Cursor{})
	wantReason(t, err, ReasonTooLarge)
	if n := requests.Load(); n != maxCommitPages {
		t.Fatalf("requests = %d, want %d", n, maxCommitPages)
	}
}

func TestGitHubRangePagesAreCapped(t *testing.T) {
	g, requests := endlessPages(t, true)
	_, err := g.Range(context.Background(), ghSrc, "1111111", "trunk", "CardOut")
	wantReason(t, err, ReasonTooLarge)
	if n := requests.Load(); n != maxCommitPages {
		t.Fatalf("requests = %d, want %d", n, maxCommitPages)
	}
}

func TestGitHubUnsupportedSource(t *testing.T) {
	g := newGitHub(http.DefaultClient, "http://127.0.0.1:1", zerolog.Nop())
	for _, u := range []string{"https://gitlab.com/a/b", "https://github.com/only", "http://github.com/a/b", "https://github.com/a/b/c"} {
		_, err := g.Probe(context.Background(), Source{URL: u, GitHub: true})
		wantReason(t, err, ReasonUnsupported)
	}
	_, _, err := g.Commits(context.Background(), ghSrc, "--evil", "CardOut", time.Time{}, Cursor{})
	wantReason(t, err, ReasonUnsupported)
}

func TestParseAPIBase(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", defaultAPI},
		{"https://api.github.com", "https://api.github.com"},
		{"http://127.0.0.1:9000/", "http://127.0.0.1:9000"},
		{"https://ghe.example.com/api/v3//", "https://ghe.example.com/api/v3"},
	} {
		if got, err := ParseAPIBase(tc.in); err != nil || got != tc.want {
			t.Errorf("ParseAPIBase(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{
		"api.github.com", "ftp://api.github.com", "https://", "https://:443", "https://user:pw@ghe.example.com",
		"https://ghe.example.com/?x=1", "https://ghe.example.com/?", "https://ghe.example.com/#top", "https://ghe.example.com#",
		"https://ghe example.com", "/api/v3",
	} {
		if got, err := ParseAPIBase(in); err == nil {
			t.Errorf("ParseAPIBase(%q) = %q, want an error", in, got)
		}
	}
	if _, err := ParseAPIBase("https://user:s3cret@ghe.example.com"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("credentials error = %v, want one without the password", err)
	}
}
