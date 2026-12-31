package notify

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

// readOnly lists the Store methods that must not publish; every other method is a mutator.
var readOnly = map[string]bool{
	"ListRepos": true, "PublicRepos": true, "PublicRepo": true, "ListCards": true, "ListCardsPage": true, "Counts": true, "Overview": true,
	"GetCard": true, "ResolveKey": true, "Ancestors": true, "Tree": true, "GetRules": true, "RulesSources": true, "CheckDefaults": true, "MergeDue": true, "Close": true,
	"RepoToken": true, "PreviewEdit": true, "ListReadable": true, "Ready": true, "Stats": true, "TableRows": true, "IssueSyncDue": true, "ListRunReports": true,
	"IssueCreateDue": true, "IssuesWaiting": true, "IssueCreating": true,
	"IssueCreateHold": true, // moves the next try a failed card shows; stale on the board until the card's next change, which is accepted
	"SignIn":          true, "SignInNew": true, "AgentTokenAuth": true, "ListAgentTokens": true, "Session": true, "SessionToken": true, "AccountGrant": true, "SetAccountGrant": true, "OwnerLogin": true,
	"ListWorkspaces": true, "CheckGitHost": true, "WorkspaceID": true,
	"MultiWorkspace": true, "MemberOf": true, "ListMembers": true,
	"ListGrants": true, "RepoAccess": true, "RepoWorkspace": true, "ListAudit": true, "RecordAudit": true,
	"CreateWorkspace":       true, // tells only its owner's streams; see TestNotifyingWorkspaceChanges
	"EnsureOwner":           true, // the owner's own row: it changes no one's access
	"CreateAgentToken":      true, // a new token changes no one's open stream
	"UserState":             true,
	"OwnerUsers":            true,
	"AgentTokenLive":        true,
	"AccountUser":           true,
	"AdminPins":             true,
	"SetAdminPin":           true, // which account is a CardOut admin changes no workspace's access
	"DropAdminPin":          true,
	"AdminOverview":         true,
	"AdminUsers":            true,
	"AdminUser":             true,
	"AdminRepos":            true,
	"AdminWorkspaces":       true,
	"ListPlans":             true,
	"SignOut":               true, // called with forgetToken false; it publishes only when it forgets the token
	"WorkspacePlan":         true,
	"SetPlan":               true, // a plan's limits change no card, repository or access
	"AssignPlan":            true, // as SetPlan: the board reads the plan when it draws
	"LinkInstallation":      true, // the repos it covers are read again, which publishes their changes
	"WorkspaceInstallation": true,
	"InstallationWorkspace": true,
	"WebhookDelivery":       true, // a delivery id changes no repo or card
	"WebhookDeliverySeen":   true,
	"SettleWorkspaces":      true, // as AssignPlan
	"ExportWorkspace":       true, // its audit row changes no repo, card or access
}

func TestNotifyingPublishesEveryMutator(t *testing.T) {
	iface := reflect.TypeFor[store.Store]()
	for name := range readOnly {
		if _, ok := iface.MethodByName(name); !ok {
			t.Errorf("readOnly lists %s, which store.Store no longer has", name)
		}
	}
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		t.Run(m.Name, func(t *testing.T) {
			b := NewBroker(zerolog.Nop(), DefaultCaps)
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			other, cancelB := subscribe(t, b, apptest.RepoB)
			defer cancelB()

			apptest.CallStore(Wrap(apptest.FakeStore{Err: errors.New("boom")}, b, nil), m)
			apptest.AssertEmpty(t, ch)

			apptest.CallStore(Wrap(apptest.FakeStore{}, b, nil), m)
			if readOnly[m.Name] {
				apptest.AssertEmpty(t, ch)
				return
			}
			got := apptest.Recv(t, ch)
			if got.Kind != "repos" && got.Kind != "members" && got.Repo != apptest.RepoA {
				t.Errorf("change = %+v, want one for %s", got, apptest.RepoA)
			}
			for len(other) > 0 {
				if c := <-other; c.Kind != "repos" && c.Kind != "members" {
					t.Errorf("%s got %+v", apptest.RepoB, c)
				}
			}
		})
	}
}

