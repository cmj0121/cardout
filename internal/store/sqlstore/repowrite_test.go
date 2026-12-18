package sqlstore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func TestCreateRepo(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	gen, err := s.CreateRepo(ctx, core.NewRepo{URL: "git@github.com:CMJ0121/CardOut.git", Name: "  zeta  "})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(gen.Hash) || gen.Name != "zeta" || gen.NextID != 1 ||
		gen.URL == nil || *gen.URL != "https://github.com/cmj0121/cardout" || gen.HasToken || gen.ReadStatus != core.ReadUnknown {
		t.Fatalf("generated repo = %+v", gen)
	}
	s.rand = hashRand(repoB)
	named, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://gitlab.com/group/sub/proj.git"})
	if err != nil || named.Hash != repoB || named.Name != "sub/proj" {
		t.Fatalf("default name repo = %+v, %v", named, err)
	}
	addRepo(t, s, repoA, "alpha")

	for _, dup := range []string{"https://github.com/cmj0121/CARDOUT.GIT", "git@github.com:cmj0121/cardout.Git"} {
		_, err = s.CreateRepo(ctx, core.NewRepo{URL: dup})
		wantCode(t, err, core.Conflict)
	}
	_, err = s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj0121/CARDOUT/"})
	wantCode(t, err, core.Conflict)
	if want := "repository https://github.com/cmj0121/cardout already exists as " + gen.Hash; err.Error() != want {
		t.Fatalf("conflict = %q, want %q", err, want)
	}
	for _, in := range []core.NewRepo{{}, {URL: "/tmp/repo"}, {URL: "file:///tmp/repo"}, {URL: "https://github.com/only"}} {
		_, err = s.CreateRepo(ctx, in)
		wantCode(t, err, core.Invalid)
	}

	repos, err := s.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		got = append(got, r.Hash+" "+r.Name)
	}
	if want := []string{repoA + " alpha", repoB + " sub/proj", gen.Hash + " zeta"}; !slices.Equal(got, want) {
		t.Fatalf("ListRepos = %v, want %v", got, want)
	}
}

func TestCreateRepoRetriesHashCollision(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	s.rand = hashRand(repoA, repoA, repoB)
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL(repoB)})
	if err != nil || r.Hash != repoB {
		t.Fatalf("CreateRepo = %+v, %v; want %s after two collisions", r, err, repoB)
	}
	s.rand = hashRand(repoA, repoA, repoA, repoA, repoA, repoB)
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: testURL("0000000C")}); err == nil {
		t.Fatal("five collisions did not fail")
	}
	if repos, _ := s.ListRepos(ctx); len(repos) != 2 {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestRepoTokens(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("k", 32))))

	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/private", Token: new(" ghp_secret ")})
	if err != nil || !r.HasToken {
		t.Fatalf("CreateRepo with token = %+v, %v", r, err)
	}
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_secret" {
		t.Fatalf("RepoToken = %q, %v", tok, err)
	}
	var stored []byte
	if err := s.db.QueryRow(s.q("SELECT token_cipher FROM repos WHERE hash = ?"), r.Hash).Scan(&stored); err != nil || bytes.Contains(stored, []byte("ghp_secret")) {
		t.Fatalf("stored cipher = %q, %v", stored, err)
	}
	listed, _ := s.ListRepos(ctx)
	js, _ := json.Marshal(listed)
	if bytes.Contains(js, []byte("ghp_secret")) || bytes.Contains(js, []byte("cipher")) || !bytes.Contains(js, []byte(`"hasToken":true`)) {
		t.Fatalf("repo JSON = %s", js)
	}

	swapped, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/swapped", Token: new("other_token")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE repos SET (token_cipher, token_salt, token_nonce) = (SELECT token_cipher, token_salt, token_nonce FROM repos WHERE hash = ?) WHERE hash = ?"),
		r.Hash, swapped.Hash); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, swapped.Hash); err == nil {
		t.Fatalf("row-swapped token opened: %q", tok)
	}

	plain := addRepo(t, s, repoA, "plain")
	if tok, err := s.RepoToken(ctx, plain.Hash); err != nil || tok != "" || plain.HasToken {
		t.Fatalf("no-token repo = %+v, %q, %v", plain, tok, err)
	}
	_, err = s.RepoToken(ctx, "FFFFFFFF")
	wantCode(t, err, core.NotFound)
	for _, in := range []core.NewRepo{
		{URL: "https://gitlab.com/cmj/x", Token: new("tok")},
		{URL: "https://github.com/cmj/empty", Token: new("  ")},
		{URL: "https://github.com/cmj/long", Token: new(strings.Repeat("t", core.MaxToken+1))},
	} {
		_, err := s.CreateRepo(ctx, in)
		wantCode(t, err, core.Invalid)
	}
	s.Close()

	other := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("z", 32))))
	if _, err := other.RepoToken(ctx, r.Hash); err == nil || core.CodeOf(err) != "" {
		t.Fatalf("RepoToken with another secret = %v, want a plain error", err)
	}

	none := open(t)
	_, err = none.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/x", Token: new("tok")})
	wantCode(t, err, core.Invalid)
	if err.Error() != "set CARDOUT_SECRET to store a token" {
		t.Fatalf("no secret = %q", err)
	}
	if repos, _ := none.ListRepos(ctx); len(repos) != 0 {
		t.Fatalf("refused token stored a repo: %+v", repos)
	}
}

