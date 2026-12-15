// Running git for the cache reader: a bare environment, bounded output and stderr turned into a reason.

package gitsrc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// run executes git with the hardening flags in repo (or the cache dir when repo is ""). git runs
// in the cache dir with an empty HOME and looks for no repository above it, so neither the
// server's working directory nor a checkout around the cache lends it config.
// err is always a *ReadError; stderr is returned for callers that tell failures apart.
func (g *gitCLI) run(ctx context.Context, repo string, args ...string) (stdout []byte, stderr string, err error) {
	return g.runEnv(ctx, repo, "", args...)
}

// runEnv is run with one extra environment variable ("" for none).
func (g *gitCLI) runEnv(ctx context.Context, repo, extraEnv string, args ...string) (stdout []byte, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	if err := os.MkdirAll(filepath.Join(g.dir, homeDir), 0o700); err != nil {
		g.logger.Debug().Err(err).Str("dir", g.dir).Msg("git cache directory unusable")
		return nil, "", readErr(ReasonUnsupported)
	}

	full := []string{"-c", "credential.helper=", "-c", "core.askPass=true", "-c", "http.followRedirects=false",
		"-c", "protocol.allow=never"}
	for _, p := range g.protocols {
		full = append(full, "-c", "protocol."+p+".allow=always")
	}
	if pin, ok := ctx.Value(pinKey{}).(string); ok {
		full = append(full, "-c", "http.curloptResolve="+pin)
	}
	if repo != "" {
		full = append(full, "--git-dir="+repo)
	}
	cmd := exec.CommandContext(ctx, g.bin, append(full, args...)...)
	cmd.Dir = g.dir
	cmd.Env = append(gitEnv(), "HOME="+filepath.Join(g.dir, homeDir), "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.dir))
	if extraEnv != "" {
		cmd.Env = append(cmd.Env, extraEnv)
	}
	cmd.WaitDelay = waitDelay
	killGroup(cmd)
	var out, errOut bytes.Buffer
	capped := &cappedBuffer{buf: &out, max: maxStdoutBytes}
	cmd.Stdout = capped
	cmd.Stderr = &limitedBuffer{buf: &errOut, max: maxStderrBytes}
	err = cmd.Run()
	switch {
	case capped.over:
		g.logger.Debug().Str("git", args[0]).Int("limit", maxStdoutBytes).Msg("git output too large")
		return nil, "", readErr(ReasonTooLarge)
	case err == nil:
		return out.Bytes(), errOut.String(), nil
	case ctx.Err() != nil:
		g.logger.Debug().Str("git", args[0]).Err(ctx.Err()).Str("stderr", trimStderr(errOut.String())).Msg("git timed out")
		return nil, "", readErr(ReasonNetwork)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		g.logger.Debug().Str("git", args[0]).Err(err).Msg("git did not run")
		return nil, "", readErr(ReasonUnsupported)
	}
	reason := classify(errOut.String())
	g.logger.Debug().Str("git", args[0]).Str("reason", reason).Str("stderr", trimStderr(errOut.String())).Msg("git failed")
	return nil, errOut.String(), readErr(reason)
}

var userinfo = regexp.MustCompile(`://[^/@\s]*@`)

// trimStderr is git's stderr for a debug log: at most 512 bytes, URL userinfo removed.
func trimStderr(s string) string {
	s = strings.TrimSpace(userinfo.ReplaceAllString(s, "://"))
	if len(s) > 512 {
		s = s[:512] + "..."
	}
	return s
}

// gitEnv is the parent environment without GIT_* variables (a hook's GIT_DIR must not leak in),
// locale (stderr is matched in English) or CARDOUT_SECRET, plus no terminal prompt, no askpass helper, and no
// system or global config.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "LANG") && !strings.HasPrefix(kv, "LC_") &&
			!strings.HasPrefix(kv, "CARDOUT_SECRET=") {
			env = append(env, kv)
		}
	}
	return append(env,
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=true",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
	)
}

func classify(stderr string) string {
	s := strings.ToLower(stderr)
	switch {
	case strings.Contains(s, "authentication failed"), strings.Contains(s, "could not read username"),
		strings.Contains(s, "could not read password"), strings.Contains(s, "terminal prompts disabled"),
		strings.Contains(s, "permission denied"), strings.Contains(s, "returned error: 401"), strings.Contains(s, "returned error: 403"):
		return ReasonAuth
	case strings.Contains(s, "not found"), strings.Contains(s, "does not exist"),
		strings.Contains(s, "does not appear to be a git repository"), strings.Contains(s, "couldn't find remote ref"),
		strings.Contains(s, "returned error: 404"):
		return ReasonNotFound
	case strings.Contains(s, "transport") && strings.Contains(s, "not allowed"),
		strings.Contains(s, "unsupported"), strings.Contains(s, "not supported"):
		return ReasonUnsupported
	case strings.Contains(s, "returned error: 429"), strings.Contains(s, "rate limit"):
		return ReasonRateLimited
	}
	return ReasonNetwork
}

// missingPath reports a cat-file failure for a path absent from the tree.
func missingPath(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "does not exist") || strings.Contains(s, "not a valid object name") ||
		strings.Contains(s, "exists on disk, but not in")
}

// cappedBuffer keeps up to max bytes and then fails every write, which stops git with a broken pipe.
type cappedBuffer struct {
	buf  *bytes.Buffer
	max  int
	over bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		c.over = true
		return 0, errTooLarge
	}
	return c.buf.Write(p)
}

var errTooLarge = errors.New("git output over the limit")

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
