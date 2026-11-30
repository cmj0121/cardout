package gitsrc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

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
	if hits.Load() != 1 {
		t.Fatalf("hits during backoff = %d, want 1", hits.Load())
	}
}
