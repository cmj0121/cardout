// GitHub pull requests: one pull request, its files and the commit status of its head.

package gitsrc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

// MaxPullFiles is the most files GitHub lists for one pull request; a larger one cannot be
// read whole.
const MaxPullFiles = 3000

// maxPullFilePages bounds PullFiles to MaxPullFiles files in pages of 100.
const maxPullFilePages = MaxPullFiles / 100

// PullRequest is the part of a pull request the server reads.
type PullRequest struct {
	HeadSHA      string
	ChangedFiles int
}

// PullFile is one file a pull request changes; PreviousFilename is set on a rename.
type PullFile struct {
	Filename         string
	PreviousFilename string
}

// Commit status states.
const (
	StatusSuccess = "success"
	StatusFailure = "failure"
)

// CommitStatus is one status set on a commit.
type CommitStatus struct {
	State       string // StatusSuccess or StatusFailure
	Context     string
	Description string
}

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// pullURL returns the API URL of pull request number of fullName.
func (g *github) pullURL(fullName string, number int) (string, bool) {
	base, ok := g.fullNameBase(fullName)
	if !ok || number <= 0 {
		return "", false
	}
	return base + "/pulls/" + strconv.Itoa(number), true
}

// PullRequest reads pull request number of fullName (GET /repos/{o}/{r}/pulls/{n}).
func (g *github) PullRequest(ctx context.Context, token, fullName string, number int) (PullRequest, error) {
	u, ok := g.pullURL(fullName, number)
	if !ok {
		return PullRequest{}, readErr(ReasonUnsupported)
	}
	body, _, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
	if err != nil {
		return PullRequest{}, err
	}
	if !found {
		return PullRequest{}, readErr(ReasonNotFound)
	}
	var pr struct {
		ChangedFiles int `json:"changed_files"`
		Head         struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if json.Unmarshal(body, &pr) != nil || !commitSHA.MatchString(pr.Head.SHA) {
		return PullRequest{}, readErr(ReasonUnsupported)
	}
	return PullRequest{HeadSHA: pr.Head.SHA, ChangedFiles: pr.ChangedFiles}, nil
}

// PullFiles lists the files pull request number of fullName changes
// (GET /repos/{o}/{r}/pulls/{n}/files); too_large past MaxPullFiles files.
func (g *github) PullFiles(ctx context.Context, token, fullName string, number int) ([]PullFile, error) {
	base, ok := g.pullURL(fullName, number)
	if !ok {
		return nil, readErr(ReasonUnsupported)
	}
	var files []PullFile
	u := base + "/files?" + url.Values{"per_page": {"100"}}.Encode()
	for page := 0; u != ""; page++ {
		if page == maxPullFilePages {
			return nil, readErr(ReasonTooLarge)
		}
		body, next, found, err := g.fetch(ctx, Source{Token: token}, u, "application/vnd.github+json", false)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, readErr(ReasonNotFound)
		}
		var list []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
		}
		if json.Unmarshal(body, &list) != nil {
			return nil, readErr(ReasonUnsupported)
		}
		for _, f := range list {
			files = append(files, PullFile{Filename: f.Filename, PreviousFilename: f.PreviousFilename})
		}
		u = next
	}
	return files, nil
}

// SetCommitStatus sets st on commit sha of fullName (POST /repos/{o}/{r}/statuses/{sha}).
func (g *github) SetCommitStatus(ctx context.Context, token, fullName, sha string, st CommitStatus) error {
	base, ok := g.fullNameBase(fullName)
	if !ok || !commitSHA.MatchString(sha) || st.Context == "" ||
		st.State != StatusSuccess && st.State != StatusFailure {
		return readErr(ReasonUnsupported)
	}
	return g.send(ctx, token, http.MethodPost, base+"/statuses/"+sha,
		map[string]string{"state": st.State, "context": st.Context, "description": st.Description})
}

// PullRequest reads a pull request with an installation token.
func (a *App) PullRequest(ctx context.Context, token, fullName string, number int) (PullRequest, error) {
	return a.gh.PullRequest(ctx, token, fullName, number)
}

// PullFiles lists a pull request's files with an installation token.
func (a *App) PullFiles(ctx context.Context, token, fullName string, number int) ([]PullFile, error) {
	return a.gh.PullFiles(ctx, token, fullName, number)
}

// SetCommitStatus sets a commit status with an installation token.
func (a *App) SetCommitStatus(ctx context.Context, token, fullName, sha string, st CommitStatus) error {
	return a.gh.SetCommitStatus(ctx, token, fullName, sha, st)
}
