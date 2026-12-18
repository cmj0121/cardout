package main

import (
	"fmt"
	"os"
)

// githubScopeEnv names the repository scope GitHub sign-in asks for: repo, or public_repo to
// leave private repositories out of what a sign-in token reaches.
const githubScopeEnv = "CARDOUT_GITHUB_SCOPE"

// githubScope reads githubScopeEnv: repo or public_repo (unset is repo), in every mode.
func githubScope() (string, error) {
	switch v := os.Getenv(githubScopeEnv); v {
	case "":
		return "repo", nil
	case "repo", "public_repo":
		return v, nil
	default:
		return "", fmt.Errorf("%s must be repo or public_repo, got %q", githubScopeEnv, v)
	}
}
