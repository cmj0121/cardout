// Checks on the text of a card: required, length and acceptance criteria.

package core

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// RequireText trims text and rejects it when empty or longer than max runes.
func RequireText(text, what string, max int) (string, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return "", Errorf(Invalid, "%s is required", what)
	}
	return t, CheckLength(t, what, max)
}

// CheckLength rejects text whose trimmed form is longer than max runes.
func CheckLength(text, what string, max int) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(text)); n > max {
		return Errorf(Invalid, "%s is %d characters, the limit is %d", what, n, max)
	}
	return nil
}

// TrimAC is ac with each item trimmed, as CheckLength measured it; never nil.
func TrimAC(ac []string) []string {
	out := make([]string, len(ac))
	for i, item := range ac {
		out[i] = strings.TrimSpace(item)
	}
	return out
}

// CheckAC rejects acceptance criteria with too many items or an item that is too long.
func CheckAC(ac []string) error {
	if len(ac) > MaxACItems {
		return Errorf(Invalid, "ac has %d items, the limit is %d", len(ac), MaxACItems)
	}
	for i, item := range ac {
		if err := CheckLength(item, fmt.Sprintf("ac item %d", i+1), MaxACItem); err != nil {
			return err
		}
	}
	return nil
}

// ValidateFields checks a new card's type, subject, summary and acceptance criteria.
func ValidateFields(typ, subject, summary string, ac []string) error {
	if !slices.Contains(Types, typ) {
		return Errorf(Invalid, "bad type %s", typ)
	}
	if _, err := RequireText(subject, "subject", MaxSubject); err != nil {
		return err
	}
	if err := CheckLength(summary, "summary", MaxSummary); err != nil {
		return err
	}
	return CheckAC(ac)
}

// EqualPtr reports whether a and b are both nil or point at equal strings.
func EqualPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Deref is what p points to; the zero value when it points to nothing.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// NonEmpty points at s, or at nothing when s is empty: the inverse of Deref for a string.
func NonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
