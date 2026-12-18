package httpapi_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/store"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

// swapAPI and swapProbe run swap, when there is one, once they have checked a credential.
type swapAPI struct {
	*pickerAPI
	swap func()
}

func (f *swapAPI) RepoInfo(ctx context.Context, token, fullName string) (gitsrc.UserRepo, error) {
	r, err := f.pickerAPI.RepoInfo(ctx, token, fullName)
	if f.swap != nil {
		f.swap()
	}
	return r, err
}

type swapProbe struct {
	*apptest.Reader
	swap func()
}

func (r *swapProbe) Probe(ctx context.Context, src gitsrc.Source) (string, error) {
	branch, err := r.Reader.Probe(ctx, src)
	if r.swap != nil {
		r.swap()
	}
	return branch, err
}

// TestCredentialOfReplacedRepo: a token or a sign-in checked against a repository that an import
// replaces meanwhile with one of another URL is not stored for that one. Each route stores it when
// nothing changed.
func TestCredentialOfReplacedRepo(t *testing.T) {
	const checked, other = "https://github.com/octo/checked", "https://github.com/octo/other"
	for _, tc := range []struct {
		name, method, path, body, source string // path follows the repository's
	}{
		{"token", "PATCH", "", `{"token":"ghp_own"}`, core.TokenFromRepo},
		{"token with the URL", "PATCH", "", `{"url":"` + checked + `","token":"ghp_own"}`, core.TokenFromRepo},
		{"link-login", "POST", "/link-login", "", core.TokenFromLogin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			api, rd := &swapAPI{pickerAPI: newPickerAPI()}, &swapProbe{Reader: apptest.NewReader()}
			e := uitest.NewAuth(t, api, server.WithReader(rd))
			cookie := e.SignIn(t)
			repo, err := e.St.CreateRepo(ctx, core.NewRepo{URL: checked})
			if err != nil {
				t.Fatal(err)
			}
			send := func() (int, string) {
				rec := e.Do(t, uitest.Req{Method: tc.method, Path: "/api/v1/repos/" + repo.Hash + tc.path,
					Origin: uitest.Canonical, Body: tc.body, Cookies: []*http.Cookie{cookie}})
				return rec.Code, rec.Body.String()
			}
			find := func() core.Repo {
				t.Helper()
				r, err := store.FindRepo(ctx, e.St, repo.Hash)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			swaps := 0
			swap := func() {
				if swaps++; swaps > 1 {
					return
				}
				b, err := e.St.ExportWorkspace(ctx, core.DefaultWorkspace)
				if err != nil {
					t.Error(err)
					return
				}
				var buf bytes.Buffer
				if err := core.WriteBoard(&buf, b); err != nil {
					t.Error(err)
					return
				}
				if _, err := e.St.ImportWorkspace(ctx, core.DefaultWorkspace, strings.NewReader(strings.ReplaceAll(buf.String(), checked, other)),
					core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "default"}); err != nil {
					t.Error(err)
				}
			}
			api.swap, rd.swap = swap, swap
			if code, body := send(); code != http.StatusConflict || !strings.Contains(body, `"conflict"`) {
				t.Errorf("after the swap = %d %s, want conflict", code, body)
			}
			if r := find(); swaps == 0 || core.Deref(r.URL) != other || r.TokenSource != core.TokenNone {
				t.Errorf("after %d swaps the repository is %+v, want %s without a credential", swaps, r, other)
			}

			apptest.ExecAt(t, e.DBPath, "UPDATE repos SET url = ? WHERE hash = ?", checked, repo.Hash)
			if code, body := send(); code != http.StatusOK || find().TokenSource != tc.source {
				t.Errorf("with nothing changed = %d %s", code, body)
			}
		})
	}
}
