package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/store"
)

func subscribe(t *testing.T, b *Broker, repo string) (<-chan Change, func()) {
	t.Helper()
	ch, cancel, ok := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Repo: repo})
	if !ok {
		t.Fatalf("subscribe %s refused", repo)
	}
	return ch, cancel
}

func setCaps(t *testing.T, total, perWorkspace, perMember, perRepo int) {
	t.Helper()
	oldT, oldW, oldM, oldR := maxStreams, maxWorkspaceStreams, maxMemberStreams, maxRepoStreams
	maxStreams, maxWorkspaceStreams, maxMemberStreams, maxRepoStreams = total, perWorkspace, perMember, perRepo
	t.Cleanup(func() { maxStreams, maxWorkspaceStreams, maxMemberStreams, maxRepoStreams = oldT, oldW, oldM, oldR })
}

func TestBrokerStreamCaps(t *testing.T) {
	setCaps(t, 100, 3, 100, 2)
	b := NewBroker(zerolog.Nop())
	refused := func(repo string) {
		t.Helper()
		if _, _, ok := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Repo: repo}); ok {
			t.Fatalf("subscribe %s accepted over the cap", repo)
		}
	}
	_, cancelA1 := subscribe(t, b, apptest.RepoA)
	_, cancelA2 := subscribe(t, b, apptest.RepoA)
	refused(apptest.RepoA)
	_, cancelB := subscribe(t, b, apptest.RepoB)
	defer cancelB()
	refused(apptest.RepoC)

	cancelA1()
	cancelA1()
	_, cancelC := subscribe(t, b, apptest.RepoC)
	defer cancelC()
	refused(apptest.RepoA)
	cancelA2()
	_, cancelA3 := subscribe(t, b, apptest.RepoA)
	defer cancelA3()
}

func TestBrokerRoutesByRepo(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	a, cancelA := subscribe(t, b, apptest.RepoA)
	defer cancelA()
	other, cancelB := subscribe(t, b, apptest.RepoB)
	defer cancelB()

	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "cards", Keys: []string{apptest.KeyA(1)}})
	if c := apptest.Recv(t, a); c.Repo != apptest.RepoA || c.Kind != "cards" || len(c.Keys) != 1 {
		t.Errorf("got %+v", c)
	}
	apptest.AssertEmpty(t, other)

	b.Publish(Change{Workspace: core.DefaultWorkspace, Kind: "repos"})
	if apptest.Recv(t, a).Kind != "repos" || apptest.Recv(t, other).Kind != "repos" {
		t.Error(`"repos" did not reach every subscriber`)
	}
}

func TestBrokerAllRepos(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	all, cancel := subscribe(t, b, AllRepos)
	defer cancel()

	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "cards", Keys: []string{apptest.KeyA(1)}})
	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoB, Kind: "rules"})
	b.Publish(Change{Workspace: core.DefaultWorkspace, Kind: "repos"})
	if c := apptest.Recv(t, all); c.Repo != apptest.RepoA || c.Kind != "cards" {
		t.Errorf("first = %+v, want cards of %s", c, apptest.RepoA)
	}
	if c := apptest.Recv(t, all); c.Repo != apptest.RepoB || c.Kind != "rules" {
		t.Errorf("second = %+v, want rules of %s", c, apptest.RepoB)
	}
	if c := apptest.Recv(t, all); c.Kind != "repos" {
		t.Errorf("third = %+v, want repos", c)
	}
	apptest.AssertEmpty(t, all)
}

