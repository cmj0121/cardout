package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// exportedFile is a board file from another server: workspace "src" there holds repositories
// 00001AAA (two cards, rules) and 00001BBB (no card).
func exportedFile(t *testing.T) []byte {
	t.Helper()
	bg := context.Background()
	src := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	ws := addWorkspace(t, src, "src")
	src.rand = hashRand("00001AAA", "00001BBB")
	for _, h := range []string{"00001AAA", "00001BBB"} {
		if _, err := src.CreateRepo(bg, core.NewRepo{URL: testURL(h), Name: h, Workspace: ws}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := src.CreateCard(bg, core.NewCard{Repo: "00001AAA", Type: "task", Subject: "moved"}, core.Actor{Kind: "human", Name: "bob"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := src.SyncRules(bg, "00001AAA", []byte("version: 1\nverify: [make test]\n"), core.SourceAgent, core.Actor{Kind: "agent", Name: "claude-1"}); err != nil {
		t.Fatal(err)
	}
	file, err := src.ExportWorkspace(bg, ws)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteBoard(&buf, file); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// imports lists workspace's workspace.import audit rows, oldest first.
func imports(t *testing.T, s *SQL, workspace int64) []core.AuditEntry {
	t.Helper()
	var out []core.AuditEntry
	for _, e := range auditOf(t, s, workspace) {
		if e.Action == core.AuditWorkspaceImport {
			out = append(out, e)
		}
	}
	return out
}

func usageOf(t *testing.T, s *SQL, workspace int64) core.Usage {
	t.Helper()
	p, err := s.WorkspacePlan(context.Background(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	return p.Usage
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// TestImportWorkspace: a file from another server is previewed without a write, then imported
// into the workspace it is sent to whatever the file names; a repository already there is
// refused unless replaced with the workspace's slug as confirmation; one another workspace holds
// is always refused without naming it; each import, refused or not, is in the audit log.
func TestImportWorkspace(t *testing.T) {
	bg := context.Background()
	file := exportedFile(t)
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, s, "acme")
	other := addWorkspace(t, s, "other")
	alice := core.Actor{Kind: "human", Name: "alice"}
	ctx := store.InWorkspace(store.AuditAs(bg, alice), acme)
	in := func(ws int64, opt core.WorkspaceImport) (core.ImportPreview, error) {
		return s.ImportWorkspace(store.InWorkspace(store.AuditAs(bg, alice), ws), ws, bytes.NewReader(file), opt)
	}

	// a dry run previews both repositories and writes nothing, not even an audit row
	p, err := in(acme, core.WorkspaceImport{DryRun: true})
	if err != nil || !p.DryRun || len(p.Added) != 2 || len(p.Replaced) != 0 || len(p.Refused) != 0 || p.Repos != 2 || p.Cards != 2 {
		t.Fatalf("dry run = %+v, %v", p, err)
	}
	if !reflect.DeepEqual(p.Added[0], core.ImportedRepo{Hash: "00001AAA", Name: "00001AAA", URL: new(testURL("00001AAA")), Cards: 2, Review: core.ReviewApproved}) || p.Added[1].Cards != 0 {
		t.Fatalf("dry run added = %+v", p.Added)
	}
	if u := usageOf(t, s, acme); u.Repos != 0 || u.Cards != 0 || len(imports(t, s, acme)) != 0 {
		t.Fatalf("dry run wrote: %+v, %d audit rows", u, len(imports(t, s, acme)))
	}

	// the import goes to acme, not the file's src workspace
	if p, err = in(acme, core.WorkspaceImport{}); err != nil || p.DryRun || len(p.Added) != 2 {
		t.Fatalf("import = %+v, %v", p, err)
	}
	for _, h := range []string{"00001AAA", "00001BBB"} {
		if ws := repoWorkspace(t, s, h); ws != acme {
			t.Fatalf("%s in workspace %d, want acme %d", h, ws, acme)
		}
	}
	if cards, err := s.ListCards(ctx, core.CardFilter{Repo: "00001AAA"}); err != nil || len(cards) != 2 {
		t.Fatalf("cards = %d, %v", len(cards), err)
	}
	if rules, err := s.GetRules(ctx, "00001AAA"); err != nil || len(rules.Verify) != 1 {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	rows := imports(t, s, acme)
	if len(rows) != 1 || rows[0].Actor != alice {
		t.Fatalf("audit = %+v", rows)
	}
	if d := detail(t, rows[0]); d["outcome"] != "imported" || d["added"] != float64(2) || d["repos"] != float64(2) || d["cards"] != float64(2) {
		t.Fatalf("audit detail = %s", rows[0].Detail)
	}

	// a third card in acme, which a replace drops
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: "00001AAA", Type: "task", Subject: "local"}, alice); err != nil {
		t.Fatal(err)
	}

	// already there: refused by default, and a replace without the right slug is refused too
	_, err = in(acme, core.WorkspaceImport{})
	wantCode(t, err, core.Conflict)
	if !strings.Contains(err.Error(), "repository 00001AAA already exists") || !strings.Contains(err.Error(), "confirm=acme") {
		t.Fatalf("refused = %v", err)
	}
	for _, confirm := range []string{"", "other", "ACME"} {
		_, err = in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: confirm})
		wantCode(t, err, core.Conflict)
		if !strings.Contains(err.Error(), "confirm set to this workspace's slug acme") {
			t.Fatalf("replace confirm %q = %v", confirm, err)
		}
	}
	if u := usageOf(t, s, acme); u.Repos != 2 || u.Cards != 3 {
		t.Fatalf("refused imports wrote: %+v", u)
	}
	p, err = in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, DryRun: true})
	if err != nil || len(p.Added) != 0 || len(p.Replaced) != 2 || len(p.Refused) != 1 || p.Cards != 2 ||
		!reflect.DeepEqual(p.Replaced[0], core.ImportedRepo{Hash: "00001AAA", Name: "00001AAA", URL: new(testURL("00001AAA")), Cards: 2, CurrentCards: 3, Review: core.ReviewApproved}) {
		t.Fatalf("replace dry run = %+v, %v", p, err)
	}
	if p, err = in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "acme"}); err != nil || len(p.Replaced) != 2 {
		t.Fatalf("replace = %+v, %v", p, err)
	}
	if u := usageOf(t, s, acme); u.Repos != 2 || u.Cards != 2 {
		t.Fatalf("after replace: %+v", u)
	}
	rows = imports(t, s, acme)
	if len(rows) != 6 {
		t.Fatalf("audit rows = %d, want 6", len(rows))
	}
	if d := detail(t, rows[1]); d["outcome"] != "refused" || !strings.Contains(d["reason"].(string), "already exists") {
		t.Fatalf("refused row = %s", rows[1].Detail)
	}
	if d := detail(t, rows[5]); d["outcome"] != "imported" || d["replaced"] != float64(2) || d["onConflict"] != core.OnConflictReplace {
		t.Fatalf("replace row = %s", rows[5].Detail)
	}

	// another workspace of this server holds the hashes: refused, replace or not, without naming acme
	for _, opt := range []core.WorkspaceImport{{}, {OnConflict: core.OnConflictReplace, Confirm: "other"}, {DryRun: true}} {
		p, err := in(other, opt)
		msg := strings.Join(p.Refused, "; ")
		if err != nil {
			wantCode(t, err, core.Conflict)
			msg = err.Error()
		}
		if !strings.Contains(msg, "repository 00001AAA cannot be imported here") || strings.Contains(msg, "another workspace") || strings.Contains(msg, "acme") {
			t.Fatalf("other %+v = %q", opt, msg)
		}
	}
	if u := usageOf(t, s, other); u.Repos != 0 || len(imports(t, s, other)) != 2 {
		t.Fatalf("other wrote %+v, %d audit rows", u, len(imports(t, s, other)))
	}

	// a context scoped to another workspace does not reach acme
	_, err = s.ImportWorkspace(store.InWorkspace(bg, other), acme, bytes.NewReader(file), core.WorkspaceImport{})
	wantCode(t, err, core.NotFound)

	// a bad option, a bad file and a body that cannot be read are refused and recorded
	_, err = in(acme, core.WorkspaceImport{OnConflict: "merge"})
	wantCode(t, err, core.Invalid)
	_, err = s.ImportWorkspace(ctx, acme, strings.NewReader(`{"format":"nope"}`), core.WorkspaceImport{})
	wantCode(t, err, core.Invalid)
	_, err = s.ImportWorkspace(ctx, acme, failingReader{}, core.WorkspaceImport{})
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("read error = %v", err)
	}
	rows = imports(t, s, acme)
	if len(rows) != 9 {
		t.Fatalf("audit rows = %d, want 9", len(rows))
	}
	for i, want := range []string{"on_conflict must be", "board format", "the file could not be read: connection reset"} {
		if d := detail(t, rows[6+i]); d["outcome"] != "refused" || !strings.Contains(d["reason"].(string), want) {
			t.Fatalf("row %d = %s, want %q", 6+i, rows[6+i].Detail, want)
		}
	}

	// a read-only workspace takes no import, and says so in its log
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE id = ?"), core.StateReadOnly, acme); err != nil {
		t.Fatal(err)
	}
	_, err = in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "acme"})
	wantCode(t, err, core.ReadOnly)
	if p, err := in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "acme", DryRun: true}); err != nil ||
		len(p.Refused) != 1 || p.Refused[0] != "workspace acme is read only" {
		t.Fatalf("read-only dry run = %+v, %v", p, err)
	}
	if rows = imports(t, s, acme); len(rows) != 10 || detail(t, rows[9])["outcome"] != "refused" {
		t.Fatalf("read-only row = %+v", rows)
	}
}

