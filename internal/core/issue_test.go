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
