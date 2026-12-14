// Helpers the tests of this package share.

package core

import (
	"slices"
	"testing"
)

const homeDefaults = `version: 1
verify:
  - make test
  - make lint
agents:
  parallel: 5
  language: zh-TW
  skills: [wisdom:code, wisdom:review]
merge_check:
  limit: 7
`

// wantCode fails the test unless err carries code.
func wantCode(t *testing.T, err error, code Code) {
	t.Helper()
	if got := CodeOf(err); got != code {
		t.Fatalf("code = %q (err %v), want %q", got, err, code)
	}
}

// wantSources checks the listed keys' sources; every other key must be built-in.
func wantSources(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	for _, k := range RuleKeys {
		w := want[k]
		if w == "" {
			w = FromBuiltIn
		}
		if got[k] != w {
			t.Errorf("source of %s = %q, want %q (all: %v)", k, got[k], w, got)
		}
	}
	if len(got) != len(RuleKeys) {
		t.Errorf("sources has %d keys, want %d", len(got), len(RuleKeys))
	}
}

func rulesEqual(a, b Rules) bool {
	return slices.Equal(a.Verify, b.Verify) && slices.Equal(a.Skills, b.Skills) &&
		a.Parallel == b.Parallel && a.Language == b.Language && a.MergeLimit == b.MergeLimit
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
