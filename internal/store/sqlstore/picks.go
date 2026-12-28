// Picking a card: the lease, the pick token and the checks that a caller holds it.

package sqlstore

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"io"
	"slices"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

// actorWritable loads a card for a write by: an agent must hold it (and comes back with the
// holder's name), anyone else goes through writable.
func (s *SQL) actorWritable(ctx context.Context, tx *sql.Tx, key string, by core.Actor) (core.Card, core.Actor, error) {
	if by.Kind == "agent" {
		return s.held(ctx, tx, key, by)
	}
	c, err := s.writable(ctx, tx, key)
	return c, by, err
}

// leaseRenew is the extra assignment that renews an agent holder's lease with its write.
func leaseRenew(by core.Actor) string {
	if by.Kind == "agent" {
		return ", lease_at = updated_at"
	}
	return ""
}

// writable loads a card for a write and clears an expired pick.
func (s *SQL) writable(ctx context.Context, tx *sql.Tx, key string) (core.Card, error) {
	c, err := s.mustFind(ctx, tx, key)
	if err != nil || c.Pick != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, s.q("UPDATE cards SET "+clearPick+" WHERE key = ? AND pick_at IS NOT NULL"), key)
	return c, err
}

// held loads a card for a write by its holder: Forbidden unless by holds a live pick on it
// and presents its pick token.
func (s *SQL) held(ctx context.Context, tx *sql.Tx, key string, by core.Actor) (core.Card, core.Actor, error) {
	token := by.Token
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, by, err
	}
	c, err := s.writable(ctx, tx, key)
	if err != nil {
		return c, by, err
	}
	ok := c.Pick != nil && c.Pick.Agent == by.Name
	if ok {
		if ok, err = s.tokenMatches(ctx, tx, key, token); err != nil {
			return c, by, err
		}
	}
	if !ok {
		return c, by, core.Errorf(core.Forbidden, "%s does not hold %s", by.Name, key)
	}
	return c, by, nil
}

// pickTokenBytes is the size of a pick token before encoding: 256 random bits.
const pickTokenBytes = 32

// newPickToken returns a fresh pick token and the hash stored for it.
func (s *SQL) newPickToken() (token, hash string, err error) {
	b := make([]byte, pickTokenBytes)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashPickToken(token), nil
}

func hashPickToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// tokenMatches reports whether token is the one issued at key's current pick. A pick
// without a stored hash (made before tokens existed) matches no token.
func (s *SQL) tokenMatches(ctx context.Context, tx *sql.Tx, key, token string) (bool, error) {
	var stored sql.NullString
	if err := tx.QueryRowContext(ctx, s.q("SELECT pick_token_hash FROM cards WHERE key = ?"), key).Scan(&stored); err != nil {
		return false, err
	}
	if !stored.Valid || token == "" {
		return false, nil
	}
	return subtle.ConstantTimeCompare([]byte(stored.String), []byte(hashPickToken(token))) == 1, nil
}

// renew restarts the holder's lease at the card's last update.
func (s *SQL) renew(ctx context.Context, tx *sql.Tx, key string) error {
	_, err := tx.ExecContext(ctx, s.q("UPDATE cards SET lease_at = updated_at WHERE key = ?"), key)
	return err
}

func (s *SQL) PickCard(ctx context.Context, key string, model *string, by core.Actor) (core.Card, error) {
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, err
	}
	model, err = core.CheckCardModel(model)
	if err != nil {
		return core.Card{}, err
	}
	reported := ""
	if model != nil {
		reported = *model
	}
	var card core.Card
	err = s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if err := s.approved(ctx, tx, c.Repo); err != nil {
			return err
		}
		empty, err := s.isEmptyGoal(ctx, tx, c)
		if err != nil {
			return err
		}
		if empty && c.Status != "initial" && c.Status != "queued" && c.Status != "planning" {
			return core.Errorf(core.Forbidden, "an empty epic or story can be picked only to plan it, while it is queued or planning")
		}
		if core.IsGoal(c) && !empty && c.Status != "verifying" {
			return core.Errorf(core.Forbidden, "an epic or story can be picked only to verify its goal, while it is verifying")
		}
		if c.Status == "initial" {
			return core.Errorf(core.Forbidden, "cannot pick an initial card: queue it first")
		}
		if !slices.Contains(core.Pickable, c.Status) {
			return core.Errorf(core.Forbidden, "cannot pick a %s card", c.Status)
		}
		if c.Pick != nil {
			return core.Errorf(core.Conflict, "%s is held by %s", key, c.Pick.Agent)
		}
		inStep := ""
		if c.Step != nil && (c.Step.Source == core.PairFromStep || c.Step.Source == core.PairFromRules) {
			inStep = " in its " + c.Step.Name + " step"
		}
		agent, wanted := c.PickPair()
		if !core.AgentMatches(agent, by.Name) {
			return core.Errorf(core.Forbidden, "%s is for %s agents%s", key, *agent, inStep)
		}
		if !core.ModelMatches(wanted, reported) {
			return core.Errorf(core.Forbidden, "%s is for model %s%s", key, *wanted, inStep)
		}
		if len(c.WaitingOn) > 0 {
			return core.Errorf(core.Forbidden, "%s waits on %s", key, strings.Join(c.WaitingOn, ", "))
		}
		r, err := s.rules(ctx, tx, c.Repo)
		if err != nil {
			return err
		}
		if (c.Status == "queued" || core.IsGoal(c)) && r.OnMissingAC && len(c.AC) == 0 {
			_, err = s.setStatusCause(ctx, tx, c, "blocked", core.BlockMissingAC, "block", "missing acceptance criteria", by, dropPick)
			if err != nil {
				return err
			}
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		text := "Picked"
		if model != nil {
			text = "Picked (model " + *model + ")"
		}
		if err := s.touch(ctx, tx, key, by, "pick", text, "", ""); err != nil {
			return err
		}
		token, hash, err := s.newPickToken()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			s.q("UPDATE cards SET pick_at = updated_at, lease_at = updated_at, pick_agent = ?, pick_model = ?, pick_token_hash = ? WHERE key = ?"), by.Name, model, hash, key); err != nil {
			return err
		}
		if card, err = s.fullCard(ctx, tx, key); err != nil {
			return err
		}
		card.PickToken = token
		return nil
	})
	return card, err
}
