package httpapi

import (
	"fmt"
	"testing"
	"time"
)

func pendingAt(t *testing.T, now time.Time) {
	old := installNow
	installNow = func() time.Time { return now }
	t.Cleanup(func() { installNow = old })
}

// TestPendingInstallCap: the installs kept are capped across people, and an expired one goes
// when the next is added.
func TestPendingInstallCap(t *testing.T) {
	in := &installer{pending: map[string]pendingInstall{}}
	for i := range installCap + 5 {
		in.addPending(pendingInstall{state: fmt.Sprint(i), user: int64(i + 1), at: int64(1000 + i)})
	}
	if len(in.pending) != installCap {
		t.Fatalf("pending = %d, want %d", len(in.pending), installCap)
	}
	if _, ok := in.pending[digest("0")]; ok {
		t.Fatal("oldest install kept")
	}
	if _, ok := in.pending[digest(fmt.Sprint(installCap+4))]; !ok {
		t.Fatal("newest install dropped")
	}
	in.addPending(pendingInstall{state: "late", user: 1, at: 1000 + int64(installTTL.Seconds()) + 3600})
	if len(in.pending) != 1 {
		t.Fatalf("expired installs kept: %d", len(in.pending))
	}
}

// TestPendingInstallPerUser: a person holds at most installsPerUser installs; past it their own
// oldest goes, and another person's install outlives 1000 of theirs.
func TestPendingInstallPerUser(t *testing.T) {
	in := &installer{pending: map[string]pendingInstall{}}
	pendingAt(t, time.Unix(1000, 0))
	in.addPending(pendingInstall{state: "victim", user: 7, at: 1000})
	for i := range 1000 {
		in.addPending(pendingInstall{state: fmt.Sprint(i), user: 9, at: 1000 + int64(i/100)})
	}
	if len(in.pending) != installsPerUser+1 {
		t.Fatalf("pending = %d, want %d", len(in.pending), installsPerUser+1)
	}
	if _, ok := in.pending[digest("0")]; ok {
		t.Fatal("the flooding person's oldest install kept")
	}
	if _, ok := in.pending[digest("999")]; !ok {
		t.Fatal("newest install dropped")
	}
	if p, ok := in.find("victim", true); !ok || p.user != 7 {
		t.Fatal("another person's install was evicted")
	}
}

// TestPendingInstallCapDropsFromTheLargestHolder: at the cap, the person holding the most
// installs loses their oldest, not a person holding one.
func TestPendingInstallCapDropsFromTheLargestHolder(t *testing.T) {
	in := &installer{pending: map[string]pendingInstall{}}
	for i := range installCap - installsPerUser {
		in.addPending(pendingInstall{state: fmt.Sprint("single", i), user: int64(100 + i), at: 1000})
	}
	for i := range installsPerUser {
		in.addPending(pendingInstall{state: fmt.Sprint("many", i), user: 9, at: int64(1001 + i)})
	}
	in.addPending(pendingInstall{state: "new", user: 8, at: 1100})
	if len(in.pending) != installCap {
		t.Fatalf("pending = %d, want %d", len(in.pending), installCap)
	}
	if _, ok := in.pending[digest("many0")]; ok {
		t.Fatal("the largest holder's oldest install kept")
	}
	for i := range installCap - installsPerUser {
		if _, ok := in.pending[digest(fmt.Sprint("single", i))]; !ok {
			t.Fatalf("the only install of user %d dropped", 100+i)
		}
	}
	for _, kept := range []string{"many1", "new"} {
		if _, ok := in.pending[digest(kept)]; !ok {
			t.Fatalf("install %s dropped", kept)
		}
	}
}
