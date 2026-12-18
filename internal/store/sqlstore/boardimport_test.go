package sqlstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func TestBoardRoundTrip(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("m", 32))), WithClock(clock.now))
	s.rand = hashRand("AB12CD34")
	token := "ghp_secret_board"
	repo, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/cmj/board-export", Name: "Board", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	ada := core.Actor{Kind: "human", Name: "ada"}
	bot := core.Actor{Kind: "agent", Name: "bot"}
	epic := mustCreate(t, s, core.NewCard{Repo: repo.Hash, Type: "story", Subject: "epic", Summary: "the epic"})
	agent, model := "bot", "grok-4"
	task := mustCreate(t, s, core.NewCard{
		Repo: repo.Hash, Type: "task", Subject: "ship", Summary: "move the board",
		AC: []string{"cards match", "activity matches"}, Parent: &epic.Key,
		Agent: &agent, Model: &model,
	})
	if _, err := s.Comment(ctx, task.Key, "noted", ada); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueCard(ctx, task.Key, "", ada); err != nil {
		t.Fatal(err)
	}
	picked, err := s.PickCard(ctx, task.Key, &model, bot)
	if err != nil {
		t.Fatal(err)
	}
	holder := bot
	holder.Token = picked.PickToken
	for _, step := range []struct{ to, text string }{
		{"planning", "plan"},
		{"processing", "build"},
		{"verifying", "check"},
	} {
		if _, err := s.SetStatus(ctx, task.Key, step.to, step.text, holder); err != nil {
			t.Fatalf("status %s: %v", step.to, err)
		}
	}
	if _, err := s.RequestChanges(ctx, task.Key, "review asked for changes", holder); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStatus(ctx, task.Key, "verifying", "check again", holder); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PassCard(ctx, task.Key, "ok", holder); err != nil {
		t.Fatal(err)
	}
	branch, pr := "feat/board", "https://example.invalid/pr/9"
	if _, err := s.LinkCard(ctx, task.Key, &branch, &pr, holder); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("ab", 20)
	if err := s.SetVerifyBase(ctx, task.Key, &sha); err != nil {
		t.Fatal(err)
	}
	rules := []byte("version: 1\nagents:\n  language: zh-TW\n  parallel: 2\n")
	if _, _, err := s.SyncRules(ctx, repo.Hash, rules, core.SourceAgent, bot); err != nil {
		t.Fatal(err)
	}
	imported, err := s.ImportIssues(ctx, repo.Hash, []core.NewIssue{{
		Issue: core.Issue{Number: 7, URL: "https://github.com/cmj/board-export/issues/7"}, Type: "bug", Subject: "from an issue",
	}}, ada)
	if err != nil || len(imported.Imported) != 1 {
		t.Fatalf("ImportIssues = %+v, %v", imported, err)
	}
	if _, err := s.StackCard(ctx, task.Key, &imported.Imported[0].Key, ada); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DependCard(ctx, task.Key, []string{imported.Imported[0].Key}, ada); err != nil {
		t.Fatal(err)
	}
	cursor := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := s.SetRepoRead(ctx, repo.Hash, core.RepoRead{
		Status: core.ReadOK, DefaultBranch: "main", CursorSHA: sha, CursorAt: &cursor,
	}); err != nil {
		t.Fatal(err)
	}

	exported, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteBoard(&buf, exported); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	for _, secret := range []string{token, "token_cipher", "tokenCipher", "token_salt", "token_nonce", "session"} {
		if strings.Contains(text, secret) {
			t.Fatalf("export contains %q", secret)
		}
	}
	if exported.Format != core.BoardFormat || exported.Version != core.BoardVersion {
		t.Fatalf("file identity = %s %d", exported.Format, exported.Version)
	}
	if len(exported.Repositories) != 1 || exported.Repositories[0].Rules == nil {
		t.Fatalf("repos = %+v", exported.Repositories)
	}
	if exported.Repositories[0].Rules.Language != "zh-TW" || exported.Repositories[0].Rules.Parallel != 2 {
		t.Fatalf("rules = %+v", exported.Repositories[0].Rules)
	}

	dst := openConfig(t, testDB(t))
	if _, err := dst.ImportBoard(ctx, exported, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	again, err := dst.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	left := exported
	left.ExportedAt = ""
	again.ExportedAt = ""
	if got, want := boardJSON(t, again), boardJSON(t, left); got != want {
		t.Fatalf("round trip\n got %s\nwant %s", got, want)
	}
	got, err := dst.GetCard(ctx, task.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != "ship" || got.Status != "verifying" || got.Parent == nil || *got.Parent != epic.Key || got.ReviewRounds != 1 {
		t.Fatalf("card = %+v", got)
	}
	if got.Branch == nil || *got.Branch != branch || got.PR == nil || *got.PR != pr || got.VerifyBase == nil || *got.VerifyBase != sha {
		t.Fatalf("links = %+v", got)
	}
	if got.StackedOn == nil || *got.StackedOn != imported.Imported[0].Key {
		t.Fatalf("stackedOn = %v", got.StackedOn)
	}
	if !slices.Equal(got.DependsOn, []string{imported.Imported[0].Key}) {
		t.Fatalf("dependsOn = %v", got.DependsOn)
	}
	if len(got.Activity) == 0 || got.Activity[len(got.Activity)-1].Kind == "" {
		t.Fatalf("activity = %+v", got.Activity)
	}
	linked, err := dst.GetCard(ctx, imported.Imported[0].Key)
	if err != nil || linked.Issue == nil || *linked.Issue != (core.Issue{Number: 7, URL: "https://github.com/cmj/board-export/issues/7"}) {
		t.Fatalf("imported issue card = %+v, %v", linked, err)
	}
	rulesOut, err := dst.GetRules(ctx, repo.Hash)
	if err != nil || rulesOut.Language != "zh-TW" || rulesOut.Parallel != 2 {
		t.Fatalf("rules = %+v, %v", rulesOut, err)
	}
	if tok, err := dst.RepoToken(ctx, repo.Hash); err != nil || tok != "" {
		t.Fatalf("imported token = %q, %v", tok, err)
	}
	repos, err := dst.ListRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].HasToken {
		t.Fatalf("repos = %+v, %v", repos, err)
	}

	if _, err := dst.ImportBoard(ctx, exported, core.OnConflictRefuse); core.CodeOf(err) != core.Conflict || !strings.Contains(err.Error(), repo.Hash) {
		t.Fatalf("refuse = %v", err)
	}
	same, err := dst.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same.ExportedAt = ""
	if boardJSON(t, same) != boardJSON(t, again) {
		t.Fatal("refuse wrote the database")
	}

	exported.Repositories[0].Cards[1].Subject = "replaced"
	res, err := dst.ImportBoard(ctx, exported, core.OnConflictReplace)
	if err != nil || res.Replaced != 1 || res.Repositories != 1 {
		t.Fatalf("replace = %+v, %v", res, err)
	}
	got, err = dst.GetCard(ctx, task.Key)
	if err != nil || got.Subject != "replaced" {
		t.Fatalf("after replace = %+v, %v", got, err)
	}
	if _, err := dst.RepoToken(ctx, repo.Hash); err != nil {
		t.Fatal(err)
	}

	clash := exported
	clash.Repositories = append([]core.BoardRepo(nil), exported.Repositories...)
	clash.Repositories[0].Hash = "DEADBEEF"
	for i := range clash.Repositories[0].Cards {
		c := &clash.Repositories[0].Cards[i]
		c.Key = fmt.Sprintf("CO-DEADBEEF-%d", c.ID)
		for _, ref := range []**string{&c.Parent, &c.StackedOn} {
			if *ref != nil {
				id := (**ref)[strings.LastIndex(**ref, "-")+1:]
				moved := "CO-DEADBEEF-" + id
				*ref = &moved
			}
		}
		for j, d := range c.DependsOn {
			c.DependsOn[j] = "CO-DEADBEEF-" + d[strings.LastIndex(d, "-")+1:]
		}
	}
	if _, err := dst.ImportBoard(ctx, clash, core.OnConflictReplace); core.CodeOf(err) != core.Conflict || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("url clash = %v", err)
	}

	at := "2026-06-01T00:00:00.000Z"
	extra := core.BoardFile{
		Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at,
		Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "extra", NextID: 2, ReadStatus: core.ReadUnknown,
			Cards: []core.BoardCard{{
				Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "extra",
				Summary: "", AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
				Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
			}},
		}},
	}
	if _, err := dst.ImportBoard(ctx, extra, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.GetCard(ctx, task.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.GetCard(ctx, "CO-00ABCDEF-1"); err != nil {
		t.Fatal(err)
	}
}

func TestBoardRejectsBadFiles(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	if _, err := core.ReadBoard(strings.NewReader(
		`{"format":"cardout-board","version":1,"exportedAt":"` + at + `","repositories":[],"token":"x"}`)); core.CodeOf(err) != core.Invalid {
		t.Fatalf("unknown field = %v", err)
	}
	s := open(t)
	bad := core.BoardFile{Format: "nope", Version: 1, ExportedAt: at}
	if _, err := s.ImportBoard(context.Background(), bad, core.OnConflictRefuse); core.CodeOf(err) != core.Invalid {
		t.Fatalf("format = %v", err)
	}
	bad.Format = core.BoardFormat
	bad.Version = core.BoardVersion + 1
	if _, err := s.ImportBoard(context.Background(), bad, core.OnConflictRefuse); core.CodeOf(err) != core.Invalid {
		t.Fatalf("version = %v", err)
	}
	if _, err := s.ImportBoard(context.Background(), core.BoardFile{Format: core.BoardFormat, Version: 1, ExportedAt: at}, "merge"); core.CodeOf(err) != core.Invalid {
		t.Fatalf("on-conflict = %v", err)
	}
}

func TestBoardRejectsBadStacks(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	card := func(id int, stacked string) core.BoardCard {
		c := core.BoardCard{
			Key: fmt.Sprintf("CO-00ABCDEF-%d", id), ID: id, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: int64(id), CreatedAt: at, UpdatedAt: at,
			Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
		if stacked != "" {
			c.StackedOn = &stacked
		}
		return c
	}
	for name, cards := range map[string][]core.BoardCard{
		"self":    {card(1, "CO-00ABCDEF-1")},
		"missing": {card(1, "CO-00ABCDEF-9")},
		"other":   {card(1, "CO-11111111-1")},
		"epic":    {card(1, "CO-00ABCDEF-2"), func() core.BoardCard { c := card(2, ""); c.Type = "epic"; return c }()},
		"cycle":   {card(1, "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-1"), card(3, "CO-00ABCDEF-2")},
	} {
		b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: core.ReadUnknown, Cards: cards,
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, core.OnConflictRefuse); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "stackedOn") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestBoardRejectsBadDepends(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	card := func(id int, deps ...string) core.BoardCard {
		return core.BoardCard{
			Key: fmt.Sprintf("CO-00ABCDEF-%d", id), ID: id, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: int64(id), CreatedAt: at, UpdatedAt: at, DependsOn: deps,
			Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
	}
	epic := func(id int, deps ...string) core.BoardCard { c := card(id, deps...); c.Type = "epic"; return c }
	for name, cards := range map[string][]core.BoardCard{
		"self":    {card(1, "CO-00ABCDEF-1")},
		"missing": {card(1, "CO-00ABCDEF-9")},
		"other":   {card(1, "CO-11111111-1")},
		"repeat":  {card(1, "CO-00ABCDEF-2", "CO-00ABCDEF-2"), card(2)},
		"on epic": {card(1, "CO-00ABCDEF-2"), epic(2)},
		"epic":    {epic(1, "CO-00ABCDEF-2"), card(2)},
		"cycle":   {card(1, "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-1"), card(3, "CO-00ABCDEF-4", "CO-00ABCDEF-2"), card(4)},
	} {
		b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: core.ReadUnknown, Cards: cards,
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, core.OnConflictRefuse); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "dependsOn") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	diamond := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
		Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: core.ReadUnknown,
		Cards: []core.BoardCard{card(1, "CO-00ABCDEF-2", "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-4"), card(3, "CO-00ABCDEF-4"), card(4)},
	}}}
	if _, err := open(t).ImportBoard(context.Background(), diamond, core.OnConflictRefuse); err != nil {
		t.Fatalf("diamond: %v", err)
	}
}

