// Seeding an empty database with the demo board.

package sqlstore

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cmj0121/cardout/internal/core"
)

//go:embed demo.json
var demoJSON []byte

// demoLease is how long a seeded pick stays held after seeding.
const demoLease = 24 * time.Hour

type demoData struct {
	Repos []struct {
		Hash, Name, URL string // URL is unreachable (example.invalid) so no demo read hits the network
		Cards           []demoCard
	}
}

type demoCard struct {
	ID               int
	Type, Status     string
	Subject, Summary string
	AC               []string
	Parent           *int
	Pick             *struct{ At, Agent string }
	Branch, PR       *string
	BlockCause       *string
	Activity         []core.Event
}

// SeedDemo fills an empty database with the demo repositories and cards in one
// transaction; it returns false and does nothing when any repo exists.
func (s *SQL) SeedDemo(ctx context.Context) (bool, error) {
	return s.seed(ctx, demoJSON)
}

func (s *SQL) seed(ctx context.Context, data []byte) (bool, error) {
	var demo demoData
	if err := json.Unmarshal(data, &demo); err != nil {
		return false, fmt.Errorf("demo data: %w", err)
	}
	// lease_at + handle time (no rules are seeded, so the default) = seed time + demoLease
	leaseAt := s.now().UTC().Add(demoLease - time.Duration(core.DefaultRules().HandleTime)*time.Minute).Format(core.TimeLayout)
	seeded := false
	err := s.write(ctx, reposLock, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, s.q("SELECT EXISTS (SELECT 1 FROM repos)")).Scan(&exists); err != nil || exists {
			return err
		}
		for _, r := range demo.Repos {
			next := 1
			for _, c := range r.Cards {
				next = max(next, c.ID+1)
			}
			if _, err := tx.ExecContext(ctx, s.q("INSERT INTO repos (hash, name, next_id, url) VALUES (?, ?, ?, ?)"), r.Hash, r.Name, next, r.URL); err != nil {
				return err
			}
			for rank, c := range r.Cards {
				if err := s.seedCard(ctx, tx, r.Hash, rank, c, leaseAt); err != nil {
					return err
				}
			}
		}
		seeded = true
		return nil
	})
	return seeded, err
}

func (s *SQL) seedCard(ctx context.Context, tx *sql.Tx, repo string, rank int, c demoCard, leaseAt string) error {
	key := core.CardKey(repo, c.ID)
	if len(c.Activity) == 0 {
		return fmt.Errorf("demo card %s has no activity", key)
	}
	ac, err := json.Marshal(c.AC)
	if err != nil {
		return err
	}
	var parent, pickAt, pickAgent, lease *string
	if c.Parent != nil {
		parent = new(core.CardKey(repo, *c.Parent))
	}
	if c.Pick != nil {
		pickAt, pickAgent, lease = &c.Pick.At, &c.Pick.Agent, &leaseAt
	}
	cause, err := core.CheckBlockCause(key, c.Status, c.BlockCause)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		s.q("INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank, pick_at, pick_agent, branch, pr, created_at, updated_at, lease_at, block_cause) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"),
		key, repo, c.ID, c.Type, c.Status, c.Subject, c.Summary, string(ac), parent, rank, pickAt, pickAgent, c.Branch, c.PR,
		c.Activity[0].At, c.Activity[len(c.Activity)-1].At, lease, cause)
	if err != nil {
		return err
	}
	for _, e := range c.Activity {
		if err := s.logEvent(ctx, tx, key, e.At, e.Actor, e.Kind, e.Text, e.From, e.To); err != nil {
			return err
		}
	}
	return nil
}
