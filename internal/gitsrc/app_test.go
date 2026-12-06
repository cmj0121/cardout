package gitsrc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
)

func testAppKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
}

func TestParseAppKey(t *testing.T) {
	key, raw := testAppKey(t)
	got, err := ParseAppKey(raw)
	if err != nil || !got.Equal(key) {
		t.Fatalf("ParseAppKey = %v, %v", got, err)
	}
	if _, err := ParseAppKey([]byte("not a key")); err == nil {
		t.Fatal("a non-PEM key parsed")
	}
}

// appServer is a fake GitHub API for App id 42 whose JWT handler checks the App's signature.
func appServer(t *testing.T, key *rsa.PrivateKey, h func(w http.ResponseWriter, r *http.Request, appAuth bool)) (*App, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims := jwt.RegisteredClaims{}
		tok, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
			jwt.WithValidMethods([]string{"RS256"}))
		appAuth := err == nil && tok.Valid && claims.Issuer == "42" &&
			claims.ExpiresAt.Sub(claims.IssuedAt.Time) <= 10*time.Minute
		h(w, r, appAuth)
	}))
	t.Cleanup(srv.Close)
	var logs bytes.Buffer
	return NewApp(srv.Client(), srv.URL, 42, key, zerolog.New(&logs).Level(zerolog.DebugLevel)), &logs
}

func TestAppSlug(t *testing.T) {
	key, _ := testAppKey(t)
	app, _ := appServer(t, key, func(w http.ResponseWriter, r *http.Request, appAuth bool) {
		if r.URL.Path != "/app" || !appAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"slug":"cardout-test"}`)
	})
	if slug, err := app.Slug(context.Background()); err != nil || slug != "cardout-test" {
		t.Fatalf("Slug = %q, %v", slug, err)
	}
	other, _ := testAppKey(t)
	wrong, _ := appServer(t, key, func(w http.ResponseWriter, _ *http.Request, appAuth bool) {
		if !appAuth {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	wrong.key = other
	_, err := wrong.Slug(context.Background())
	wantReason(t, err, ReasonAuth)
}

func TestAppClientID(t *testing.T) {
	key, _ := testAppKey(t)
	body := `{"slug":"cardout-test","client_id":"Iv23liABCDEF"}`
	status := http.StatusOK
	app, _ := appServer(t, key, func(w http.ResponseWriter, r *http.Request, appAuth bool) {
		if r.URL.Path != "/app" || !appAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	if id, err := app.ClientID(context.Background()); err != nil || id != "Iv23liABCDEF" {
		t.Fatalf("ClientID = %q, %v", id, err)
	}
	body = `{"slug":"cardout-test"}`
	_, err := app.ClientID(context.Background())
	wantReason(t, err, ReasonNotFound)
	status = http.StatusBadGateway
	_, err = app.ClientID(context.Background())
	wantReason(t, err, ReasonNetwork)
}

func TestAppInstallationToken(t *testing.T) {
	key, _ := testAppKey(t)
	const instToken = "ghs_installationSECRET"
	app, logs := appServer(t, key, func(w http.ResponseWriter, r *http.Request, appAuth bool) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/7/access_tokens" && appAuth:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":"`+instToken+`","expires_at":"2030-01-01T00:00:00Z"}`)
		case r.URL.Path == "/app/installations/8/access_tokens":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/app/installations/9/access_tokens":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	got, err := app.InstallationToken(context.Background(), 7)
	if err != nil || got.Token != instToken || !got.ExpiresAt.Equal(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("InstallationToken = %+v, %v", got, err)
	}
	_, err = app.InstallationToken(context.Background(), 8)
	wantReason(t, err, ReasonNotFound)
	_, err = app.InstallationToken(context.Background(), 9)
	wantReason(t, err, ReasonNetwork)
	_, err = app.InstallationToken(context.Background(), 0)
	wantReason(t, err, ReasonUnsupported)
	if strings.Contains(logs.String(), instToken) {
		t.Fatal("the installation token was logged")
	}
}

func TestAppInstallationRepos(t *testing.T) {
	key, _ := testAppKey(t)
	var srvURL string
	app, _ := appServer(t, key, func(w http.ResponseWriter, r *http.Request, _ bool) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("page") == "2" {
			_, _ = io.WriteString(w, `{"repositories":[{"full_name":"octo/b"}]}`)
			return
		}
		w.Header().Set("Link", `<`+srvURL+`/installation/repositories?per_page=100&page=2>; rel="next"`)
		_, _ = io.WriteString(w, `{"repositories":[{"full_name":"octo/a"}]}`)
	})
	srvURL = app.gh.api
	names, err := app.InstallationRepos(context.Background(), testToken)
	if err != nil || strings.Join(names, ",") != "octo/a,octo/b" {
		t.Fatalf("InstallationRepos = %v, %v", names, err)
	}
	_, err = app.InstallationRepos(context.Background(), "bad")
	wantReason(t, err, ReasonAuth)
}

func TestGitHubOrgAdmin(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.EscapedPath() {
		case "/user/memberships/orgs/octo":
			_, _ = io.WriteString(w, `{"state":"active","role":"admin","organization":{"login":"octo"}}`)
		case "/user/memberships/orgs/acme":
			_, _ = io.WriteString(w, `{"state":"active","role":"member"}`)
		case "/user/memberships/orgs/pend":
			_, _ = io.WriteString(w, `{"state":"pending","role":"admin"}`)
		case "/user/memberships/orgs/bad":
			_, _ = io.WriteString(w, `not json`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	for org, want := range map[string]bool{"octo": true, "acme": false, "pend": false, "nobody": false, "": false, "octo/x": false} {
		if got, err := g.OrgAdmin(ctx, testToken, org); err != nil || got != want {
			t.Errorf("OrgAdmin(%q) = %v, %v; want %v", org, got, err, want)
		}
	}
	_, err := g.OrgAdmin(ctx, testToken, "bad")
	wantReason(t, err, ReasonUnsupported)
	_, err = g.OrgAdmin(ctx, "nope", "octo")
	wantReason(t, err, ReasonAuth)
}

func TestGitHubUserInstallations(t *testing.T) {
	g, _ := newTestGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user/installations" || r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"total_count":2,"installations":[{"id":7,"account":{"login":"octo","id":9919,"type":"Organization"}},{"id":9,"account":{"login":"acme"}}]}`)
	})
	got, err := g.UserInstallations(context.Background(), testToken)
	if err != nil || len(got) != 2 || got[0] != (UserInstallation{ID: 7, Account: "octo", AccountID: 9919, AccountType: "Organization"}) || got[1].Account != "acme" {
		t.Fatalf("UserInstallations = %+v, %v", got, err)
	}
	_, err = g.UserInstallations(context.Background(), "nope")
	wantReason(t, err, ReasonAuth)
}