func TestBoardRejectsNegativeCounters(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	for name, set := range map[string]func(*core.BoardCard){
		"verifyFailures": func(c *core.BoardCard) { c.VerifyFailures = -1 },
		"reviewRounds":   func(c *core.BoardCard) { c.ReviewRounds = -1 },
		"mergeChecks":    func(c *core.BoardCard) { c.MergeChecks = -1 },
	} {
		c := core.BoardCard{
			Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
			Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
		set(&c)
		b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: core.ReadUnknown, Cards: []core.BoardCard{c},
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, core.OnConflictRefuse); core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), "negative counter") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// TestBoardKeepsWorkspace: export names each repo's workspace, and import puts it back there.
func TestBoardKeepsWorkspace(t *testing.T) {
	ctx := context.Background()
	src := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, src, "acme")
	src.rand = hashRand("0000AC4E", "00000DEF")
	inAcme, err := src.CreateRepo(ctx, core.NewRepo{URL: testURL("0000AC4E"), Name: "acme", Workspace: acme})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.CreateRepo(ctx, core.NewRepo{URL: testURL("00000DEF"), Name: "default"}); err != nil {
		t.Fatal(err)
	}
	file, err := src.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]string{}
	for _, r := range file.Repositories {
		slugs[r.Hash] = r.Workspace
	}
	if slugs[inAcme.Hash] != "acme" || slugs["00000DEF"] != "" {
		t.Fatalf("exported workspaces = %v", slugs)
	}
	scoped, err := src.ExportBoard(store.InWorkspace(ctx, acme))
	if err != nil || len(scoped.Repositories) != 1 || scoped.Repositories[0].Hash != inAcme.Hash {
		t.Fatalf("scoped export = %+v, %v", scoped.Repositories, err)
	}

	dst := open(t)
	_, err = dst.ImportBoard(ctx, file, core.OnConflictRefuse)
	wantCode(t, err, core.Invalid)
	if !strings.Contains(err.Error(), "unknown workspace acme; create it first") {
		t.Fatalf("unknown workspace = %v", err)
	}
	if empty, err := dst.ExportBoard(ctx); err != nil || len(empty.Repositories) != 0 {
		t.Fatalf("refused import wrote %+v, %v", empty.Repositories, err)
	}

	addWorkspace(t, dst, "other")
	there := addWorkspace(t, dst, "acme")
	for _, mode := range []string{core.OnConflictRefuse, core.OnConflictReplace} {
		if _, err := dst.ImportBoard(ctx, file, mode); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if got := repoWorkspace(t, dst, inAcme.Hash); got != there {
			t.Fatalf("%s: acme repo in workspace %d, want %d", mode, got, there)
		}
		if got := repoWorkspace(t, dst, "00000DEF"); got != core.DefaultWorkspace {
			t.Fatalf("%s: default repo in workspace %d", mode, got)
		}
	}

	moved := file
	moved.Repositories = slices.Clone(file.Repositories)
	for i := range moved.Repositories {
		if moved.Repositories[i].Hash == inAcme.Hash {
			moved.Repositories[i].Workspace = "other"
		}
	}
	for _, mode := range []string{core.OnConflictRefuse, core.OnConflictReplace} {
		_, err := dst.ImportBoard(ctx, moved, mode)
		wantCode(t, err, core.Conflict)
		if want := "repository " + inAcme.Hash + " belongs to workspace acme, file says other"; !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", mode, err)
		}
	}
	if got := repoWorkspace(t, dst, inAcme.Hash); got != there {
		t.Fatalf("moved to workspace %d", got)
	}
}

