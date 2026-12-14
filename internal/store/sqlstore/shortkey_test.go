package sqlstore

import (
	"context"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestResolveKey(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ name, key, repo, want string }{
		{"full key unchanged", kb(1), "", kb(1)},
		{"full key ignores repo", ka(3), repoB, ka(3)},
		{"short key with repo", "CO-1", repoB, kb(1)},
		{"short key unique id", "CO-2", "", ka(2)},
		{"short key with no card", "CO-9", "", "CO-9"},
		{"not a key", "CO-0", "", "CO-0"},
		{"short key beyond the id range", "CO-99999999999", "", "CO-99999999999"},
		{"lowercase is not a key", "co-2", "", "co-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ResolveKey(ctx, tc.key, tc.repo)
			if err != nil || got != tc.want {
				t.Fatalf("ResolveKey(%q, %q) = %q, %v; want %q", tc.key, tc.repo, got, err, tc.want)
			}
		})
	}

	_, err := s.ResolveKey(ctx, "CO-1", "")
	if core.CodeOf(err) != core.Invalid || !strings.Contains(err.Error(), ka(1)+", "+kb(1)) {
		t.Fatalf("ambiguous CO-1: %v; want invalid naming %s and %s", err, ka(1), kb(1))
	}

	if _, err := s.GetCard(ctx, "CO-9"); core.CodeOf(err) != core.NotFound {
		t.Fatalf("GetCard(CO-9) = %v, want not_found", err)
	}
}

func TestCardShortKey(t *testing.T) {
	s := fixture(t)
	c, err := s.GetCard(context.Background(), kb(1))
	if err != nil || c.ShortKey != "CO-1" {
		t.Fatalf("GetCard(%s).ShortKey = %q, %v; want CO-1", kb(1), c.ShortKey, err)
	}
	cards, err := s.ListCards(context.Background(), core.CardFilter{Repo: repoA})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if want := "CO-" + strings.TrimPrefix(c.Key, "CO-"+repoA+"-"); c.ShortKey != want {
			t.Errorf("%s shortKey = %q, want %q", c.Key, c.ShortKey, want)
		}
	}
}
