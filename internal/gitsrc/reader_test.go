package gitsrc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/rs/zerolog"
)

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
	if b, err := New(t.TempDir(), srv.Client(), base, false, zerolog.Nop()).Probe(ctx, ghSrc); err != nil || b != "trunk" {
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

func TestNewSweepsStaleInitDirs(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, initPrefix+"123")
	keep := filepath.Join(dir, "0123456789abcdef.git")
	for _, d := range []string{filepath.Join(stale, "objects"), keep} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	New(dir, nil, "", false, zerolog.Nop())
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale init dir: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("cache removed: %v", err)
	}
}
