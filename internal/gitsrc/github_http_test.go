package gitsrc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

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

// observed records what a client tells its Observer.
type observed struct {
	classes []string
	pauses  int
}

func (o *observed) option() Option {
	return WithObserver(Observer{
		APIError:       func(class string) { o.classes = append(o.classes, class) },
		RateLimitPause: func() { o.pauses++ },
	})
}

// TestGitHubObserverClasses: an answer the call returns as an error is told to the observer
// once, by its class, on a read and on a write. An answer that is no error is not: a success,
// nor the 404, 409 and 422 a read takes for "absent", which a write does not.
func TestGitHubObserverClasses(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		header      map[string]string
		read, write string // the class counted; "" for none
	}{
		{"ok", http.StatusOK, nil, "", ""},
		{"unauthorized", http.StatusUnauthorized, nil, ClassUnauthorized, ClassUnauthorized},
		{"forbidden", http.StatusForbidden, nil, ClassUnauthorized, ClassUnauthorized},
		{"not found", http.StatusNotFound, nil, "", ClassNotFound},
		{"gone", http.StatusGone, nil, ClassNotFound, ClassNotFound},
		{"conflict", http.StatusConflict, nil, "", ClassOther},
		{"unprocessable", http.StatusUnprocessableEntity, nil, "", ClassOther},
		{"rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, ClassRateLimited, ClassRateLimited},
		{"too many", http.StatusTooManyRequests, nil, ClassRateLimited, ClassRateLimited},
		{"server error", http.StatusBadGateway, nil, ClassServer, ClassServer},
		{"teapot", http.StatusTeapot, nil, ClassOther, ClassOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, write := range []bool{false, true} {
				class := tc.read
				if write {
					class = tc.write
				}
				var want []string
				if class != "" {
					want = []string{class}
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					for k, v := range tc.header {
						w.Header().Set(k, v)
					}
					w.WriteHeader(tc.status)
					if tc.status == http.StatusOK {
						fmt.Fprint(w, `{"default_branch":"main"}`)
					}
				}))
				t.Cleanup(srv.Close)
				var o observed
				g := newGitHub(srv.Client(), srv.URL, zerolog.Nop(), o.option())
				var err error
				if write {
					err = g.send(context.Background(), testToken, http.MethodPost, srv.URL+"/x", map[string]string{})
				} else {
					_, _, _, err = g.get(context.Background(), ghSrc, srv.URL+"/x", "application/vnd.github+json")
				}
				if (err != nil) != (class != "") || !slices.Equal(o.classes, want) {
					t.Errorf("write %v: error %v with classes = %v, want %v", write, err, o.classes, want)
				}
				if wantPauses := map[bool]int{true: 1}[class == ClassRateLimited]; o.pauses != wantPauses {
					t.Errorf("write %v: pauses = %d, want %d", write, o.pauses, wantPauses)
				}
			}
		})
	}
}

// TestGitHubObserverNetwork: a request with no answer is a network error, on a read and a write.
func TestGitHubObserverNetwork(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	var o observed
	g := newGitHub(srv.Client(), srv.URL, zerolog.Nop(), o.option())
	srv.Close()
	_, _ = g.Probe(context.Background(), ghSrc)
	_ = g.send(context.Background(), testToken, http.MethodPost, srv.URL+"/x", map[string]string{})
	if !slices.Equal(o.classes, []string{ClassNetwork, ClassNetwork}) || o.pauses != 0 {
		t.Fatalf("classes = %v, pauses = %d, want two network errors", o.classes, o.pauses)
	}
}

// TestGitHubObserverBodies: an answer over maxBody is "other", one cut short is a network error.
func TestGitHubObserverBodies(t *testing.T) {
	for want, h := range map[string]http.HandlerFunc{
		ClassOther: func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxBody+1))
		},
		ClassNetwork: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("short"))
		},
	} {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		var o observed
		g := newGitHub(srv.Client(), srv.URL, zerolog.Nop(), o.option())
		if _, err := g.Probe(context.Background(), ghSrc); err == nil {
			t.Fatalf("%s: Probe answered no error", want)
		}
		if !slices.Equal(o.classes, []string{want}) {
			t.Errorf("classes = %v, want %s", o.classes, want)
		}
	}
}

// TestGitHubObserverPauses: a back-off is one pause, however many rate-limit answers arrive
// during it; a call it refuses makes no request and is no error; the next back-off is another.
func TestGitHubObserverPauses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	var o observed
	g := newGitHub(srv.Client(), srv.URL, zerolog.Nop(), o.option())
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return now }

	_, _ = g.Probe(context.Background(), ghSrc)
	_, _ = g.Probe(context.Background(), ghSrc) // refused by the back-off
	if len(o.classes) != 1 || o.pauses != 1 {
		t.Fatalf("during the back-off: classes = %v, pauses = %d, want one of each", o.classes, o.pauses)
	}
	late := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}}
	_ = g.limit(late, testToken) // the answer to a request sent before the back-off began
	if o.pauses != 1 {
		t.Fatalf("pauses after a second answer in one back-off = %d, want 1", o.pauses)
	}
	_ = g.limit(late, "another-token")
	if o.pauses != 2 {
		t.Fatalf("pauses after another token's back-off = %d, want 2", o.pauses)
	}
	now = now.Add(2 * time.Minute)
	_, _ = g.Probe(context.Background(), ghSrc)
	if len(o.classes) != 2 || o.pauses != 3 {
		t.Fatalf("after the back-off: classes = %v, pauses = %d, want 2 and 3", o.classes, o.pauses)
	}
}

// TestGitHubObserverUnset: a client built without an observer, or with an empty one, works.
func TestGitHubObserverUnset(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithObserver(Observer{})}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		t.Cleanup(srv.Close)
		g := newGitHub(srv.Client(), srv.URL, zerolog.Nop(), opts...)
		_, err := g.Probe(context.Background(), ghSrc)
		wantReason(t, err, ReasonRateLimited)
	}
}

// TestGitHubObserverConstructors: each public constructor passes its observer to the client it
// builds, the App's also for the installation token it mints itself.
func TestGitHubObserverConstructors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	ctx := context.Background()
	key, _ := testAppKey(t)
	var api, rd, app observed
	_, _ = NewGitHubAPI(srv.Client(), srv.URL, zerolog.Nop(), api.option()).User(ctx, testToken)
	_, _ = New(t.TempDir(), srv.Client(), srv.URL, false, zerolog.Nop(), rd.option()).Probe(ctx, ghSrc)
	a := NewApp(srv.Client(), srv.URL, 42, key, zerolog.Nop(), app.option())
	_, _ = a.InstallationToken(ctx, 7)
	srv.Close()
	_, _ = a.InstallationToken(ctx, 7)
	for name, o := range map[string]*observed{"NewGitHubAPI": &api, "New": &rd} {
		if !slices.Equal(o.classes, []string{ClassServer}) {
			t.Errorf("%s: classes = %v, want one server error", name, o.classes)
		}
	}
	if !slices.Equal(app.classes, []string{ClassServer, ClassNetwork}) {
		t.Errorf("NewApp: classes = %v, want a server and a network error", app.classes)
	}
}