func TestUpdateRepo(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, WithSecret(testBox(t, strings.Repeat("k", 32))))
	legacyRepo(t, s, repoA)
	other := addRepo(t, s, repoB, "other")

	r, err := s.getRepo(ctx, s.db, repoA)
	if err != nil || r.URL != nil || r.ReadStatus != core.ReadNoURL {
		t.Fatalf("legacy = %+v, %v", r, err)
	}
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true, Token: new("tok")})
	wantCode(t, err, core.Invalid)
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: *other.URL})
	wantCode(t, err, core.Conflict)

	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "git@github.com:CMJ/Legacy.git", SetName: true, Name: " renamed ", SetToken: true, Token: new("tok")})
	if err != nil || r.URL == nil || *r.URL != "https://github.com/cmj/legacy" || r.Name != "renamed" || !r.HasToken || r.ReadStatus != core.ReadUnknown {
		t.Fatalf("set url = %+v, %v", r, err)
	}
	if _, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "https://github.com/cmj/legacy.git"}); err != nil {
		t.Fatalf("same URL again: %v", err)
	}
	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: "https://github.com/cmj/elsewhere"})
	wantCode(t, err, core.Invalid)

	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "auth"}); err != nil {
		t.Fatal(err)
	}
	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true, Token: new("tok2")})
	if tok, _ := s.RepoToken(ctx, repoA); err != nil || tok != "tok2" || r.ReadStatus != core.ReadUnknown || r.LastReadError != nil {
		t.Fatalf("replace token = %+v, %q, %v", r, tok, err)
	}
	r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetToken: true})
	if tok, _ := s.RepoToken(ctx, repoA); err != nil || r.HasToken || tok != "" {
		t.Fatalf("clear token = %+v, %q, %v", r, tok, err)
	}

	_, err = s.UpdateRepo(ctx, repoB, core.RepoPatch{SetToken: true, Token: new("tok")})
	wantCode(t, err, core.Invalid) // example.invalid is not GitHub
	_, err = s.UpdateRepo(ctx, "FFFFFFFF", core.RepoPatch{SetName: true, Name: "x"})
	wantCode(t, err, core.NotFound)
}

