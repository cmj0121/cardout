// The card tools anyone calls: listing, reading, filing and converting cards.

package mcpapi

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
)

type cardListIn struct {
	Repo   string   `json:"repo,omitempty" jsonschema:"repository hash; the same as repos with one hash"`
	Repos  []string `json:"repos,omitempty" jsonschema:"repository hashes (at most 100), with repo if set; with neither, every repository you can access"`
	Status []string `json:"status,omitempty" jsonschema:"keep only these statuses"`
	Type   []string `json:"type,omitempty" jsonschema:"keep only these card types"`
	Parent string   `json:"parent,omitempty" jsonschema:"keep only direct children of this card key"`
	Q      string   `json:"q,omitempty" jsonschema:"Case-insensitive text to find in the subject or summary"`
}

// listedCard is a card without its activity log.
type listedCard struct {
	core.Card
	Activity []core.Event `json:"activity,omitempty"`
}

type cardListOut struct {
	Cards []listedCard `json:"cards"`
}

type keyIn struct {
	Key  string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
}

type cardFileIn struct {
	Agent     string   `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Repo      string   `json:"repo" jsonschema:"repository hash"`
	Type      string   `json:"type" jsonschema:"epic, story, task or bug"`
	Subject   string   `json:"subject" jsonschema:"one-line title"`
	Summary   string   `json:"summary,omitempty" jsonschema:"longer description"`
	AC        []string `json:"ac,omitempty" jsonschema:"acceptance criteria, one per item"`
	Parent    string   `json:"parent,omitempty" jsonschema:"parent card key"`
	ForAgent  string   `json:"for_agent,omitempty" jsonschema:"agent name prefix that may pick the card (e.g. claude, codex); empty = any agent"`
	Model     string   `json:"model,omitempty" jsonschema:"model the sub-agent working the card should use (e.g. opus, sonnet or a full model ID); empty = no preference"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of existing tasks or bugs this task or bug waits on: it is not dispatched until each has passed or merged"`
	Routine   bool     `json:"routine,omitempty" jsonschema:"true: a routine task that starts over from initial each time a round of it ends; a task only, and no card may depend on or stack on it"`
}

// cardConvertIn asks card_convert for a card's new type, as POST /cards/:key/convert does.
type cardConvertIn struct {
	Agent  string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key    string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo   string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	Type   string `json:"type" jsonschema:"the card's new type: epic, story, task or bug"`
	Mode   string `json:"mode,omitempty" jsonschema:"how the cards beneath it are reshaped when the type changes level: demote or detach going down; wrap, promote or detach going up; empty when it has none beneath it or for task <-> bug"`
	DryRun bool   `json:"dry_run,omitempty" jsonschema:"true: report the changes the conversion would make and write none"`
}

// TreeIn is a card tree to file, as card_file_tree takes it; the board's API takes the same shape.
type TreeIn struct {
	Type      string   `json:"type" jsonschema:"epic, story, task or bug"`
	Subject   string   `json:"subject" jsonschema:"one-line title"`
	Summary   string   `json:"summary,omitempty" jsonschema:"longer description"`
	AC        []string `json:"ac,omitempty" jsonschema:"acceptance criteria, one per item"`
	ForAgent  string   `json:"for_agent,omitempty" jsonschema:"agent name prefix that may pick the card (e.g. claude, codex); empty = any agent"`
	Model     string   `json:"model,omitempty" jsonschema:"model the sub-agent working the card should use (e.g. opus, sonnet or a full model ID); empty = no preference"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of existing tasks or bugs, or the ref of a card filed earlier in this same call, this task or bug waits on: it is not dispatched until each has passed or merged"`
	Routine   bool     `json:"routine,omitempty" jsonschema:"true: a routine task that starts over from initial each time a round of it ends; a task only, and no card may depend on or stack on it"`
	Ref       string   `json:"ref,omitempty" jsonschema:"batch-local label other cards of this same call name in depends_on; not stored"`
	Children  []TreeIn `json:"children,omitempty" jsonschema:"child cards, filed in order"`
}