// skillStore keeps the skills reported to it.
type skillStore struct {
	apptest.FakeStore
	got *[]string
}

func (s skillStore) SetStatus(_ context.Context, _, _, _ string, _ core.Actor, skills ...string) (core.Card, error) {
	*s.got = skills
	return core.Card{}, nil
}

func (s skillStore) PassCard(_ context.Context, _, _ string, _ core.Actor, skills ...string) (core.Card, error) {
	*s.got = skills
	return core.Card{}, nil
}

func TestNotifyingPassesReportedSkills(t *testing.T) {
	var got []string
	st := Wrap(skillStore{got: &got}, NewBroker(zerolog.Nop(), DefaultCaps), nil)
	want := []string{"wisdom:code", "wisdom:commit"}
	for name, call := range map[string]func() (core.Card, error){
		"SetStatus": func() (core.Card, error) {
			return st.SetStatus(context.Background(), apptest.KeyA(1), "verifying", "x", core.Actor{}, want...)
		},
		"PassCard": func() (core.Card, error) {
			return st.PassCard(context.Background(), apptest.KeyA(1), "x", core.Actor{}, want...)
		},
	} {
		got = nil
		if _, err := call(); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s reported %v, %v, want %v", name, got, err, want)
		}
	}
}

func TestNotifyingQueuePublishesEveryMovedCard(t *testing.T) {
	for name, fn := range map[string]func(store.Store) ([]core.Card, error){
		"QueueCard": func(st store.Store) ([]core.Card, error) {
			return st.QueueCard(context.Background(), apptest.KeyA(1), "", core.Actor{Kind: "local"})
		},
		"UnqueueCard": func(st store.Store) ([]core.Card, error) {
			return st.UnqueueCard(context.Background(), apptest.KeyA(1), "", core.Actor{Kind: "local"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := NewBroker(zerolog.Nop(), DefaultCaps)
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			if _, err := fn(Wrap(apptest.FakeStore{}, b, nil)); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{apptest.KeyA(2), apptest.KeyA(3)} {
				if got := apptest.Recv(t, ch); got.Kind != "cards" || !slices.Equal(got.Keys, []string{want}) {
					t.Errorf("change = %+v, want cards %s", got, want)
				}
			}
			apptest.AssertEmpty(t, ch)
		})
	}
}

// moveStore returns moved from MoveCard.
type moveStore struct {
	apptest.FakeStore
	moved    []core.Card
	respaced bool
}

func (m moveStore) MoveCard(context.Context, string, core.Target, core.Actor) (core.Moved, error) {
	return core.Moved{Cards: m.moved, Respaced: m.respaced}, nil
}

func (m moveStore) RepoWorkspace(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, nil
}

func TestNotifyingSignOutForgetPublishesRepos(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()

	if err := Wrap(apptest.FakeStore{Err: errors.New("boom")}, b, nil).SignOut(context.Background(), "c", true); err == nil {
		t.Fatal("SignOut error swallowed")
	}
	apptest.AssertEmpty(t, ch)

	if err := Wrap(apptest.FakeStore{}, b, nil).SignOut(context.Background(), "c", true); err != nil {
		t.Fatal(err)
	}
	if got := apptest.Recv(t, ch); got.Kind != "repos" {
		t.Fatalf("change = %+v, want repos", got)
	}
}

func TestNotifyingMoveCardKeysAndRepo(t *testing.T) {
	for name, moved := range map[string][]core.Card{
		"in result": {{Key: "CO-" + apptest.RepoB + "-9", Repo: apptest.RepoB}, {Key: apptest.KeyA(1), Repo: apptest.RepoA}},
		"empty":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			b := NewBroker(zerolog.Nop(), DefaultCaps)
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			if _, err := Wrap(moveStore{moved: moved}, b, nil).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, local); err != nil {
				t.Fatal(err)
			}
			if c := apptest.Recv(t, ch); c.Repo != apptest.RepoA || len(c.Keys) != 1 || c.Keys[0] != apptest.KeyA(1) {
				t.Errorf("change = %+v, want cards [%s] for %s", c, apptest.KeyA(1), apptest.RepoA)
			}
		})
	}
}

