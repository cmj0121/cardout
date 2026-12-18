package main

import (
	"fmt"
	"os"
)

// gitPrivateEnv, set to 1, lets a repository URL resolve to a private-network address.
const gitPrivateEnv = "CARDOUT_GIT_PRIVATE"

// gitPrivate reads gitPrivateEnv: 1 or 0 (unset is 0), in every mode.
func gitPrivate() (bool, error) {
	switch v := os.Getenv(gitPrivateEnv); v {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be 1 or 0, got %q", gitPrivateEnv, v)
	}
}
