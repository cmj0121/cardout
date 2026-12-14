// The clone command: clones a board repository, or records an existing clone, in the agents' repos.yaml.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

// cloneServerEnv names the server the clone command asks, read from the process environment
// only, never .env, so a .env in the directory clone runs in cannot send the token elsewhere; the
// token comes from tokenEnv, the environment or .env only, as for serve, so it never shows in the
// process list.
const cloneServerEnv = "CARDOUT_URL"

// cloneTimeout bounds the server lookup; the git clone itself is not bounded.
const cloneTimeout = 30 * time.Second

var cloneHashPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}$`)

// CloneCmd clones a repository on the board, or records an existing clone, in the local map
// ~/.config/cardout/repos.yaml that agents read to find a repository's clone by its hash.
type CloneCmd struct {
	Hash   string `arg:"" help:"Repository hash on the board (e.g. 09956572)."`
	Path   string `arg:"" optional:"" help:"Directory to clone into (default: the repository name in the current directory); with --map, the existing clone."`
	Map    bool   `help:"Do not clone: record the existing clone at <path>, once its origin is the repository's URL."`
	Server string `default:"http://127.0.0.1:8080" env:"CARDOUT_URL" help:"CardOut server to look the hash up on; CARDOUT_URL is read from the process environment, never .env. The token, when the server needs one, is read from CARDOUT_TOKEN in the environment or .env only."`
}

func (c *CloneCmd) Run(logger zerolog.Logger) error {
	if !cloneHashPattern.MatchString(c.Hash) {
		return fmt.Errorf("%q is not a repository hash (8 hex digits, e.g. 09956572)", c.Hash)
	}
	hash := strings.ToUpper(c.Hash)
	if c.Map && c.Path == "" {
		return errors.New("--map needs the path of the existing clone: cardout clone --map <hash> <path>")
	}
	mapFile, err := repoMapPath()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cloneTimeout)
	repoURL, err := lookupRepo(ctx, c.Server, os.Getenv(tokenEnv), hash)
	cancel()
	if err != nil {
		return err
	}
	dir := c.Path
	if !c.Map {
		if dir == "" {
			dir = repoURL.Name
		}
		if err := gitRun("", "clone", "--", repoURL.Canonical, dir); err != nil {
			return fmt.Errorf("git clone %s: %w", repoURL.Canonical, err)
		}
	}
	top, err := checkOrigin(dir, repoURL)
	if err != nil {
		return err
	}
	if err := updateRepoMap(mapFile, hash, top); err != nil {
		return err
	}
	logger.Info().Str("hash", hash).Str("url", repoURL.Canonical).Str("path", top).Str("map", mapFile).Msg("clone recorded")
	return nil
}

// repoMapPath is $HOME/.config/cardout/repos.yaml, the path agents look for on every system.
func repoMapPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find the home directory for the repository map: %w", err)
	}
	return filepath.Join(home, ".config", "cardout", "repos.yaml"), nil
}

// lookupRepo asks server for the repository whose hash is hash and returns its parsed URL.
// A missing hash, a refused token and a repository without a URL each fail with a message that
// says so; token is sent only over https or to a loopback host.
func lookupRepo(ctx context.Context, server, token, hash string) (core.RepoURL, error) {
	base, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil {
		return core.RepoURL{}, fmt.Errorf("--server %q must be an http(s):// URL such as http://127.0.0.1:8080", server)
	}
	if token != "" && !plainOK(base.String()) {
		return core.RepoURL{}, fmt.Errorf("refusing to send %s over plain http to %s; use https:// (http:// only on a loopback host)", tokenEnv, base.Host)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/api/v1/repos", nil)
	if err != nil {
		return core.RepoURL{}, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return core.RepoURL{}, fmt.Errorf("cannot reach the CardOut server at %s: %w", base.Host, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		hint := "set " + tokenEnv + " to the server's token or an OAuth access token"
		if token != "" {
			hint = "the server refused " + tokenEnv
		}
		return core.RepoURL{}, fmt.Errorf("no access to the repositories on %s (HTTP %d): %s", base.Host, resp.StatusCode, hint)
	case resp.StatusCode != http.StatusOK:
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
		if body.Error.Message != "" {
			return core.RepoURL{}, fmt.Errorf("the CardOut server at %s answered HTTP %d: %s", base.Host, resp.StatusCode, body.Error.Message)
		}
		return core.RepoURL{}, fmt.Errorf("the CardOut server at %s answered HTTP %d", base.Host, resp.StatusCode)
	}
	var repos []core.Repo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&repos); err != nil {
		return core.RepoURL{}, fmt.Errorf("the CardOut server at %s sent an unreadable repository list: %w", base.Host, err)
	}
	for _, r := range repos {
		if !strings.EqualFold(r.Hash, hash) {
			continue
		}
		if r.URL == nil {
			return core.RepoURL{}, fmt.Errorf("repository %s has no URL on the board; add one in Repo setup first", hash)
		}
		u, err := core.ParseRepoURL(*r.URL)
		if err != nil {
			return core.RepoURL{}, fmt.Errorf("repository %s has an unusable URL: %w", hash, err)
		}
		return u, nil
	}
	return core.RepoURL{}, fmt.Errorf("unknown repository %s: it is not on %s, or this token cannot see it", hash, base.Host)
}

// checkOrigin returns the top level of the git work tree at dir once its origin, as written in
// its config, is the repository's URL after both are normalized as the server normalizes them.
func checkOrigin(dir string, want core.RepoURL) (string, error) {
	top, err := gitOutput(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not a git work tree: %w", dir, err)
	}
	origin, err := gitOutput(top, "config", "--get", "remote.origin.url")
	if err != nil || origin == "" {
		return "", fmt.Errorf("%s has no origin remote; it must be a clone of %s", top, want.Canonical)
	}
	got, err := core.ParseRepoURL(origin)
	if err != nil {
		return "", fmt.Errorf("origin of %s (%s) is not a repository URL CardOut accepts (%w); it must be %s", top, redactURL(origin), err, want.Canonical)
	}
	if got.Canonical != want.Canonical {
		return "", fmt.Errorf("origin of %s is %s, not the repository's URL %s; refusing to map a different repository", top, got.Canonical, want.Canonical)
	}
	return top, nil
}

// redactURL hides any userinfo, which may carry a token, in a URL shown in an error.
func redactURL(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User != nil && u.Host != "" {
		u.User = url.User("xxxxx")
		return u.String()
	}
	if strings.Contains(raw, "@") && !strings.HasPrefix(raw, "git@") {
		return "(hidden: it may carry credentials)"
	}
	return raw
}

// repoMap is the file at repoMapPath: repository hash to the absolute path of its clone.
type repoMap struct {
	Repos map[string]string `yaml:"repos"`
}

// updateRepoMap sets hash to path in the map file, keeping every other entry; a file that does
// not parse is left as it is. The file is replaced atomically, mode 0600 in a 0700 directory.
func updateRepoMap(file, hash, path string) error {
	var m repoMap
	data, err := os.ReadFile(file)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := yaml.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("%s does not parse, so it was left unchanged: %w", file, err)
		}
	}
	if m.Repos == nil {
		m.Repos = map[string]string{}
	}
	m.Repos[hash] = path
	out, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".repos-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// gitRun runs git in dir ("" = the current directory) with its output on this terminal.
func gitRun(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
	return cmd.Run()
}

// gitOutput runs git in dir and returns its trimmed standard output; stderr goes into the error.
func gitOutput(dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}
