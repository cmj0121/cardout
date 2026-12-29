// The fake GitHub: the App with its installation, the issue API and the token endpoint.

package apptest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

// App is a GitHub App whose installation 7 covers octo/private and octo/issues. Its pull
// requests have head SHA(9) and Files, unless Err fails every pull request call; it records
// every status it is asked to set.
type App struct {
	Mu          sync.Mutex
	Mints       int
	Files       []gitsrc.PullFile
	Changed     int   // ChangedFiles; len(Files) when 0
	Err         error // returned by every pull request call
	Statuses    []SetStatus
	AppClientID string // the App's client ID; ClientID when empty
	ClientErr   error  // returned by ClientID
	ClientAsks  int    // ClientID calls
}

// SetStatus is one SetCommitStatus call an App saw.
type SetStatus struct {
	Token, Repo, SHA string
	gitsrc.CommitStatus
}

func (f *App) PullRequest(_ context.Context, token, fullName string, number int) (gitsrc.PullRequest, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.Err != nil {
		return gitsrc.PullRequest{}, f.Err
	}
	if token != InstToken || number <= 0 {
		return gitsrc.PullRequest{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	n := f.Changed
	if n == 0 {
		n = len(f.Files)
	}
	return gitsrc.PullRequest{HeadSHA: SHA(9), ChangedFiles: n}, nil
}

func (f *App) PullFiles(_ context.Context, token, fullName string, number int) ([]gitsrc.PullFile, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	if token != InstToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	if len(f.Files) > gitsrc.MaxPullFiles {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonTooLarge}
	}
	return f.Files, nil
}

func (f *App) SetCommitStatus(_ context.Context, token, fullName, sha string, st gitsrc.CommitStatus) error {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.Statuses = append(f.Statuses, SetStatus{Token: token, Repo: fullName, SHA: sha, CommitStatus: st})
	return nil
}

func (*App) Slug(context.Context) (string, error) { return "cardout-test", nil }

func (f *App) ClientID(context.Context) (string, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.ClientAsks++
	if f.ClientErr != nil {
		return "", f.ClientErr
	}
	if f.AppClientID == "" {
		return ClientID, nil
	}
	return f.AppClientID, nil
}

func (f *App) InstallationToken(_ context.Context, id int64) (gitsrc.InstallationToken, error) {
	if id != 7 {
		return gitsrc.InstallationToken{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	f.Mu.Lock()
	f.Mints++
	f.Mu.Unlock()
	return gitsrc.InstallationToken{Token: InstToken, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (*App) InstallationRepos(_ context.Context, token string) ([]string, error) {
	if token != InstToken {
		return nil, &gitsrc.ReadError{Reason: gitsrc.ReasonAuth}
	}
	return []string{"Octo/Private", "octo/issues"}, nil
}

// IssueAPI records the issue writes of the sync; issues are open unless Closed says otherwise,
// and each call fails with Fail while it is set. Calls must carry OwnToken to octo/issues.
type IssueAPI struct {
	gitsrc.GitHubAPI // nil: the sync calls only the issue methods below
	Mu               sync.Mutex
	Closed           map[int]bool
	Fail             error
	FailCreate       error          // fails CreateIssue alone, which then makes no issue
	LoseCreate       bool           // CreateIssue makes the issue, but answers a network error
	Created          []CreatedIssue // what CreateIssue made, numbered from 101, and IssuesSince lists
	Calls            []string
}

// CreatedIssue is an issue of an IssueAPI, last updated At.
type CreatedIssue struct {
	gitsrc.Issue
	At time.Time
}

// NewIssueAPI returns an IssueAPI whose issues are all open.
func NewIssueAPI() *IssueAPI { return &IssueAPI{Closed: map[int]bool{}} }

func (f *IssueAPI) record(token, fullName, call string) error {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if token != OwnToken {
		return fmt.Errorf("token %q, want the repository's own", token)
	}
	if fullName != "octo/issues" {
		return &gitsrc.ReadError{Reason: gitsrc.ReasonNotFound}
	}
	if f.Fail != nil {
		return f.Fail
	}
	f.Calls = append(f.Calls, call)
	return nil
}

func (f *IssueAPI) IssueOpen(_ context.Context, token, fullName string, number int) (bool, error) {
	if err := f.record(token, fullName, fmt.Sprintf("open? #%d", number)); err != nil {
		return false, err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return !f.Closed[number], nil
}

func (f *IssueAPI) CommentIssue(_ context.Context, token, fullName string, number int, body string) error {
	return f.record(token, fullName, fmt.Sprintf("comment #%d %s", number, body))
}

func (f *IssueAPI) CloseIssue(_ context.Context, token, fullName string, number int, reason string) error {
	if err := f.record(token, fullName, fmt.Sprintf("close #%d %s", number, reason)); err != nil {
		return err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.Closed[number] = true
	return nil
}

// CreateIssue makes the issue after the last one in Created.
func (f *IssueAPI) CreateIssue(_ context.Context, token, fullName, title, body string) (gitsrc.Issue, error) {
	if err := f.record(token, fullName, "create "+title); err != nil {
		return gitsrc.Issue{}, err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.FailCreate != nil {
		return gitsrc.Issue{}, f.FailCreate
	}
	number := 101
	for _, c := range f.Created {
		number = max(number, c.Number+1)
	}
	is := gitsrc.Issue{Number: number, Title: title, Body: body, Labels: []string{},
		URL: fmt.Sprintf("https://github.com/%s/issues/%d", fullName, number)}
	f.Created = append(f.Created, CreatedIssue{Issue: is, At: time.Now()})
	if f.LoseCreate {
		return gitsrc.Issue{}, &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	}
	return is, nil
}

// IssuesSince lists the issues in Created whose At is not before since.
func (f *IssueAPI) IssuesSince(_ context.Context, token, fullName string, since time.Time) ([]gitsrc.Issue, error) {
	if err := f.record(token, fullName, "list issues"); err != nil {
		return nil, err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	out := []gitsrc.Issue{}
	for _, c := range f.Created {
		if !c.At.Before(since) {
			out = append(out, c.Issue)
		}
	}
	return out, nil
}

// Take returns the calls so far and forgets them.
func (f *IssueAPI) Take() []string {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	out := f.Calls
	f.Calls = nil
	return out
}

// Refresh is GitHub's token endpoint for grant_type=refresh_token: the live refresh token
// ghr_<n> buys ghu_<n+1> and ghr_<n+1>, and is spent; any other answers bad_refresh_token, as
// GitHub does, with 200.
type Refresh struct {
	*httptest.Server
	Mu    sync.Mutex
	N     int
	Calls int
	Delay time.Duration
}

// NewRefresh starts the endpoint, closed when the test ends; ghr_0 is live.
func NewRefresh(t *testing.T) *Refresh {
	f := &Refresh{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.Mu.Lock()
		f.Calls++
		delay := f.Delay
		f.Mu.Unlock()
		time.Sleep(delay)
		f.Mu.Lock()
		defer f.Mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/token" || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("client_id") != ClientID ||
			r.Form.Get("client_secret") != ClientSecret || r.Form.Get("refresh_token") != fmt.Sprintf("ghr_%d", f.N) {
			fmt.Fprint(w, `{"error":"bad_refresh_token","error_description":"The refresh token passed is incorrect or expired."}`)
			return
		}
		f.N++
		fmt.Fprintf(w, `{"access_token":"ghu_%d","expires_in":28800,"refresh_token":"ghr_%d","refresh_token_expires_in":15897600,"token_type":"bearer","scope":""}`, f.N, f.N)
	}))
	t.Cleanup(f.Close)
	return f
}

// Count is how many requests reached the endpoint.
func (f *Refresh) Count() int {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return f.Calls
}

// Exchange trades refreshToken at the endpoint as the server's sign-in does: with the client's
// ID and secret, through oauth2.
func (f *Refresh) Exchange(ctx context.Context, refreshToken string) (*oauth2.Token, error) {
	cfg := oauth2.Config{ClientID: ClientID, ClientSecret: ClientSecret,
		Endpoint: oauth2.Endpoint{AuthURL: f.URL + "/authorize", TokenURL: f.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}}
	return cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
}

// Expiring is an App user token ghu_0 with its refresh token ghr_0, which a Refresh takes, the
// token expiring in left.
func Expiring(left time.Duration) core.GitHubAccount {
	now := time.Now()
	return core.GitHubAccount{Token: "ghu_0", RefreshToken: "ghr_0", TokenExpiry: now.Add(left), RefreshExpiry: now.Add(180 * 24 * time.Hour)}
}