func TestAllEventsStream(t *testing.T) {
	st := apptest.OpenStore(t)
	ctx := context.Background()
	for _, u := range []string{"https://example.invalid/t/a", "https://example.invalid/t/b"} {
		if _, err := st.CreateRepo(ctx, core.NewRepo{URL: u}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(newTestServer(zerolog.Nop(), st))
	t.Cleanup(srv.Close)
	s := openStream(t, srv.URL+"/api/v1/events")
	for _, repo := range []string{apptest.RepoA, apptest.RepoB} {
		resp, err := http.Post(srv.URL+"/api/v1/repos/"+repo+"/cards", "application/json",
			strings.NewReader(`{"type":"task","subject":"s"}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create in %s = %d", repo, resp.StatusCode)
		}
		if b := s.next(t); !strings.Contains(b, `"repo":"`+repo+`"`) || !strings.Contains(b, `"kind":"cards"`) {
			t.Errorf("change for %s = %q", repo, b)
		}
	}
}

func TestBrokerOverflowResync(t *testing.T) {
	var logs apptest.LogBuf
	b := NewBroker(zerolog.New(&logs))
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	for range subscriberBuffer * 2 {
		b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "cards"})
	}
	for i := range subscriberBuffer - 1 {
		if c := apptest.Recv(t, ch); c.Kind != "cards" {
			t.Fatalf("change %d = %+v, want cards", i, c)
		}
	}
	if c := apptest.Recv(t, ch); c.Kind != "resync" || c.Repo != apptest.RepoA {
		t.Fatalf("last = %+v, want one resync", c)
	}
	apptest.AssertEmpty(t, ch)
	if n := strings.Count(logs.String(), "resync sent"); n != 1 {
		t.Errorf("logged %d resyncs, want 1: %s", n, logs.String())
	}

	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "rules"})
	if c := apptest.Recv(t, ch); c.Kind != "rules" {
		t.Fatalf("after drain = %+v, want delivery to resume", c)
	}
}

func TestBrokerUnsubscribe(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	ch, cancel := subscribe(t, b, apptest.RepoA)
	cancel()
	cancel()
	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "cards"})
	if _, open := <-ch; open {
		t.Fatal("channel still open after unsubscribe")
	}
}

// fakeStore succeeds with cards of apptest.RepoA, or fails every call with err.
type fakeStore struct{ err error }

func (f fakeStore) card() (core.Card, error) {
	return core.Card{Key: apptest.KeyA(1), Repo: apptest.RepoA}, f.err
}

func (f fakeStore) ListRepos(context.Context) ([]core.Repo, error)   { return nil, f.err }
func (f fakeStore) PublicRepos(context.Context) ([]core.Repo, error) { return nil, f.err }
func (f fakeStore) PublicRepo(context.Context, string) (core.Repo, error) {
	return core.Repo{}, f.err
}
func (f fakeStore) ListWorkspaces(context.Context, int64) ([]core.Workspace, error) {
	return nil, f.err
}
func (f fakeStore) MultiWorkspace() bool                                      { return false }
func (f fakeStore) MemberOf(context.Context, int64, string) (int, error)      { return 0, f.err }
func (f fakeStore) ListMembers(context.Context, int64) ([]core.Member, error) { return nil, f.err }
func (f fakeStore) AddMember(context.Context, int64, string, core.Member) (core.Member, error) {
	return core.Member{}, f.err
}
func (f fakeStore) SetMemberRole(context.Context, int64, string, int64, string) (core.Member, error) {
	return core.Member{}, f.err
}
func (f fakeStore) RemoveMember(context.Context, int64, string, int64) error { return f.err }
func (f fakeStore) EnsureOwner(context.Context, int64, int64, string) error  { return f.err }
func (f fakeStore) CreateWorkspace(context.Context, core.NewWorkspace) (core.Workspace, error) {
	return core.Workspace{}, f.err
}
func (f fakeStore) DeleteWorkspace(context.Context, string, string, int64) error { return f.err }
func (f fakeStore) CheckGitHost(context.Context, string, string) error           { return f.err }
func (f fakeStore) WorkspaceID(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, f.err
}
func (f fakeStore) SetPlan(_ context.Context, p core.Plan) (core.Plan, error) { return p, f.err }
func (f fakeStore) AssignPlan(context.Context, string, string) (core.WorkspacePlan, error) {
	return core.WorkspacePlan{}, f.err
}
func (f fakeStore) WorkspacePlan(context.Context, int64) (core.WorkspacePlan, error) {
	return core.WorkspacePlan{}, f.err
}
func (f fakeStore) LinkInstallation(_ context.Context, _ int64, in core.Installation) (core.Installation, error) {
	return in, f.err
}
func (f fakeStore) WorkspaceInstallation(context.Context, int64) (core.Installation, error) {
	return core.Installation{}, f.err
}
func (f fakeStore) InstallationWorkspace(context.Context, int64) (int64, error) {
	return core.DefaultWorkspace, f.err
}
func (f fakeStore) WebhookDelivery(context.Context, string) (bool, error) { return true, f.err }
func (f fakeStore) WebhookDeliverySeen(context.Context, string) (bool, error) {
	return false, f.err
}
func (f fakeStore) SettleWorkspaces(context.Context) ([]core.WorkspacePlan, error) {
	return nil, f.err
}
func (f fakeStore) ExportWorkspace(context.Context, int64) (core.BoardFile, error) {
	return core.BoardFile{}, f.err
}
func (f fakeStore) ImportWorkspace(context.Context, int64, io.Reader, core.WorkspaceImport) (core.ImportPreview, error) {
	return core.ImportPreview{}, f.err
}
func (f fakeStore) ListAudit(context.Context, int64, int64, int) (core.AuditPage, error) {
	return core.AuditPage{}, f.err
}
func (f fakeStore) ListGrants(context.Context, int64) ([]core.Grant, error) { return nil, f.err }
func (f fakeStore) SetGrant(context.Context, int64, core.Grant) (core.Grant, error) {
	return core.Grant{}, f.err
}
func (f fakeStore) RemoveGrant(context.Context, int64, string, string, string) error { return f.err }
func (f fakeStore) RepoAccess(context.Context, int64, string, string, string) (string, error) {
	return core.AccessWrite, f.err
}
func (f fakeStore) RepoWorkspace(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, f.err
}
func (f fakeStore) ListCards(context.Context, core.CardFilter) ([]core.Card, error) {
	return nil, f.err
}
func (f fakeStore) Counts(context.Context, string) (map[string]int, error)      { return nil, f.err }
func (f fakeStore) Overview(context.Context) ([]core.RepoOverview, error)       { return nil, f.err }
func (f fakeStore) GetCard(context.Context, string) (core.Card, error)          { return f.card() }
func (f fakeStore) ResolveKey(_ context.Context, key, _ string) (string, error) { return key, f.err }
func (f fakeStore) Ancestors(context.Context, string) ([]core.Card, error) {
	return nil, f.err
}
func (f fakeStore) Tree(context.Context, string) (core.Node, error) { return core.Node{}, f.err }
func (f fakeStore) GetRules(context.Context, string) (core.Rules, error) {
	return core.Rules{}, f.err
}
func (f fakeStore) MergeDue(context.Context, string) ([]core.Card, []string, error) {
	return nil, nil, f.err
}
func (f fakeStore) SignIn(context.Context, core.GitHubAccount, time.Duration) (string, error) {
	return "", f.err
}
func (f fakeStore) Session(context.Context, string) (core.Session, error) {
	return core.Session{}, f.err
}
func (f fakeStore) CreateAgentToken(context.Context, int64, core.NewAgentToken) (core.AgentToken, string, error) {
	return core.AgentToken{}, "", f.err
}
func (f fakeStore) ListAgentTokens(context.Context, int64, int64) ([]core.AgentToken, error) {
	return nil, f.err
}
func (f fakeStore) RevokeAgentToken(context.Context, int64, int64, int64) error { return f.err }
func (f fakeStore) AgentTokenAuth(context.Context, string) (core.TokenAuth, error) {
	return core.TokenAuth{}, f.err
}
func (f fakeStore) SessionToken(context.Context, string) (string, error) { return "", f.err }
func (f fakeStore) AccountGrant(context.Context, string) (core.AccountGrant, error) {
	return core.AccountGrant{}, f.err
}
func (f fakeStore) SetAccountGrant(context.Context, string, string, core.AccountGrant) (bool, error) {
	return false, f.err
}
func (f fakeStore) OwnerLogin(context.Context, string) (string, int64, error) { return "", 0, f.err }
func (f fakeStore) SignOut(context.Context, string, bool) error               { return f.err }
func (f fakeStore) Ready(context.Context) error                               { return f.err }
func (f fakeStore) Close() error                                              { return f.err }

func (f fakeStore) CreateRepo(context.Context, core.NewRepo) (core.Repo, error) {
	return core.Repo{Hash: apptest.RepoA}, f.err
}
func (f fakeStore) CreateCard(context.Context, core.NewCard, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) UpdateCard(context.Context, string, core.CardPatch, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) ConvertCard(_ context.Context, _ string, in core.Convert, _ core.Actor) (core.Conversion, error) {
	c, err := f.card()
	return core.Conversion{Key: c.Key, Repo: c.Repo, DryRun: in.DryRun, Changes: []core.CardChange{{Key: c.Key}}}, err
}
func (f fakeStore) MoveCard(context.Context, string, core.Target, core.Actor) ([]core.Card, error) {
	c, err := f.card()
	return []core.Card{c}, err
}
func (f fakeStore) Comment(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) CloseCard(context.Context, string, string, core.Actor) (core.Closed, error) {
	c, err := f.card()
	return core.Closed{Card: c, StackedBlocked: []string{}}, err
}
func (f fakeStore) CloseLanded(context.Context, string, string, core.Actor) (core.Closed, error) {
	c, err := f.card()
	return core.Closed{Card: c, StackedBlocked: []string{}, StackedRestarted: []string{}}, err
}
func (f fakeStore) CloseMerged(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}
func (f fakeStore) Unblock(context.Context, string, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) QueueCard(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}
func (f fakeStore) UnqueueCard(context.Context, string, string, core.Actor) ([]core.Card, error) {
	return f.moved()
}

// moved returns two cards of apptest.RepoA, as an epic's queue fan-out does.
func (f fakeStore) moved() ([]core.Card, error) {
	return []core.Card{{Key: apptest.KeyA(2), Repo: apptest.RepoA}, {Key: apptest.KeyA(3), Repo: apptest.RepoA}}, f.err
}
func (f fakeStore) UpdateRepo(context.Context, string, core.RepoPatch) (core.Repo, error) {
	return core.Repo{Hash: apptest.RepoA}, f.err
}
func (f fakeStore) DeleteRepo(context.Context, string, core.Actor) error     { return f.err }
func (f fakeStore) RepoToken(context.Context, string) (string, error)        { return "", f.err }
func (f fakeStore) SetRepoRead(context.Context, string, core.RepoRead) error { return f.err }
func (f fakeStore) ListReadable(context.Context) ([]core.Repo, error)        { return nil, f.err }
func (f fakeStore) SetVerifyBase(context.Context, string, *string) error     { return f.err }
func (f fakeStore) SyncDefaults(context.Context, string, []byte, core.Actor) (core.Repo, core.Rules, error) {
	return core.Repo{Hash: apptest.RepoA}, core.Rules{}, f.err
}
func (f fakeStore) RulesSources(context.Context, string) (map[string]string, string, error) {
	return nil, "", f.err
}
func (f fakeStore) SyncRules(context.Context, string, []byte, string, core.Actor) (core.Repo, core.Rules, error) {
	return core.Repo{Hash: apptest.RepoA}, core.Rules{}, f.err
}
func (f fakeStore) CreateTree(context.Context, string, *string, core.NewTree, core.Actor) (core.Node, error) {
	c, err := f.card()
	return core.Node{Card: c}, err
}
func (f fakeStore) FileTrees(context.Context, string, *string, []core.NewTree, bool, core.Actor) ([]core.Node, error) {
	c, err := f.card()
	return []core.Node{{Card: c}}, err
}
func (f fakeStore) ImportIssues(context.Context, string, []core.NewIssue, core.Actor) (core.IssueImport, error) {
	c, err := f.card()
	return core.IssueImport{Imported: []core.Card{c}}, err
}
func (f fakeStore) PickCard(context.Context, string, *string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) ReleaseCard(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) RenewCard(context.Context, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) SetStatus(context.Context, string, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) FailVerify(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) RequestChanges(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) PassCard(context.Context, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) BlockCard(context.Context, string, string, string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) LinkCard(context.Context, string, *string, *string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) StackCard(context.Context, string, *string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) DependCard(context.Context, string, []string, core.Actor) (core.Card, error) {
	return f.card()
}
func (f fakeStore) MergeReport(context.Context, string, []string, []string, core.Actor) (core.MergeResult, error) {
	return core.MergeResult{Merged: []string{apptest.KeyA(1)}}, f.err
}

func (f fakeStore) IssueSyncDue(context.Context, int) ([]core.IssueSync, error) { return nil, f.err }
func (f fakeStore) IssueSynced(context.Context, string, int64) (bool, error)    { return true, f.err }
func (f fakeStore) IssueSyncFailed(context.Context, string, string, time.Time) error {
	return f.err
}

func (f fakeStore) CreateRunReport(context.Context, core.NewRunReport, core.Actor) (core.RunReport, error) {
	return core.RunReport{Repo: apptest.RepoA}, f.err
}
func (f fakeStore) ListRunReports(context.Context, string, int) ([]core.RunReport, error) {
	return nil, f.err
}

func (f fakeStore) MergeCheck(context.Context, string, core.MergeScan, core.Actor) (core.MergeResult, error) {
	return core.MergeResult{Merged: []string{apptest.KeyA(1)}}, f.err
}

// readOnly lists the Store methods that must not publish; every other method is a mutator.
var readOnly = map[string]bool{
	"ListRepos": true, "PublicRepos": true, "PublicRepo": true, "ListCards": true, "Counts": true, "Overview": true,
	"GetCard": true, "ResolveKey": true, "Ancestors": true, "Tree": true, "GetRules": true, "RulesSources": true, "MergeDue": true, "Close": true,
	"RepoToken": true, "ListReadable": true, "Ready": true, "IssueSyncDue": true, "ListRunReports": true,
	"SignIn": true, "AgentTokenAuth": true, "ListAgentTokens": true, "Session": true, "SessionToken": true, "AccountGrant": true, "SetAccountGrant": true, "OwnerLogin": true,
	"ListWorkspaces": true, "CheckGitHost": true, "WorkspaceID": true,
	"MultiWorkspace": true, "MemberOf": true, "ListMembers": true,
	"ListGrants": true, "RepoAccess": true, "RepoWorkspace": true, "ListAudit": true,
	"CreateWorkspace":       true, // tells only its owner's streams; see TestNotifyingWorkspaceChanges
	"EnsureOwner":           true, // the owner's own row: it changes no one's access
	"CreateAgentToken":      true, // a new token changes no one's open stream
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

// callStore calls method name of st with a background context, apptest.RepoA for
// every string argument and zero values otherwise.
func callStore(st store.Store, m reflect.Method) {
	args := make([]reflect.Value, m.Type.NumIn())
	for i := range args {
		in := m.Type.In(i)
		switch {
		case in == reflect.TypeFor[context.Context]():
			args[i] = reflect.ValueOf(context.Background())
		case in.Kind() == reflect.String:
			args[i] = reflect.ValueOf(apptest.RepoA)
		case in == reflect.TypeFor[int64]():
			args[i] = reflect.ValueOf(core.DefaultWorkspace)
		default:
			args[i] = reflect.Zero(in)
		}
	}
	reflect.ValueOf(st).MethodByName(m.Name).Call(args)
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
			b := NewBroker(zerolog.Nop())
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			other, cancelB := subscribe(t, b, apptest.RepoB)
			defer cancelB()

			callStore(Notifying(fakeStore{err: errors.New("boom")}, b), m)
			apptest.AssertEmpty(t, ch)

			callStore(Notifying(fakeStore{}, b), m)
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
			b := NewBroker(zerolog.Nop())
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			if _, err := fn(Notifying(fakeStore{}, b)); err != nil {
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
	fakeStore
	moved []core.Card
}

func (m moveStore) MoveCard(context.Context, string, core.Target, core.Actor) ([]core.Card, error) {
	return m.moved, nil
}

func (m moveStore) RepoWorkspace(context.Context, string) (int64, error) {
	return core.DefaultWorkspace, nil
}

func TestNotifyingSignOutForgetPublishesRepos(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()

	if err := Notifying(fakeStore{err: errors.New("boom")}, b).SignOut(context.Background(), "c", true); err == nil {
		t.Fatal("SignOut error swallowed")
	}
	apptest.AssertEmpty(t, ch)

	if err := Notifying(fakeStore{}, b).SignOut(context.Background(), "c", true); err != nil {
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
			b := NewBroker(zerolog.Nop())
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			if _, err := Notifying(moveStore{moved: moved}, b).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, localActor); err != nil {
				t.Fatal(err)
			}
			if c := apptest.Recv(t, ch); c.Repo != apptest.RepoA || len(c.Keys) != 1 || c.Keys[0] != apptest.KeyA(1) {
				t.Errorf("change = %+v, want cards [%s] for %s", c, apptest.KeyA(1), apptest.RepoA)
			}
		})
	}
}

// closeStore closes ka(1) and blocks ka(2) and ka(3), which were stacked on it.
type closeStore struct{ fakeStore }

func (closeStore) CloseCard(context.Context, string, string, core.Actor) (core.Closed, error) {
	return core.Closed{Card: core.Card{Key: apptest.KeyA(1), Repo: apptest.RepoA}, StackedBlocked: []string{apptest.KeyA(2), apptest.KeyA(3)}}, nil
}

func TestNotifyingCloseCardPublishesStackedBlocked(t *testing.T) {
	b := NewBroker(zerolog.Nop())
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	if _, err := Notifying(closeStore{}, b).CloseCard(context.Background(), apptest.KeyA(1), "x", localActor); err != nil {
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
			b := NewBroker(zerolog.New(&logs))
			ch, cancel := subscribe(t, b, apptest.RepoA)
			defer cancel()
			st := moveStore{fakeStore: fakeStore{err: errors.New("boom")}, moved: tc.moved}
			if _, err := Notifying(st, b).MoveCard(context.Background(), apptest.KeyA(1), core.Target{}, localActor); err != nil {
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
	b := NewBroker(zerolog.Nop())
	ch, cancel := subscribe(t, b, apptest.RepoA)
	defer cancel()
	if _, _, err := Notifying(fakeStore{}, b).SyncRules(context.Background(), apptest.RepoA, nil, core.SourceAgent, localActor); err != nil {
		t.Fatal(err)
	}
	if c := apptest.Recv(t, ch); c.Kind != "rules" || c.Repo != apptest.RepoA {
		t.Errorf("first = %+v, want rules for %s", c, apptest.RepoA)
	}
	if c := apptest.Recv(t, ch); c.Kind != "repos" {
		t.Errorf("second = %+v, want repos", c)
	}
}

func TestEventsUnknownRepo(t *testing.T) {
	assertError(t, newAPI(t).do(t, "GET", "/api/v1/repos/"+apptest.RepoA+"/events", ""), "not_found")
}

func TestEventsStreamCap(t *testing.T) {
	setCaps(t, 64, 64, 64, 1)
	var logs apptest.LogBuf
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newTestServer(zerolog.New(&logs).Level(zerolog.DebugLevel), st))
	t.Cleanup(srv.Close)
	url := srv.URL + "/api/v1/repos/" + apptest.RepoA + "/events"

	s := openEvents(t, srv.URL, apptest.RepoA)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable || body.Error.Code != "unavailable" || body.Error.Message != "too many live streams" {
		t.Fatalf("over the cap = %d %+v (%v), want 503 unavailable", resp.StatusCode, body, err)
	}

	s.resp.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot not freed after the stream closed: status %d", resp.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"event stream started", "event stream ended", `"reason":"client gone"`, `"duration"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log missing %q: %s", want, logs.String())
		}
	}
}

type sseStream struct {
	resp   *http.Response
	blocks chan string
}

func openEvents(t *testing.T, url, repo string) *sseStream {
	t.Helper()
	return openStream(t, url+"/api/v1/repos/"+repo+"/events")
}

func openStream(t *testing.T, url string) *sseStream {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return openStreamOf(t, req)
}

func openStreamOf(t *testing.T, req *http.Request) *sseStream {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for k, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	s := &sseStream{resp: resp, blocks: make(chan string)}
	go func() {
		defer close(s.blocks)
		r := bufio.NewReader(resp.Body)
		var block strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\n" {
				s.blocks <- strings.TrimSuffix(block.String(), "\n")
				block.Reset()
				continue
			}
			block.WriteString(line)
		}
	}()
	if got := s.next(t); got != "retry: 3000" {
		t.Fatalf("first block = %q", got)
	}
	if got := s.next(t); got != "event: ready\ndata: {}" {
		t.Fatalf("second block = %q", got)
	}
	return s
}

func (s *sseStream) next(t *testing.T) string {
	t.Helper()
	select {
	case b, ok := <-s.blocks:
		if !ok {
			t.Fatal("stream ended")
		}
		return b
	case <-time.After(5 * time.Second):
		t.Fatal("no event within 5s")
	}
	return ""
}

func (s *sseStream) change(t *testing.T) Change {
	t.Helper()
	b := s.next(t)
	data, ok := strings.CutPrefix(b, "event: change\ndata: ")
	if !ok {
		t.Fatalf("block = %q, want a change", b)
	}
	var c Change
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatalf("decode %q: %v", data, err)
	}
	return c
}

