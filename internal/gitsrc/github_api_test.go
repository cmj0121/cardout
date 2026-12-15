package gitsrc

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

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
	for _, bad := range []string{"", ".", "..", "octo/../x", "a?b", "a#b", "a%2fb", "a.b", "a b", "octo\n", strings.Repeat("a", 40)} {
		_, err = g.UserByLogin(context.Background(), testToken, bad)
		wantReason(t, err, ReasonNotFound)
	}
	if len(auth) != 3 {
		t.Fatalf("requests = %d; a malformed login must not reach GitHub", len(auth))
	}
}

// TestGitHubUserByLoginForms: an enterprise's managed users and old accounts with hyphens at an end
// or in a row are asked for, each at its own path.
func TestGitHubUserByLoginForms(t *testing.T) {
	var path string
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		fmt.Fprint(w, `{"id":7,"login":"x"}`)
	})
	for _, login := range []string{"jane_acme", "octo-", "-octo", "oc--to"} {
		if u, err := g.UserByLogin(context.Background(), "", login); err != nil || u.ID != 7 || path != "/users/"+login {
			t.Errorf("UserByLogin(%q) = %+v, %v at %s", login, u, err, path)
		}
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
