package gitsrc

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

const headSHA = "0123456789abcdef0123456789abcdef01234567"

func TestGitHubPullRequest(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/octo/private/pulls/9" || r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"number":9,"changed_files":12,"head":{"sha":"`+headSHA+`","ref":"x"}}`)
	})
	pr, err := g.PullRequest(context.Background(), testToken, "octo/private", 9)
	if err != nil || pr.HeadSHA != headSHA || pr.ChangedFiles != 12 {
		t.Fatalf("PullRequest = %+v, %v", pr, err)
	}
	_, err = g.PullRequest(context.Background(), testToken, "octo/private", 8)
	wantReason(t, err, ReasonNotFound)
	_, err = g.PullRequest(context.Background(), testToken, "octo/private", 0)
	wantReason(t, err, ReasonUnsupported)
	_, err = g.PullRequest(context.Background(), testToken, "octo", 9)
	wantReason(t, err, ReasonUnsupported)

	bad, _ := newTestGitHub(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"head":{"sha":"../../x"}}`)
	})
	_, err = bad.PullRequest(context.Background(), testToken, "octo/private", 9)
	wantReason(t, err, ReasonUnsupported)
}

// filesServer serves pages files of 100 each (the last one short by one) and a next link
// after each page but the last.
func filesServer(t *testing.T, pages int) *github {
	t.Helper()
	var g *github
	g, _ = newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/octo/private/pulls/9/files" || r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		n := 100
		if page == pages {
			n = 99
		}
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"filename":"f%d-%d","status":"modified"}`, page, i)
		}
		if page == 1 {
			items[0] = `{"filename":"new/.cardout.yaml","previous_filename":"old/.CardOut.yml","status":"renamed"}`
		}
		if page < pages {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/octo/private/pulls/9/files?per_page=100&page=%d>; rel="next"`, g.api, page+1))
		}
		_, _ = io.WriteString(w, "["+strings.Join(items, ",")+"]")
	})
	return g
}

func TestGitHubPullFiles(t *testing.T) {
	files, err := filesServer(t, 3).PullFiles(context.Background(), testToken, "octo/private", 9)
	if err != nil || len(files) != 299 {
		t.Fatalf("PullFiles = %d files, %v", len(files), err)
	}
	if f := files[0]; f.Filename != "new/.cardout.yaml" || f.PreviousFilename != "old/.CardOut.yml" {
		t.Fatalf("renamed file = %+v", f)
	}
	if f := files[298]; f.Filename != "f3-98" || f.PreviousFilename != "" {
		t.Fatalf("last file = %+v", f)
	}

	full, err := filesServer(t, maxPullFilePages).PullFiles(context.Background(), testToken, "octo/private", 9)
	if err != nil || len(full) != MaxPullFiles-1 {
		t.Fatalf("PullFiles of %d pages = %d files, %v", maxPullFilePages, len(full), err)
	}
	_, err = filesServer(t, maxPullFilePages+1).PullFiles(context.Background(), testToken, "octo/private", 9)
	wantReason(t, err, ReasonTooLarge)

	_, err = filesServer(t, 1).PullFiles(context.Background(), testToken, "octo/private", 8)
	wantReason(t, err, ReasonNotFound)
	_, err = filesServer(t, 1).PullFiles(context.Background(), testToken, "octo/private", -1)
	wantReason(t, err, ReasonUnsupported)

	limited, _ := newTestGitHub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	})
	_, err = limited.PullFiles(context.Background(), testToken, "octo/private", 9)
	wantReason(t, err, ReasonRateLimited)
}

func TestGitHubSetCommitStatus(t *testing.T) {
	g, seen := issueServer(t, http.StatusCreated, `{"id":1}`)
	st := CommitStatus{State: StatusFailure, Context: "cardout/guard", Description: "needs review"}
	if err := g.SetCommitStatus(context.Background(), testToken, "octo/private", headSHA, st); err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.method != http.MethodPost || r.path != "/repos/octo/private/statuses/"+headSHA || r.auth != "Bearer "+testToken {
		t.Fatalf("request = %+v", r)
	}
	if r.body["state"] != "failure" || r.body["context"] != "cardout/guard" || r.body["description"] != "needs review" {
		t.Fatalf("body = %v", r.body)
	}
	for name, bad := range map[string]func() error{
		"sha": func() error { return g.SetCommitStatus(context.Background(), testToken, "octo/private", "../x", st) },
		"state": func() error {
			st := st
			st.State = "pending"
			return g.SetCommitStatus(context.Background(), testToken, "octo/private", headSHA, st)
		},
		"repo": func() error { return g.SetCommitStatus(context.Background(), testToken, "octo", headSHA, st) },
	} {
		if err := bad(); err == nil {
			t.Fatalf("bad %s set a status", name)
		} else {
			wantReason(t, err, ReasonUnsupported)
		}
	}
	if len(*seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(*seen))
	}
	denied, _ := issueServer(t, http.StatusForbidden, `{}`)
	wantReason(t, denied.SetCommitStatus(context.Background(), testToken, "octo/private", headSHA, st), ReasonAuth)
}
