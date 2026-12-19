// The failure counters of serve: built first and handed, as plain callbacks, to the GitHub
// clients, which know nothing of the metrics.

package main

import (
	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/ops"
)

// countGitHub makes a GitHub client count its failed calls and its back-offs in c.
func countGitHub(c *ops.Counters) gitsrc.Option {
	return gitsrc.WithObserver(gitsrc.Observer{APIError: c.GitHubError, RateLimitPause: c.GitHubRateLimitPause})
}
