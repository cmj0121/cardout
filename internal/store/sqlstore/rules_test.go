package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestSyncRules(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	r, err := s.GetRules(ctx, repoA)
	if err != nil || !reflect.DeepEqual(r, core.DefaultRules()) {
		t.Fatalf("rules before sync = %+v, %v", r, err)
	}
	_, err = s.GetRules(ctx, "00000000")
	wantCode(t, err, core.Invalid)

	text := "version: 1\nrepo:\n  hash: " + strings.ToLower(repoA) + "\n  name: renamed\nverify:\n  - make test\nhandle_time: 1h\n"
	repo, r, err := s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, agentA)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Hash != repoA || repo.Name != "renamed" || r.HandleTime != 60 || !slices.Equal(r.Verify, []string{"make test"}) {
		t.Fatalf("repo = %+v, rules = %+v", repo, r)
	}
	if got, _ := s.GetRules(ctx, repoA); !reflect.DeepEqual(got, r) {
		t.Fatalf("GetRules = %+v, want %+v", got, r)
	}
	if got, _ := s.GetRules(ctx, repoB); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("other repo rules = %+v", got)
	}
	repo, _, err = s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, agentB)
	if err != nil || repo.Name != "renamed" {
		t.Fatalf("resync = %+v, %v", repo, err)
	}

	rows, err := s.db.Query(s.q("SELECT actor_kind, actor_name, old_rules, new_rules FROM repo_rules_log WHERE repo = ? ORDER BY seq"), repoA)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var kind, name, newRules string
		var old sql.NullString
		if err := rows.Scan(&kind, &name, &old, &newRules); err != nil {
			t.Fatal(err)
		}
		log = append(log, fmt.Sprintf("%s/%s old=%v new=%v", kind, name, old.Valid, newRules != ""))
	}
	if want := []string{"agent/claude old=false new=true", "agent/codex old=true new=true"}; !slices.Equal(log, want) {
		t.Fatalf("log = %v", log)
	}
	var by string
	if err := s.db.QueryRow(s.q("SELECT synced_by FROM repo_rules WHERE repo = ?"), repoA).Scan(&by); err != nil || by != "codex" {
		t.Fatalf("synced_by = %s, %v", by, err)
	}

	_, _, err = s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoA+"\nhandle_time: 1m\n"), core.SourceAgent, agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, "00000000", []byte(text), core.SourceAgent, agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, repoA, []byte(text), "web", agentA)
	wantCode(t, err, core.Invalid)
	_, _, err = s.SyncRules(ctx, repoA, []byte(text), core.SourceAgent, human)
	wantCode(t, err, core.Invalid)
	var n int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repo_rules_log")).Scan(&n); err != nil || n != 2 {
		t.Fatalf("log rows = %d, %v", n, err)
	}
}

func TestLegacyRulesReadAsPrivate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	legacy := `{"defaultBranch":"trunk","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5}`
	if _, err := s.db.Exec(s.q("INSERT INTO repo_rules (repo, rules, synced_at, synced_by) VALUES (?, ?, '2026-01-01T00:00:00Z', 'claude')"), repoA, legacy); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetRules(ctx, repoA)
	if err != nil || r.Visibility != "private" || r.Parallel != 3 || r.DefaultBranch != "trunk" || r.AutoMerge || r.AutoQueuedBy != "human" || r.MergeMethod != "merge" || r.Language != "" || r.Skills == nil || len(r.Skills) != 0 {
		t.Fatalf("rules = %+v, %v", r, err)
	}
	if _, r, err = s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoA+"\nseo:\n  visibility: public\nagents:\n  parallel: 6\n"), core.SourceRemote, agentA); err != nil || r.Visibility != "public" || r.Parallel != 6 {
		t.Fatalf("sync = %+v, %v", r, err)
	}
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Visibility != "public" || r.Parallel != 6 || r.AutoMerge {
		t.Fatalf("rules after sync = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nrepo:\n  hash: "+repoA+"\nagents:\n  auto_merge: true\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || !r.AutoMerge {
		t.Fatalf("rules after auto_merge true = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  merge_method: squash\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.MergeMethod != "squash" {
		t.Fatalf("rules after merge_method squash = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  auto_queued_by: any\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.AutoQueuedBy != "any" {
		t.Fatalf("rules after auto_queued_by any = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.AutoQueuedBy != "human" {
		t.Fatalf("rules after dropping auto_queued_by = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  language: zh-TW\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Language != "zh-TW" {
		t.Fatalf("rules after language zh-TW = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Language != "" {
		t.Fatalf("rules after dropping language = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\nagents:\n  skills: [wisdom:code, wisdom:review]\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || !slices.Equal(r.Skills, []string{"wisdom:code", "wisdom:review"}) {
		t.Fatalf("rules after skills = %+v, %v", r, err)
	}
	syncRules(t, s, "version: 1\n")
	if r, err = s.GetRules(ctx, repoA); err != nil || r.Skills == nil || len(r.Skills) != 0 {
		t.Fatalf("rules after dropping skills = %+v, %v", r, err)
	}
}

func TestSyncRulesKeyedByRepo(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	repo, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nrepo:\n  hash: "+repoB+"\n"), core.SourceAgent, agentA)
	if err != nil || repo.Hash != repoA || repo.RulesHash == nil || *repo.RulesHash != repoB {
		t.Fatalf("mismatched hash sync = %+v, %v", repo, err)
	}
	if got, _ := s.GetRules(ctx, repoB); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("yaml hash repo got rules %+v", got)
	}
	repo, _, err = s.SyncRules(ctx, repoA, []byte("version: 1\nhandle_time: 1h\n"), core.SourceRemote, core.System)
	if err != nil || repo.RulesHash != nil {
		t.Fatalf("hashless sync = %+v, %v", repo, err)
	}
	if r, _ := s.GetRules(ctx, repoA); r.HandleTime != 60 {
		t.Fatalf("rules = %+v", r)
	}
	repo, r, err := s.SyncRules(ctx, repoA, nil, core.SourceRemote, core.System)
	if err != nil || repo.RulesHash != nil || !reflect.DeepEqual(r, core.DefaultRules()) {
		t.Fatalf("missing file sync = %+v, %+v, %v", repo, r, err)
	}
	if got, _ := s.GetRules(ctx, repoA); !reflect.DeepEqual(got, core.DefaultRules()) {
		t.Fatalf("rules after missing file = %+v", got)
	}
	for _, by := range []core.Actor{human, {Kind: "system"}, {Kind: "web", Name: "x"}} {
		_, _, err = s.SyncRules(ctx, repoA, nil, core.SourceRemote, by)
		wantCode(t, err, core.Invalid)
	}

	rows, err := s.db.Query(s.q("SELECT actor_kind, actor_name, source FROM repo_rules_log WHERE repo = ? ORDER BY seq"), repoA)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var kind, name, source string
		if err := rows.Scan(&kind, &name, &source); err != nil {
			t.Fatal(err)
		}
		log = append(log, kind+"/"+name+"/"+source)
	}
	if want := []string{"agent/claude/agent", "system/merge-check/remote", "system/merge-check/remote"}; !slices.Equal(log, want) {
		t.Fatalf("log = %v", log)
	}
}
