package store

import (
	"context"
	"slices"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestWorkspaceScope(t *testing.T) {
	ctx := context.Background()
	if id, ok := WorkspaceOf(ctx); ok || id != 0 {
		t.Fatalf("WorkspaceOf(unscoped) = %d, %v", id, ok)
	}
	scoped := InWorkspace(ctx, 7)
	if id, ok := WorkspaceOf(scoped); !ok || id != 7 {
		t.Fatalf("WorkspaceOf = %d, %v, want 7", id, ok)
	}
	// the innermost scope wins, and dropping it leaves the outer context as it was
	if id, _ := WorkspaceOf(InWorkspace(scoped, 9)); id != 9 {
		t.Errorf("nested scope = %d, want 9", id)
	}
	if id, ok := WorkspaceOf(Unscoped(scoped)); ok || id != 0 {
		t.Errorf("WorkspaceOf(Unscoped) = %d, %v", id, ok)
	}
	if id, ok := WorkspaceOf(scoped); !ok || id != 7 {
		t.Errorf("the scoped context changed: %d, %v", id, ok)
	}
}

func TestGrantees(t *testing.T) {
	ctx := context.Background()
	if g, ok := GranteeOf(ctx); ok || g != (core.Grantee{}) || Grantees(ctx) != nil {
		t.Fatalf("an unlimited context has grantee %+v", g)
	}
	member := AsGrantee(ctx, core.GrantMember, "1")
	token := AsGrantee(member, core.GrantToken, "2")
	other := AsGrantee(member, core.GrantToken, "3")
	want := []core.Grantee{{Kind: core.GrantMember, Subject: "1"}, {Kind: core.GrantToken, Subject: "2"}}
	if got := Grantees(token); !slices.Equal(got, want) {
		t.Errorf("Grantees = %+v, want %+v", got, want)
	}
	if g, ok := GranteeOf(token); !ok || g != want[0] {
		t.Errorf("GranteeOf = %+v, %v, want the first", g, ok)
	}
	// each context keeps its own list: adding to one must not show in a sibling or the parent
	if got := Grantees(other); len(got) != 2 || got[1].Subject != "3" {
		t.Errorf("sibling grantees = %+v", got)
	}
	if got := Grantees(member); len(got) != 1 {
		t.Errorf("parent grantees = %+v", got)
	}
}

func TestAuditActor(t *testing.T) {
	ctx := context.Background()
	if got := AuditActor(ctx); got != SystemActor {
		t.Errorf("AuditActor(plain) = %+v, want the system actor", got)
	}
	if got := AuditActor(ByTokenOf(ctx, "alice")); got.Kind != SystemActor.Kind || got.Member != "alice" {
		t.Errorf("AuditActor(token) = %+v, want the system actor of member alice", got)
	}
	in := core.Actor{Kind: "agent", Name: "claude", Token: "secret"}
	got := AuditActor(ByTokenOf(AuditAs(ctx, in), "alice"))
	if got != (core.Actor{Kind: "agent", Name: "claude", Member: "alice"}) {
		t.Errorf("AuditActor = %+v, want the actor without its token, with the member", got)
	}
	in.Member = "bob"
	if got := AuditActor(ByTokenOf(AuditAs(ctx, in), "alice")); got.Member != "bob" {
		t.Errorf("member = %q, want the actor's own to win", got.Member)
	}
	if TokenMember(ctx) != "" || TokenMember(ByTokenOf(ctx, "alice")) != "alice" {
		t.Error("TokenMember does not follow ByTokenOf")
	}
}

func TestAllowReadOnly(t *testing.T) {
	ctx := context.Background()
	if ReadOnlyAllowed(ctx) {
		t.Error("a plain context allows read-only writes")
	}
	if !ReadOnlyAllowed(InWorkspace(AllowReadOnly(ctx), 1)) {
		t.Error("AllowReadOnly is lost in a derived context")
	}
}
