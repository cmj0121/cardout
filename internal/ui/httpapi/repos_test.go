package httpapi_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/secret"
	"github.com/cmj0121/cardout/internal/store/sqlstore"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
)

const testToken = "ghp_secretvalue123"

func newSecretAPI(t *testing.T) *uitest.API {
	t.Helper()
	box, err := secret.New(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	return uitest.NewAPI(t, sqlstore.WithSecret(box))
}

// noToken fails when any response of e (repo list included) carries the token.
func noToken(t *testing.T, e *uitest.API, body string) {
	t.Helper()
	if strings.Contains(body, testToken) || strings.Contains(e.Do(t, "GET", "/api/v1/repos", "").Body.String(), testToken) {
		t.Fatalf("token leaked: %s", body)
	}
}

func legacyRepo(t *testing.T, e *uitest.API, hash string) {
	t.Helper()
	db, err := sql.Open("sqlite", e.Path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)", hash); err != nil {
		t.Fatalf("insert legacy repo: %v", err)
	}
}

func TestImportRepo(t *testing.T) {
	e := newSecretAPI(t)
	const url = "https://github.com/cmj/cardout"
	e.Rd.SetFile(url, "version: 1\nrepo:\n  hash: 1234ABCD\nverify:\n  - make test\n")

	rec := e.Do(t, "POST", "/api/v1/repos", `{"url":"https://github.com/CMJ/CardOut.git","token":" `+testToken+` "}`)
	if rec.Code != 201 {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	noToken(t, e, rec.Body.String())
	for _, field := range []string{`"url":`, `"hasToken":true`, `"readStatus":"ok"`, `"lastReadError":null`, `"lastReadAt":"`} {
		if !strings.Contains(rec.Body.String(), field) {
			t.Errorf("import body %s lacks %s", rec.Body.String(), field)
		}
	}
	if p := e.Rd.Probed(); len(p) == 0 || p[0] != (gitsrc.Source{URL: url, GitHub: true, Token: testToken}) {
		t.Errorf("probes = %+v", p)
	}
	rules := uitest.OK[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200)
	if !slices.Equal(rules.Verify, []string{"make test"}) || rules.DefaultBranch != "main" {
		t.Errorf("rules = %+v", rules)
	}
}

func TestImportRepoRejected(t *testing.T) {
	e := newSecretAPI(t)
	e.Rd.SetErr("https://github.com/cmj/private", &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound})

	rec := e.Do(t, "POST", "/api/v1/repos", `{"url":"https://github.com/cmj/private","token":"`+testToken+`"}`)
	if msg := uitest.AssertError(t, rec, "invalid"); msg != "unreadable: not_found" {
		t.Errorf("unreadable message = %q", msg)
	}
	noToken(t, e, rec.Body.String())
	before := len(e.Rd.Probed())
	e.Fail(t, "POST", "/api/v1/repos", `{"url":"https://gitlab.com/cmj/x","token":"t"}`, "invalid")
	e.Fail(t, "POST", "/api/v1/repos", `{"url":"https://github.com/cmj/x","hash":"`+apptest.RepoA+`"}`, "invalid")
	if n := len(e.Rd.Probed()); n != before {
		t.Errorf("rejected bodies probed %d times", n-before)
	}
	if got := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(got) != 0 {
		t.Errorf("stored = %+v, want nothing", got)
	}
}

