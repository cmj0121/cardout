package repocreds

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/gitsrc"
)

func TestClientIDPrefixes(t *testing.T) {
	for _, c := range []struct{ a, b, wantA, wantB string }{
		{"Iv23liABCDEFGH", "Ov23liXYZ12345", "Iv23liAB…", "Ov23liXY…"},
		{"Iv23liABCDEFGH", "Iv23liABCDxxxx", "Iv23liABCDE…", "Iv23liABCDx…"},
		{"Iv1.short", "abc", "Iv1.shor…", "abc"},
	} {
		if a, b := ClientIDPrefixes(c.a, c.b); a != c.wantA || b != c.wantB {
			t.Errorf("ClientIDPrefixes(%q, %q) = %q, %q", c.a, c.b, a, b)
		}
	}
}

func TestCheckAppClientID(t *testing.T) {
	ctx := context.Background()
	if err := CheckAppClientID(ctx, &apptest.App{}, apptest.ClientID); err != nil {
		t.Fatalf("match = %v", err)
	}
	var mm *ClientIDMismatch
	err := CheckAppClientID(ctx, &apptest.App{AppClientID: "Iv23liAPPCLIENT"}, "Ov23liOAUTHAPP")
	if !errors.As(err, &mm) || mm.App != "Iv23liAPPCLIENT" || mm.SignIn != "Ov23liOAUTHAPP" ||
		!strings.Contains(err.Error(), "Iv23liAP…") || !strings.Contains(err.Error(), "Ov23liOA…") {
		t.Fatalf("mismatch = %v", err)
	}
	down := &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}
	if err := CheckAppClientID(ctx, &apptest.App{ClientErr: down}, apptest.ClientID); !errors.Is(err, down) || errors.As(err, &mm) {
		t.Fatalf("unreachable = %v", err)
	}
}

// TestClientCheckAsksAgain: an unanswered check asks GitHub again once clientRecheck passed, and
// a settled one never asks again.
func TestClientCheckAsksAgain(t *testing.T) {
	ctx := context.Background()
	app := &apptest.App{ClientErr: &gitsrc.ReadError{Reason: gitsrc.ReasonNetwork}}
	logs := &apptest.LogBuf{}
	k := NewClientCheck(app, apptest.ClientID, false, zerolog.New(logs), nil)
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	k.now = func() time.Time { return now }

	if state, _ := k.Result(ctx); state != StateUnknown || app.ClientAsks != 1 {
		t.Fatalf("down = %s after %d asks", state, app.ClientAsks)
	}
	if state, _ := k.Result(ctx); state != StateUnknown || app.ClientAsks != 1 {
		t.Fatalf("too soon = %s after %d asks", state, app.ClientAsks)
	}
	app.ClientErr = nil
	now = now.Add(clientRecheck)
	if state, _ := k.Result(ctx); state != StateMatch || app.ClientAsks != 2 {
		t.Fatalf("back = %s after %d asks", state, app.ClientAsks)
	}
	now = now.Add(time.Hour)
	if state, _ := k.Result(ctx); state != StateMatch || app.ClientAsks != 2 {
		t.Fatalf("settled = %s after %d asks", state, app.ClientAsks)
	}
	if !strings.Contains(logs.String(), "GitHub sign-in uses the GitHub App's client ID") {
		t.Fatalf("logs = %s", logs)
	}

	verified := &apptest.App{}
	if state, _ := NewClientCheck(verified, apptest.ClientID, true, zerolog.Nop(), nil).Result(ctx); state != StateMatch || verified.ClientAsks != 0 {
		t.Fatalf("verified = %s after %d asks", state, verified.ClientAsks)
	}
}
