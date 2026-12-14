// Tests of the branch and pull request checks.

package core

import (
	"strings"
	"testing"
)

func TestCheckBranch(t *testing.T) {
	for _, ok := range []string{"main", " feat/co-1 ", "release-1.2", "a_b"} {
		if b, err := CheckBranch(ok); err != nil || b != strings.TrimSpace(ok) {
			t.Errorf("CheckBranch(%q) = %q, %v", ok, b, err)
		}
	}
	for _, bad := range []string{"", "  ", "-force", "a..b", "a.lock", "a/", "/a", "a b", "a;rm", strings.Repeat("b", MaxBranch+1)} {
		if _, err := CheckBranch(bad); CodeOf(err) != Invalid {
			t.Errorf("CheckBranch(%q) err = %v, want Invalid", bad, err)
		}
	}
	if !BranchChars("a..b") || BranchChars("a b") || BranchChars("") {
		t.Error("BranchChars checks characters only")
	}
}

func TestCheckPR(t *testing.T) {
	for _, ok := range []string{"https://github.com/o/r/pull/1", " http://git.local/pr/2 "} {
		if u, err := CheckPR(ok); err != nil || u != strings.TrimSpace(ok) {
			t.Errorf("CheckPR(%q) = %q, %v", ok, u, err)
		}
	}
	for _, bad := range []string{"", "ftp://github.com/o/r", "github.com/o/r/pull/1", "https://", "http://[::1", "https://x/" + strings.Repeat("p", MaxPR)} {
		if _, err := CheckPR(bad); CodeOf(err) != Invalid {
			t.Errorf("CheckPR(%q) err = %v, want Invalid", bad, err)
		}
	}
}

func TestCheckLink(t *testing.T) {
	if v, err := CheckLink(nil, CheckBranch); v != nil || err != nil {
		t.Errorf("nil = %v, %v", v, err)
	}
	if v, err := CheckLink(new(" main "), CheckBranch); err != nil || deref(v) != "main" {
		t.Errorf("trimmed = %q, %v", deref(v), err)
	}
	if _, err := CheckLink(new("a..b"), CheckBranch); CodeOf(err) != Invalid {
		t.Errorf("bad = %v", err)
	}
}
