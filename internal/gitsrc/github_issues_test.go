package gitsrc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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

// TestGitHubIssuesCreatedSince: the issues come newest first and end at the first one created before
// since, whatever pages follow; an issue of unknown age is no answer.
func TestGitHubIssuesCreatedSince(t *testing.T) {
	var queries []string
	var endless atomic.Int32
	g, srv := newTestGitHub(t, nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := func(page string) {
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=%s>; rel="next"`, srv.URL, r.URL.Path, page))
		}
		switch r.URL.Path {
		case "/repos/octo/a/issues":
			q := r.URL.Query()
			queries = append(queries, q.Encode())
			if q.Get("page") == "" {
				next("2")
				fmt.Fprint(w, `[{"number":4,"title":"Done","state":"closed","body":"b","html_url":"https://github.com/octo/a/issues/4","created_at":"2026-12-01T01:00:00Z"}]`)
				return
			}
			next("3")
			fmt.Fprint(w, `[{"number":3,"title":"Fix","html_url":"https://github.com/octo/a/pull/3","pull_request":{"url":"x"},"created_at":"2026-12-01T00:30:00Z"},
				{"number":2,"title":"Old","html_url":"https://github.com/octo/a/issues/2","created_at":"2026-12-01T00:29:59Z","updated_at":"2026-12-02T00:00:00Z"},
				{"number":1,"title":"Odd","html_url":"https://github.com/octo/a/issues/1","created_at":"2026-12-01T09:00:00Z"}]`)
		case "/repos/octo/endless/issues":
			endless.Add(1)
			next("x")
			fmt.Fprint(w, `[]`)
		case "/repos/octo/undated/issues":
			fmt.Fprint(w, `[{"number":1,"title":"x","html_url":"https://github.com/octo/undated/issues/1"}]`)
		default:
			http.NotFound(w, r)
		}
	})
	since := time.Date(2026, 12, 1, 8, 30, 0, 0, time.FixedZone("CST", 8*3600))
	got, err := g.IssuesCreatedSince(context.Background(), testToken, "octo/a", since)
	want := []Issue{
		{Number: 4, Title: "Done", Body: "b", URL: "https://github.com/octo/a/issues/4", Labels: []string{}, CreatedAt: since.Add(30 * time.Minute).UTC()},
		{Number: 3, Title: "Fix", URL: "https://github.com/octo/a/pull/3", Labels: []string{}, PullRequest: true, CreatedAt: since.UTC()},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("IssuesCreatedSince = %+v, %v", got, err)
	}
	if len(queries) != 2 || queries[0] != "direction=desc&per_page=30&sort=created&state=all" {
		t.Fatalf("queries = %q", queries)
	}
	for repo, reason := range map[string]string{"octo/missing": ReasonNotFound, "octo": ReasonUnsupported,
		"octo/undated": ReasonUnsupported, "octo/endless": ReasonTooLarge} {
		_, err = g.IssuesCreatedSince(context.Background(), testToken, repo, since)
		wantReason(t, err, reason)
	}
	if endless.Load() != 20 {
		t.Fatalf("pages read = %d, want 20", endless.Load())
	}
}

// issueRequest is one request the fake issue API saw.
type issueRequest struct {
	method, path, auth string
	body               map[string]string
}

func issueServer(t *testing.T, status int, reply string) (*github, *[]issueRequest) {
	t.Helper()
	var seen []issueRequest
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		req := issueRequest{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &req.body); err != nil {
				t.Errorf("body %q: %v", data, err)
			}
			if ct := r.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
		}
		seen = append(seen, req)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	})
	return g, &seen
}

func TestGitHubIssueOpen(t *testing.T) {
	for state, want := range map[string]bool{"open": true, "closed": false} {
		g, seen := issueServer(t, http.StatusOK, `{"number":4,"state":"`+state+`"}`)
		open, err := g.IssueOpen(context.Background(), testToken, "octo/issues", 4)
		if err != nil || open != want {
			t.Fatalf("IssueOpen(%s) = %v, %v", state, open, err)
		}
		if r := (*seen)[0]; r.method != http.MethodGet || r.path != "/repos/octo/issues/issues/4" || r.auth != "Bearer "+testToken {
			t.Fatalf("request = %+v", r)
		}
	}
	g, _ := issueServer(t, http.StatusNotFound, `{}`)
	_, err := g.IssueOpen(context.Background(), testToken, "octo/issues", 4)
	wantReason(t, err, ReasonNotFound)
	_, err = g.IssueOpen(context.Background(), testToken, "octo/issues", 0)
	wantReason(t, err, ReasonUnsupported)
}

func TestGitHubCreateIssue(t *testing.T) {
	g, seen := issueServer(t, http.StatusCreated, `{"number":12,"title":"Crash","body":"It breaks","html_url":"https://github.com/octo/issues/issues/12"}`)
	is, err := g.CreateIssue(context.Background(), testToken, "octo/issues", "Crash", "It breaks")
	want := Issue{Number: 12, Title: "Crash", Body: "It breaks", URL: "https://github.com/octo/issues/issues/12", Labels: []string{}}
	if err != nil || !reflect.DeepEqual(is, want) {
		t.Fatalf("CreateIssue = %+v, %v", is, err)
	}
	r := (*seen)[0]
	if r.method != http.MethodPost || r.path != "/repos/octo/issues/issues" || r.auth != "Bearer "+testToken ||
		!reflect.DeepEqual(r.body, map[string]string{"title": "Crash", "body": "It breaks"}) {
		t.Fatalf("request = %+v", r)
	}
	_, err = g.CreateIssue(context.Background(), testToken, "octo", "x", "")
	wantReason(t, err, ReasonUnsupported)
	if len(*seen) != 1 {
		t.Fatalf("a bad create was sent: %+v", *seen)
	}
}

// TestGitHubCreateIssueUnknown: a 2xx that does not tell which issue was made is a network
// error, since one may have been. The observer hears of an answer it could not read.
func TestGitHubCreateIssueUnknown(t *testing.T) {
	reply := func(s string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, s)
		}
	}
	for name, tc := range map[string]struct {
		h       http.HandlerFunc
		classes []string
	}{
		"empty":     {reply(""), nil},
		"not JSON":  {reply("<html>"), nil},
		"no number": {reply(`{"html_url":"https://github.com/o/r/issues/1"}`), nil},
		"no URL":    {reply(`{"number":1}`), nil},
		"http URL":  {reply(`{"number":1,"html_url":"http://github.com/o/r/issues/1"}`), nil},
		"oversized": {reply(`{"number":1,"html_url":"https://github.com/o/r/issues/1"}` + strings.Repeat(" ", maxBody)), []string{ClassOther}},
		"cut short": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			reply(`{"number":1`)(w, r)
		}, []string{ClassNetwork}},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := newTestGitHub(t, tc.h)
			var o observed
			o.option()(g)
			_, err := g.CreateIssue(context.Background(), testToken, "octo/issues", "x", "")
			wantReason(t, err, ReasonNetwork)
			if !slices.Equal(o.classes, tc.classes) {
				t.Fatalf("classes = %v, want %v", o.classes, tc.classes)
			}
		})
	}
}

func TestGitHubCommentIssue(t *testing.T) {
	g, seen := issueServer(t, http.StatusCreated, `{"id":1}`)
	if err := g.CommentIssue(context.Background(), testToken, "octo/issues", 4, "Hello **world**"); err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.method != http.MethodPost || r.path != "/repos/octo/issues/issues/4/comments" || r.auth != "Bearer "+testToken || r.body["body"] != "Hello **world**" {
		t.Fatalf("request = %+v", r)
	}
}

func TestGitHubCloseIssue(t *testing.T) {
	for _, reason := range []string{CloseCompleted, CloseNotPlanned} {
		g, seen := issueServer(t, http.StatusOK, `{}`)
		if err := g.CloseIssue(context.Background(), testToken, "octo/issues", 4, reason); err != nil {
			t.Fatal(err)
		}
		r := (*seen)[0]
		if r.method != http.MethodPatch || r.path != "/repos/octo/issues/issues/4" || r.body["state"] != "closed" || r.body["state_reason"] != reason {
			t.Fatalf("request = %+v", r)
		}
	}
	g, seen := issueServer(t, http.StatusOK, `{}`)
	wantReason(t, g.CloseIssue(context.Background(), testToken, "octo/issues", 4, "reopened"), ReasonUnsupported)
	wantReason(t, g.CloseIssue(context.Background(), testToken, "octo", 4, CloseCompleted), ReasonUnsupported)
	if len(*seen) != 0 {
		t.Fatalf("a bad close was sent: %+v", *seen)
	}
}

func TestGitHubIssueWriteErrors(t *testing.T) {
	for status, reason := range map[int]string{
		http.StatusNotFound:            ReasonNotFound,
		http.StatusGone:                ReasonNotFound,
		http.StatusUnauthorized:        ReasonAuth,
		http.StatusForbidden:           ReasonAuth,
		http.StatusUnprocessableEntity: ReasonUnsupported,
		http.StatusBadGateway:          ReasonNetwork,
	} {
		g, _ := issueServer(t, status, `{"message":"no"}`)
		_, err := g.CreateIssue(context.Background(), testToken, "octo/issues", "x", "")
		wantReason(t, err, reason)
		wantReason(t, g.CommentIssue(context.Background(), testToken, "octo/issues", 4, "x"), reason)
	}
}

func TestGitHubIssueWritesBackOffAfterRateLimit(t *testing.T) {
	var hits atomic.Int32
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "0")
		w.WriteHeader(http.StatusForbidden)
	})
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }
	wantReason(t, g.CommentIssue(context.Background(), testToken, "octo/issues", 4, "x"), ReasonRateLimited)
	wantReason(t, g.CloseIssue(context.Background(), testToken, "octo/issues", 4, CloseCompleted), ReasonRateLimited)
	_, err := g.CreateIssue(context.Background(), testToken, "octo/issues", "x", "")
	wantReason(t, err, ReasonRateLimited)
	if e, _ := errors.AsType[*ReadError](err); !e.Until.Equal(now.Add(time.Minute)) {
		t.Fatalf("Until = %v, want a minute from now", e.Until)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits during backoff = %d, want 1", hits.Load())
	}
}