// TestImportWorkspacePlan: an import that would take its workspace past its plan's repositories
// or cards is refused whole, with the reason, and writes nothing but its audit row.
func TestImportWorkspacePlan(t *testing.T) {
	bg := context.Background()
	file := exportedFile(t)
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	one, two := 1, 2
	for _, c := range []struct {
		plan core.Plan
		want string
	}{
		{core.Plan{Name: "one-repo", MaxRepos: &one}, "the one-repo plan allows 1 repositories, and this import would make 2"},
		{core.Plan{Name: "one-card", MaxRepos: &two, MaxCards: &one}, "the one-card plan allows 1 cards, and this import would make 2"},
	} {
		t.Run(c.plan.Name, func(t *testing.T) {
			ws := addWorkspace(t, s, c.plan.Name)
			if _, err := s.SetPlan(bg, c.plan); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AssignPlan(bg, c.plan.Name, c.plan.Name); err != nil {
				t.Fatal(err)
			}
			ctx := store.InWorkspace(bg, ws)
			p, err := s.ImportWorkspace(ctx, ws, bytes.NewReader(file), core.WorkspaceImport{DryRun: true})
			if err != nil || len(p.Refused) != 1 || p.Refused[0] != c.want {
				t.Fatalf("dry run = %+v, %v", p, err)
			}
			_, err = s.ImportWorkspace(ctx, ws, bytes.NewReader(file), core.WorkspaceImport{})
			wantCode(t, err, core.Quota)
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refused = %v", err)
			}
			if u := usageOf(t, s, ws); u.Repos != 0 || u.Cards != 0 {
				t.Fatalf("refused import wrote %+v", u)
			}
			rows := imports(t, s, ws)
			if len(rows) != 1 || detail(t, rows[0])["reason"] != "import refused: "+c.want {
				t.Fatalf("audit = %+v", rows)
			}
		})
	}
}