// Store is t as the store files it.
func (t TreeIn) Store() core.NewTree {
	n := core.NewTree{Type: t.Type, Subject: t.Subject, Summary: t.Summary, AC: t.AC, Agent: core.NonEmpty(t.ForAgent), Model: core.NonEmpty(t.Model), DependsOn: t.DependsOn, Routine: t.Routine, Ref: t.Ref}
	for _, c := range t.Children {
		n.Children = append(n.Children, c.Store())
	}
	return n
}

type cardFileTreeIn struct {
	Agent  string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Repo   string `json:"repo" jsonschema:"repository hash"`
	Parent string `json:"parent,omitempty" jsonschema:"card key the root is filed under"`
	Root   TreeIn `json:"root" jsonschema:"the card tree to file"`
}

// cardTools registers the tools that read cards and file new ones.
func (m *mcpTools) cardTools(s *mcp.Server) {
	st := m.st

	addTool(s, m, "card_list", "List the cards of one or more repositories, each repository's in rank order; filter by status, type, parent or text.",
		func(ctx context.Context, in cardListIn) (cardListOut, error) {
			repos, access, err := m.repos(ctx, in.Repo, in.Repos)
			if err != nil {
				return cardListOut{}, err
			}
			out := cardListOut{Cards: []listedCard{}}
			for _, repo := range repos {
				cards, err := st.ListCards(ctx, core.CardFilter{Repo: repo, Status: in.Status, Type: in.Type, Query: in.Q})
				if err != nil {
					return cardListOut{}, err
				}
				if !access[repo] {
					return cardListOut{}, repoNotFound(repo)
				}
				for _, c := range cards {
					if in.Parent != "" && (c.Parent == nil || *c.Parent != in.Parent) {
						continue
					}
					out.Cards = append(out.Cards, listedCard{Card: c})
				}
			}
			return out, nil
		})
	addTool(s, m, "card_get", "Read one card with its activity log.",
		func(ctx context.Context, in keyIn) (core.Card, error) {
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			return st.GetCard(ctx, key)
		})
	nodeSchema := recursiveSchema[core.Node, core.Node]("node")
	addSchemaTool(s, m, &mcp.Tool{Name: "card_tree", Description: "Read a card and all of its descendants.", OutputSchema: nodeSchema},
		func(ctx context.Context, in keyIn) (core.Node, error) {
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Node{}, err
			}
			return st.Tree(ctx, key)
		})

	addTool(s, m, "card_file", "File one new card at the bottom of the repository's backlog.",
		func(ctx context.Context, in cardFileIn) (core.Card, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return core.Card{}, err
			}
			return st.CreateCard(ctx, core.NewCard{
				Repo: in.Repo, Type: in.Type, Subject: in.Subject, Summary: in.Summary,
				AC: in.AC, Parent: core.NonEmpty(in.Parent), Agent: core.NonEmpty(in.ForAgent), Model: core.NonEmpty(in.Model), DependsOn: in.DependsOn, Routine: in.Routine, Place: "bottom",
			}, by)
		})
	addSchemaTool(s, m, &mcp.Tool{
		Name:         "card_file_tree",
		Description:  "File a whole card tree (e.g. an epic with stories and tasks) in one step.",
		InputSchema:  recursiveSchema[cardFileTreeIn, TreeIn]("tree"),
		OutputSchema: nodeSchema,
	},
		func(ctx context.Context, in cardFileTreeIn) (core.Node, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return core.Node{}, err
			}
			return st.CreateTree(ctx, in.Repo, core.NonEmpty(in.Parent), in.Root.Store(), by)
		})

	addTool(s, m, "card_convert", "Change a card's type and reshape the cards beneath it as mode says, in one step; returns every card it changes. Not a holder tool: no card in the subtree may be picked, processing, verifying or merged. Use dry_run first to preview, and convert only when a person asked to.",
		func(ctx context.Context, in cardConvertIn) (core.Conversion, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return core.Conversion{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Conversion{}, err
			}
			return st.ConvertCard(ctx, key, core.Convert{Type: in.Type, Mode: in.Mode, DryRun: in.DryRun}, by)
		})
}
