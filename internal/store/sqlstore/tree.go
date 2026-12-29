// Filing whole trees of cards in one transaction.

package sqlstore

import (
	"context"
	"database/sql"

	"github.com/cmj0121/cardout/internal/core"
)

func (s *SQL) CreateTree(ctx context.Context, repo string, parent *string, root core.NewTree, by core.Actor) (core.Node, error) {
	nodes, err := s.fileTrees(ctx, repo, parent, []core.NewTree{root}, false, by)
	if err != nil {
		return core.Node{}, err
	}
	return nodes[0], nil
}

func (s *SQL) FileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error) {
	if len(roots) == 0 {
		return nil, core.Errorf(core.Invalid, "roots must hold at least one card tree")
	}
	if queue && !by.Person() {
		return nil, core.Errorf(core.Forbidden, "only a person can queue the cards filed")
	}
	return s.fileTrees(ctx, repo, parent, roots, queue, by)
}

// fileTrees files every root beneath parent in one transaction, in order, and with queue moves
// each filed task, bug and empty goal to queued.
func (s *SQL) fileTrees(ctx context.Context, repo string, parent *string, roots []core.NewTree, queue bool, by core.Actor) ([]core.Node, error) {
	size := 0
	for _, root := range roots {
		if err := core.CheckTree(root); err != nil {
			return nil, err
		}
		size += core.TreeSize(root)
	}
	if size > core.MaxTreeNodes {
		return nil, core.Errorf(core.Invalid, "trees have more than %d cards", core.MaxTreeNodes)
	}
	refs, err := core.TreeRefs(roots)
	if err != nil {
		return nil, err
	}
	var nodes []core.Node
	err = s.write(ctx, repo, func(tx *sql.Tx) error {
		filed := map[string]string{}
		if err := s.approved(ctx, tx, repo); err != nil {
			return err
		}
		for _, root := range roots {
			if err := core.ValidateTree(root); err != nil {
				return err
			}
		}
		if err := s.cardQuota(ctx, tx, repo, size); err != nil {
			return err
		}
		for _, root := range roots {
			if err := s.checkNewParent(ctx, tx, repo, root.Type, parent); err != nil {
				return err
			}
		}
		wantIssue, err := s.filesIssues(ctx, tx, repo)
		if err != nil {
			return err
		}
		rank, err := s.endRank(ctx, tx, repo, false)
		if err != nil {
			return err
		}
		var toQueue []string
		var insert func(t core.NewTree, parent *string) (string, error)
		insert = func(t core.NewTree, parent *string) (string, error) {
			deps, err := core.ResolveRefs(t.DependsOn, refs, filed)
			if err != nil {
				return "", err
			}
			if deps, err = s.checkDeps(ctx, tx, core.Card{Repo: repo, Type: t.Type}, deps); err != nil {
				return "", err
			}
			key, err := s.insertRow(ctx, tx, core.NewCard{Repo: repo, Type: t.Type, Subject: t.Subject, Summary: t.Summary, AC: t.AC, Parent: parent, Agent: t.Agent, Model: t.Model, Steps: t.Steps, DependsOn: deps, Routine: t.Routine, WantIssue: wantIssue}, rank, by)
			if err != nil {
				return "", err
			}
			rank += rankGap
			if t.Ref != "" {
				filed[t.Ref] = key
			}
			if len(t.Children) == 0 {
				toQueue = append(toQueue, key)
			}
			for _, child := range t.Children {
				if _, err := insert(child, &key); err != nil {
					return "", err
				}
			}
			return key, nil
		}
		var keys []string
		for _, root := range roots {
			key, err := insert(root, parent)
			if err != nil {
				return err
			}
			if err := s.reopenGoals(ctx, tx, parent, key, by); err != nil {
				return err
			}
			keys = append(keys, key)
		}
		if queue {
			for _, key := range toQueue {
				c, err := s.mustFind(ctx, tx, key)
				if err != nil {
					return err
				}
				if _, err := s.setStatus(ctx, tx, c, "queued", "queue", "Queued", by, dropPick); err != nil {
					return err
				}
			}
		}
		nodes = make([]core.Node, 0, len(keys))
		for _, key := range keys {
			node, err := s.tree(ctx, tx, key)
			if err != nil {
				return err
			}
			nodes = append(nodes, node)
		}
		return nil
	})
	return nodes, err
}
