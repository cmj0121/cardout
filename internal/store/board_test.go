package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBoardRoundTrip(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{tick: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, strings.Repeat("m", 32))), WithClock(clock.now))
	s.rand = hashRand("AB12CD34")
	token := "ghp_secret_board"
	repo, err := s.CreateRepo(ctx, NewRepo{URL: "https://github.com/cmj/board-export", Name: "Board", Token: &token})
	if err != nil {
		t.Fatal(err)
	}
	ada := Actor{Kind: "human", Name: "ada"}
	bot := Actor{Kind: "agent", Name: "bot"}
	epic := mustCreate(t, s, NewCard{Repo: repo.Hash, Type: "epic", Subject: "epic", Summary: "the epic"})
	agent, model := "bot", "grok-4"
	task := mustCreate(t, s, NewCard{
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
	picked, err := s.PickCard(ctx, task.Key, bot)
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
	if _, _, err := s.SyncRules(ctx, repo.Hash, rules, SourceAgent, bot); err != nil {
		t.Fatal(err)
	}
	imported, err := s.ImportIssues(ctx, repo.Hash, []NewIssue{{
		Issue: Issue{Number: 7, URL: "https://github.com/cmj/board-export/issues/7"}, Type: "bug", Subject: "from an issue",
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
	if err := s.SetRepoRead(ctx, repo.Hash, RepoRead{
		Status: ReadOK, DefaultBranch: "main", CursorSHA: sha, CursorAt: &cursor,
	}); err != nil {
		t.Fatal(err)
	}

	exported, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteBoard(&buf, exported); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	for _, secret := range []string{token, "token_cipher", "tokenCipher", "token_salt", "token_nonce", "session"} {
		if strings.Contains(text, secret) {
			t.Fatalf("export contains %q", secret)
		}
	}
	if exported.Format != BoardFormat || exported.Version != BoardVersion {
		t.Fatalf("file identity = %s %d", exported.Format, exported.Version)
	}
	if len(exported.Repositories) != 1 || exported.Repositories[0].Rules == nil {
		t.Fatalf("repos = %+v", exported.Repositories)
	}
	if exported.Repositories[0].Rules.Language != "zh-TW" || exported.Repositories[0].Rules.Parallel != 2 {
		t.Fatalf("rules = %+v", exported.Repositories[0].Rules)
	}

	dst := openConfig(t, testDB(t))
	if _, err := dst.ImportBoard(ctx, exported, OnConflictRefuse); err != nil {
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
	if err != nil || linked.Issue == nil || *linked.Issue != (Issue{Number: 7, URL: "https://github.com/cmj/board-export/issues/7"}) {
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

	if _, err := dst.ImportBoard(ctx, exported, OnConflictRefuse); CodeOf(err) != Conflict || !strings.Contains(err.Error(), repo.Hash) {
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
	res, err := dst.ImportBoard(ctx, exported, OnConflictReplace)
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
	clash.Repositories = append([]BoardRepo(nil), exported.Repositories...)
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
	if _, err := dst.ImportBoard(ctx, clash, OnConflictReplace); CodeOf(err) != Conflict || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("url clash = %v", err)
	}

	at := "2026-06-01T00:00:00.000Z"
	extra := BoardFile{
		Format: BoardFormat, Version: BoardVersion, ExportedAt: at,
		Repositories: []BoardRepo{{
			Hash: "00ABCDEF", Name: "extra", NextID: 2, ReadStatus: ReadUnknown,
			Cards: []BoardCard{{
				Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "extra",
				Summary: "", AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
				Activity: []Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
			}},
		}},
	}
	if _, err := dst.ImportBoard(ctx, extra, OnConflictRefuse); err != nil {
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
	if _, err := ReadBoard(strings.NewReader(
		`{"format":"cardout-board","version":1,"exportedAt":"` + at + `","repositories":[],"token":"x"}`)); CodeOf(err) != Invalid {
		t.Fatalf("unknown field = %v", err)
	}
	s := open(t)
	bad := BoardFile{Format: "nope", Version: 1, ExportedAt: at}
	if _, err := s.ImportBoard(context.Background(), bad, OnConflictRefuse); CodeOf(err) != Invalid {
		t.Fatalf("format = %v", err)
	}
	bad.Format = BoardFormat
	bad.Version = BoardVersion + 1
	if _, err := s.ImportBoard(context.Background(), bad, OnConflictRefuse); CodeOf(err) != Invalid {
		t.Fatalf("version = %v", err)
	}
	if _, err := s.ImportBoard(context.Background(), BoardFile{Format: BoardFormat, Version: 1, ExportedAt: at}, "merge"); CodeOf(err) != Invalid {
		t.Fatalf("on-conflict = %v", err)
	}
}

func TestBoardRejectsBadStacks(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := Actor{Kind: "human", Name: "ada"}
	card := func(id int, stacked string) BoardCard {
		c := BoardCard{
			Key: fmt.Sprintf("CO-00ABCDEF-%d", id), ID: id, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: id, CreatedAt: at, UpdatedAt: at,
			Activity: []Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
		if stacked != "" {
			c.StackedOn = &stacked
		}
		return c
	}
	for name, cards := range map[string][]BoardCard{
		"self":    {card(1, "CO-00ABCDEF-1")},
		"missing": {card(1, "CO-00ABCDEF-9")},
		"other":   {card(1, "CO-11111111-1")},
		"epic":    {card(1, "CO-00ABCDEF-2"), func() BoardCard { c := card(2, ""); c.Type = "epic"; return c }()},
		"cycle":   {card(1, "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-1"), card(3, "CO-00ABCDEF-2")},
	} {
		b := BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: at, Repositories: []BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: ReadUnknown, Cards: cards,
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, OnConflictRefuse); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "stackedOn") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestBoardRejectsBadDepends(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := Actor{Kind: "human", Name: "ada"}
	card := func(id int, deps ...string) BoardCard {
		return BoardCard{
			Key: fmt.Sprintf("CO-00ABCDEF-%d", id), ID: id, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: id, CreatedAt: at, UpdatedAt: at, DependsOn: deps,
			Activity: []Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
	}
	epic := func(id int, deps ...string) BoardCard { c := card(id, deps...); c.Type = "epic"; return c }
	for name, cards := range map[string][]BoardCard{
		"self":    {card(1, "CO-00ABCDEF-1")},
		"missing": {card(1, "CO-00ABCDEF-9")},
		"other":   {card(1, "CO-11111111-1")},
		"repeat":  {card(1, "CO-00ABCDEF-2", "CO-00ABCDEF-2"), card(2)},
		"on epic": {card(1, "CO-00ABCDEF-2"), epic(2)},
		"epic":    {epic(1, "CO-00ABCDEF-2"), card(2)},
		"cycle":   {card(1, "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-1"), card(3, "CO-00ABCDEF-4", "CO-00ABCDEF-2"), card(4)},
	} {
		b := BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: at, Repositories: []BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: ReadUnknown, Cards: cards,
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, OnConflictRefuse); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "dependsOn") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	diamond := BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: at, Repositories: []BoardRepo{{
		Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: ReadUnknown,
		Cards: []BoardCard{card(1, "CO-00ABCDEF-2", "CO-00ABCDEF-3"), card(2, "CO-00ABCDEF-4"), card(3, "CO-00ABCDEF-4"), card(4)},
	}}}
	if _, err := open(t).ImportBoard(context.Background(), diamond, OnConflictRefuse); err != nil {
		t.Fatalf("diamond: %v", err)
	}
}

func boardJSON(t *testing.T, b BoardFile) string {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestBoardRejectsNegativeCounters(t *testing.T) {
	at := "2026-06-01T00:00:00.000Z"
	ada := Actor{Kind: "human", Name: "ada"}
	for name, set := range map[string]func(*BoardCard){
		"verifyFailures": func(c *BoardCard) { c.VerifyFailures = -1 },
		"reviewRounds":   func(c *BoardCard) { c.ReviewRounds = -1 },
		"mergeChecks":    func(c *BoardCard) { c.MergeChecks = -1 },
	} {
		c := BoardCard{
			Key: "CO-00ABCDEF-1", ID: 1, Type: "task", Status: "initial", Subject: "s",
			AC: []string{}, Rank: 1, CreatedAt: at, UpdatedAt: at,
			Activity: []Event{{At: at, Actor: ada, Kind: "created", Text: "Created task"}},
		}
		set(&c)
		b := BoardFile{Format: BoardFormat, Version: BoardVersion, ExportedAt: at, Repositories: []BoardRepo{{
			Hash: "00ABCDEF", Name: "x", NextID: 10, ReadStatus: ReadUnknown, Cards: []BoardCard{c},
		}}}
		if _, err := open(t).ImportBoard(context.Background(), b, OnConflictRefuse); CodeOf(err) != Invalid || !strings.Contains(err.Error(), "negative counter") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
