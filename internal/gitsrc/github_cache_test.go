package gitsrc

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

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