func TestEventsRESTAndMCP(t *testing.T) {
	srv := mcpServer(t)
	post := func(path, body string) {
		t.Helper()
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("POST %s = %d", path, resp.StatusCode)
		}
	}
	post("/api/v1/repos", `{"url":"https://example.invalid/t/a"}`)
	post("/api/v1/repos", `{"url":"https://example.invalid/t/b"}`)
	s := openEvents(t, srv.URL, apptest.RepoA)

	post("/api/v1/repos/"+apptest.RepoB+"/cards", `{"type":"task","subject":"b"}`)
	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"a"}`)
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || len(c.Keys) != 1 || c.Keys[0] != apptest.KeyA(1) {
		t.Errorf("REST change = %+v, want cards %s only", c, apptest.KeyA(1))
	}

	sess := mcpSession(t, srv.URL)
	file := func(repo string) {
		t.Helper()
		call[core.Card](t, sess, "card_file", map[string]any{"agent": "bot", "repo": repo, "type": "task", "subject": "m"})
	}
	file(apptest.RepoB)
	file(apptest.RepoA)
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || c.Keys[0] != apptest.KeyA(2) {
		t.Errorf("MCP change = %+v, want cards %s only", c, apptest.KeyA(2))
	}

	post("/api/v1/repos/"+apptest.RepoA+"/cards", `{"type":"task","subject":"c"}`)
	if c := s.change(t); c.Keys[0] != apptest.KeyA(3) {
		t.Errorf("change = %+v, want %s", c, apptest.KeyA(3))
	}

	call[core.Node](t, sess, "card_file_tree", map[string]any{"agent": "bot", "repo": apptest.RepoA, "root": map[string]any{
		"type": "story", "subject": "story",
		"children": []any{
			map[string]any{"type": "task", "subject": "child", "ac": []string{"done"}},
			map[string]any{"type": "bug", "subject": "child 2", "ac": []string{"done"}},
		},
	}})
	if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Contains(c.Keys, apptest.KeyA(4)) || !slices.Contains(c.Keys, apptest.KeyA(5)) {
		t.Errorf("MCP tree change = %+v, want cards %s and %s", c, apptest.KeyA(4), apptest.KeyA(5))
	}

	perCard := func(via string) {
		t.Helper()
		for _, want := range []string{apptest.KeyA(5), apptest.KeyA(6)} {
			if c := s.change(t); c.Repo != apptest.RepoA || c.Kind != "cards" || !slices.Equal(c.Keys, []string{want}) {
				t.Errorf("%s change = %+v, want cards %s", via, c, want)
			}
		}
	}
	post("/api/v1/cards/"+apptest.KeyA(4)+"/queue", `{}`)
	perCard("REST queue")
	post("/api/v1/cards/"+apptest.KeyA(4)+"/unqueue", `{"text":"later"}`)
	perCard("REST unqueue")
	call[cardsOut](t, sess, "card_queue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP queue")
	call[cardsOut](t, sess, "card_unqueue", map[string]any{"agent": "bot", "key": apptest.KeyA(4)})
	perCard("MCP unqueue")
}

// runServer starts Run on a loopback port with one repo and returns its URL and stop function.
func runServer(t *testing.T) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	st := apptest.OpenStore(t)
	if _, err := st.CreateRepo(context.Background(), core.NewRepo{URL: "https://example.invalid/t/a"}); err != nil {
		t.Fatal(err)
	}
	addrs := make(addrWriter, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- Run(ctx, "127.0.0.1:0", newTestServer(zerolog.Nop(), st), zerolog.New(addrs)) }()
	select {
	case addr := <-addrs:
		return "http://" + addr, cancel, done
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not start listening")
	}
	return "", nil, nil
}

func TestEventsHeartbeatOutlivesReadTimeout(t *testing.T) {
	oldHB, oldRT := heartbeat, readTimeout
	heartbeat, readTimeout = 10*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { heartbeat, readTimeout = oldHB, oldRT })

	url, cancel, done := runServer(t)
	s := openEvents(t, url, apptest.RepoA)
	for i := range 20 {
		if b := s.next(t); b != ": ping" {
			t.Fatalf("block %d = %q, want ping", i, b)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEventsEndOnShutdown(t *testing.T) {
	url, cancel, done := runServer(t)
	s := openEvents(t, url, apptest.RepoA)

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v, want nil (graceful shutdown)", err)
		}
		if d := time.Since(start); d >= shutdownTimeout {
			t.Fatalf("shutdown took %v, want < %v", d, shutdownTimeout)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Fatal("Run did not return with an open event stream")
	}
	select {
	case _, ok := <-s.blocks:
		if ok {
			t.Fatal("got a block after shutdown, want end of stream")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream still open after shutdown")
	}
}

// TestSignedOutSessionStreamEnds: signing out ends that session's open event stream at the next
// recheck, while it stays open as long as the session lives.
func TestSignedOutSessionStreamEnds(t *testing.T) {
	old := heartbeat
	heartbeat = 20 * time.Millisecond
	t.Cleanup(func() { heartbeat = old })
	e := newSvcEnv(t)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = e.wrapped(t, srv.Listener.Addr().String())
	srv.Start()
	t.Cleanup(srv.Close)

	s := streamAs(t, srv, "/api/v1/events", e.owner)
	for range 3 {
		if got := s.next(t); got != ": ping" {
			t.Fatalf("signed-in stream = %q, want a ping", got)
		}
	}
	if err := e.st.SignOut(context.Background(), e.owner.Value, false); err != nil {
		t.Fatal(err)
	}
	s.ends(t)
}