func TestRenameRepo(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	repo := addRepo(t, s, repoA, "first")
	legacyRepo(t, s, repoB)
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "kept"}, core.Actor{Kind: "human", Name: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "auth"}); err != nil {
		t.Fatal(err)
	}

	r, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: "  Renamed  "})
	if err != nil || r.Hash != repoA || r.Name != "Renamed" || r.ReadStatus != core.ReadUnreadable {
		t.Fatalf("rename an unreadable repo = %+v, %v", r, err)
	}
	if c, err := s.GetCard(ctx, "CO-"+repoA+"-1"); err != nil || c.Subject != "kept" {
		t.Fatalf("card after rename = %+v, %v", c, err)
	}

	u, err := core.ParseRepoURL(*repo.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, blank := range []string{"", "   "} {
		r, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: blank})
		if err != nil || r.Name != u.DisplayName() {
			t.Fatalf("blank %q = %+v, %v, want %q", blank, r, err, u.DisplayName())
		}
	}

	_, err = s.UpdateRepo(ctx, repoA, core.RepoPatch{SetName: true, Name: strings.Repeat("x", core.MaxRepoName+1)})
	wantCode(t, err, core.Invalid)
	if r, _ := s.getRepo(ctx, s.db, repoA); r.Name != u.DisplayName() {
		t.Fatalf("a refused name changed it to %q", r.Name)
	}
	// A repo without a URL has no owner/repo to go back to.
	_, err = s.UpdateRepo(ctx, repoB, core.RepoPatch{SetName: true, Name: " "})
	wantCode(t, err, core.Invalid)
}

func TestSetRepoReadAndListReadable(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	legacyRepo(t, s, repoB)

	at := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, DefaultBranch: "main", CursorSHA: "abc123", CursorAt: &at}); err != nil {
		t.Fatal(err)
	}
	r, _ := s.getRepo(ctx, s.db, repoA)
	if r.ReadStatus != core.ReadOK || r.DefaultBranch == nil || *r.DefaultBranch != "main" || r.LastReadAt == nil ||
		r.LastReadError != nil || r.CursorSHA != "abc123" || r.CursorAt == nil || !r.CursorAt.Equal(at) {
		t.Fatalf("after ok read = %+v", r)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "rate_limited"}); err != nil {
		t.Fatal(err)
	}
	r, _ = s.getRepo(ctx, s.db, repoA)
	if r.ReadStatus != core.ReadUnreadable || r.LastReadError == nil || *r.LastReadError != "rate_limited" ||
		*r.DefaultBranch != "main" || r.CursorSHA != "abc123" || !r.CursorAt.Equal(at) {
		t.Fatalf("after unreadable = %+v", r)
	}
	js, _ := json.Marshal(r)
	if bytes.Contains(js, []byte("abc123")) {
		t.Fatalf("cursor in JSON: %s", js)
	}
	later := at.Add(time.Hour)
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorSHA: "def456"}), core.Invalid)
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorAt: &later}), core.Invalid)
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CursorSHA != "abc123" || !r.CursorAt.Equal(at) {
		t.Fatalf("rejected cursor changed the repo: %+v", r)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, CursorSHA: "def456", CursorAt: &later}); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CursorSHA != "def456" || !r.CursorAt.Equal(later) {
		t.Fatalf("new cursor = %q %v", r.CursorSHA, r.CursorAt)
	}
	wantCode(t, s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadNoURL}), core.Invalid)
	wantCode(t, s.SetRepoRead(ctx, "FFFFFFFF", core.RepoRead{Status: core.ReadOK}), core.NotFound)

	readable, err := s.ListReadable(ctx)
	if err != nil || len(readable) != 1 || readable[0].Hash != repoA {
		t.Fatalf("ListReadable = %+v, %v", readable, err)
	}
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		setReview(t, s, repoA, state)
		if readable, err := s.ListReadable(ctx); err != nil || len(readable) != 0 {
			t.Fatalf("ListReadable of a %s repository = %+v, %v", state, readable, err)
		}
	}
	all, _ := s.ListRepos(ctx)
	if len(all) != 2 || all[0].Hash != repoA || all[1].ReadStatus != core.ReadNoURL {
		t.Fatalf("ListRepos = %+v", all)
	}
}

