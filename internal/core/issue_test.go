// Tests of the issue check.

package core

import (
	"strings"
	"testing"
)

func TestCheckIssue(t *testing.T) {
	got, err := CheckIssue(Issue{Number: 7, URL: " https://github.com/o/r/issues/7 ", Sync: &SyncState{Error: "x"}})
	if err != nil || got != (Issue{Number: 7, URL: "https://github.com/o/r/issues/7"}) {
		t.Errorf("checked = %+v, %v", got, err)
	}
	for _, bad := range []Issue{
		{Number: 0, URL: "https://github.com/o/r/issues/7"},
		{Number: -1, URL: "https://github.com/o/r/issues/7"},
		{Number: 7},
		{Number: 7, URL: "http://github.com/o/r/issues/7"},
		{Number: 7, URL: "https://"},
		{Number: 7, URL: "https://[::1"},
		{Number: 7, URL: "https://x/" + strings.Repeat("p", MaxPR)},
	} {
		if _, err := CheckIssue(bad); CodeOf(err) != Invalid {
			t.Errorf("CheckIssue(%+v) err = %v, want Invalid", bad, err)
		}
	}
}

func TestIssueMarker(t *testing.T) {
	const key, nonce = "CO-3F9A1B2C-12", "0123456789abcdef0123456789abcdef"
	marker := IssueMarker(key, nonce)
	if marker != "<!-- cardout:CO-3F9A1B2C-12:0123456789abcdef0123456789abcdef -->" {
		t.Fatalf("marker = %q", marker)
	}
	for _, body := range []string{marker, "text\n\n" + marker, "text\r\n" + marker + " \r\n\r\n"} {
		if k, n, ok := ParseIssueMarker(body); !ok || k != key || n != nonce {
			t.Errorf("%q: %q, %q, %v", body, k, n, ok)
		}
	}
	for _, body := range []string{
		"", "\n", "text", marker + "\nmore", "text " + marker, marker + " text",
		IssueMarker("CO-12", nonce), IssueMarker(key, ""), IssueMarker(key, nonce[1:]), IssueMarker(key, strings.ToUpper(nonce)),
	} {
		if k, n, ok := ParseIssueMarker(body); ok || k != "" || n != "" {
			t.Errorf("%q read as the marker of %q", body, k)
		}
	}
}
