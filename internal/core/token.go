// Agent tokens: a member's bearer credential and the checks on a new one.

package core

import (
	"slices"
	"strings"
	"time"
)

// Agent token limits.
const (
	AgentTokenPrefix = "cot_"              // every agent token starts with it, so it reads as one
	MaxTokenName     = 100                 // runes
	MaxTokenRepos    = 100                 // repositories named by one token
	MaxMemberTokens  = 50                  // live tokens one member holds in one workspace
	DefaultTokenTTL  = 90 * 24 * time.Hour // when the creator names none
	MaxTokenTTL      = 365 * 24 * time.Hour
)

// AgentToken is a member's bearer credential for MCP and the API. Its value is shown once, when
// it is created; the database keeps only its hash.
type AgentToken struct {
	ID         int64    `json:"id"`
	Workspace  int64    `json:"-"`
	UserID     int64    `json:"userId"`
	Login      string   `json:"login"`
	Name       string   `json:"name"`
	Access     string   `json:"access"`   // AccessRead | AccessWrite
	AllRepos   bool     `json:"allRepos"` // every repository the member may reach, else Repos
	Repos      []string `json:"repos"`
	CreatedAt  string   `json:"createdAt"`
	ExpiresAt  string   `json:"expiresAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
}

// NewAgentToken is what a member asks for when creating a token: either AllRepos or 1..MaxTokenRepos
// Repos, and a lifetime of TTL (0 = DefaultTokenTTL, at most MaxTokenTTL).
type NewAgentToken struct {
	UserID   int64
	Name     string
	Access   string
	AllRepos bool
	Repos    []string
	TTL      time.Duration
	Via      string // how it was issued, for the audit log: "" on the board or API, "oauth"
}

// TokenAuth is a live agent token with its member's current role in the token's workspace.
type TokenAuth struct {
	AgentToken
	Role string
}

// IsAgentToken reports whether value has the form of an agent token.
func IsAgentToken(value string) bool { return strings.HasPrefix(value, AgentTokenPrefix) }

// LimitedRole reports whether role reaches a repository only through a grant.
func LimitedRole(role string) bool { return role != RoleOwner && role != RoleAdmin }

// CheckNewToken validates in and returns its name, repos (sorted, without repeats) and lifetime.
func CheckNewToken(in NewAgentToken) (string, []string, time.Duration, error) {
	name, err := RequireText(in.Name, "name", MaxTokenName)
	if err != nil {
		return "", nil, 0, err
	}
	if in.Access != AccessRead && in.Access != AccessWrite {
		return "", nil, 0, Errorf(Invalid, "access must be read or write")
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultTokenTTL
	}
	if ttl < 0 || ttl > MaxTokenTTL {
		return "", nil, 0, Errorf(Invalid, "a token lasts 1 to %d days", int(MaxTokenTTL/(24*time.Hour)))
	}
	repos := slices.Clone(in.Repos)
	slices.Sort(repos)
	repos = slices.Compact(repos)
	switch {
	case in.AllRepos && len(repos) > 0:
		return "", nil, 0, Errorf(Invalid, "name repos or allRepos, not both")
	case !in.AllRepos && len(repos) == 0:
		return "", nil, 0, Errorf(Invalid, "name the token's repos, or allRepos")
	case len(repos) > MaxTokenRepos:
		return "", nil, 0, Errorf(Invalid, "a token names at most %d repos", MaxTokenRepos)
	}
	return name, repos, ttl, nil
}
