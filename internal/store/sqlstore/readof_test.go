package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// setURL gives repoA another URL straight in the database, as no store method does in place.
func setURL(t *testing.T, s *SQL, _, url string) {
	t.Helper()
	if _, err := s.db.Exec(s.q("UPDATE repos SET url = ? WHERE hash = ?"), url, repoA); err != nil {
		t.Fatal(err)
	}
}

// TestReadOfBindsWrites: every write a remote read leads to is refused, and changes nothing, once the
// repository it read is closed or has another URL; another repository's writes, and the same ones
// while nothing changed, go through.
func TestReadOfBindsWrites(t *testing.T) {
	s := fixture(t)
	bg := context.Background()
	passed(t, s, ka(3))
	base := getCard(t, s, ka(3)).VerifyBase
	sha := "00000000000000000000000000000000000000aa"
	writes := []struct {
		name string
		do   func(ctx context.Context) error
	}{
		{"SyncRules", func(ctx context.Context) error {
			_, _, err := s.SyncRules(ctx, repoA, []byte("version: 1\nverify:\n  - remote\n"), core.SourceRemote, core.System)
			return err
		}},
		{"SetRepoRead", func(ctx context.Context) error {
			return s.SetRepoRead(ctx, repoA, core.RepoRead{Status: core.ReadOK, DefaultBranch: "trunk"})
		}},
		{"SetVerifyBase", func(ctx context.Context) error { return s.SetVerifyBase(ctx, ka(4), &sha) }},
		{"ImportIssues", func(ctx context.Context) error {
			_, err := s.ImportIssues(ctx, repoA, []core.NewIssue{newIssue(4, "task", "x")}, human)
			return err
		}},
		{"MergeCheck", func(ctx context.Context) error {
			_, err := s.MergeCheck(ctx, repoA, core.MergeScan{Checked: []string{ka(3)}, Landed: []core.Landing{{Key: ka(3), Base: base}}}, core.System)
			return err
		}},
		{"CloseLanded", func(ctx context.Context) error {
			_, err := s.CloseLanded(ctx, ka(5), "landed", human)
			return err
		}},
	}
	repo, err := s.getRepo(bg, s.db, repoA)
	if err != nil {
		t.Fatal(err)
	}
	ctx := store.ReadOf(bg, repo)
	board := func() string {
		t.Helper()
		b, err := s.ExportBoard(bg)
		if err != nil {
			t.Fatal(err)
		}
		b.ExportedAt = ""
		return boardJSON(t, b)
	}
	for _, tc := range []struct {
		name        string
		set         func(t *testing.T, s *SQL, hash, value string)
		value, back string
		refused     func(error) bool
	}{
		{"pending", setReview, core.ReviewPending, core.ReviewApproved, func(err error) bool { return core.CodeOf(err) == core.NotApproved }},
		{"rejected", setReview, core.ReviewRejected, core.ReviewApproved, func(err error) bool { return core.CodeOf(err) == core.NotApproved }},
		{"another URL", setURL, "https://example.invalid/other", *repo.URL, func(err error) bool { return errors.Is(err, store.ErrReplaced) }},
	} {
		tc.set(t, s, repoA, tc.value)
		before := board()
		for _, w := range writes {
			if err := w.do(ctx); !tc.refused(err) {
				t.Errorf("%s: %s = %v, want it refused", tc.name, w.name, err)
			}
		}
		if board() != before {
			t.Errorf("%s: a refused write changed the board", tc.name)
		}
		if err := s.SetRepoRead(ctx, repoB, core.RepoRead{Status: core.ReadOK}); err != nil {
			t.Errorf("%s: another repository = %v", tc.name, err)
		}
		tc.set(t, s, repoA, tc.back)
	}
	for _, w := range writes {
		if err := w.do(ctx); err != nil {
			t.Errorf("unchanged: %s = %v", w.name, err)
		}
	}
}

