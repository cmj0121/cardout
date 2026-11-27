// Package version holds the build version injected via ldflags.
package version

import "fmt"

var (
	// Version is the release version, set via -ldflags -X at build time.
	Version = "dev"
	// Commit is the 8-char commit hash, set via -ldflags -X at build time.
	Commit = "unknown"
)

// String returns "<Version> (<Commit>)", e.g. "0.1.0 (5d05e452)".
func String() string {
	return fmt.Sprintf("%s (%s)", Version, Commit)
}