func TestPatchRepo(t *testing.T) {
	e := newSecretAPI(t)
	const url = "https://github.com/cmj/cardout"
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"`+url+`"}`, 201)
	path := "/api/v1/repos/" + apptest.RepoA

	probes := len(e.Rd.Probed())
	if rec := e.DoOrigin(t, "PATCH", path, `{"name":"renamed"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"renamed"`) {
		t.Errorf("rename = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(e.Rd.Probed()); n != probes {
		t.Errorf("rename probed %d times", n-probes)
	}

	rec := e.Do(t, "PATCH", path, `{"token":"`+testToken+`"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"hasToken":true`) {
		t.Fatalf("set token = %d %s", rec.Code, rec.Body.String())
	}
	noToken(t, e, rec.Body.String())
	if p := e.Rd.Probed(); p[len(p)-1].Token != testToken {
		t.Errorf("token not probed: %+v", p[len(p)-1])
	}

	e.Rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	e.Fail(t, "PATCH", path, `{"token":"bad"}`, "invalid")
	e.Rd.SetErr(url, nil)
	uitest.OK[core.Repo](t, e, "POST", path+"/refresh", "", 200)
	if p := e.Rd.Probed(); p[len(p)-1].Token != testToken {
		t.Errorf("read after a refused token used %+v", p[len(p)-1])
	}

	if r := uitest.OK[core.Repo](t, e, "PATCH", path, `{"token":null}`, 200); r.HasToken || r.ReadStatus != "ok" {
		t.Errorf("remove token = %+v", r)
	}

	for name, body := range map[string]string{
		"other url":     `{"url":"https://github.com/cmj/other"}`,
		"null name":     `{"name":null}`,
		"null url":      `{"url":null}`,
		"unknown field": `{"hash":"x"}`,
		"bad token":     `{"token":1}`,
	} {
		t.Run(name, func(t *testing.T) { e.Fail(t, "PATCH", path, body, "invalid") })
	}
	uitest.AssertError(t, e.DoOrigin(t, "PATCH", "/api/v1/repos/"+apptest.RepoC, `{"name":"x"}`), "not_found")
}

func TestPatchLegacyRepo(t *testing.T) {
	e := newSecretAPI(t)
	legacyRepo(t, e, apptest.RepoB)
	path := "/api/v1/repos/" + apptest.RepoB
	if r := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(r) != 1 || r[0].ReadStatus != "no_url" || r[0].URL != nil {
		t.Fatalf("legacy = %+v", r)
	}
	e.Fail(t, "POST", path+"/refresh", "", "invalid")
	e.Fail(t, "PATCH", path, `{"token":"t"}`, "invalid")

	e.Rd.SetErr("https://github.com/cmj/legacy", &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound})
	e.Fail(t, "PATCH", path, `{"url":"https://github.com/cmj/legacy"}`, "invalid")
	e.Rd.SetErr("https://github.com/cmj/legacy", nil)

	r := uitest.OK[core.Repo](t, e, "PATCH", path, `{"url":"git@github.com:cmj/legacy.git","token":"`+testToken+`"}`, 200)
	if r.URL == nil || *r.URL != "https://github.com/cmj/legacy" || !r.HasToken || r.ReadStatus != "ok" {
		t.Errorf("add url = %+v", r)
	}
}

func TestRefreshRepo(t *testing.T) {
	e := uitest.NewAPI(t)
	const url = "https://example.invalid/cmj/cardout"
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"`+url+`"}`, 201)
	path := "/api/v1/repos/" + apptest.RepoA + "/refresh"

	e.Rd.SetFile(url, "version: 1\nhandle_time: 2h\n")
	if r := uitest.OK[core.Repo](t, e, "POST", path, "", 200); r.ReadStatus != "ok" || r.LastReadError != nil ||
		r.LastCheckAt == nil || r.NextCheckAt == nil {
		t.Errorf("refresh = %+v", r)
	} else if last, next := parseAt(t, *r.LastCheckAt), parseAt(t, *r.NextCheckAt); next.Sub(last) != 15*time.Minute {
		t.Errorf("refresh next check %v after the last", next.Sub(last))
	}
	if repos := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(repos) != 1 || repos[0].NextCheckAt == nil {
		t.Errorf("list repos = %+v", repos)
	}
	if rules := uitest.OK[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); rules.HandleTime != 120 {
		t.Errorf("rules after refresh = %+v", rules)
	}

	e.Rd.SetFile(url, "version: [")
	if r := uitest.OK[core.Repo](t, e, "POST", path, "", 200); r.ReadStatus != "unreadable" || r.LastReadError == nil ||
		!strings.HasPrefix(*r.LastReadError, ".cardout.yaml: ") {
		t.Errorf("refresh bad yaml = %+v", r)
	}

	e.Rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork})
	r := uitest.OK[core.Repo](t, e, "POST", path, "", 200)
	if r.ReadStatus != "unreadable" || r.LastReadError == nil || !strings.Contains(*r.LastReadError, "network") || r.LastReadAt == nil ||
		r.LastCheckAt != nil || r.NextCheckAt != nil {
		t.Errorf("refresh unreadable = %+v", r)
	}
	if rules := uitest.OK[core.Rules](t, e, "GET", "/api/v1/repos/"+apptest.RepoA+"/rules", "", 200); rules.HandleTime != 120 {
		t.Errorf("unreadable refresh changed rules: %+v", rules)
	}
	e.Fail(t, "POST", "/api/v1/repos/"+apptest.RepoC+"/refresh", "", "not_found")
}

