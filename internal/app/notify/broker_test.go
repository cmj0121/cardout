package notify

import (
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/core"
)

func subscribe(t *testing.T, b *Broker, repo string) (<-chan Change, func()) {
	t.Helper()
	ch, cancel, ok := b.Subscribe(Subscriber{Workspace: core.DefaultWorkspace, Repo: repo})
	if !ok {
		t.Fatalf("subscribe %s refused", repo)
	}
	return ch, cancel
}

func TestBrokerStreamCaps(t *testing.T) {
	b := NewBroker(zerolog.Nop(), Caps{Total: 100, Workspace: 3, Member: 100, Repo: 2})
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
	b := NewBroker(zerolog.Nop(), DefaultCaps)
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
	b := NewBroker(zerolog.Nop(), DefaultCaps)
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

func TestBrokerOverflowResync(t *testing.T) {
	var logs apptest.LogBuf
	b := NewBroker(zerolog.New(&logs), DefaultCaps)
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
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	ch, cancel := subscribe(t, b, apptest.RepoA)
	cancel()
	cancel()
	b.Publish(Change{Workspace: core.DefaultWorkspace, Repo: apptest.RepoA, Kind: "cards"})
	if _, open := <-ch; open {
		t.Fatal("channel still open after unsubscribe")
	}
}

func TestBrokerKeepsWorkspacesApart(t *testing.T) {
	b := NewBroker(zerolog.Nop(), DefaultCaps)
	sub := func(s Subscriber) <-chan Change {
		t.Helper()
		ch, cancel, ok := b.Subscribe(s)
		if !ok {
			t.Fatalf("subscribe %+v refused", s)
		}
		t.Cleanup(cancel)
		return ch
	}
	one := sub(Subscriber{Workspace: 1, Member: "u:1"})
	two := sub(Subscriber{Workspace: 2, Member: "u:2"})
	twoRepo := sub(Subscriber{Workspace: 2, Member: "u:3", Repo: apptest.RepoB})

	for _, c := range []Change{{Repo: apptest.RepoB, Kind: "cards"}, {Kind: "repos", About: apptest.RepoB}, {Kind: "members"}} {
		c.Workspace = 2
		b.Publish(c)
		if got := apptest.Recv(t, two); got.Kind != c.Kind {
			t.Errorf("workspace 2 got %+v, want %s", got, c.Kind)
		}
		if got := apptest.Recv(t, twoRepo); got.Kind != c.Kind {
			t.Errorf("workspace 2's repo stream got %+v, want %s", got, c.Kind)
		}
		apptest.AssertEmpty(t, one)
	}
	b.Publish(Change{Repo: apptest.RepoB, Kind: "cards"})
	apptest.AssertEmpty(t, two)
	b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace})
	apptest.Recv(t, one)
	apptest.Recv(t, two)
	apptest.Recv(t, twoRepo)
	b.Publish(Change{Kind: "repos", Workspace: EveryWorkspace, Member: "u:2"})
	apptest.Recv(t, two)
	apptest.AssertEmpty(t, one)
	apptest.AssertEmpty(t, twoRepo)
}

// TestBrokerCapsPerWorkspaceAndMember: a workspace or member at its cap leaves the others theirs.
func TestBrokerCapsPerWorkspaceAndMember(t *testing.T) {
	b := NewBroker(zerolog.Nop(), Caps{Total: 100, Workspace: 2, Member: 100, Repo: 100})
	for range 2 {
		if _, _, ok := b.Subscribe(Subscriber{Workspace: 1}); !ok {
			t.Fatal("refused under the workspace cap")
		}
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Repo: apptest.RepoB}); ok {
		t.Fatal("a full workspace took another stream")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 2}); !ok {
		t.Fatal("another workspace was refused")
	}

	b = NewBroker(zerolog.Nop(), Caps{Total: 100, Workspace: 100, Member: 1, Repo: 100})
	_, cancel, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1"})
	if !ok {
		t.Fatal("refused under the member cap")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1", Repo: apptest.RepoB}); ok {
		t.Fatal("a member over their cap took another stream")
	}
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:2"}); !ok {
		t.Fatal("another member was refused")
	}
	cancel()
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 1, Member: "u:1"}); !ok {
		t.Fatal("a freed slot was refused")
	}

	b = NewBroker(zerolog.Nop(), Caps{Total: 1, Workspace: 100, Member: 100, Repo: 100})
	b.Subscribe(Subscriber{Workspace: 1})
	if _, _, ok := b.Subscribe(Subscriber{Workspace: 2}); ok {
		t.Fatal("over the server's cap")
	}
}

func TestMemberKey(t *testing.T) {
	for _, tc := range []struct {
		id    int64
		login string
		want  string
	}{{7, "x", "u:7"}, {0, "x", "l:x"}, {0, "", ""}} {
		if got := MemberKey(tc.id, tc.login); got != tc.want {
			t.Errorf("MemberKey(%d, %q) = %q, want %q", tc.id, tc.login, got, tc.want)
		}
	}
}