func TestRepoCheckTimes(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	addRepo(t, s, repoA, "a")
	legacyRepo(t, s, repoB)

	r, _ := s.getRepo(ctx, s.db, repoA)
	if r.LastCheckAt != nil || r.NextCheckAt != nil {
		t.Fatalf("never checked = %v, %v", r.LastCheckAt, r.NextCheckAt)
	}
	js, _ := json.Marshal(r)
	if !bytes.Contains(js, []byte(`"lastCheckAt":null`)) || !bytes.Contains(js, []byte(`"nextCheckAt":null`)) {
		t.Fatalf("never-checked JSON: %s", js)
	}

	// The default 15-minute interval before any rules are synced.
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	r, _ = s.getRepo(ctx, s.db, repoA)
	if r.LastCheckAt == nil || r.NextCheckAt == nil || *r.LastCheckAt != r.CheckAt.UTC().Format(core.TimeLayout) {
		t.Fatalf("checked = %v, %v (check at %v)", r.LastCheckAt, r.NextCheckAt, r.CheckAt)
	}
	last, _ := time.Parse(core.TimeLayout, *r.LastCheckAt)
	next, _ := time.Parse(core.TimeLayout, *r.NextCheckAt)
	if next.Sub(last) != 15*time.Minute {
		t.Fatalf("default interval = %v", next.Sub(last))
	}

	// The synced rules' interval, on every way a repo is read.
	text := "version: 1\nrepo:\n  hash: " + repoA + "\nmerge_check:\n  interval: 5m\nseo:\n  visibility: public\n"
	if _, _, err := s.SyncRules(ctx, repoA, []byte(text), core.SourceRemote, agentA); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK}); err != nil {
		t.Fatal(err)
	}
	all, _ := s.ListRepos(ctx)
	public, _ := s.PublicRepos(ctx)
	one, _ := s.PublicRepo(ctx, repoA)
	for _, r := range []core.Repo{all[0], public[0], one} {
		if r.LastCheckAt == nil || r.NextCheckAt == nil {
			t.Fatalf("synced = %+v", r)
		}
		last, _ := time.Parse(core.TimeLayout, *r.LastCheckAt)
		next, _ := time.Parse(core.TimeLayout, *r.NextCheckAt)
		if next.Sub(last) != 5*time.Minute {
			t.Fatalf("synced interval = %v", next.Sub(last))
		}
	}
	if all[1].LastCheckAt != nil || all[1].NextCheckAt != nil {
		t.Fatalf("no-url repo = %+v", all[1])
	}

	// An unreadable repository has no check times to show.
	if err := s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadUnreadable, Error: "network"}); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.getRepo(ctx, s.db, repoA); r.CheckAt == nil || r.LastCheckAt != nil || r.NextCheckAt != nil {
		t.Fatalf("unreadable = %+v", r)
	}
}

func TestConcurrentURLClaimConflicts(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	for i := range 10 {
		legacy := fmt.Sprintf("0000000%X", i)
		if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, next_id) VALUES (?, 'legacy', 1)"), legacy); err != nil {
			t.Fatal(err)
		}
		u := fmt.Sprintf("https://example.invalid/race/r%d", i)
		var wg sync.WaitGroup
		var createErr, updateErr error
		wg.Go(func() { _, createErr = s.CreateRepo(ctx, core.NewRepo{URL: u}) })
		wg.Go(func() { _, updateErr = s.UpdateRepo(ctx, legacy, core.RepoPatch{SetURL: true, URL: u}) })
		wg.Wait()
		switch {
		case createErr == nil && updateErr == nil:
			t.Fatalf("round %d: both claimed %s", i, u)
		case createErr == nil:
			wantCode(t, updateErr, core.Conflict)
		case updateErr == nil:
			wantCode(t, createErr, core.Conflict)
		default:
			t.Fatalf("round %d: create %v, update %v", i, createErr, updateErr)
		}
	}
}

func TestReposURLUniqueIndex(t *testing.T) {
	s := open(t)
	_, err := s.db.Exec(s.q("INSERT INTO repos (hash, name, url) VALUES ('0000000A', 'x', 'https://h/a/b'), ('0000000B', 'y', 'https://h/a/b')"))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate url = %v, want a unique violation", err)
	}
	if _, err := s.db.Exec(s.q("INSERT INTO repos (hash, name) VALUES ('0000000A', 'x'), ('0000000B', 'y'), ('0000000C', 'z')")); err != nil {
		t.Fatalf("several NULL urls: %v", err)
	}
}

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

