// Filing a card, editing it and commenting on it.

package sqlstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) CreateCard(ctx context.Context, in core.NewCard, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, in.Repo, func(tx *sql.Tx) error {
		key, err := s.insertCard(ctx, tx, in, by)
		if err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// insertCard validates and inserts one card, returning its key.
func (s *SQL) insertCard(ctx context.Context, tx *sql.Tx, in core.NewCard, by core.Actor) (string, error) {
	if err := s.approved(ctx, tx, in.Repo); err != nil {
		return "", err
	}
	if err := core.ValidateFields(in.Type, in.Subject, in.Summary, in.AC); err != nil {
		return "", err
	}
	if err := core.CheckRoutine(in.Type, in.Routine); err != nil {
		return "", err
	}
	if err := s.cardQuota(ctx, tx, in.Repo, 1); err != nil {
		return "", err
	}
	if _, _, err := core.CheckAssign(in.Agent, in.Model); err != nil {
		return "", err
	}
	if _, err := core.CheckSteps(in.Steps, "steps"); err != nil {
		return "", err
	}
	place := in.Place
	if place == "" {
		place = "bottom"
	}
	if place != "top" && place != "bottom" {
		return "", core.Errorf(core.Invalid, "bad place %s", place)
	}
	if err := s.checkNewParent(ctx, tx, in.Repo, in.Type, in.Parent); err != nil {
		return "", err
	}
	deps, err := s.checkDeps(ctx, tx, core.Card{Repo: in.Repo, Type: in.Type}, in.DependsOn)
	if err != nil {
		return "", err
	}
	in.DependsOn = deps
	if in.WantIssue, err = s.filesIssues(ctx, tx, in.Repo); err != nil {
		return "", err
	}
	rank, err := s.endRank(ctx, tx, in.Repo, place == "top")
	if err != nil {
		return "", err
	}
	key, err := s.insertRow(ctx, tx, in, rank, by)
	if err != nil {
		return "", err
	}
	return key, s.reopenGoals(ctx, tx, in.Parent, key, by)
}

// checkNewParent rejects filing a card of repo and type typ under parent when parent is
// unknown, in another repository, closed or of a type the hierarchy does not allow it beneath.
func (s *SQL) checkNewParent(ctx context.Context, tx *sql.Tx, repo, typ string, parent *string) error {
	if parent == nil {
		return nil
	}
	p, err := s.mustFind(ctx, tx, *parent)
	if err != nil {
		return err
	}
	if p.Repo != repo {
		return core.Errorf(core.CrossRepo, "parent must be in the same repository")
	}
	if err := core.CheckParentOpen(p); err != nil {
		return err
	}
	return core.CheckPlacement(typ, &p.Type)
}

// insertRow inserts in's row at rank and its created event, then one each for its steps and dependencies; the repo, fields and parent are
// already checked.
func (s *SQL) insertRow(ctx context.Context, tx *sql.Tx, in core.NewCard, rank int64, by core.Actor) (string, error) {
	subject := strings.TrimSpace(in.Subject)
	acJSON, err := json.Marshal(core.TrimAC(in.AC))
	if err != nil {
		return "", err
	}
	var nextID int
	if err := tx.QueryRowContext(ctx, s.q("UPDATE repos SET next_id = next_id + 1 WHERE hash = ? RETURNING next_id - 1"), in.Repo).Scan(&nextID); err != nil {
		return "", err
	}
	agent, model, err := core.CheckAssign(in.Agent, in.Model)
	if err != nil {
		return "", err
	}
	checked, err := core.CheckSteps(in.Steps, "steps")
	if err != nil {
		return "", err
	}
	steps, err := stepsJSON(checked)
	if err != nil {
		return "", err
	}
	at := s.stamp()
	key := core.CardKey(in.Repo, nextID)
	var issueNumber *int
	var issueURL *string
	text := "Created " + in.Type
	if in.Routine {
		text = "Created routine " + in.Type
	}
	if in.Issue != nil {
		issueNumber, issueURL = &in.Issue.Number, &in.Issue.URL
		text += fmt.Sprintf(" from GitHub issue #%d", in.Issue.Number)
	}
	var nonce *string
	if in.WantIssue {
		b := make([]byte, 16)
		_, _ = rand.Read(b) // crypto/rand.Read never returns an error
		nonce = new(hex.EncodeToString(b))
	}
	deps, err := depsJSON(in.DependsOn)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx,
		s.q("INSERT INTO cards (key, repo, id, type, status, subject, summary, ac, parent, rank, created_at, updated_at, agent, model, issue_number, issue_url, issue_nonce, depends_on, routine, steps) "+
			"VALUES (?, ?, ?, ?, 'initial', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"),
		key, in.Repo, nextID, in.Type, subject, strings.TrimSpace(in.Summary), string(acJSON), in.Parent, rank, at, at, agent, model, issueNumber, issueURL, nonce, deps, in.Routine, steps)
	if err != nil {
		return "", err
	}
	if err := s.logEvent(ctx, tx, key, at, by, "created", text, "", ""); err != nil {
		return "", err
	}
	if checked != nil {
		if err := s.logEvent(ctx, tx, key, at, by, "edit", linkText("Steps", new(checked.Text())), "", ""); err != nil {
			return "", err
		}
	}
	if len(in.DependsOn) > 0 {
		return key, s.logEvent(ctx, tx, key, at, by, "link", dependsText(in.DependsOn), "", "")
	}
	return key, nil
}

func (s *SQL) UpdateCard(ctx context.Context, key string, p core.CardPatch, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status == "merged" || c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot edit a %s card", c.Status)
		}
		var changed []string
		next := c
		if p.Subject != nil {
			subject, err := core.RequireText(*p.Subject, "subject", core.MaxSubject)
			if err != nil {
				return err
			}
			if subject != c.Subject {
				next.Subject = subject
				changed = append(changed, "Changed subject")
			}
		}
		if p.Summary != nil {
			if err := core.CheckLength(*p.Summary, "summary", core.MaxSummary); err != nil {
				return err
			}
			if summary := strings.TrimSpace(*p.Summary); summary != c.Summary {
				next.Summary = summary
				changed = append(changed, "Changed summary")
			}
		}
		if p.AC != nil {
			if err := core.CheckAC(*p.AC); err != nil {
				return err
			}
			if ac := core.TrimAC(*p.AC); !slices.Equal(ac, c.AC) {
				next.AC = ac
				changed = append(changed, "Changed ac")
			}
		}
		if p.Type != nil {
			if !slices.Contains(core.Types, *p.Type) {
				return core.Errorf(core.Invalid, "bad type %s", *p.Type)
			}
			if *p.Type != c.Type {
				next.Type = *p.Type
				changed = append(changed, "Changed type")
			}
		}
		if p.SetParent {
			if p.Parent != nil {
				if err := s.checkParent(ctx, tx, c, *p.Parent); err != nil {
					return err
				}
			}
			if !core.EqualPtr(p.Parent, c.Parent) {
				next.Parent = p.Parent
				changed = append(changed, "Changed parent")
			}
		}
		if p.SetBranch {
			branch, err := core.CheckLink(p.Branch, core.CheckBranch)
			if err != nil {
				return err
			}
			if !core.EqualPtr(branch, c.Branch) {
				next.Branch = branch
				changed = append(changed, linkText("Branch", branch))
			}
		}
		if p.SetPR {
			pr, err := core.CheckLink(p.PR, core.CheckPR)
			if err != nil {
				return err
			}
			if !core.EqualPtr(pr, c.PR) {
				next.PR = pr
				changed = append(changed, linkText("Pull request", pr))
			}
		}
		if p.SetAgent {
			agent, err := core.CheckCardAgent(p.Agent)
			if err != nil {
				return err
			}
			if !core.EqualPtr(agent, c.Agent) {
				next.Agent = agent
				changed = append(changed, linkText("Agent", agent))
			}
		}
		if p.SetModel {
			model, err := core.CheckCardModel(p.Model)
			if err != nil {
				return err
			}
			if !core.EqualPtr(model, c.Model) {
				next.Model = model
				changed = append(changed, linkText("Model", model))
			}
		}
		if p.SetSteps {
			steps, err := core.CheckSteps(p.Steps, "steps")
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(steps, c.Steps) {
				next.Steps = steps
				var text *string
				if steps != nil {
					text = new(steps.Text())
				}
				changed = append(changed, linkText("Steps", text))
			}
		}
		if p.DependsOn != nil {
			deps, err := s.checkDeps(ctx, tx, next, *p.DependsOn)
			if err != nil {
				return err
			}
			if !slices.Equal(deps, c.DependsOn) {
				next.DependsOn = deps
				changed = append(changed, dependsText(deps))
			}
		}
		var linked string
		if p.SetStackedOn {
			var b *string
			if p.StackedOn != nil && strings.TrimSpace(*p.StackedOn) != "" {
				if c.Type != "task" && c.Type != "bug" {
					return core.Errorf(core.Invalid, "only a task or bug can be stacked")
				}
				k := strings.ToUpper(strings.TrimSpace(*p.StackedOn))
				if err := s.checkStack(ctx, tx, c, k); err != nil {
					return err
				}
				b = &k
			}
			if !core.EqualPtr(b, c.StackedOn) {
				next.StackedOn = b
				linked = "Stack cleared"
				if b != nil {
					linked = "Stacked on " + *b
				}
			}
		}
		if p.Routine != nil && *p.Routine != c.Routine {
			next.Routine = *p.Routine
			changed = append(changed, routineText(next.Routine))
			if next.Routine {
				if err := s.noDependents(ctx, tx, core.Card{Key: c.Key, Repo: c.Repo}, "it cannot be a routine task"); err != nil {
					return err
				}
				stacked, err := s.keys(ctx, tx, "stacked_on = ? AND status NOT IN ('merged', 'closed')", c.Key)
				if err != nil {
					return err
				}
				if len(stacked) > 0 {
					return core.Errorf(core.Invalid, "%s is stacked on this card, so it cannot be a routine task", strings.Join(stacked, ", "))
				}
			}
		}
		if err := core.CheckRoutine(next.Type, next.Routine); err != nil {
			return err
		}
		if next.Type != c.Type || !core.EqualPtr(next.Parent, c.Parent) {
			if err := s.checkHierarchy(ctx, tx, next, next.Type != c.Type); err != nil {
				return err
			}
		}
		if next.Type != c.Type && next.Type != "task" && next.Type != "bug" {
			if err := s.noDependents(ctx, tx, next, "it must stay a task or bug"); err != nil {
				return err
			}
		}
		if len(changed) == 0 && linked == "" {
			card, err = s.fullCard(ctx, tx, key)
			return err
		}
		acJSON, err := json.Marshal(next.AC)
		if err != nil {
			return err
		}
		deps, err := depsJSON(next.DependsOn)
		if err != nil {
			return err
		}
		steps, err := stepsJSON(next.Steps)
		if err != nil {
			return err
		}
		at := s.stamp()
		_, err = tx.ExecContext(ctx,
			s.q("UPDATE cards SET subject = ?, summary = ?, ac = ?, type = ?, parent = ?, branch = ?, pr = ?, agent = ?, model = ?, steps = ?, depends_on = ?, routine = ?, stacked_on = ?, updated_at = ? WHERE key = ?"),
			next.Subject, next.Summary, string(acJSON), next.Type, next.Parent, next.Branch, next.PR, next.Agent, next.Model, steps, deps, next.Routine, next.StackedOn, at, key)
		if err != nil {
			return err
		}
		for _, text := range changed {
			if err := s.logEvent(ctx, tx, key, at, by, "edit", text, "", ""); err != nil {
				return err
			}
		}
		if linked != "" {
			if err := s.logEvent(ctx, tx, key, at, by, "link", linked, "", ""); err != nil {
				return err
			}
		}
		if !core.EqualPtr(next.Parent, c.Parent) {
			if err := s.reopenGoals(ctx, tx, next.Parent, key, by); err != nil {
				return err
			}
			if c.Parent != nil {
				text := fmt.Sprintf("%s, its last card, was moved away: it is an empty goal again", key)
				if err := s.emptied(ctx, tx, *c.Parent, text, by); err != nil {
					return err
				}
			}
		}
		if next.Type != c.Type && core.IsGoal(next) {
			if err := s.emptied(ctx, tx, key, "Now an empty goal: its status starts over from initial", by); err != nil {
				return err
			}
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// checkParent rejects a parent in another repo or one that would close a cycle.
func (s *SQL) checkParent(ctx context.Context, q querier, c core.Card, parent string) error {
	if parent == c.Key {
		return core.Errorf(core.Invalid, "a card cannot be its own parent")
	}
	p, err := s.mustFind(ctx, q, parent)
	if err != nil {
		return err
	}
	if p.Repo != c.Repo {
		return core.Errorf(core.CrossRepo, "parent must be in the same repository")
	}
	if err := core.CheckParentOpen(p); err != nil {
		return err
	}
	for p.Parent != nil {
		if *p.Parent == c.Key {
			return core.Errorf(core.Invalid, "parent %s would create a cycle", parent)
		}
		if p, err = s.mustFind(ctx, q, *p.Parent); err != nil {
			return err
		}
	}
	return nil
}

// linkText describes setting or clearing a card field such as a branch, pull request, agent, model or steps.
func linkText(what string, v *string) string {
	if v == nil {
		return what + " cleared"
	}
	return what + " set to " + *v
}

// stepsJSON is the stored form of a card's checked steps: NULL when it sets none.
func stepsJSON(steps *core.Steps) (*string, error) {
	if steps == nil {
		return nil, nil
	}
	b, err := json.Marshal(steps)
	if err != nil {
		return nil, err
	}
	return new(string(b)), nil
}

func (s *SQL) Comment(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	var card core.Card
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		var err error
		if _, by, err = s.actorWritable(ctx, tx, key, by); err != nil {
			return err
		}
		body, err := core.RequireText(text, "comment", core.MaxEventText)
		if err != nil {
			return err
		}
		if err := s.touch(ctx, tx, key, by, "comment", body, "", ""); err != nil {
			return err
		}
		if by.Kind == "agent" {
			if err := s.renew(ctx, tx, key); err != nil {
				return err
			}
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

func (s *SQL) PreviewEdit(ctx context.Context, key string, p core.TextPatch) (core.CardEdit, error) {
	var edit core.CardEdit
	err := s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.editable(ctx, tx, key)
		if err != nil {
			return err
		}
		if edit, err = core.TextOf(c).Edit(p); err != nil {
			return err
		}
		return errDryRun
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	return edit, err
}

func (s *SQL) EditCard(ctx context.Context, key string, e core.CardEdit, by core.Actor) (core.Card, error) {
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, err
	}
	var card core.Card
	err = s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.editable(ctx, tx, key)
		if err != nil {
			return err
		}
		if !core.TextOf(c).Equal(e.Before) {
			return core.Errorf(core.Conflict, "%s changed since the edit was shown to the user: read it again and ask again", key)
		}
		edit, err := e.Before.Edit(e.Patch())
		if err != nil {
			return err
		}
		acJSON, err := json.Marshal(core.TrimAC(edit.After.AC))
		if err != nil {
			return err
		}
		at := s.stamp()
		if _, err := tx.ExecContext(ctx, s.q("UPDATE cards SET subject = ?, summary = ?, ac = ?, updated_at = ? WHERE key = ?"),
			edit.After.Subject, edit.After.Summary, string(acJSON), at, key); err != nil {
			return err
		}
		for _, text := range edit.Events() {
			if err := s.logEvent(ctx, tx, key, at, by, "edit", text, "", ""); err != nil {
				return err
			}
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}

// editable loads a card whose text an agent may edit; Forbidden when its status, its pick or a
// card beneath it rules that out.
func (s *SQL) editable(ctx context.Context, tx *sql.Tx, key string) (core.Card, error) {
	c, err := s.writable(ctx, tx, key)
	if err != nil {
		return c, err
	}
	var beneath []core.Card
	if core.IsGoal(c) {
		if beneath, err = s.descendants(ctx, tx, c); err != nil {
			return c, err
		}
	}
	return c, core.CheckEditable(c, beneath)
}

func (s *SQL) Reply(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
	by, err := core.AgentActor(by)
	if err != nil {
		return core.Card{}, err
	}
	body, err := core.RequireText(text, "comment", core.MaxEventText)
	if err != nil {
		return core.Card{}, err
	}
	var card core.Card
	err = s.write(ctx, cardLock(key), func(tx *sql.Tx) error {
		c, err := s.writable(ctx, tx, key)
		if err != nil {
			return err
		}
		if c.Status == "closed" {
			return core.Errorf(core.Forbidden, "cannot reply to a closed card")
		}
		if c.Pick != nil && c.Pick.Agent == by.Name {
			return core.Errorf(core.Forbidden, "%s holds %s: comment with its pick_token", by.Name, key)
		}
		if err := s.touch(ctx, tx, key, by, "reply", body, "", ""); err != nil {
			return err
		}
		card, err = s.fullCard(ctx, tx, key)
		return err
	})
	return card, err
}
