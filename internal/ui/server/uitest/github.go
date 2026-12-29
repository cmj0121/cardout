// The fakes of GitHub: its OAuth token endpoint and the API a sign-in reads the account through.

package uitest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// TestCode is the authorization code FakeOAuth trades for apptest.AccessToken.
const TestCode = "oauth-code-abc123"

// FakeOAuth is GitHub's token endpoint: it accepts TestCode with the verifier whose S256
// challenge was allowed, answering apptest.AccessToken.
type FakeOAuth struct {
	*httptest.Server
	mu         sync.Mutex
	challenges map[string]bool
	callback   string // the redirect_uri the token request must carry
	grant      string // extra JSON fields of the answer
}

// NewFakeOAuth starts the endpoint for a sign-in whose callback is on origin.
func NewFakeOAuth(t *testing.T, origin string) *FakeOAuth {
	f := &FakeOAuth{challenges: map[string]bool{}, callback: origin + "/auth/github/callback"}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		f.mu.Lock()
		okVerifier := f.challenges[base64.RawURLEncoding.EncodeToString(sum[:])]
		callback, grant := f.callback, f.grant
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/token" || r.Form.Get("client_id") != apptest.ClientID || r.Form.Get("client_secret") != apptest.ClientSecret ||
			r.Form.Get("code") != TestCode || !okVerifier || r.Form.Get("redirect_uri") != callback {
			fmt.Fprint(w, `{"error":"bad_verification_code","error_description":"The code passed is incorrect or expired."}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer","scope":"repo,read:user,user:email"%s}`, apptest.AccessToken, grant)
	}))
	t.Cleanup(f.Close)
	return f
}

// Allow makes the endpoint accept the verifier of an S256 challenge.
func (f *FakeOAuth) Allow(challenge string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.challenges[challenge] = true
}

// Grant adds JSON fields to the token answer, such as an expiring token's refresh token: text
// that starts with a comma.
func (f *FakeOAuth) Grant(fields string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grant = fields
}

// GitHub is the GitHub API of one signed-in account: User and UserEmails answer Account and
// Emails to apptest.AccessToken, UserByLogin finds Accounts, and every other read is
// unsupported; a test embeds it and overrides what it needs.
type GitHub struct {
	Account  gitsrc.GitHubUser
	Emails   []gitsrc.GitHubEmail
	Err      error                        // fails User, UserEmails and UserByLogin
	Accounts map[string]gitsrc.GitHubUser // the accounts UserByLogin finds, by lowercased login
}

func (f GitHub) UserByLogin(_ context.Context, _, login string) (gitsrc.GitHubUser, error) {
	if f.Err != nil {
		return gitsrc.GitHubUser{}, f.Err
	}
	u, ok := f.Accounts[strings.ToLower(login)]
	if !ok {
		return gitsrc.GitHubUser{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	return u, nil
}

func (f GitHub) UserEmails(_ context.Context, token string) ([]gitsrc.GitHubEmail, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	if token != apptest.AccessToken {
		return nil, errors.New("wrong token")
	}
	return f.Emails, nil
}

func (f GitHub) User(_ context.Context, token string) (gitsrc.GitHubUser, error) {
	if f.Err != nil {
		return gitsrc.GitHubUser{}, f.Err
	}
	if token != apptest.AccessToken {
		return gitsrc.GitHubUser{}, errors.New("wrong token")
	}
	return f.Account, nil
}

func unsupported() error { return &gitsrc.ReadError{Reason: gitsrc.ReasonUnsupported} }

func (GitHub) UserRepos(context.Context, string, int) ([]gitsrc.UserRepo, int, error) {
	return nil, 0, unsupported()
}

func (GitHub) RepoInfo(context.Context, string, string) (gitsrc.UserRepo, error) {
	return gitsrc.UserRepo{}, unsupported()
}

func (GitHub) IssueOpen(context.Context, string, string, int) (bool, error) {
	return false, errors.New("unexpected issue read")
}

func (GitHub) CommentIssue(context.Context, string, string, int, string) error {
	return errors.New("unexpected issue comment")
}

func (GitHub) CloseIssue(context.Context, string, string, int, string) error {
	return errors.New("unexpected issue close")
}

func (GitHub) CreateIssue(context.Context, string, string, string, string) (gitsrc.Issue, error) {
	return gitsrc.Issue{}, errors.New("unexpected issue create")
}

func (GitHub) IssuesCreatedSince(context.Context, string, string, time.Time) ([]gitsrc.Issue, error) {
	return nil, errors.New("unexpected issue list")
}

func (GitHub) UserInstallations(context.Context, string) ([]gitsrc.UserInstallation, error) {
	return nil, unsupported()
}

func (GitHub) OrgAdmin(context.Context, string, string) (bool, error) {
	return false, unsupported()
}

func (GitHub) RepoIssues(context.Context, string, string) ([]gitsrc.Issue, error) {
	return nil, unsupported()
}