// reviewOf is the review of repo hash as the admin list reads it.
func reviewOf(t *testing.T, s *SQL, hash string) core.AdminRepo {
	t.Helper()
	repos, _, err := s.AdminRepos(context.Background(), core.AdminQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if r.Hash == hash {
			return core.AdminRepo{Hash: hash, Review: r.Review, ReviewRequestedBy: r.ReviewRequestedBy,
				ReviewRequestedAt: r.ReviewRequestedAt, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt}
		}
	}
	t.Fatalf("repository %s is not listed", hash)
	return core.AdminRepo{}
}

// setReview stores state as boss's decision on repo hash.
func setReview(t *testing.T, s *SQL, hash, state string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE repos SET review = ?, reviewed_by = 'boss', reviewed_at = 'then' WHERE hash = ?"), state, hash); err != nil {
		t.Fatal(err)
	}
}

// TestCreateRepoPending: a repository starts approved and never reviewed, or pending with who asked,
// an agent token's member and not the agent's own name, and the time; every read answers the state.
func TestCreateRepoPending(t *testing.T) {
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	s := openFixed(t, &now)
	at := now.Format(core.TimeLayout)
	ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "alice"})
	agent := store.ByTokenOf(store.AuditAs(context.Background(), core.Actor{Kind: "agent", Name: "claude"}), "bob")
	for _, tc := range []struct {
		name string
		ctx  context.Context
		in   core.NewRepo
		want core.AdminRepo
	}{
		{"approved", ctx, core.NewRepo{URL: "https://h/o/open"}, core.AdminRepo{Review: core.ReviewApproved}},
		{"pending", ctx, core.NewRepo{URL: "https://h/o/wait", Pending: true},
			core.AdminRepo{Review: core.ReviewPending, ReviewRequestedBy: new("alice"), ReviewRequestedAt: &at}},
		{"pending by an agent", agent, core.NewRepo{URL: "https://h/o/agent", Pending: true},
			core.AdminRepo{Review: core.ReviewPending, ReviewRequestedBy: new("bob"), ReviewRequestedAt: &at}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := s.CreateRepo(tc.ctx, tc.in)
			if err != nil || r.Review != tc.want.Review {
				t.Fatalf("CreateRepo = %+v, %v, want %s", r, err, tc.want.Review)
			}
			tc.want.Hash = r.Hash
			if got := reviewOf(t, s, r.Hash); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("review = %+v, want %+v", got, tc.want)
			}
			if by := tc.want.ReviewRequestedBy; by != nil {
				page, err := s.ListAudit(context.Background(), core.DefaultWorkspace, 0, 1)
				if err != nil || len(page.Entries) != 1 || cmp.Or(page.Entries[0].Actor.Member, page.Entries[0].Actor.Name) != *by {
					t.Errorf("audit row = %+v, %v, want actor %s", page.Entries, err, *by)
				}
			}
			repos, err := s.ListRepos(context.Background())
			i := slices.IndexFunc(repos, func(l core.Repo) bool { return l.Hash == r.Hash })
			if err != nil || i < 0 || repos[i].Review != tc.want.Review {
				t.Errorf("ListRepos = %+v, %v, want %s as %s", repos, err, r.Hash, tc.want.Review)
			}
		})
	}
}

