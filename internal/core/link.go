// A card's branch and pull request: their form.

package core

import (
	"net/url"
	"regexp"
	"strings"
)

// branchPattern holds the characters of a branch name.
var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// BranchChars reports whether b holds only the characters a branch name may: letters, digits
// and . _ / -, which are safe to paste into a shell command.
func BranchChars(b string) bool { return branchPattern.MatchString(b) }

// validBranch reports whether b is a git branch name safe to pass to git: no option, refspec or shell syntax.
// It mirrors gitsrc's validBranch, which this package does not import.
func validBranch(b string) bool {
	return BranchChars(b) && !strings.HasPrefix(b, "-") && !strings.Contains(b, "..") &&
		!strings.HasSuffix(b, ".lock") && !strings.HasSuffix(b, "/") && !strings.HasPrefix(b, "/")
}

// CheckBranch trims a git branch name and rejects one that is empty, too long or unsafe.
func CheckBranch(branch string) (string, error) {
	b, err := RequireText(branch, "branch", MaxBranch)
	if err != nil {
		return "", err
	}
	if !validBranch(b) {
		return "", Errorf(Invalid, "bad branch %s", b)
	}
	return b, nil
}

// CheckPR trims a pull request URL and rejects one that is not an http(s) URL with a host.
func CheckPR(pr string) (string, error) {
	u, err := RequireText(pr, "pr", MaxPR)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", Errorf(Invalid, "pr must be an http or https URL")
	}
	return u, nil
}

// CheckLink applies check to a non-nil value; nil passes through.
func CheckLink(v *string, check func(string) (string, error)) (*string, error) {
	if v == nil {
		return nil, nil
	}
	t, err := check(*v)
	return &t, err
}