// TestNotifyingMoveCardRespaced: a move that respaced the repository reaches the caller as such,
// and publishes a resync, as it rewrote the rank of every card; any other move publishes the
// moved card alone, complete.
func TestNotifyingMoveCardRespaced(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	st := moveStore{moved: []core.Card{{Key: apptest.KeyA(1), Repo: apptest.RepoA}, {Key: apptest.KeyA(2), Repo: apptest.RepoA}}, respaced: true}
	out, err := Wrap(st, b, nil).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, local)
	if err != nil || !out.Respaced || len(out.Cards) != 2 {
		t.Fatalf("MoveCard = %+v, %v, want the two cards, respaced", out, err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "resync" || c.Repo != apptest.RepoA || len(c.Keys) != 0 || c.Complete {
		t.Errorf("change = %+v, want a resync of %s", c, apptest.RepoA)
	}
	apptest.AssertEmpty(t, ch)

	st.respaced = false
	if _, err := Wrap(st, b, nil).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, local); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "cards" || !slices.Equal(c.Keys, []string{apptest.KeyA(1)}) || !c.Complete {
		t.Errorf("change = %+v, want complete cards [%s]", c, apptest.KeyA(1))
	}
	apptest.AssertEmpty(t, ch)
}

// closeStore closes ka(1) and blocks ka(2) and ka(3), which were stacked on it.
type closeStore struct{ apptest.FakeStore }

func (closeStore) CloseCard(context.Context, string, string, core.Actor) (core.Closed, error) {
	return core.Closed{Card: core.Card{Key: apptest.KeyA(1), Repo: apptest.RepoA}, StackedBlocked: []string{apptest.KeyA(2), apptest.KeyA(3)}}, nil
}

func TestNotifyingCloseCardPublishesStackedBlocked(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	if _, err := Wrap(closeStore{}, b, nil).CloseCard(context.Background(), apptest.KeyA(1), "x", local); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "cards" || !slices.Equal(c.Keys, []string{apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3)}) {
		t.Errorf("change = %+v, want cards %s, %s, %s", c, apptest.KeyA(1), apptest.KeyA(2), apptest.KeyA(3))
	}
	apptest.AssertEmpty(t, ch)
}

func TestNotifyingMoveCardRereadFails(t *testing.T) {
	for name, tc := range map[string]struct {
		moved  []core.Card
		resync bool
	}{
		"repo known":   {moved: []core.Card{{Key: apptest.KeyA(2), Repo: apptest.RepoA}}, resync: true},
		"repo unknown": {moved: nil},
	} {
		t.Run(name, func(t *testing.T) {
			var logs apptest.LogBuf
			b := NewBroker(zerolog.New(&logs), DefaultCaps)
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			st := moveStore{FakeStore: apptest.FakeStore{Err: errors.New("boom")}, moved: tc.moved}
			if _, err := Wrap(st, b, nil).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, local); err != nil {
				t.Fatal(err)
			}
			if tc.resync {
				if c := apptest.Recv(t, ch); c.Kind != "resync" || c.Repo != apptest.RepoA {
					t.Errorf("change = %+v, want resync for %s", c, apptest.RepoA)
				}
			}
			apptest.AssertEmpty(t, ch)
			if !strings.Contains(logs.String(), "re-read after move failed") || !strings.Contains(logs.String(), "boom") {
				t.Errorf("log = %q, want the re-read failure", logs.String())
			}
		})
	}
}