// TestUpdateRepoPending: only the patch that gives a repository its first URL can make it pending;
// any other patch keeps the state and who decided it.
func TestUpdateRepoPending(t *testing.T) {
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	s := openFixed(t, &now)
	at := now.Format(core.TimeLayout)
	ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: "alice"})
	const url = "https://h/o/first"
	never := core.AdminRepo{Hash: repoA, Review: core.ReviewApproved}
	legacyRepo(t, s, repoA)

	patch := func(p core.RepoPatch, want core.AdminRepo) {
		t.Helper()
		r, err := s.UpdateRepo(ctx, repoA, p)
		if err != nil || r.Review != want.Review {
			t.Fatalf("UpdateRepo %+v = %+v, %v, want %s", p, r, err, want.Review)
		}
		if got := reviewOf(t, s, repoA); !reflect.DeepEqual(got, want) {
			t.Fatalf("review after %+v = %+v, want %+v", p, got, want)
		}
	}
	patch(core.RepoPatch{SetName: true, Name: "x", Pending: true}, never)
	// a patch that fails after its URL was set changes nothing
	if _, err := s.UpdateRepo(ctx, repoA, core.RepoPatch{SetURL: true, URL: url, SetToken: true, Token: new("tok"), Pending: true}); core.CodeOf(err) != core.Invalid {
		t.Fatalf("a token for another host = %v, want invalid", err)
	}
	if got := reviewOf(t, s, repoA); !reflect.DeepEqual(got, never) {
		t.Fatalf("review after a failed patch = %+v", got)
	}
	patch(core.RepoPatch{SetURL: true, URL: url, Pending: true},
		core.AdminRepo{Hash: repoA, Review: core.ReviewPending, ReviewRequestedBy: new("alice"), ReviewRequestedAt: &at})

	for _, state := range []string{core.ReviewPending, core.ReviewApproved, core.ReviewRejected} {
		if _, err := s.db.Exec(s.q("UPDATE repos SET review = ?, reviewed_by = 'boss', reviewed_at = 'then' WHERE hash = ?"), state, repoA); err != nil {
			t.Fatal(err)
		}
		want := core.AdminRepo{Hash: repoA, Review: state, ReviewRequestedBy: new("alice"), ReviewRequestedAt: &at, ReviewedBy: new("boss"), ReviewedAt: new("then")}
		for _, pending := range []bool{true, false} {
			patch(core.RepoPatch{SetURL: true, URL: url, Pending: pending}, want)
			patch(core.RepoPatch{SetName: true, Name: "y", Pending: pending}, want)
			patch(core.RepoPatch{SetToken: true, Pending: pending}, want)
		}
	}

	legacyRepo(t, s, repoB)
	if r, err := s.UpdateRepo(ctx, repoB, core.RepoPatch{SetURL: true, URL: "https://h/o/second"}); err != nil || r.Review != core.ReviewApproved {
		t.Fatalf("a first URL without Pending = %+v, %v, want approved", r, err)
	}
	if got := reviewOf(t, s, repoB); got.ReviewRequestedBy != nil || got.ReviewRequestedAt != nil {
		t.Fatalf("a first URL without Pending asked for a review: %+v", got)
	}

	// a closed repository that lost its URL waits for a review of the one it gets
	for hash, state := range map[string]string{"C0FFEE01": core.ReviewPending, "C0FFEE02": core.ReviewRejected} {
		legacyRepo(t, s, hash)
		setReview(t, s, hash, state)
		r, err := s.UpdateRepo(ctx, hash, core.RepoPatch{SetURL: true, URL: "https://h/o/" + hash})
		if err != nil || r.Review != core.ReviewPending {
			t.Fatalf("a first URL on a %s repository = %+v, %v, want pending", state, r, err)
		}
		if got, want := reviewOf(t, s, hash), (core.AdminRepo{Hash: hash, Review: core.ReviewPending, ReviewRequestedBy: new("alice"), ReviewRequestedAt: &at}); !reflect.DeepEqual(got, want) {
			t.Fatalf("review = %+v, want %+v", got, want)
		}
	}
}

// TestUpdateRepoCheckedURL: a patch whose credential was checked against a URL is a conflict, and
// changes nothing, on a repository with another; without one it is taken whatever the URL.
func TestUpdateRepoCheckedURL(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	const noURL = "C0FFEE01"
	legacyRepo(t, s, noURL)
	for i, tc := range []struct {
		hash    string
		checked *string
		code    core.Code
	}{
		{repoA, nil, ""}, {repoA, new(testURL(repoA)), ""}, {repoA, new(testURL(repoB)), core.Conflict}, {repoA, new(""), core.Conflict},
		{noURL, nil, ""}, {noURL, new(""), ""}, {noURL, new(testURL(noURL)), core.Conflict},
	} {
		name := fmt.Sprintf("patch %d", i)
		_, err := s.UpdateRepo(ctx, tc.hash, core.RepoPatch{SetName: true, Name: name, CheckedURL: tc.checked})
		if core.CodeOf(err) != tc.code || (tc.code == "" && err != nil) {
			t.Errorf("%s = %v, want %q", name, err, tc.code)
		}
		if r, err := s.getRepo(ctx, s.db, tc.hash); err != nil || (r.Name == name) != (tc.code == "") {
			t.Errorf("%s left the name %q, %v", name, r.Name, err)
		}
	}
}

