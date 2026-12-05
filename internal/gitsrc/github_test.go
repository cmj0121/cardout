package gitsrc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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
	if g.etags.len() != 2 || conditional.Load() != 0 {
		t.Fatalf("cache entries = %d, conditional requests = %d; want 2, 0", g.etags.len(), conditional.Load())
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
	want := now.Add(60 * time.Second)
	if e, _ := errors.AsType[*ReadError](err); !e.Until.Equal(want) {
		t.Fatalf("Until = %v, want %v", e.Until, want)
	}
	_, err = g.Probe(context.Background(), ghSrc)
	wantReason(t, err, ReasonRateLimited)
	if e, _ := errors.AsType[*ReadError](err); !e.Until.Equal(want) {
		t.Fatalf("Until during backoff = %v, want %v", e.Until, want)
	}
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
		{"issue reference beside", "feat: x\n\nbody\n\nRefs: #12\nCardOut: CO-A-1", []string{"CO-A-1"}},
		{"issue in another repo", "feat: x\n\nCardOut: CO-A-1\nRefs: octo/other#12", []string{"CO-A-1"}},
		{"issue reference without colon", "feat: x\n\nRefs #12\nCardOut: CO-A-1", nil},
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
	// %s is the API base: a page link must stay on its host, look-alikes included
	for _, link := range []string{"https://evil.example/steal?page=2", "%s.evil.example/steal?page=2", "%s@evil.example/steal", "%s:1/steal"} {
		t.Run(link, func(t *testing.T) {
			var hits atomic.Int32
			var g *github
			g, _ = newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				next := link
				if strings.Contains(link, "%s") {
					next = fmt.Sprintf(link, g.api)
				}
				w.Header().Set("Link", "<"+next+`>; rel="next"`)
				fmt.Fprint(w, `[{"sha":"c1","commit":{"message":"x","committer":{"date":"2026-11-01T00:00:00Z"}}}]`)
			})
			cs, _, err := g.Commits(context.Background(), ghSrc, "trunk", "CardOut", time.Time{}, Cursor{})
			if err != nil || len(cs) != 1 || hits.Load() != 1 {
				t.Fatalf("commits = %+v, %v after %d requests", cs, err, hits.Load())
			}
		})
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

func TestGitHubUser(t *testing.T) {
	api := NewGitHubAPI(nil, "", zerolog.Nop())
	if g, ok := api.(*github); !ok || g.api != defaultAPI {
		t.Fatalf("NewGitHubAPI default base = %+v", api)
	}
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" {
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer " + testToken:
			fmt.Fprint(w, `{"id":583231,"login":"octocat","name":"The Octocat","avatar_url":"https://avatars.example/o"}`)
		case "Bearer nameless":
			fmt.Fprint(w, `{"id":10137,"login":"ghost","name":null,"avatar_url":""}`)
		case "Bearer junk":
			fmt.Fprint(w, `{"name":"x"}`)
		case "Bearer noid":
			fmt.Fprint(w, `{"login":"x"}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	u, err := g.User(context.Background(), testToken)
	if err != nil || u != (GitHubUser{ID: 583231, Login: "octocat", Name: "The Octocat", AvatarURL: "https://avatars.example/o"}) {
		t.Fatalf("User = %+v, %v", u, err)
	}
	if u, err := g.User(context.Background(), "nameless"); err != nil || u != (GitHubUser{ID: 10137, Login: "ghost"}) {
		t.Fatalf("User(nameless) = %+v, %v", u, err)
	}
	_, err = g.User(context.Background(), "junk")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.User(context.Background(), "noid")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.User(context.Background(), "revoked")
	wantReason(t, err, ReasonAuth)
}

func TestGitHubUserByLogin(t *testing.T) {
	var auth []string
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.URL.Path != "/users/Octo-Cat" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"id":583231,"login":"octo-cat","name":"The Octocat","avatar_url":""}`)
	})
	u, err := g.UserByLogin(context.Background(), testToken, "Octo-Cat")
	if err != nil || u != (GitHubUser{ID: 583231, Login: "octo-cat", Name: "The Octocat"}) {
		t.Fatalf("UserByLogin = %+v, %v", u, err)
	}
	if _, err := g.UserByLogin(context.Background(), "", "Octo-Cat"); err != nil {
		t.Fatalf("UserByLogin without a token = %v", err)
	}
	if !slices.Equal(auth, []string{"Bearer " + testToken, ""}) {
		t.Fatalf("Authorization = %q", auth)
	}
	_, err = g.UserByLogin(context.Background(), testToken, "nobody")
	wantReason(t, err, ReasonNotFound)
	for _, bad := range []string{"", "-octo", "octo-", "oc--to", "octo/../x", "a?b", strings.Repeat("a", 40)} {
		_, err = g.UserByLogin(context.Background(), testToken, bad)
		wantReason(t, err, ReasonNotFound)
	}
	if len(auth) != 3 {
		t.Fatalf("requests = %d; a malformed login must not reach GitHub", len(auth))
	}
}