// TestBoardURLClashesPerWorkspace: a URL clashes only with a repo of the workspace it goes to.
func TestBoardURLClashesPerWorkspace(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	addWorkspace(t, s, "acme")
	addRepo(t, s, "0000000A", "a")
	url := testURL("0000000A")
	at := "2026-06-01T00:00:00.000Z"
	b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
		Hash: "0000000B", Workspace: "acme", Name: "b", NextID: 1, URL: &url, ReadStatus: core.ReadUnknown,
	}}}
	if _, err := s.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatalf("same URL in another workspace: %v", err)
	}
	b.Repositories[0].Hash, b.Repositories[0].Workspace = "0000000C", ""
	_, err := s.ImportBoard(ctx, b, core.OnConflictReplace)
	wantCode(t, err, core.Conflict)
	if !strings.Contains(err.Error(), "URL") || strings.Contains(err.Error(), "--on-conflict") {
		t.Fatalf("url clash = %v", err)
	}

	// one file with the same URL in two workspaces, as an export of such a database has
	dst := open(t)
	addWorkspace(t, dst, "acme")
	both := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{
		{Hash: "0000000D", Name: "d", NextID: 1, URL: &url, ReadStatus: core.ReadUnknown},
		{Hash: "0000000E", Workspace: "acme", Name: "e", NextID: 1, URL: &url, ReadStatus: core.ReadUnknown},
	}}
	if _, err := dst.ImportBoard(ctx, both, core.OnConflictRefuse); err != nil {
		t.Fatalf("same URL in two workspaces of one file: %v", err)
	}
	both.Repositories[1].Workspace = "default"
	both.Repositories[0].Hash, both.Repositories[1].Hash = "0000000F", "00000010"
	_, err = open(t).ImportBoard(ctx, both, core.OnConflictRefuse)
	wantCode(t, err, core.Invalid)
	if !strings.Contains(err.Error(), "is used by") {
		t.Fatalf("same URL twice in one workspace: %v", err)
	}
}