// TestMigrationRepoReview runs migration 41 up, down and up again: the repositories from before it
// are approved and keep their cards, and a state it does not know is refused.
func TestMigrationRepoReview(t *testing.T) {
	ctx := context.Background()
	db, p := migrationProvider(t, goalsMigration(postgresDialect{}))
	if _, err := p.UpTo(ctx, 40); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO repos (hash, name, next_id, url) VALUES ('" + repoA + "', 'a', 2, 'https://h/o/a'), ('" + repoB + "', 'legacy', 1, NULL)",
		"INSERT INTO cards (key, repo, id, type, status, subject, rank, created_at, updated_at) VALUES ('" + ka(1) + "', '" + repoA + "', 1, 'task', 'queued', 'x', 0, 'a', 'b')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const data = "SELECT r.hash, r.workspace_id, r.name, r.next_id, r.url, c.key FROM repos r LEFT JOIN cards c ON c.repo = r.hash ORDER BY r.hash"
	before := dumpRows(t, db, data)
	for range 2 {
		if _, err := p.UpTo(ctx, 41); err != nil {
			t.Fatalf("up: %v", err)
		}
		got := dumpRows(t, db, "SELECT review, review_requested_by, review_requested_at, reviewed_by, reviewed_at FROM repos")
		if want := "[approved <nil> <nil> <nil> <nil>]"; !slices.Equal(got, []string{want, want}) {
			t.Fatalf("reviews = %q, want each %q", got, want)
		}
		if _, err := db.Exec("UPDATE repos SET review = 'bogus'"); err == nil {
			t.Fatal("an unknown state was stored")
		}
		// the state is lost on the way down, so the next way up approves this one
		if _, err := db.Exec("UPDATE repos SET review = 'rejected', reviewed_by = 'boss' WHERE hash = '" + repoA + "'"); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DownTo(ctx, 40); err != nil {
			t.Fatalf("down: %v", err)
		}
		for _, col := range []string{"review", "review_requested_by", "review_requested_at", "reviewed_by", "reviewed_at"} {
			if _, err := db.Exec("SELECT " + col + " FROM repos"); err == nil {
				t.Fatalf("%s survived the down migration", col)
			}
		}
		if got := dumpRows(t, db, data); !slices.Equal(got, before) {
			t.Fatalf("rows = %q, want %q", got, before)
		}
	}
}

// TestReviewRequested: the write that makes a repository pending says so, and no other write or read
// of it does.
func TestReviewRequested(t *testing.T) {
	ctx := context.Background()
	s := fixture(t)
	for _, pending := range []bool{true, false} {
		url := "https://github.com/o/new-" + strconv.FormatBool(pending)
		r, err := s.CreateRepo(ctx, core.NewRepo{URL: url, Pending: pending})
		if err != nil || r.ReviewRequested != pending {
			t.Errorf("created pending=%v: %+v, %v", pending, r, err)
		}
		if r, err = s.UpdateRepo(ctx, r.Hash, core.RepoPatch{SetURL: true, URL: url, Pending: true}); err != nil || r.ReviewRequested {
			t.Errorf("the URL it has, pending=%v: %+v, %v", pending, r, err)
		}
		for i, want := range []bool{pending, false} { // its first URL, then the same again
			if i == 0 {
				if _, err := s.db.Exec(s.q("UPDATE repos SET url = NULL, review = 'approved' WHERE hash = ?"), r.Hash); err != nil {
					t.Fatal(err)
				}
			}
			if r, err = s.UpdateRepo(ctx, r.Hash, core.RepoPatch{SetURL: true, URL: url, Pending: pending}); err != nil || r.ReviewRequested != want {
				t.Errorf("first URL %d, pending=%v: %+v, %v", i, pending, r, err)
			}
		}
	}
}