func TestRefreshUndecryptableToken(t *testing.T) {
	e := newSecretAPI(t)
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"https://github.com/cmj/cardout","token":"`+testToken+`"}`, 201)

	other, err := secret.New(strings.Repeat("z", 32))
	if err != nil {
		t.Fatal(err)
	}
	rd := apptest.NewReader()
	e2 := &uitest.API{H: uitest.NewServer(zerolog.Nop(), apptest.OpenStoreAt(t, e.Path, sqlstore.WithSecret(other)), server.WithReader(rd)), Path: e.Path, Rd: rd}
	r := uitest.OK[core.Repo](t, e2, "POST", "/api/v1/repos/"+apptest.RepoA+"/refresh", "", 200)
	if r.ReadStatus != "unreadable" || r.LastReadError == nil || !strings.Contains(*r.LastReadError, "enter it again") || !r.HasToken {
		t.Errorf("refresh = %+v", r)
	}
	if len(rd.Probed()) != 0 {
		t.Errorf("probed without the token: %+v", rd.Probed())
	}
}

func TestImportWithoutReader(t *testing.T) {
	e := &uitest.API{H: server.New(zerolog.Nop(), nil, apptest.OpenStore(t))}
	if msg := uitest.AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":"https://github.com/cmj/cardout"}`), "invalid"); msg != "unreadable: unsupported" {
		t.Errorf("message = %q", msg)
	}
}

func TestImportDuplicateBeforeProbe(t *testing.T) {
	e := newSecretAPI(t)
	const url = "https://github.com/cmj/private"
	uitest.OK[core.Repo](t, e, "POST", "/api/v1/repos", `{"url":"`+url+`","token":"`+testToken+`"}`, 201)
	legacyRepo(t, e, apptest.RepoB)
	e.Rd.SetErr(url, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth})
	probes := len(e.Rd.Probed())

	want := "repository " + url + " already exists as " + apptest.RepoA
	if msg := uitest.AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":"git@github.com:CMJ/private.git"}`), "conflict"); msg != want {
		t.Errorf("import message = %q, want %q", msg, want)
	}
	if msg := uitest.AssertError(t, e.Do(t, "PATCH", "/api/v1/repos/"+apptest.RepoB, `{"url":"`+url+`"}`), "conflict"); msg != want {
		t.Errorf("patch message = %q, want %q", msg, want)
	}
	if n := len(e.Rd.Probed()); n != probes {
		t.Errorf("duplicates probed %d times", n-probes)
	}
}

func TestProbeFailureStatus(t *testing.T) {
	e := uitest.NewAPI(t)
	for reason, code := range map[string]string{
		gitsrc.ReasonAuth:        "invalid",
		gitsrc.ReasonNotFound:    "invalid",
		gitsrc.ReasonUnsupported: "invalid",
		gitsrc.ReasonNetwork:     "unavailable",
		gitsrc.ReasonRateLimited: "unavailable",
	} {
		t.Run(reason, func(t *testing.T) {
			url := "https://example.invalid/probe/" + reason
			e.Rd.SetErr(url, &gitsrc.ReadError{Reason: reason})
			if msg := uitest.AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":"`+url+`"}`), code); msg != "unreadable: "+reason {
				t.Errorf("message = %q", msg)
			}
		})
	}
	// what the operator can change reaches the caller: a private host names CARDOUT_GIT_PRIVATE
	const private = "https://example.invalid/probe/private"
	e.Rd.SetErr(private, &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported, Detail: gitsrc.PrivateRefused})
	if msg := uitest.AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":"`+private+`"}`), "invalid"); msg != "unreadable: unsupported: "+gitsrc.PrivateRefused || !strings.Contains(msg, "CARDOUT_GIT_PRIVATE=1") {
		t.Errorf("private message = %q", msg)
	}
	e.Rd.SetErr("https://example.invalid/probe/slow", context.DeadlineExceeded)
	if msg := uitest.AssertError(t, e.Do(t, "POST", "/api/v1/repos", `{"url":"https://example.invalid/probe/slow"}`), "unavailable"); msg != "unreadable: timed out" {
		t.Errorf("timeout message = %q", msg)
	}
	if got := uitest.OK[[]core.Repo](t, e, "GET", "/api/v1/repos", "", 200); len(got) != 0 {
		t.Errorf("stored = %+v, want nothing", got)
	}
}

func parseAt(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