// TestBoardVersions: a version 2 file from the release before workspaces still imports, into the
// default workspace, and may not name a workspace.
func TestBoardVersions(t *testing.T) {
	ctx := context.Background()
	v2 := `{"format":"cardout-board","version":2,"exportedAt":"2026-06-01T00:00:00.000Z","repositories":[{
		"hash":"00ABCDEF","name":"old","nextId":2,"url":null,"defaultBranch":null,"readStatus":"unknown",
		"lastReadError":null,"lastReadAt":null,"rulesHash":null,"cursorAt":null,"lastCheckAt":null,
		"rules":{"defaultBranch":"main","trailer":"Cardout","verify":[],"maxRetries":3,"onMissingAc":true,
			"handleTimeMinutes":30,"mergeIntervalMinutes":15,"mergeLimit":5,"visibility":"private","parallel":3,
			"autoMerge":false,"autoQueuedBy":"human","language":"","skills":[]},
		"rulesSyncedAt":"2026-06-01T00:00:00.000Z","rulesSyncedBy":"bot",
		"cards":[{"key":"CO-00ABCDEF-1","id":1,"type":"task","status":"initial","subject":"s","summary":"",
			"ac":[],"parent":null,"rank":1,"branch":null,"pr":null,"createdAt":"2026-06-01T00:00:00.000Z",
			"updatedAt":"2026-06-01T00:00:00.000Z","passedAt":null,"verifyFailures":0,"mergeChecks":0,
			"mergeDueAt":null,"verifyBase":null,"activity":[]}]}]}`
	b, err := core.ReadBoard(strings.NewReader(v2))
	if err != nil {
		t.Fatal(err)
	}
	s := open(t)
	if _, err := s.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatalf("version 2: %v", err)
	}
	if got := repoWorkspace(t, s, "00ABCDEF"); got != core.DefaultWorkspace {
		t.Fatalf("version 2 repo in workspace %d", got)
	}
	if r, err := s.GetRules(ctx, "00ABCDEF"); err != nil || r.MaxReviewRounds != core.DefaultRules().MaxReviewRounds {
		t.Fatalf("rules = %+v, %v", r, err)
	}
	for _, version := range []int{core.LegacyBoardVersion, 2} {
		named := b
		named.Version = version
		named.Repositories = slices.Clone(b.Repositories)
		named.Repositories[0].Workspace = "default"
		_, err := open(t).ImportBoard(ctx, named, core.OnConflictRefuse)
		wantCode(t, err, core.Invalid)
		if !strings.Contains(err.Error(), "names a workspace") {
			t.Fatalf("version %d with a workspace: %v", version, err)
		}
	}
}