func TestGitHubUserEmails(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/emails" {
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer " + testToken:
			fmt.Fprint(w, `[{"email":"octo@example.com","verified":true,"primary":true},{"email":"old@example.com","verified":false}]`)
		case "Bearer junk":
			fmt.Fprint(w, `{"email":"x"}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	got, err := g.UserEmails(context.Background(), testToken)
	want := []GitHubEmail{{Email: "octo@example.com", Verified: true}, {Email: "old@example.com"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("UserEmails = %+v, %v; want %+v", got, err, want)
	}
	_, err = g.UserEmails(context.Background(), "junk")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.UserEmails(context.Background(), "revoked")
	wantReason(t, err, ReasonAuth)
}

func TestGitHubUserRepos(t *testing.T) {
	var queries []string
	g, srv := newTestGitHub(t, nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/repos" || r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		switch q.Get("page") {
		case "1":
			w.Header().Set("Link", fmt.Sprintf(`<%s/user/repos?page=2&per_page=100>; rel="next", <%s/user/repos?page=3>; rel="last"`, srv.URL, srv.URL))
			fmt.Fprint(w, `[{"full_name":"octo/a","html_url":"https://github.com/octo/a","description":"A","private":true,"pushed_at":"2026-11-01T10:00:00Z"},
				{"full_name":"octo/b","html_url":"https://github.com/octo/b","description":null,"private":false,"pushed_at":null}]`)
		case "2":
			fmt.Fprint(w, `[]`)
		default:
			fmt.Fprint(w, `{"oops":1}`)
		}
	})
	repos, next, err := g.UserRepos(context.Background(), testToken, 1)
	want := []UserRepo{
		{FullName: "octo/a", URL: "https://github.com/octo/a", Description: "A", Private: true, PushedAt: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
		{FullName: "octo/b", URL: "https://github.com/octo/b"},
	}
	if err != nil || next != 2 || !reflect.DeepEqual(repos, want) {
		t.Fatalf("UserRepos(1) = %+v, %d, %v", repos, next, err)
	}
	if queries[0] != "affiliation=owner%2Ccollaborator%2Corganization_member&page=1&per_page=100&sort=pushed" {
		t.Fatalf("query = %s", queries[0])
	}
	if repos, next, err := g.UserRepos(context.Background(), testToken, 2); err != nil || next != 0 || len(repos) != 0 {
		t.Fatalf("UserRepos(2) = %+v, %d, %v", repos, next, err)
	}
	_, _, err = g.UserRepos(context.Background(), testToken, 3)
	wantReason(t, err, ReasonUnsupported)
	_, _, err = g.UserRepos(context.Background(), "revoked", 1)
	wantReason(t, err, ReasonAuth)
}

func TestGitHubRepoInfo(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/octo/secret.repo":
			fmt.Fprint(w, `{"full_name":"octo/secret.repo","html_url":"https://github.com/octo/secret.repo","private":true,"pushed_at":"2026-11-02T00:00:00Z"}`)
		case "/repos/octo/limited":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	})
	r, err := g.RepoInfo(context.Background(), testToken, "octo/secret.repo")
	if err != nil || r != (UserRepo{FullName: "octo/secret.repo", URL: "https://github.com/octo/secret.repo", Private: true,
		PushedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}) {
		t.Fatalf("RepoInfo = %+v, %v", r, err)
	}
	_, err = g.RepoInfo(context.Background(), testToken, "octo/missing")
	wantReason(t, err, ReasonNotFound)
	_, err = g.RepoInfo(context.Background(), testToken, "octo/a/b")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.RepoInfo(context.Background(), testToken, "octo/limited")
	wantReason(t, err, ReasonRateLimited)
}

func TestGitHubETagCacheIsPerToken(t *testing.T) {
	var conditional atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, `{"default_branch":"trunk"}`)
	})
	other := ghSrc
	other.Token = "ghp_otherTOKEN456"
	for _, src := range []Source{ghSrc, other} {
		if _, err := g.Probe(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	if conditional.Load() != 0 || g.etags.len() != 2 {
		t.Fatalf("conditional = %d, entries = %d; want 0, 2", conditional.Load(), g.etags.len())
	}
	for k := range g.etags.index {
		if strings.Contains(k, testToken) {
			t.Fatalf("cache key carries the token: %q", k)
		}
	}
}

func TestGitHubETagCacheIsCapped(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, "x")
	})
	for i := range maxCached + 10 {
		if _, err := g.ReadFile(context.Background(), ghSrc, "trunk", fmt.Sprintf("f%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if g.etags.len() != maxCached {
		t.Fatalf("cache entries = %d, want %d", g.etags.len(), maxCached)
	}
}

// TestGitHubETagCacheBytesAreBounded: the cache never holds more than its byte bound, evicts the
// least recently used entry first and keeps no response larger than the bound.
func TestGitHubETagCacheBytesAreBounded(t *testing.T) {
	var conditional atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		etag := `"` + r.URL.Path + `"`
		if r.Header.Get("If-None-Match") == etag {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		if strings.HasSuffix(r.URL.Path, "/big") {
			fmt.Fprint(w, strings.Repeat("b", 4000))
			return
		}
		fmt.Fprint(w, strings.Repeat("x", 200))
	})
	g.etags.maxBytes = 1000
	read := func(name string) {
		t.Helper()
		if _, err := g.ReadFile(context.Background(), ghSrc, "trunk", name); err != nil {
			t.Fatal(err)
		}
		if g.etags.size > g.etags.maxBytes {
			t.Fatalf("cache holds %d bytes, bound %d", g.etags.size, g.etags.maxBytes)
		}
	}
	read("f0")
	read("f1")
	read("f0") // f0 is now the most recently used
	if conditional.Load() != 1 {
		t.Fatalf("conditional = %d, want f0 revalidated", conditional.Load())
	}
	read("f2") // over the bound: f1 goes
	read("big")
	if g.etags.len() != 2 {
		t.Fatalf("cache entries = %d, want f0 and f2", g.etags.len())
	}
	conditional.Store(0)
	read("f0")
	read("f2")
	if conditional.Load() != 2 {
		t.Fatalf("conditional = %d, want f0 and f2 still cached", conditional.Load())
	}
	read("f1")
	if conditional.Load() != 2 {
		t.Fatal("f1 was revalidated although it was evicted")
	}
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

func TestGitHubUserCallsAreNotCached(t *testing.T) {
	var conditional atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			conditional.Add(1)
		}
		w.Header().Set("ETag", `"v1"`)
		switch r.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"id":1,"login":"octocat"}`)
		case "/user/repos":
			fmt.Fprint(w, `[]`)
		default:
			fmt.Fprint(w, `{"full_name":"octo/a","default_branch":"trunk"}`)
		}
	})
	if _, err := g.Probe(context.Background(), Source{URL: "https://github.com/octo/a", GitHub: true, Token: testToken}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := g.User(context.Background(), testToken); err != nil {
			t.Fatal(err)
		}
		if _, _, err := g.UserRepos(context.Background(), testToken, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := g.RepoInfo(context.Background(), testToken, "octo/a"); err != nil {
			t.Fatal(err)
		}
	}
	if conditional.Load() != 0 || g.etags.len() != 1 {
		t.Fatalf("conditional = %d, entries = %d; want 0, 1", conditional.Load(), g.etags.len())
	}
}

