// Tests of repository URL parsing.

package core

import (
	"strings"
	"testing"
)

func TestParseRepoURL(t *testing.T) {
	tests := []struct {
		in   string
		want RepoURL
		name string
	}{
		{"https://github.com/cmj0121/cardout", RepoURL{"https://github.com/cmj0121/cardout", "github.com", "cmj0121", "cardout", true}, "cmj0121/cardout"},
		{" https://GitHub.com/CMJ0121/CardOut.git/ ", RepoURL{"https://github.com/cmj0121/cardout", "github.com", "cmj0121", "cardout", true}, "cmj0121/cardout"},
		{"git@github.com:cmj0121/cardout.git", RepoURL{"https://github.com/cmj0121/cardout", "github.com", "cmj0121", "cardout", true}, "cmj0121/cardout"},
		{"ssh://git@github.com:22/cmj0121/cardout", RepoURL{"https://github.com/cmj0121/cardout", "github.com", "cmj0121", "cardout", true}, "cmj0121/cardout"},
		{"https://github.com/o/R.GIT", RepoURL{"https://github.com/o/r", "github.com", "o", "r", true}, "o/r"},
		{"https://github.com/o/r.Git/", RepoURL{"https://github.com/o/r", "github.com", "o", "r", true}, "o/r"},
		{"git@github.com:O/R.GIT", RepoURL{"https://github.com/o/r", "github.com", "o", "r", true}, "o/r"},
		{"ssh://git@github.com/o/r.gIt", RepoURL{"https://github.com/o/r", "github.com", "o", "r", true}, "o/r"},
		{"https://git.example.com/g/Proj.GIT", RepoURL{"https://git.example.com/g/Proj", "git.example.com", "g", "Proj", false}, "g/Proj"},
		{"https://GitLab.com/Group/Repo.git", RepoURL{"https://gitlab.com/Group/Repo", "gitlab.com", "Group", "Repo", false}, "Group/Repo"},
		{"git@git.example.com:a/b/c", RepoURL{"https://git.example.com/a/b/c", "git.example.com", "", "c", false}, "b/c"},
		{"https://example.invalid:8443/x/y/", RepoURL{"https://example.invalid/x/y", "example.invalid", "x", "y", false}, "x/y"},
	}
	for _, tt := range tests {
		got, err := ParseRepoURL(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseRepoURL(%q) = %+v, %v; want %+v", tt.in, got, err, tt.want)
			continue
		}
		if got.DisplayName() != tt.name {
			t.Errorf("DisplayName(%q) = %q, want %q", tt.in, got.DisplayName(), tt.name)
		}
	}
}

func TestParseRepoURLRejects(t *testing.T) {
	for _, in := range []string{
		"", "   ",
		"file:///tmp/repo", "/tmp/repo", "./repo", "repo", "C:/repo/x",
		"http://github.com/a/b", "git://github.com/a/b", "ftp://h/a/b",
		"https://user@github.com/a/b", "https://git:pw@github.com/a/b", "ssh://root@host/a/b",
		"https://github.com/a/b?x=1", "https://github.com/a/b#frag", "https://github.com/a/b?",
		"git@host:a/b#x",
		"https://github.com/a", "https://github.com/", "git@host:a",
		"https://github.com/a/b/tree/main",
		"https://h/a/../b", "https://h/a//b", "https://h/a b/c", "https://h/-a/%2e%2e",
		"https://bad_host/a/b", "https:///a/b",
		"https://h/" + strings.Repeat("a", 2001) + "/b",
	} {
		if got, err := ParseRepoURL(in); CodeOf(err) != Invalid {
			t.Errorf("ParseRepoURL(%q) = %+v, %v; want Invalid", in, got, err)
		}
	}
}

func TestParseRepoURLDoesNotEchoInput(t *testing.T) {
	_, err := ParseRepoURL("https://git:ghp_secret@github.com/a/b")
	if err == nil || strings.Contains(err.Error(), "ghp_secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseRepoURLRejectsLocalHosts(t *testing.T) {
	for _, in := range []string{
		"https://localhost/a/b", "https://LOCALHOST:8443/a/b", "git@localhost:a/b", "ssh://git@api.localhost/a/b",
		"https://127.0.0.1/a/b", "https://127.8.9.10/a/b", "https://127.1/a/b", "https://2130706433/a/b",
		"https://0x7f.0.0.1/a/b", "https://0177.0.0.1/a/b",
		"https://169.254.169.254/a/b", "https://169.254.1.1/a/b",
		"https://0.0.0.0/a/b", "https://0/a/b",
		"https://metadata.google.internal/a/b", "git@metadata.google.internal:a/b",
	} {
		if got, err := ParseRepoURL(in); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("ParseRepoURL(%q) = %+v, %v; want Invalid loopback", in, got, err)
		}
	}
}

func TestParseRepoURLRejectsIPv6Literals(t *testing.T) {
	for _, in := range []string{"https://[::1]/a/b", "https://[fe80::1]/a/b", "https://[::ffff:127.0.0.1]/a/b", "https://[2001:db8::1]/a/b"} {
		if _, err := ParseRepoURL(in); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "bad host") {
			t.Errorf("ParseRepoURL(%q) = %v; want Invalid bad host", in, err)
		}
	}
}

func TestParseRepoURLAllowsPrivateHosts(t *testing.T) {
	for _, in := range []string{
		"https://10.0.0.5/a/b", "https://192.168.1.20/a/b", "https://172.16.0.1/a/b",
		"git@192.168.1.20:a/b", "https://git.lan/a/b", "https://mylocalhost.example/a/b",
		"https://metadata.example/a/b", "https://1.2.3.4/a/b",
	} {
		if _, err := ParseRepoURL(in); err != nil {
			t.Errorf("ParseRepoURL(%q): %v; want allowed", in, err)
		}
	}
}