// TestBoardVersion3: a version 3 file naming a workspace still imports into it, approved, and may
// not carry a review state.
func TestBoardVersion3(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	acme := addWorkspace(t, s, "acme")
	b := core.BoardFile{Format: core.BoardFormat, Version: 3, ExportedAt: "2026-06-01T00:00:00.000Z",
		Repositories: []core.BoardRepo{{Hash: "00ABCDEF", Workspace: "acme", Name: "old", NextID: 1, URL: new("https://h/o/old")}}}
	if _, err := s.ImportBoard(ctx, b, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	if ws, r := repoWorkspace(t, s, "00ABCDEF"), reviewOf(t, s, "00ABCDEF"); ws != acme || r.Review != core.ReviewApproved {
		t.Fatalf("imported into %d as %s, want %d approved", ws, r.Review, acme)
	}
	b.Repositories[0].Review = core.ReviewApproved
	_, err := s.ImportBoard(ctx, b, core.OnConflictReplace)
	wantCode(t, err, core.Invalid)
}

// TestBoardReviewRoundTrip: an operator's export and import keeps each repository's state, in an
// empty database and when it replaces repositories in another state.
func TestBoardReviewRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := open(t)
	src.rand = hashRand("00000001", "00000002", "00000003")
	want := map[string]string{"00000001": core.ReviewPending, "00000002": core.ReviewApproved, "00000003": core.ReviewRejected}
	for range want {
		r, err := src.CreateRepo(ctx, core.NewRepo{URL: "https://h/o/" + rand.Text(), Pending: true})
		if err != nil {
			t.Fatal(err)
		}
		setReview(t, src, r.Hash, want[r.Hash])
		if err := src.SetRepoRead(ctx, r.Hash, core.RepoRead{Status: core.ReadUnreadable, Error: "gone"}); err != nil {
			t.Fatal(err)
		}
	}
	exported, err := src.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteBoard(&buf, exported); err != nil {
		t.Fatal(err)
	}
	file, err := core.ReadBoard(&buf)
	if err != nil {
		t.Fatal(err)
	}
	dst := openConfig(t, testDB(t))
	for _, mode := range []string{core.OnConflictRefuse, core.OnConflictReplace} {
		if _, err := dst.ImportBoard(ctx, file, mode); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		again, err := dst.ExportBoard(ctx)
		if err != nil {
			t.Fatal(err)
		}
		again.ExportedAt = exported.ExportedAt
		if got, want := boardJSON(t, again), boardJSON(t, exported); got != want {
			t.Errorf("%s: round trip\n got %s\nwant %s", mode, got, want)
		}
		for hash, state := range want {
			if got := reviewOf(t, dst, hash).Review; got != state {
				t.Errorf("%s: %s is %s, want %s", mode, hash, got, state)
			}
			// the replace that follows finds every repository in another state
			setReview(t, dst, hash, map[string]string{core.ReviewPending: core.ReviewApproved,
				core.ReviewApproved: core.ReviewRejected, core.ReviewRejected: core.ReviewApproved}[state])
		}
	}
}

