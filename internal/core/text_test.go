// Tests of the text checks.

package core

import (
	"slices"
	"strings"
	"testing"
)

func TestRequireText(t *testing.T) {
	if got, err := RequireText("  hi  ", "subject", 2); got != "hi" || err != nil {
		t.Errorf("trimmed = %q, %v", got, err)
	}
	if _, err := RequireText(" \n ", "subject", 2); CodeOf(err) != Invalid || err.Error() != "subject is required" {
		t.Errorf("blank: %v", err)
	}
	if _, err := RequireText("abc", "subject", 2); CodeOf(err) != Invalid || err.Error() != "subject is 3 characters, the limit is 2" {
		t.Errorf("long: %v", err)
	}
	// the limit counts runes, not bytes, of the trimmed text
	if err := CheckLength("  日本  ", "summary", 2); err != nil {
		t.Error(err)
	}
	if err := CheckLength("", "summary", 0); err != nil {
		t.Error(err)
	}
}

func TestAC(t *testing.T) {
	if got := TrimAC([]string{" a ", "b\n"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("TrimAC = %q", got)
	}
	if got := TrimAC(nil); got == nil || len(got) != 0 {
		t.Errorf("TrimAC(nil) = %#v, want an empty list", got)
	}
	if err := CheckAC(make([]string, MaxACItems)); err != nil {
		t.Error(err)
	}
	if err := CheckAC(make([]string, MaxACItems+1)); CodeOf(err) != Invalid {
		t.Errorf("too many items: %v", err)
	}
	err := CheckAC([]string{"ok", strings.Repeat("x", MaxACItem+1)})
	if CodeOf(err) != Invalid || !strings.HasPrefix(err.Error(), "ac item 2 is ") {
		t.Errorf("a long item: %v", err)
	}
}

func TestValidateFields(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		typ, subject, summary string
		ac                    []string
		code                  Code
	}{
		{name: "ok", typ: "task", subject: "Do it", summary: "why", ac: []string{"done"}},
		{name: "every type", typ: "epic", subject: "Do it"},
		{name: "bad type", typ: "chore", subject: "Do it", code: Invalid},
		{name: "no subject", typ: "task", subject: " ", code: Invalid},
		{name: "long subject", typ: "task", subject: strings.Repeat("s", MaxSubject+1), code: Invalid},
		{name: "long summary", typ: "task", subject: "Do it", summary: strings.Repeat("s", MaxSummary+1), code: Invalid},
		{name: "bad ac", typ: "task", subject: "Do it", ac: make([]string, MaxACItems+1), code: Invalid},
	} {
		if err := ValidateFields(tc.typ, tc.subject, tc.summary, tc.ac); CodeOf(err) != tc.code {
			t.Errorf("%s: err = %v, want code %q", tc.name, err, tc.code)
		}
	}
}

func TestEqualPtr(t *testing.T) {
	a, b := "x", "x"
	for _, tc := range []struct {
		a, b *string
		want bool
	}{
		{nil, nil, true}, {&a, nil, false}, {nil, &b, false}, {&a, &b, true}, {&a, new("y"), false},
	} {
		if EqualPtr(tc.a, tc.b) != tc.want {
			t.Errorf("EqualPtr(%q, %q) != %v", Deref(tc.a), Deref(tc.b), tc.want)
		}
	}
}

func TestDeref(t *testing.T) {
	if s := "x"; Deref(&s) != "x" || Deref[string](nil) != "" || Deref[int](nil) != 0 {
		t.Fatal("Deref")
	}
}

func TestNonEmpty(t *testing.T) {
	if p := NonEmpty("x"); p == nil || *p != "x" || NonEmpty("") != nil {
		t.Fatal("NonEmpty")
	}
}
