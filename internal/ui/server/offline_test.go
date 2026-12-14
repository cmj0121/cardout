package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/gitsrc"
	"github.com/cmj0121/cardout/internal/ui/auth"
)

// TestOfflineReadsNothing: the reader of a server given none answers every read as unsupported.
func TestOfflineReadsNothing(t *testing.T) {
	ctx, src := context.Background(), gitsrc.Source{}
	var rd gitsrc.Reader = offline{}
	reads := map[string]func() error{
		"Probe":    func() error { _, err := rd.Probe(ctx, src); return err },
		"Head":     func() error { _, err := rd.Head(ctx, src, "main"); return err },
		"ReadFile": func() error { _, err := rd.ReadFile(ctx, src, "main", ".cardout.yaml"); return err },
		"Range":    func() error { _, err := rd.Range(ctx, src, "main", "", ""); return err },
		"Commits": func() error {
			_, _, err := rd.Commits(ctx, src, "main", "", time.Time{}, gitsrc.Cursor{})
			return err
		},
	}
	for name, read := range reads {
		var re *gitsrc.ReadError
		if err := read(); !errors.As(err, &re) || re.Reason != gitsrc.ReasonUnsupported {
			t.Errorf("%s = %v, want an unsupported read", name, err)
		}
	}
}

// TestCheckService: service mode is refused without the public URL its guard allows.
func TestCheckService(t *testing.T) {
	var local, bare, full options
	WithService(auth.ServiceConfig{Token: "t"})(&bare)
	WithService(auth.ServiceConfig{Token: "t"})(&full)
	WithPublicURL("https://cards.example.com")(&full)
	if err := checkService(local); err != nil {
		t.Errorf("local mode = %v, want nil", err)
	}
	if err := checkService(bare); err == nil {
		t.Error("service mode without a public URL = nil, want an error")
	}
	if err := checkService(full); err != nil {
		t.Errorf("service mode with a public URL = %v, want nil", err)
	}
}
