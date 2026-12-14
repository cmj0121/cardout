// Tests of the agent token checks.

package core

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCheckNewToken(t *testing.T) {
	name, repos, ttl, err := CheckNewToken(NewAgentToken{Name: " ci ", Access: AccessWrite, Repos: []string{"B", "A", "B"}})
	if err != nil || name != "ci" || !slices.Equal(repos, []string{"A", "B"}) || ttl != DefaultTokenTTL {
		t.Errorf("checked = %q, %v, %v, %v", name, repos, ttl, err)
	}
	if _, repos, ttl, err := CheckNewToken(NewAgentToken{Name: "all", Access: AccessRead, AllRepos: true, TTL: MaxTokenTTL}); err != nil || len(repos) != 0 || ttl != MaxTokenTTL {
		t.Errorf("every repository for the longest life = %v, %v, %v", repos, ttl, err)
	}

	many := make([]string, MaxTokenRepos+1)
	for i := range many {
		many[i] = CardKey("AAAAAAAA", i)
	}
	for _, tc := range []struct {
		name string
		in   NewAgentToken
		say  string
	}{
		{"no name", NewAgentToken{Access: AccessRead, AllRepos: true}, "name is required"},
		{"long name", NewAgentToken{Name: strings.Repeat("n", MaxTokenName+1), Access: AccessRead, AllRepos: true}, "name is 101 characters"},
		{"bad access", NewAgentToken{Name: "t", Access: "admin", AllRepos: true}, "access must be read or write"},
		{"negative life", NewAgentToken{Name: "t", Access: AccessRead, AllRepos: true, TTL: -time.Hour}, "a token lasts 1 to 365 days"},
		{"too long a life", NewAgentToken{Name: "t", Access: AccessRead, AllRepos: true, TTL: MaxTokenTTL + time.Second}, "a token lasts 1 to 365 days"},
		{"repos and all", NewAgentToken{Name: "t", Access: AccessRead, AllRepos: true, Repos: []string{"A"}}, "name repos or allRepos, not both"},
		{"neither", NewAgentToken{Name: "t", Access: AccessRead}, "name the token's repos, or allRepos"},
		{"too many repos", NewAgentToken{Name: "t", Access: AccessRead, Repos: many}, "a token names at most 100 repos"},
	} {
		if _, _, _, err := CheckNewToken(tc.in); CodeOf(err) != Invalid || !strings.Contains(err.Error(), tc.say) {
			t.Errorf("%s: err = %v, want Invalid with %q", tc.name, err, tc.say)
		}
	}
}

func TestIsAgentToken(t *testing.T) {
	if !IsAgentToken(AgentTokenPrefix+"abc") || IsAgentToken("ghp_abc") || IsAgentToken("") {
		t.Error("IsAgentToken goes by the prefix")
	}
}
