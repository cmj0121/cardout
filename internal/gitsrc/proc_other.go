//go:build !unix

// Process control of git where process groups do not exist.

package gitsrc

import "os/exec"

// killGroup keeps exec's default cancel (kill the git process); WaitDelay bounds the rest.
func killGroup(*exec.Cmd) {}