func TestNotifyingSyncRulesKinds(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	if _, _, err := Wrap(apptest.FakeStore{}, b, nil).SyncRules(context.Background(), apptest.RepoA, nil, core.SourceAgent, local); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "rules" || c.Repo != apptest.RepoA {
		t.Errorf("first = %+v, want rules for %s", c, apptest.RepoA)
	}
	if c := apptest.Recv(t, ch); c.Kind != "repos" {
		t.Errorf("second = %+v, want repos", c)
	}
}

// TestNotifyingWorkspaceChanges: a new workspace is told only to its owner's streams; a deleted
// one's streams read their access again.
func TestNotifyingWorkspaceChanges(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	owner, cancelO, _ := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Member: MemberKey(101, "alice")})
	defer cancelO()
	other, cancelX, _ := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Member: MemberKey(5, "bob")})
	defer cancelX()
	st := Wrap(apptest.FakeStore{}, b, nil)
	if _, err := st.CreateWorkspace(t.Context(), core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, owner); c.Kind != "repos" {
		t.Fatalf("owner got %+v", c)
	}
	apptest.AssertEmpty(t, other)
	if err := st.DeleteWorkspace(t.Context(), "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan Change{owner, other} {
		if c := apptest.Recv(t, ch); c.Kind != "members" {
			t.Fatalf("after delete = %+v, want members", c)
		}
	}
}

// local is the person the mutations are made as.
var local = core.Actor{Kind: "human", Name: "local"}

// decidedStore holds a repository that already has the state a decision gives it.
type decidedStore struct{ moveStore }

func (decidedStore) DecideRepo(context.Context, string, string, bool, core.Actor) (core.AdminRepo, bool, error) {
	return core.AdminRepo{Hash: apptest.RepoA}, false, nil
}

// TestNotifyingDecideRepo: a decision on a repository reaches its own workspace's streams, whatever
// workspace ctx is scoped to; an approval also wakes the agents waiting there for cards, and one
// that changes nothing publishes nothing.
func TestNotifyingDecideRepo(t *testing.T) {
	for _, approve := range []bool{false, true} {
		b := NewBroker(zerolog.Nop(), DefaultCaps)
		own, cancelOwn := subscribe(t, b, apptest.RepoA)
		defer cancelOwn()
		other, cancelOther, _ := b.Subscribe(Subscriber{Workspace: 2, Repo: AllRepos})
		defer cancelOther()
		waiting, cancelWait := b.Wake(core.DefaultWorkspace)
		defer cancelWait()
		st := Wrap(moveStore{}, b, nil)
		if _, _, err := st.DecideRepo(store.InWorkspace(t.Context(), 2), apptest.RepoA, "https://h/o/a", approve, local); err != nil {
			t.Fatal(err)
		}
		if c := apptest.Recv(t, own); c.Kind != "repos" || c.About != apptest.RepoA {
			t.Errorf("approve %v: change = %+v, want repos about %s", approve, c, apptest.RepoA)
		}
		if approve {
			if c := apptest.Recv(t, own); c.Kind != "resync" || c.Repo != apptest.RepoA {
				t.Errorf("change = %+v, want a resync of %s", c, apptest.RepoA)
			}
		}
		apptest.AssertEmpty(t, own)
		apptest.AssertEmpty(t, other)
		if woke(waiting) != approve {
			t.Errorf("approve %v: waiting agents woken = %v", approve, !approve)
		}

		if _, _, err := Wrap(decidedStore{}, b, nil).DecideRepo(t.Context(), apptest.RepoA, "https://h/o/a", approve, local); err != nil {
			t.Fatal(err)
		}
		apptest.AssertEmpty(t, own)
		if woke(waiting) {
			t.Errorf("approve %v again woke the waiting agents", approve)
		}
	}
}