// TestBoardRejectsBadRules: a file's rules keep the ranges .cardout.yaml has.
func TestBoardRejectsBadRules(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	for name, set := range map[string]func(*core.Rules){
		"handleTimeMinutes":      func(r *core.Rules) { r.HandleTime = -5 },
		"maxRetries":             func(r *core.Rules) { r.MaxRetries = 21 },
		"maxReviewRounds":        func(r *core.Rules) { r.MaxReviewRounds = -1 },
		"mergeIntervalMinutes":   func(r *core.Rules) { r.MergeInterval = 24*60 + 1 },
		"mergeLimit":             func(r *core.Rules) { r.MergeLimit = 101 },
		"parallel":               func(r *core.Rules) { r.Parallel = 9 },
		"defaultBranch":          func(r *core.Rules) { r.DefaultBranch = "rel 1" },
		`defaultBranch "$(id)"`:  func(r *core.Rules) { r.DefaultBranch = "$(id)" },
		"defaultBranch \"`id`\"": func(r *core.Rules) { r.DefaultBranch = "`id`" },
		`defaultBranch "a;b"`:    func(r *core.Rules) { r.DefaultBranch = "a;b" },
		`defaultBranch "rel@1"`:  func(r *core.Rules) { r.DefaultBranch = "rel@1" },
	} {
		rules := core.DefaultRules()
		set(&rules)
		b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 1, ReadStatus: core.ReadUnknown,
			Rules: &rules, RulesSyncedAt: at, RulesSyncedBy: "bot",
		}}}
		_, err := open(t).ImportBoard(context.Background(), b, core.OnConflictRefuse)
		wantCode(t, err, core.Invalid)
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// TestBoardChecksCardText: branch and pr are checked as card_link checks them, and text is
// stored trimmed, as a created card's is.
func TestBoardChecksCardText(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	card := func() core.BoardCard {
		return core.BoardCard{
			Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
			Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
	}
	file := func(c core.BoardCard) core.BoardFile {
		return core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 2, ReadStatus: core.ReadUnknown, Cards: []core.BoardCard{c},
		}}}
	}
	for name, set := range map[string]func(*core.BoardCard){
		"bad branch":        func(c *core.BoardCard) { v := "feat..x"; c.Branch = &v },
		"bad branch -x":     func(c *core.BoardCard) { v := "-x"; c.Branch = &v },
		"bad branch feat x": func(c *core.BoardCard) { v := "feat x"; c.Branch = &v },
		"pr must be":        func(c *core.BoardCard) { v := "javascript:alert(1)"; c.PR = &v },
	} {
		c := card()
		set(&c)
		_, err := open(t).ImportBoard(context.Background(), file(c), core.OnConflictRefuse)
		wantCode(t, err, core.Invalid)
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	c := card()
	branch, pr := " feat/x ", " https://example.invalid/pr/1 "
	c.Branch, c.PR, c.Summary, c.AC = &branch, &pr, "  the summary \n", []string{" one ", "two\t"}
	s := open(t)
	if _, err := s.ImportBoard(context.Background(), file(c), core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(context.Background(), c.Key)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Branch != "feat/x" || *got.PR != "https://example.invalid/pr/1" || got.Summary != "the summary" || !slices.Equal(got.AC, []string{"one", "two"}) {
		t.Fatalf("card = %q %q %q %q", *got.Branch, *got.PR, got.Summary, got.AC)
	}
}

// TestBoardKeepsLegacyBranches: a branch stored before 10b574d tightened the check still imports.
func TestBoardKeepsLegacyBranches(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := core.Actor{Kind: "human", Name: "ada"}
	rules := core.DefaultRules()
	rules.DefaultBranch = "x..y/"
	branch := "feature.lock"
	b := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: at, Repositories: []core.BoardRepo{{
		Hash: "00ABCDEF", Name: "x", NextID: 2, ReadStatus: core.ReadUnknown,
		Rules: &rules, RulesSyncedAt: at, RulesSyncedBy: "bot",
		Cards: []core.BoardCard{{
			Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at, Branch: &branch,
			Activity: []core.Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}},
	}}}
	s := open(t)
	if _, err := s.ImportBoard(context.Background(), b, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(context.Background(), "CO-00ABCDEF-1")
	if err != nil || *got.Branch != branch {
		t.Fatalf("card = %+v, %v", got, err)
	}
	if r, err := s.GetRules(context.Background(), "00ABCDEF"); err != nil || r.DefaultBranch != "x..y/" {
		t.Fatalf("rules = %+v, %v", r, err)
	}
}

// TestBoardBlockCause: a blocked card's cause survives export and import; a file without causes
// gives blocked cards unknown and every other card none; an unknown cause is refused.
func TestBoardBlockCause(t *testing.T) {
	ctx := context.Background()
	src := fixture(t)
	queue(t, src, ka(3))
	mustPick(t, src, ka(3), agentA) // no acceptance criteria: blocked with missing_ac
	exported, err := src.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw := boardJSON(t, exported)
	if !strings.Contains(raw, `"blockCause":"missing_ac"`) || !strings.Contains(raw, `"blockCause":null`) {
		t.Fatalf("export lacks blockCause: %s", raw)
	}

	dst := open(t)
	if _, err := dst.ImportBoard(ctx, exported, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	wantCause(t, getCard(t, dst, ka(3)), core.BlockMissingAC)
	again, err := dst.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	left := exported
	left.ExportedAt, again.ExportedAt = "", ""
	if got, want := boardJSON(t, again), boardJSON(t, left); got != want {
		t.Fatalf("round trip\n got %s\nwant %s", got, want)
	}

	var generic map[string]any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		t.Fatal(err)
	}
	for _, r := range generic["repositories"].([]any) {
		for _, c := range r.(map[string]any)["cards"].([]any) {
			delete(c.(map[string]any), "blockCause")
		}
	}
	old, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := core.ReadBoard(bytes.NewReader(old))
	if err != nil {
		t.Fatal(err)
	}
	dst = open(t)
	if _, err := dst.ImportBoard(ctx, legacy, core.OnConflictRefuse); err != nil {
		t.Fatal(err)
	}
	wantCause(t, getCard(t, dst, ka(3)), core.BlockUnknown)
	wantCause(t, getCard(t, dst, ka(1)), "")
	var stored *string
	if err := dst.db.QueryRow(dst.q("SELECT block_cause FROM cards WHERE key = ?"), ka(1)).Scan(&stored); err != nil || stored != nil {
		t.Fatalf("non-blocked block_cause = %v, %v", stored, err)
	}

	for i, c := range exported.Repositories[0].Cards {
		if c.Key == ka(3) {
			exported.Repositories[0].Cards[i].BlockCause = new("bored")
		}
	}
	_, err = open(t).ImportBoard(ctx, exported, core.OnConflictRefuse)
	wantCode(t, err, core.Invalid)
	if !strings.Contains(err.Error(), "block cause bored") {
		t.Fatalf("bad cause = %v", err)
	}
}
