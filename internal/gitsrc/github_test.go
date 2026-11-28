package gitsrc

import (
	"bytes"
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

func TestGitHubETagCacheIsBounded(t *testing.T) {
	var conditional atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			conditional.Add(1)
		}
		w.Header().Set("ETag", `"`+r.URL.RawQuery+`"`)
		if strings.Contains(r.URL.Path, "/compare/") {
			fmt.Fprint(w, `{"commits":[]}`)
			return
		}
		fmt.Fprint(w, "[]")
	})
	for d := 1; d <= 5; d++ {
		if _, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", day(d), Cursor{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []string{"1111111", "2222222", "3333333"} {
		if _, err := g.Range(context.Background(), ghSrc, b, "trunk", "CardOut"); err != nil {
			t.Fatal(err)
		}
	}
	if len(g.etags) != 2 || conditional.Load() != 0 {
		t.Fatalf("cache entries = %d, conditional requests = %d; want 2, 0", len(g.etags), conditional.Load())
	}
	if _, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", day(5), Cursor{}); err != nil {
		t.Fatal(err)
	}
	if conditional.Load() != 1 {
		t.Fatalf("repeated URL was not revalidated")
	}
}

func TestGitHubETag(t *testing.T) {
	var hits, revalidated atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			revalidated.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, `{"default_branch":"trunk"}`)
	})
	for range 2 {
		b, err := g.Probe(context.Background(), ghSrc)
		if err != nil || b != "trunk" {
			t.Fatalf("Probe = %q, %v", b, err)
		}
	}
	if hits.Load() != 2 || revalidated.Load() != 1 {
		t.Fatalf("hits = %d, revalidated = %d", hits.Load(), revalidated.Load())
	}
}

func TestGitHubErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		reason string
	}{
		{"unauthorized", http.StatusUnauthorized, nil, ReasonAuth},
		{"forbidden", http.StatusForbidden, nil, ReasonAuth},
		{"not found", http.StatusNotFound, nil, ReasonNotFound},
		{"rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, ReasonRateLimited},
		{"secondary rate limit", http.StatusForbidden, map[string]string{"Retry-After": "30"}, ReasonRateLimited},
		{"too many", http.StatusTooManyRequests, nil, ReasonRateLimited},
		{"server error", http.StatusBadGateway, nil, ReasonNetwork},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"message":"`+testToken+`"}`)
			})
			_, err := g.Probe(context.Background(), ghSrc)
			wantReason(t, err, tc.reason)
		})
	}
}

func TestGitHubBacksOffAfterRateLimit(t *testing.T) {
	var hits atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }

	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	_, err = g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	if hits.Load() != 1 {
		t.Fatalf("hits during backoff = %d, want 1", hits.Load())
	}
	now = now.Add(61 * time.Second)
	_, _ = g.Probe(context.Background(), ghSrc)
	if hits.Load() != 2 {
		t.Fatalf("hits after backoff = %d, want 2", hits.Load())
	}
}

func TestGitHubNetworkError(t *testing.T) {
	g, srv := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonNetwork)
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

func TestParseTrailers(t *testing.T) {
	cases := []struct {
		name, msg string
		want      []string
	}{
		{"subject only", "CardOut: CO-A-1", nil},
		{"trailer block", "feat: x\n\nbody text\n\nCardOut: CO-A-1\nSigned-off-by: a <a@b>\nCardOut: CO-A-2\n", []string{"CO-A-1", "CO-A-2"}},
		{"case-insensitive key", "feat: x\n\ncardout: CO-A-1", []string{"CO-A-1"}},
		{"spaces around colon", "feat: x\n\nCardOut :  CO-A-1  ", []string{"CO-A-1"}},
		{"continuation", "feat: x\n\nCardOut: CO-A-1\n  more", []string{"CO-A-1 more"}},
		{"not a trailer block", "feat: x\n\nsee CardOut: CO-A-1 here\nCardOut: CO-A-2", nil},
		{"trailer only in body", "feat: x\n\nCardOut: CO-A-1\n\nfinal paragraph", nil},
		{"crlf", "feat: x\r\n\r\nCardOut: CO-A-1\r\n", []string{"CO-A-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseTrailers(tc.msg, "CardOut"); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseTrailers = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGitHubDoesNotFollowLinkToAnotherHost(t *testing.T) {
	var hits atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Link", `<https://evil.example/steal?page=2>; rel="next"`)
		fmt.Fprint(w, `[{"sha":"c1","commit":{"message":"x","committer":{"date":"2026-11-01T00:00:00Z"}}}]`)
	})
	cs, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, Cursor{})
	if err != nil || len(cs) != 1 || hits.Load() != 1 {
		t.Fatalf("commits = %+v, %v after %d requests", cs, err, hits.Load())
	}
}

func TestGitHubRefusesRedirectToAnotherHost(t *testing.T) {
	var other atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	t.Cleanup(evil.Close)
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/x", http.StatusFound)
	})
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonNetwork)
	if other.Load() != 0 {
		t.Fatalf("redirect to another host followed")
	}
}

func TestGitHubFollowsRedirectOnAPIHost(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/cmj0121/cardout" {
			http.Redirect(w, r, "/repositories/1", http.StatusMovedPermanently)
			return
		}
		fmt.Fprint(w, `{"default_branch":"trunk"}`)
	})
	if b, err := g.Probe(context.Background(), ghSrc); err != nil || b != "trunk" {
		t.Fatalf("Probe = %q, %v", b, err)
	}
}

func TestGitHubBodyTooLarge(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, maxBody+1))
	})
	_, err := g.ReadFile(context.Background(), ghSrc, "trunk", ".cardout.yaml")
	wantReason(t, err, ReasonTooLarge)
}

func TestGitHubLogsBackoffWithoutToken(t *testing.T) {
	var logs bytes.Buffer
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	g.logger = zerolog.New(&logs)
	_, err := g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	if s := logs.String(); !strings.Contains(s, `"level":"warn"`) || !strings.Contains(s, `"until"`) || strings.Contains(s, testToken) {
		t.Fatalf("log = %s", s)
	}
}
