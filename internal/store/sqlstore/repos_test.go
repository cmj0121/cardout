package sqlstore

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestListReposEmpty(t *testing.T) {
	repos, err := open(t).ListRepos(context.Background())
	if err != nil || repos == nil || len(repos) != 0 {
		t.Fatalf("ListRepos = %#v, %v", repos, err)
	}
}

func TestPublicRepos(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	addRepo(t, s, "C0FFEE00", "cmj/aaa")
	addRepo(t, s, "D00DFEED", "cmj/never-synced")
	addRepo(t, s, "E0E0E0E0", "cmj/private")
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec(s.q("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')"), repoA, legacy); err != nil {
		t.Fatal(err)
	}
	for hash, v := range map[string]string{repoB: "public", "C0FFEE00": "public", "E0E0E0E0": "private"} {
		if _, _, err := s.SyncRules(ctx, hash, []byte("version: 1\nrepo:\n  hash: "+hash+"\nseo:\n  visibility: "+v+"\n"), core.SourceRemote, agentA); err != nil {
			t.Fatal(err)
		}
	}

	repos, err := s.PublicRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		got = append(got, r.Hash+" "+r.Name)
	}
	if want := []string{"C0FFEE00 cmj/aaa", repoB + " cmj/wisdom"}; !slices.Equal(got, want) {
		t.Errorf("PublicRepos = %v, want %v", got, want)
	}

	if r, err := s.PublicRepo(ctx, repoB); err != nil || r.Name != "cmj/wisdom" {
		t.Errorf("PublicRepo(public) = %+v, %v", r, err)
	}
	for _, hash := range []string{repoA, "D00DFEED", "E0E0E0E0", "FFFFFFFF"} {
		_, err := s.PublicRepo(ctx, hash)
		wantCode(t, err, core.NotFound)
	}

	// a closed repository is not public, whatever its rules say
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		setReview(t, s, repoB, state)
		if repos, err := s.PublicRepos(ctx); err != nil || len(repos) != 1 || repos[0].Hash != "C0FFEE00" {
			t.Errorf("PublicRepos with %s %s = %+v, %v", state, repoB, repos, err)
		}
		_, err := s.PublicRepo(ctx, repoB)
		wantCode(t, err, core.NotFound)
	}

	empty := open(t)
	if repos, err := empty.PublicRepos(ctx); err != nil || repos == nil || len(repos) != 0 {
		t.Errorf("empty PublicRepos = %#v, %v, want empty non-nil", repos, err)
	}
}

func TestListReposByteOrder(t *testing.T) {
	s := open(t)
	names := []string{"b", "B", "a", "A", "_x", "Z", "ä", "a-b", "aB"}
	for i, name := range names {
		addRepo(t, s, fmt.Sprintf("1000000%X", i), name)
	}
	repos, err := s.ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(repos))
	for i, r := range repos {
		got[i] = r.Name
	}
	want := slices.Clone(names)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ListRepos order = %q, want %q", got, want)
	}
}