// TestClosedRepoTakesNoRules: a closed repository takes no rules and no home defaults an agent
// sends; an approved one does.
func TestClosedRepoTakesNoRules(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	sync := func() [2]error {
		_, _, rules := s.SyncRules(ctx, repoA, []byte("version: 1\nverify:\n  - sent\n"), core.SourceAgent, agentA)
		_, _, defaults := s.SyncDefaults(ctx, repoA, []byte("version: 1\nverify:\n  - home\n"), agentA)
		return [2]error{rules, defaults}
	}
	for _, state := range []string{core.ReviewPending, core.ReviewRejected} {
		setReview(t, s, repoA, state)
		for _, err := range sync() {
			wantCode(t, err, core.NotApproved)
		}
		if n := rowsOf(t, s, "repo_rules", "repo = ?", repoA); n != 0 {
			t.Errorf("%s: %d rules rows", state, n)
		}
	}
	setReview(t, s, repoA, core.ReviewApproved)
	for _, err := range sync() {
		if err != nil {
			t.Error(err)
		}
	}
}

// advisoryKey is the key of an advisory lock's row in pg_locks.
const advisoryKey = "(classid::bigint << 32 | objid::bigint)"

// awaitWaiter waits until a connection waits for the lock on key, which tx holds, and returns its pid.
func awaitWaiter(ctx context.Context, s *SQL, tx *sql.Tx, key string) (int, error) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var pid int
		err := tx.QueryRowContext(ctx, s.q("SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND "+advisoryKey+
			" = hashtextextended(?, 0)"), key).Scan(&pid)
		if !errors.Is(err, sql.ErrNoRows) {
			return pid, err
		}
	}
	return 0, fmt.Errorf("nothing waits for the lock on %s", key)
}

