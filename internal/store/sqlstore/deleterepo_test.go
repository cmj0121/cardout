package sqlstore

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

// rowsOf counts the rows of table that column ties to repo hash.
func rowsOf(t *testing.T, s *SQL, table, where, hash string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM "+table+" WHERE "+where), hash).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

var repoTables = []struct{ table, where string }{
	{"repos", "hash = ?"},
	{"cards", "repo = ?"},
	{"activity", "card IN (SELECT key FROM cards WHERE repo = ?)"},
	{"repo_rules", "repo = ?"},
	{"repo_rules_log", "repo = ?"},
	{"run_reports", "repo = ?"},
}

func TestDeleteRepo(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nverify: [make test]\n"), core.SourceAgent, agentA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRunReport(ctx, core.NewRunReport{Repo: repoA, Reason: "done"}, runner); err != nil {
		t.Fatal(err)
	}
	stack(t, s, ka(4), ka(3), human)
	depend(t, s, ka(5), human, ka(3))
	if _, err := s.db.Exec(s.q("UPDATE repos SET token_cipher = ?, token_salt = ?, token_nonce = ? WHERE hash = ?"),
		[]byte("c"), []byte("s"), []byte("n"), repoA); err != nil {
		t.Fatal(err)
	}
	for _, tc := range repoTables {
		if rowsOf(t, s, tc.table, tc.where, repoA) == 0 {
			t.Fatalf("fixture has no %s row for repo A", tc.table)
		}
	}
	keepB := map[string]int{}
	for _, tc := range repoTables {
		keepB[tc.table] = rowsOf(t, s, tc.table, tc.where, repoB)
	}

	if err := s.DeleteRepo(ctx, repoA, human); err != nil {
		t.Fatalf("DeleteRepo = %v", err)
	}
	for _, tc := range repoTables {
		if n := rowsOf(t, s, tc.table, tc.where, repoA); n != 0 {
			t.Fatalf("%s keeps %d rows of the deleted repo", tc.table, n)
		}
		if n := rowsOf(t, s, tc.table, tc.where, repoB); n != keepB[tc.table] {
			t.Fatalf("%s rows of repo B = %d, want %d", tc.table, n, keepB[tc.table])
		}
	}
	repos, err := s.ListRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].Hash != repoB {
		t.Fatalf("ListRepos = %+v, %v", repos, err)
	}
	_, err = s.GetCard(ctx, ka(3))
	wantCode(t, err, core.NotFound)
	if _, err := s.GetCard(ctx, kb(1)); err != nil {
		t.Fatalf("GetCard of repo B = %v", err)
	}
	// The deleted URL is free again.
	s.rand = hashRand(repoA)
	if r, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL(repoA)}); err != nil || r.Hash != repoA || r.NextID != 1 {
		t.Fatalf("CreateRepo again = %+v, %v", r, err)
	}
}

func TestDeleteRepoRejects(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	wantCode(t, s.DeleteRepo(ctx, repoA, agentA), core.Forbidden)
	wantCode(t, s.DeleteRepo(ctx, "0BADC0DE", human), core.NotFound)
	if err := s.DeleteRepo(ctx, repoA, human); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.DeleteRepo(ctx, repoA, human), core.NotFound)
	if _, err := s.GetRules(ctx, repoA); err == nil {
		t.Fatal("GetRules of a deleted repo succeeded")
	}
	_, _, err := s.MergeDue(ctx, repoA)
	if err == nil {
		t.Fatal("MergeDue of a deleted repo succeeded")
	}
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}), core.NotFound)
}
