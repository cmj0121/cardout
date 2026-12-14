// Card keys and repository hashes: their form, building and parsing.

package core

import (
	"fmt"
	"regexp"
	"strconv"
)

// hashPattern is a repository hash.
var hashPattern = regexp.MustCompile(`^[0-9A-F]{8}$`)

// ValidHash reports whether s has the form of a repository hash: 8 upper-case hex digits.
func ValidHash(s string) bool { return hashPattern.MatchString(s) }

// fullKeyPattern is a full card key, CO-<HASH>-<ID>.
var fullKeyPattern = regexp.MustCompile(`^CO-([0-9A-F]{8})-[1-9][0-9]*$`)

// CardKey is the full key of card id of repository repo: CO-<HASH>-<ID>.
func CardKey(repo string, id int) string { return fmt.Sprintf("CO-%s-%d", repo, id) }

// KeyRepo returns the repository hash a full card key CO-<HASH>-<ID> names; ok is false for
// anything else.
func KeyRepo(key string) (hash string, ok bool) {
	m := fullKeyPattern.FindStringSubmatch(key)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// shortKeyPattern is a card key without its repo hash, CO-<ID>.
var shortKeyPattern = regexp.MustCompile(`^CO-([1-9][0-9]*)$`)

// ShortKey is card id's key without its repo hash: CO-<ID>.
func ShortKey(id int) string { return "CO-" + strconv.Itoa(id) }

// ShortKeyID returns the digits of a short key CO-<ID>; ok is false for anything else.
func ShortKeyID(key string) (id string, ok bool) {
	m := shortKeyPattern.FindStringSubmatch(key)
	if m == nil {
		return "", false
	}
	return m[1], true
}