func TestGitHubBackoffIsHashedAndPruned(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	_, _ = g.Probe(context.Background(), ghSrc)
	for k := range g.backoff {
		if strings.Contains(k, testToken) {
			t.Fatalf("backoff key carries the token: %q", k)
		}
	}
	now = now.Add(61 * time.Second)
	other := ghSrc
	other.Token = "ghp_otherTOKEN456"
	_, _ = g.Probe(context.Background(), other)
	if _, ok := g.backoff[tokenKey(testToken)]; ok || len(g.backoff) != 1 {
		t.Fatalf("backoff = %v; want only the live entry", g.backoff)
	}
}

func TestGitHubRepoIssues(t *testing.T) {
	var queries []string
	g, srv := newTestGitHub(t, nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/octo/a/issues":
			q := r.URL.Query()
			queries = append(queries, q.Encode())
			if q.Get("page") == "" {
				w.Header().Set("Link", fmt.Sprintf(`<%s/repos/octo/a/issues?page=2&per_page=100&state=open>; rel="next"`, srv.URL))
				fmt.Fprint(w, `[{"number":1,"title":"Crash","body":"It **breaks**","html_url":"https://github.com/octo/a/issues/1","labels":[{"name":"bug"}]},
					{"number":2,"title":"Fix it","body":null,"html_url":"https://github.com/octo/a/pull/2","labels":[],"pull_request":{"url":"x"}}]`)
				return
			}
			fmt.Fprint(w, `[{"number":3,"title":"Idea","body":"","html_url":"https://github.com/octo/a/issues/3"}]`)
		case "/repos/octo/endless/issues":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/octo/endless/issues?page=x>; rel="next"`, srv.URL))
			fmt.Fprint(w, `[]`)
		case "/repos/octo/broken/issues":
			fmt.Fprint(w, `{"message":"no"}`)
		default:
			http.NotFound(w, r)
		}
	})
	got, err := g.RepoIssues(context.Background(), testToken, "octo/a")
	want := []Issue{
		{Number: 1, Title: "Crash", Body: "It **breaks**", URL: "https://github.com/octo/a/issues/1", Labels: []string{"bug"}},
		{Number: 2, Title: "Fix it", URL: "https://github.com/octo/a/pull/2", Labels: []string{}, PullRequest: true},
		{Number: 3, Title: "Idea", URL: "https://github.com/octo/a/issues/3", Labels: []string{}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("RepoIssues = %+v, %v", got, err)
	}
	if queries[0] != "direction=asc&per_page=100&sort=created&state=open" {
		t.Fatalf("query = %s", queries[0])
	}
	_, err = g.RepoIssues(context.Background(), testToken, "octo/missing")
	wantReason(t, err, ReasonNotFound)
	_, err = g.RepoIssues(context.Background(), "revoked", "octo/a")
	wantReason(t, err, ReasonAuth)
	_, err = g.RepoIssues(context.Background(), testToken, "octo/broken")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.RepoIssues(context.Background(), testToken, "octo")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.RepoIssues(context.Background(), testToken, "octo/endless")
	wantReason(t, err, ReasonTooLarge)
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

// TestNewReadsAtBase checks that the Reader, the GitHubAPI and the App all call the given base.
func TestNewReadsAtBase(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/v3/repos/cmj0121/cardout":
			fmt.Fprint(w, `{"default_branch":"trunk"}`)
		case "/api/v3/user":
			fmt.Fprint(w, `{"id":7,"login":"octo"}`)
		case "/api/v3/app/installations/9/access_tokens":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"token":"ghs_x","expires_at":"2030-01-01T00:00:00Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base, err := ParseAPIBase(srv.URL + "/api/v3/")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if b, err := New(t.TempDir(), srv.Client(), base, zerolog.Nop()).Probe(ctx, ghSrc); err != nil || b != "trunk" {
		t.Fatalf("Reader Probe = %q, %v", b, err)
	}
	if u, err := NewGitHubAPI(srv.Client(), base, zerolog.Nop()).User(ctx, testToken); err != nil || u.Login != "octo" {
		t.Fatalf("GitHubAPI User = %+v, %v", u, err)
	}
	key, _ := testAppKey(t)
	if tok, err := NewApp(srv.Client(), base, 42, key, zerolog.Nop()).InstallationToken(ctx, 9); err != nil || tok.Token != "ghs_x" {
		t.Fatalf("App InstallationToken = %+v, %v", tok, err)
	}
	want := []string{"GET /api/v3/repos/cmj0121/cardout", "GET /api/v3/user", "POST /api/v3/app/installations/9/access_tokens"}
	if !slices.Equal(paths, want) {
		t.Fatalf("requests = %v, want %v", paths, want)
	}
}