// TestImportWorkspaceGitHost: on a server with more than one workspace an import is held to the
// allowed git hosts as creating a repository is, and its dry run says so.
func TestImportWorkspaceGitHost(t *testing.T) {
	bg := context.Background()
	file := exportedFile(t)
	s := openStore(t, WithGitHosts([]string{"github.com"}))
	acme := addWorkspace(t, s, "acme")
	ctx := store.InWorkspace(bg, acme)
	want := "repository host example.invalid is not allowed"
	p, err := s.ImportWorkspace(ctx, acme, bytes.NewReader(file), core.WorkspaceImport{DryRun: true})
	if err != nil || len(p.Refused) != 2 || !strings.HasPrefix(p.Refused[0], want) || !strings.HasPrefix(p.Refused[1], want) {
		t.Fatalf("dry run = %+v, %v", p, err)
	}
	_, err = s.ImportWorkspace(ctx, acme, bytes.NewReader(file), core.WorkspaceImport{})
	wantCode(t, err, core.Conflict)
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refused = %v", err)
	}
	if u := usageOf(t, s, acme); u.Repos != 0 || u.Cards != 0 {
		t.Fatalf("refused import wrote %+v", u)
	}
}

// TestImportWorkspaceDropsLiveState: a workspace import drops what the file cannot vouch for: a
// card's pick, whose token the file does not carry, and its GitHub issue link, which the issue
// sync would write to; rules that make a repository public are kept, with a repo.visibility row
// naming the importer.
func TestImportWorkspaceDropsLiveState(t *testing.T) {
	bg := context.Background()
	b, err := core.ReadBoard(bytes.NewReader(exportedFile(t)))
	if err != nil {
		t.Fatal(err)
	}
	r := &b.Repositories[0]
	r.Rules.Visibility = "public"
	c := &r.Cards[0]
	c.Status = "processing"
	c.Pick = &core.BoardPick{At: c.UpdatedAt, Agent: "claude-1", LeaseAt: "2999-01-01T00:00:00.000Z"}
	c.Issue = &core.Issue{Number: 7, URL: "https://github.com/o/r/issues/7"}
	var file bytes.Buffer
	if err := core.WriteBoard(&file, b); err != nil {
		t.Fatal(err)
	}

	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, s, "acme")
	alice := core.Actor{Kind: "human", Name: "alice"}
	ctx := store.InWorkspace(store.AuditAs(bg, alice), acme)
	if _, err := s.ImportWorkspace(ctx, acme, bytes.NewReader(file.Bytes()), core.WorkspaceImport{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCard(ctx, c.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pick != nil || got.Issue != nil || got.IssuePending != nil || got.Status != "processing" {
		t.Fatalf("imported card = %+v", got)
	}
	if rules, err := s.GetRules(ctx, r.Hash); err != nil || rules.Visibility != "public" {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	var rows []core.AuditEntry
	for _, e := range auditOf(t, s, acme) {
		if e.Action == core.AuditRepoVisibility {
			rows = append(rows, e)
		}
	}
	if len(rows) != 1 || rows[0].Actor != alice {
		t.Fatalf("visibility rows = %+v", rows)
	}
	if d := detail(t, rows[0]); d["repo"] != r.Hash || d["source"] != "import" || d["from"] != "private" || d["to"] != "public" {
		t.Fatalf("visibility row = %s", rows[0].Detail)
	}
}

// relinkOf answers each of workspace's repositories' NeedsRelink, by hash.
func relinkOf(t *testing.T, s *SQL, workspace int64) map[string]bool {
	t.Helper()
	repos, err := s.ListRepos(store.InWorkspace(context.Background(), workspace))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, r := range repos {
		out[r.Hash] = r.NeedsRelink
	}
	return out
}

// TestImportWorkspaceRelink: a file carries no token, so the repositories an import adds or
// replaces in a workspace with no GitHub App installation need re-linking until the server
// first reads them; a workspace with an installation, or a failed read, changes nothing.
func TestImportWorkspaceRelink(t *testing.T) {
	bg := context.Background()
	file := exportedFile(t)
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, s, "acme")
	alice := core.Actor{Kind: "human", Name: "alice"}
	in := func(ws int64, opt core.WorkspaceImport) {
		t.Helper()
		if _, err := s.ImportWorkspace(store.InWorkspace(store.AuditAs(bg, alice), ws), ws, bytes.NewReader(file), opt); err != nil {
			t.Fatal(err)
		}
	}
	both := map[string]bool{"00001AAA": true, "00001BBB": true}

	in(acme, core.WorkspaceImport{})
	if got := relinkOf(t, s, acme); !maps.Equal(got, both) {
		t.Fatalf("imported = %v, want %v", got, both)
	}

	// a failed read keeps it; the first successful one clears it, for that repository alone
	if err := s.SetRepoRead(bg, "00001AAA", core.RepoRead{Status: core.ReadUnreadable, Error: "repository unreadable: auth"}); err != nil {
		t.Fatal(err)
	}
	if got := relinkOf(t, s, acme); !got["00001AAA"] {
		t.Fatalf("after a failed read = %v", got)
	}
	if err := s.SetRepoRead(bg, "00001AAA", core.RepoRead{Status: core.ReadOK, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if got := relinkOf(t, s, acme); got["00001AAA"] || !got["00001BBB"] {
		t.Fatalf("after a successful read = %v", got)
	}

	// a replace brings it back, as the replaced repository's token is gone
	in(acme, core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "acme"})
	if got := relinkOf(t, s, acme); !maps.Equal(got, both) {
		t.Fatalf("replaced = %v, want %v", got, both)
	}

	// with an installation linked, the App reads them: nothing to re-link
	other := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	linked := addWorkspace(t, other, "linked")
	if _, err := other.LinkInstallation(bg, linked, core.Installation{ID: 42, Account: "octo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportWorkspace(store.InWorkspace(store.AuditAs(bg, alice), linked), linked, bytes.NewReader(file), core.WorkspaceImport{}); err != nil {
		t.Fatal(err)
	}
	if got, none := relinkOf(t, other, linked), map[string]bool{"00001AAA": false, "00001BBB": false}; !maps.Equal(got, none) {
		t.Fatalf("with an installation = %v, want %v", got, none)
	}
}

// TestImportWorkspaceReview: a workspace import ignores the file's states. A new repository is
// pending when the import asks for it; a replaced one keeps its review only with the URL it had,
// and one that was not approved never opens under its hash. One without a URL has nothing to
// review. The preview and the answer tell each state and which ones the import asked for, and a
// closed repository comes in unread.
func TestImportWorkspaceReview(t *testing.T) {
	const a, b, x, y = "00001AAA", "00001BBB", "https://h/o/x", "https://h/o/y"
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	first, second := now.Format(core.TimeLayout), now.Add(time.Hour).Format(core.TimeLayout)
	kept := func(state string) core.AdminRepo {
		return core.AdminRepo{Review: state, ReviewRequestedBy: new("alice"), ReviewRequestedAt: &first, ReviewedBy: new("boss"), ReviewedAt: new("then")}
	}
	asked := core.AdminRepo{Review: core.ReviewPending, ReviewRequestedBy: new("mallory"), ReviewRequestedAt: &second}
	open := core.AdminRepo{Review: core.ReviewApproved}
	type repos map[string]string // hash to URL, "" for none
	for _, tc := range []struct {
		name    string
		state   string // of every repository in have
		have    repos
		file    repos
		pending bool
		want    map[string]core.AdminRepo
	}{
		{"new", "", nil, repos{a: x, b: ""}, true, map[string]core.AdminRepo{a: asked, b: open}},
		{"new, no review", "", nil, repos{a: x}, false, map[string]core.AdminRepo{a: open}},
		{"approved, same URL", core.ReviewApproved, repos{a: x}, repos{a: "https://H/o/x.git"}, true, map[string]core.AdminRepo{a: kept(core.ReviewApproved)}},
		{"pending, same URL", core.ReviewPending, repos{a: x}, repos{a: x}, true, map[string]core.AdminRepo{a: kept(core.ReviewPending)}},
		{"rejected, same URL", core.ReviewRejected, repos{a: x}, repos{a: x}, true, map[string]core.AdminRepo{a: kept(core.ReviewRejected)}},
		{"rejected, same URL, no review", core.ReviewRejected, repos{a: x}, repos{a: x}, false, map[string]core.AdminRepo{a: kept(core.ReviewRejected)}},
		{"approved, another URL", core.ReviewApproved, repos{a: x}, repos{a: y}, true, map[string]core.AdminRepo{a: asked}},
		{"approved, URL dropped", core.ReviewApproved, repos{a: x}, repos{a: ""}, true, map[string]core.AdminRepo{a: open}},
		{"pending, URL dropped", core.ReviewPending, repos{a: x}, repos{a: ""}, true, map[string]core.AdminRepo{a: kept(core.ReviewPending)}},
		{"rejected, URL dropped, no review", core.ReviewRejected, repos{a: x}, repos{a: ""}, false, map[string]core.AdminRepo{a: kept(core.ReviewRejected)}},
		{"rejected, URL again, no review", core.ReviewRejected, repos{a: ""}, repos{a: x}, false, map[string]core.AdminRepo{a: asked}},
		{"approved, first URL", core.ReviewApproved, repos{a: ""}, repos{a: x}, true, map[string]core.AdminRepo{a: asked}},
		{"approved, still no URL", core.ReviewApproved, repos{a: ""}, repos{a: ""}, true, map[string]core.AdminRepo{a: kept(core.ReviewApproved)}},
		{"approved, another URL, no review", core.ReviewApproved, repos{a: x}, repos{a: y}, false, map[string]core.AdminRepo{a: open}},
		{"approved URL moved to a new hash", core.ReviewApproved, repos{a: x}, repos{a: y, b: x}, true, map[string]core.AdminRepo{a: asked, b: asked}},
		{"pending, another URL, no review", core.ReviewPending, repos{a: x}, repos{a: y}, false, map[string]core.AdminRepo{a: asked}},
		{"rejected, another URL, no review", core.ReviewRejected, repos{a: x}, repos{a: y}, false, map[string]core.AdminRepo{a: asked}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := now
			s := openFixed(t, &now)
			board := func(in repos, review string) *bytes.Buffer {
				t.Helper()
				f := core.BoardFile{Format: core.BoardFormat, Version: core.BoardVersion, ExportedAt: first}
				for _, hash := range slices.Sorted(maps.Keys(in)) {
					r := core.BoardRepo{Hash: hash, Name: hash, NextID: 1, Review: review,
						ReadStatus: core.ReadUnreadable, LastReadError: new("gone"), LastReadAt: &first, LastCheckAt: &first}
					if in[hash] != "" {
						r.URL = new(in[hash])
					}
					f.Repositories = append(f.Repositories, r)
				}
				var buf bytes.Buffer
				if err := core.WriteBoard(&buf, f); err != nil {
					t.Fatal(err)
				}
				return &buf
			}
			in := func(by string, file *bytes.Buffer, opt core.WorkspaceImport) core.ImportPreview {
				t.Helper()
				ctx := store.AuditAs(context.Background(), core.Actor{Kind: "human", Name: by})
				opt.OnConflict, opt.Confirm = core.OnConflictReplace, "default"
				p, err := s.ImportWorkspace(ctx, core.DefaultWorkspace, file, opt)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			in("alice", board(tc.have, ""), core.WorkspaceImport{Pending: true})
			for hash := range tc.have {
				setReview(t, s, hash, tc.state)
				if _, err := s.db.Exec(s.q("UPDATE repos SET review_requested_by = 'alice', review_requested_at = ? WHERE hash = ?"), first, hash); err != nil {
					t.Fatal(err)
				}
			}
			now = now.Add(time.Hour)
			for _, dry := range []bool{true, false} {
				p := in("mallory", board(tc.file, core.ReviewApproved), core.WorkspaceImport{Pending: tc.pending, DryRun: dry})
				told := append(p.Added, p.Replaced...)
				if len(told) != len(tc.want) {
					t.Fatalf("dry run %t told %+v", dry, told)
				}
				for _, r := range told {
					want := tc.want[r.Hash]
					if r.Review != want.Review || r.ReviewRequested != reflect.DeepEqual(want, asked) || (r.URL == nil) != (tc.file[r.Hash] == "") {
						t.Errorf("dry run %t told %+v, want %s", dry, r, want.Review)
					}
				}
			}
			stored, err := s.ExportBoard(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range stored.Repositories {
				read := r.ReadStatus == core.ReadUnreadable && r.LastReadError != nil && r.LastReadAt != nil && r.LastCheckAt != nil
				unread := r.ReadStatus == core.ReadUnknown && r.LastReadError == nil && r.LastReadAt == nil && r.LastCheckAt == nil
				if closed := tc.want[r.Hash].Review != core.ReviewApproved; (closed && !unread) || (!closed && !read) {
					t.Errorf("%s read = %s, %v, %v, %v", r.Hash, r.ReadStatus, r.LastReadError, r.LastReadAt, r.LastCheckAt)
				}
			}
			for hash, want := range tc.want {
				want.Hash = hash
				if got := reviewOf(t, s, hash); !reflect.DeepEqual(got, want) {
					gotJSON, _ := json.Marshal(got)
					wantJSON, _ := json.Marshal(want)
					t.Errorf("%s = %s, want %s", hash, gotJSON, wantJSON)
				}
			}
		})
	}
}
