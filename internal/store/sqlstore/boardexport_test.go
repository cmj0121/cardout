package sqlstore

import (
	"context"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// TestExportWorkspace: a workspace's export holds its own repositories, cards and rules alone,
// is recorded in its audit log with who exported how many repositories and cards, still works
// read only, and is refused to a context scoped to another workspace.
func TestExportWorkspace(t *testing.T) {
	bg := context.Background()
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	acme := addWorkspace(t, s, "acme")
	other := addWorkspace(t, s, "other")
	s.rand = hashRand("0000AC4E", "0000AC4F", "00000E7E", "00000DEF")
	alice := core.Actor{Kind: "human", Name: "alice"}
	var acmeRepos []core.Repo
	for _, h := range []string{"0000AC4E", "0000AC4F"} {
		r, err := s.CreateRepo(bg, core.NewRepo{URL: testURL(h), Name: h, Workspace: acme})
		if err != nil {
			t.Fatal(err)
		}
		acmeRepos = append(acmeRepos, r)
	}
	for _, in := range []core.NewRepo{{URL: testURL("00000E7E"), Name: "other", Workspace: other}, {URL: testURL("00000DEF"), Name: "default"}} {
		if _, err := s.CreateRepo(bg, in); err != nil {
			t.Fatal(err)
		}
	}
	for _, hash := range []string{acmeRepos[0].Hash, acmeRepos[0].Hash, acmeRepos[1].Hash, "00000E7E", "00000DEF"} {
		if _, err := s.CreateCard(bg, core.NewCard{Repo: hash, Type: "task", Subject: "work"}, alice); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SyncRules(bg, acmeRepos[0].Hash, []byte("version: 1\nverify: [make test]\n"), core.SourceAgent, core.Actor{Kind: "agent", Name: "claude-1"}); err != nil {
		t.Fatal(err)
	}

	ctx := store.AuditAs(bg, alice)
	file, err := s.ExportWorkspace(ctx, acme)
	if err != nil {
		t.Fatal(err)
	}
	if file.Format != core.BoardFormat || file.Version != core.BoardVersion || file.ExportedAt == "" {
		t.Fatalf("header = %s %d %q", file.Format, file.Version, file.ExportedAt)
	}
	cards := 0
	for _, r := range file.Repositories {
		if r.Workspace != "acme" {
			t.Fatalf("repo %s from workspace %q", r.Hash, r.Workspace)
		}
		cards += len(r.Cards)
	}
	if len(file.Repositories) != 2 || cards != 3 || file.Repositories[0].Rules == nil {
		t.Fatalf("acme export = %+v", file.Repositories)
	}

	log := auditOf(t, s, acme)
	last := log[len(log)-1]
	if last.Action != core.AuditWorkspaceExport || last.Actor != alice || last.At == "" {
		t.Fatalf("audit row = %+v", last)
	}
	if d := detail(t, last); d["repos"] != float64(2) || d["cards"] != float64(3) {
		t.Fatalf("audit detail = %s", last.Detail)
	}
	for _, ws := range []int64{other, core.DefaultWorkspace} {
		for _, e := range auditOf(t, s, ws) {
			if e.Action == core.AuditWorkspaceExport {
				t.Fatalf("workspace %d logged acme's export", ws)
			}
		}
	}

	_, err = s.ExportWorkspace(store.InWorkspace(ctx, other), acme)
	wantCode(t, err, core.NotFound)

	// the default workspace has no slug in the file, as the CLI's export writes it
	if file, err := s.ExportWorkspace(store.InWorkspace(ctx, core.DefaultWorkspace), core.DefaultWorkspace); err != nil || len(file.Repositories) != 1 ||
		file.Repositories[0].Hash != "00000DEF" || file.Repositories[0].Workspace != "" {
		t.Fatalf("default export = %+v, %v", file.Repositories, err)
	}

	// a read-only workspace can still move out
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE id = ?"), core.StateReadOnly, acme); err != nil {
		t.Fatal(err)
	}
	if file, err := s.ExportWorkspace(ctx, acme); err != nil || len(file.Repositories) != 2 {
		t.Fatalf("read-only export = %+v, %v", file.Repositories, err)
	}

	// the CLI's whole-board export still holds every workspace
	if whole, err := s.ExportBoard(bg); err != nil || len(whole.Repositories) != 4 {
		t.Fatalf("whole board = %+v, %v", whole.Repositories, err)
	}
}
