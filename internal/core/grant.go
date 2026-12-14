// Repository grants: who they are given to and what they allow.

package core

import "regexp"

// Who a grant is given to.
const (
	GrantMember = "member" // a workspace member, by GitHub user id
	GrantToken  = "token"  // an agent token, by its id
)

// What a grant allows.
const (
	AccessRead  = "read"  // read the repository and its cards
	AccessWrite = "write" // also file, edit, queue, reorder and close its cards
)

// Grant lets a member or agent token of a workspace reach one of its repositories. Owners and
// admins need none; a viewer reads even under a write grant.
type Grant struct {
	SubjectKind string `json:"subjectKind"` // GrantMember | GrantToken
	Subject     string `json:"subject"`     // a member's GitHub user id, or a token's id, in decimal
	Repo        string `json:"repo"`
	Access      string `json:"access"` // AccessRead | AccessWrite
}

// Grantee is who a grant is given to: a workspace member (Subject is their GitHub user id) or
// an agent token (Subject is its id).
type Grantee struct {
	Kind    string
	Subject string
}

// subjectPattern is what a grant's subject may hold; it is narrow enough to be written into a query inline.
var subjectPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// ValidSubject reports whether subject may be a grant's subject.
func ValidSubject(subject string) bool { return subjectPattern.MatchString(subject) }

// CheckGrantee fails with Invalid unless kind and subject name a grantee.
func CheckGrantee(kind, subject string) error {
	if kind != GrantMember && kind != GrantToken {
		return Errorf(Invalid, "subjectKind must be member or token")
	}
	if !ValidSubject(subject) {
		return Errorf(Invalid, "subject must be a member's GitHub user id or a token's id")
	}
	return nil
}