// TestImportWaitsForRepoLock: an import replaces no repository while a write to it holds its lock,
// so a read's result is checked and written against one state of it. While it waits it holds
// reposLock and not the workspace's card lock, which that write may take next.
func TestImportWaitsForRepoLock(t *testing.T) {
	if backend != "postgres" {
		t.Skip("advisory locks are postgres only")
	}
	s := fixture(t)
	ctx := context.Background()
	b, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file := []byte(boardJSON(t, b))
	for name, load := range map[string]func() error{
		"ImportBoard": func() error {
			_, err := s.ImportBoard(ctx, b, core.OnConflictReplace)
			return err
		},
		"ImportWorkspace": func() error {
			_, err := s.ImportWorkspace(ctx, core.DefaultWorkspace, bytes.NewReader(file),
				core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "default"})
			return err
		},
	} {
		done := make(chan error, 1)
		err := s.write(ctx, repoA, func(tx *sql.Tx) error {
			go func() { done <- load() }()
			if _, err := awaitWaiter(ctx, s, tx, repoA); err != nil {
				t.Errorf("%s: %v", name, err)
				return nil
			}
			for key, want := range map[string]bool{reposLock: false, fmt.Sprintf("cards:%d", core.DefaultWorkspace): true} {
				var free bool
				if err := tx.QueryRowContext(ctx, s.q("SELECT pg_try_advisory_xact_lock(hashtextextended(?, 0))"), key).Scan(&free); err != nil {
					return err
				}
				if free != want {
					t.Errorf("%s waits for the repository's lock with lock %q free = %v, want %v", name, key, free, want)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s after the release = %v", name, err)
		}
	}
}

// manyRepos is b with n more repositories, new to every server, copied from its last one without cards.
func manyRepos(b core.BoardFile, n int) core.BoardFile {
	last := b.Repositories[len(b.Repositories)-1]
	last.Cards = nil
	for i := range n {
		last.Hash = fmt.Sprintf("1%07X", i)
		last.URL = new(testURL(last.Hash))
		b.Repositories = append(b.Repositories, last)
	}
	return b
}

// TestImportLocksWhatItReplaces: an import takes the lock of no repository of its file but the ones it
// may replace, however many the file names: not a new one's, nor another workspace's,
// nor one the file does not name.
func TestImportLocksWhatItReplaces(t *testing.T) {
	if backend != "postgres" {
		t.Skip("advisory locks are postgres only")
	}
	s := fixture(t)
	ctx := context.Background()
	const foreign = "0F000000"
	acme := addWorkspace(t, s, "acme")
	s.rand = hashRand(foreign, "0A000000")
	if _, err := s.CreateRepo(store.InWorkspace(ctx, acme), core.NewRepo{URL: "https://github.com/acme/foreign"}); err != nil {
		t.Fatal(err)
	}
	b, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// in the workspace and not in the file
	if _, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/o/unnamed"}); err != nil {
		t.Fatal(err)
	}
	b = manyRepos(b, 300)
	file := []byte(boardJSON(t, b))
	for _, tc := range []struct {
		name  string
		load  func() error
		locks []string // held while it waits for repoB's, the last of them all
		done  func(error) bool
	}{
		{"ImportWorkspace", func() error {
			_, err := s.ImportWorkspace(ctx, core.DefaultWorkspace, bytes.NewReader(file),
				core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "default"})
			return err
		}, []string{workspacesLock, reposLock, repoA}, func(err error) bool {
			return core.CodeOf(err) == core.Conflict && strings.Contains(err.Error(), foreign+" cannot be imported here")
		}},
		{"ImportBoard", func() error {
			_, err := s.ImportBoard(ctx, b, core.OnConflictReplace)
			return err
		}, []string{reposLock, foreign, repoA}, func(err error) bool { return err == nil }},
	} {
		done := make(chan error, 1)
		if err := s.write(ctx, repoB, func(tx *sql.Tx) error {
			go func() { done <- tc.load() }()
			pid, err := awaitWaiter(ctx, s, tx, repoB)
			if err != nil {
				return fmt.Errorf("%s: %w (it ended with %v)", tc.name, err, <-done)
			}
			count := func(cond string, args ...any) int {
				var n int
				if err := tx.QueryRowContext(ctx, s.q("SELECT COUNT(*) FROM pg_locks WHERE locktype = 'advisory' AND granted AND pid = ?"+cond),
					append([]any{pid}, args...)...).Scan(&n); err != nil {
					t.Error(err)
				}
				return n
			}
			if n := count(""); n != len(tc.locks) {
				t.Errorf("%s holds %d locks, want %q", tc.name, n, tc.locks)
			}
			for _, key := range tc.locks {
				if count(" AND "+advisoryKey+" = hashtextextended(?, 0)", key) != 1 {
					t.Errorf("%s does not hold the lock on %s", tc.name, key)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !tc.done(err) {
			t.Errorf("%s after the release = %v", tc.name, err)
		}
	}
}

// TestImportFarOverPlan: a file naming far more repositories than the plan allows is refused for the plan.
func TestImportFarOverPlan(t *testing.T) {
	ctx := context.Background()
	b, err := core.ReadBoard(bytes.NewReader(exportedFile(t)))
	if err != nil {
		t.Fatal(err)
	}
	file := []byte(boardJSON(t, manyRepos(b, 500)))
	s := openStore(t, WithGitHosts([]string{"github.com", "example.invalid"}))
	ws := addWorkspace(t, s, "acme")
	if _, err := s.AssignPlan(ctx, "acme", core.PlanFree); err != nil {
		t.Fatal(err)
	}
	_, err = s.ImportWorkspace(ctx, ws, bytes.NewReader(file), core.WorkspaceImport{})
	wantCode(t, err, core.Quota)
	if want := "repositories, and this import would make 502"; !strings.Contains(err.Error(), want) {
		t.Errorf("refused = %v, want %q", err, want)
	}
}

// TestReadOfDeletedRepo: a write from the read of a repository deleted meanwhile is refused by the mark
// itself, before the write looks for a repository an import may have brought back.
func TestReadOfDeletedRepo(t *testing.T) {
	s := fixture(t)
	bg := context.Background()
	repo, err := s.getRepo(bg, s.db, repoA)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRepo(bg, repoA, human); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.write(store.ReadOf(bg, repo), repoA, func(*sql.Tx) error {
		t.Error("the write ran")
		return nil
	}), core.NotFound)
}

// TestReadOfAndReviews: under the mark of a read, new work is refused with the same not_approved as
// without it, and an admin's decision, which is not the read's, is still taken.
func TestReadOfAndReviews(t *testing.T) {
	s := fixture(t)
	repo, err := s.getRepo(context.Background(), s.db, repoA)
	if err != nil {
		t.Fatal(err)
	}
	ctx := store.ReadOf(context.Background(), repo)
	giveAC(t, s, ka(3))
	work := func() []error {
		_, created := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "new"}, human)
		_, queued := s.QueueCard(ctx, ka(3), "", human)
		_, picked := s.PickCard(ctx, ka(3), nil, agentA)
		return []error{created, queued, picked}
	}
	setReview(t, s, repoA, core.ReviewPending)
	for _, err := range work() {
		wantCode(t, err, core.NotApproved)
	}
	if r, changed, err := s.DecideRepo(ctx, repoA, *repo.URL, true, human); err != nil || !changed || r.Review != core.ReviewApproved {
		t.Fatalf("DecideRepo = %+v, %v, %v", r, changed, err)
	}
	for _, err := range work() {
		if err != nil {
			t.Errorf("after the approval = %v", err)
		}
	}
	const other = "https://example.invalid/other"
	setURL(t, s, repoA, other)
	setReview(t, s, repoA, core.ReviewPending)
	if _, _, err := s.DecideRepo(ctx, repoA, other, true, human); err != nil {
		t.Errorf("a decision on the URL that replaced the one read = %v", err)
	}
	if _, err := s.CreateCard(ctx, core.NewCard{Repo: repoA, Type: "task", Subject: "new"}, human); !errors.Is(err, store.ErrReplaced) {
		t.Errorf("a card from the read of the old URL = %v", err)
	}
}

// TestImportAmongWriters: imports replacing repositories run beside every writer that takes
// reposLock, a repository's lock or the workspace's card lock. Each ends, with at most a refusal of
// its own: no deadlock, and no lock waited for in vain.
func TestImportAmongWriters(t *testing.T) {
	if backend != "postgres" {
		t.Skip("SQLite has one writer")
	}
	s := fixture(t)
	ctx := context.Background()
	defer func(d time.Duration) { lockTimeout = d }(lockTimeout)
	lockTimeout = 20 * time.Second
	b, err := s.ExportBoard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(b.Repositories)
	file := []byte(boardJSON(t, b))
	read := map[string]context.Context{}
	for _, hash := range []string{repoA, repoB} {
		r, err := s.getRepo(ctx, s.db, hash)
		if err != nil {
			t.Fatal(err)
		}
		read[hash] = store.ReadOf(ctx, r)
	}
	writers := map[string]func(i int, hash string) error{
		"ImportBoard": func(int, string) error {
			_, err := s.ImportBoard(ctx, b, core.OnConflictReplace)
			return err
		},
		"ImportWorkspace": func(int, string) error {
			_, err := s.ImportWorkspace(ctx, core.DefaultWorkspace, bytes.NewReader(file),
				core.WorkspaceImport{OnConflict: core.OnConflictReplace, Confirm: "default", Pending: true})
			return err
		},
		"CreateRepo": func(i int, _ string) error {
			_, err := s.CreateRepo(ctx, core.NewRepo{URL: fmt.Sprintf("https://example.invalid/new/%d", i), Pending: true})
			return err
		},
		"UpdateRepo": func(_ int, hash string) error {
			_, err := s.UpdateRepo(ctx, hash, core.RepoPatch{SetURL: true, URL: testURL(hash), SetToken: true})
			return err
		},
		"DeleteRepo": func(_ int, hash string) error { return s.DeleteRepo(ctx, hash, human) },
		"DecideRepo": func(_ int, hash string) error {
			if _, err := s.db.Exec(s.q("UPDATE repos SET review = 'pending' WHERE hash = ?"), hash); err != nil {
				return err
			}
			_, _, err := s.DecideRepo(ctx, hash, testURL(hash), true, human)
			return err
		},
		"CreateCard": func(_ int, hash string) error {
			_, err := s.CreateCard(ctx, core.NewCard{Repo: hash, Type: "task", Subject: "new"}, human)
			return err
		},
		"SyncRules": func(_ int, hash string) error {
			_, _, err := s.SyncRules(read[hash], hash, []byte("version: 1\n"), core.SourceRemote, core.System)
			return err
		},
		"SetRepoRead": func(_ int, hash string) error {
			return s.SetRepoRead(read[hash], hash, core.RepoRead{Status: core.ReadOK})
		},
	}
	const rounds = 12
	var wg sync.WaitGroup
	for name, write := range writers {
		wg.Go(func() {
			for i := range rounds {
				err := write(i, []string{repoA, repoB}[i%2])
				switch core.CodeOf(err) {
				case core.NotFound, core.Invalid, core.Conflict, core.NotApproved: // deleted or replaced meanwhile
				default:
					if err != nil {
						t.Errorf("%s %d = %v", name, i, err)
					}
				}
			}
		})
	}
	wg.Wait()
}
