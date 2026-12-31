// The card tools anyone calls: listing, reading, filing, editing and converting cards.

package mcpapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

type cardListIn struct {
	Repo   string   `json:"repo,omitempty" jsonschema:"repository hash; the same as repos with one hash"`
	Repos  []string `json:"repos,omitempty" jsonschema:"repository hashes (at most 100), with repo if set; with neither, every repository you can access"`
	Status []string `json:"status,omitempty" jsonschema:"keep only these statuses"`
	Type   []string `json:"type,omitempty" jsonschema:"keep only these card types"`
	Parent string   `json:"parent,omitempty" jsonschema:"keep only direct children of this card key"`
	Q      string   `json:"q,omitempty" jsonschema:"Case-insensitive text to find in the subject or summary"`
	Limit  int      `json:"limit,omitempty" jsonschema:"most cards to return, 1..1000; 0 or unset = 500"`
	Cursor string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous call, to read the next page; send the same repo, repos and filters with it"`
}

// listedCard is a card without its activity log.
type listedCard struct {
	core.Card
	Activity []core.Event `json:"activity,omitempty"`
}

type cardListOut struct {
	Cards []listedCard `json:"cards"`
	// NextCursor continues the list after Cards: "" (absent) when there is no more.
	NextCursor string `json:"next_cursor,omitempty" jsonschema:"set when more cards may follow: call card_list again with it as cursor"`
}

// listCursorV1 starts a version 1 card_list cursor: then the repository hash it stopped in, a
// dot, and the store's cursor within that repository ("" from its first card).
const listCursorV1 = "1"

// encodeListCursor is a card_list cursor continuing repo after the store cursor at.
func encodeListCursor(repo, at string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(listCursorV1 + repo + "." + at))
}

// decodeListCursor reads a cursor encodeListCursor wrote; anything else is Invalid. The store
// cursor is checked by the store.
func decodeListCursor(s string) (repo, at string, err error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	text := string(b)
	if err != nil || len(s) > 256 || !strings.HasPrefix(text, listCursorV1) {
		return "", "", reqctx.Invalid("bad cursor")
	}
	repo, at, ok := strings.Cut(strings.TrimPrefix(text, listCursorV1), ".")
	if !ok || !core.ValidHash(repo) {
		return "", "", reqctx.Invalid("bad cursor")
	}
	return repo, at, nil
}

type keyIn struct {
	Key  string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
}

// StepIn is who works one step of a card and the skills it must run, as core.StepSetting.
type StepIn struct {
	Agent  *string   `json:"agent,omitempty" jsonschema:"agent name prefix that may pick the card in this step"`
	Model  *string   `json:"model,omitempty" jsonschema:"model an agent must run on to pick the card in this step"`
	Skills *[]string `json:"skills,omitempty" jsonschema:"skills to run before the card leaves this step, at most 20; an empty list = none; left out = the repository's"`
}

// StepsIn are a card's own steps, as core.Steps; the board's API takes the same shape.
type StepsIn struct {
	Plan    *StepIn `json:"plan,omitempty" jsonschema:"while the card is queued or planning; a step that sets an agent or a model replaces for_agent and model both"`
	Process *StepIn `json:"process,omitempty" jsonschema:"while the card is processing"`
	Verify  *StepIn `json:"verify,omitempty" jsonschema:"while the card is verifying and has not passed"`
}

// UnmarshalJSON refuses unknown keys: the board's API has no schema to do it.
func (s *StepIn) UnmarshalJSON(b []byte) error { return reqctx.BindJSON(b, s) }

// UnmarshalJSON refuses unknown keys, as StepIn's does.
func (s *StepsIn) UnmarshalJSON(b []byte) error { return reqctx.BindJSON(b, s) }

// Store is s as the store takes it.
func (s *StepsIn) Store() *core.Steps {
	if s == nil {
		return nil
	}
	return &core.Steps{Plan: (*core.StepSetting)(s.Plan), Process: (*core.StepSetting)(s.Process), Verify: (*core.StepSetting)(s.Verify)}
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
	Steps     *StepsIn `json:"steps,omitempty" jsonschema:"who works each step of this card and the skills it must run, over the repository's agents.steps; set it only when the user wants this card worked differently"`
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

// cardEditIn names the new text of a card; a field left out is unchanged.
type cardEditIn struct {
	Agent   string    `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key     string    `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo    string    `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	Subject *string   `json:"subject,omitempty" jsonschema:"new one-line title; left out = unchanged"`
	Summary *string   `json:"summary,omitempty" jsonschema:"new description, whole; left out = unchanged, empty clears it"`
	AC      *[]string `json:"ac,omitempty" jsonschema:"new acceptance criteria, replacing the whole list, one per item; left out = unchanged, an empty list clears them"`
}

// TreeIn is a card tree to file, as card_file_tree takes it; the board's API takes the same shape.
type TreeIn struct {
	Type      string   `json:"type" jsonschema:"epic, story, task or bug"`
	Subject   string   `json:"subject" jsonschema:"one-line title"`
	Summary   string   `json:"summary,omitempty" jsonschema:"longer description"`
	AC        []string `json:"ac,omitempty" jsonschema:"acceptance criteria, one per item"`
	ForAgent  string   `json:"for_agent,omitempty" jsonschema:"agent name prefix that may pick the card (e.g. claude, codex); empty = any agent"`
	Model     string   `json:"model,omitempty" jsonschema:"model the sub-agent working the card should use (e.g. opus, sonnet or a full model ID); empty = no preference"`
	Steps     *StepsIn `json:"steps,omitempty" jsonschema:"who works each step of this card and the skills it must run, over the repository's agents.steps; set it only when the user wants this card worked differently"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"keys of existing tasks or bugs, or the ref of a card filed earlier in this same call, this task or bug waits on: it is not dispatched until each has passed or merged"`
	Routine   bool     `json:"routine,omitempty" jsonschema:"true: a routine task that starts over from initial each time a round of it ends; a task only, and no card may depend on or stack on it"`
	Ref       string   `json:"ref,omitempty" jsonschema:"batch-local label other cards of this same call name in depends_on; not stored"`
	Children  []TreeIn `json:"children,omitempty" jsonschema:"child cards, filed in order"`
}

// Store is t as the store files it.
func (t TreeIn) Store() core.NewTree {
	n := core.NewTree{Type: t.Type, Subject: t.Subject, Summary: t.Summary, AC: t.AC, Agent: core.NonEmpty(t.ForAgent), Model: core.NonEmpty(t.Model), Steps: t.Steps.Store(), DependsOn: t.DependsOn, Routine: t.Routine, Ref: t.Ref}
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

	addTool(s, m, "card_list", "List the cards of one or more repositories, each repository's in rank order and the repositories in turn; "+
		"filter by status, type, parent or text. Results are paged: at most limit cards (default 500, at most 1000) a call; "+
		"when next_cursor is set, call again with the same arguments and cursor set to it for the next page.",
		func(ctx context.Context, in cardListIn) (cardListOut, error) {
			if in.Limit < 0 || in.Limit > core.MaxCardPage {
				return cardListOut{}, reqctx.Invalid(fmt.Sprintf("limit must be 1 to %d", core.MaxCardPage))
			}
			limit := in.Limit
			if limit == 0 {
				limit = core.DefaultCardPage
			}
			repos, access, err := m.repos(ctx, in.Repo, in.Repos)
			if err != nil {
				return cardListOut{}, err
			}
			start, at := 0, ""
			if in.Cursor != "" {
				var repo string
				if repo, at, err = decodeListCursor(in.Cursor); err != nil {
					return cardListOut{}, err
				}
				if start = slices.Index(repos, repo); start < 0 {
					if !access[repo] {
						return cardListOut{}, repoNotFound(repo)
					}
					return cardListOut{}, reqctx.Invalid("cursor names repository " + repo + ", which this list does not hold")
				}
			}
			out := cardListOut{Cards: []listedCard{}}
			for i := start; i < len(repos); i++ {
				repo := repos[i]
				page, err := st.ListCardsPage(ctx, core.CardFilter{Repo: repo, Status: in.Status, Type: in.Type, Query: in.Q, Parent: in.Parent}, limit-len(out.Cards), at)
				if err != nil {
					return cardListOut{}, err
				}
				if !access[repo] {
					return cardListOut{}, repoNotFound(repo)
				}
				for _, c := range page.Cards {
					out.Cards = append(out.Cards, listedCard{Card: c})
				}
				at = ""
				if page.Next != "" {
					out.NextCursor = encodeListCursor(repo, page.Next)
					break
				}
				if len(out.Cards) == limit {
					if i+1 < len(repos) {
						out.NextCursor = encodeListCursor(repos[i+1], "")
					}
					break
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
				AC: in.AC, Parent: core.NonEmpty(in.Parent), Agent: core.NonEmpty(in.ForAgent), Model: core.NonEmpty(in.Model), Steps: in.Steps.Store(), DependsOn: in.DependsOn, Routine: in.Routine, Place: "bottom",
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

	addTool(s, m, "card_edit", "Change the subject, summary or acceptance criteria of a card. Call it only when the user asks for the change: the server shows them the old and new text, a long one over several pages, and writes only once they confirm every page, all within 2 minutes, so the MCP client must support elicitation. A question of more than 8 pages is refused: it shows the old text as well as the new, so change one field per call when both are long. "+
		"Not a holder tool: only an initial or queued card nobody holds may be edited, an epic or story only while every card beneath it is initial, queued or closed and unpicked. Reply with card_comment on any other card. "+
		"After a failed or timed-out call, read the card again with card_get before retrying.",
		m.editCard)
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

// editCard is card_edit: it holds a slot from before it reads the card's text until it returns.
func (m *mcpTools) editCard(ctx context.Context, in cardEditIn) (core.Card, error) {
	by, err := agentActor(in.Agent)
	if err != nil {
		return core.Card{}, err
	}
	key, err := m.st.ResolveKey(ctx, in.Key, in.Repo)
	if err != nil {
		return core.Card{}, err
	}
	release, err := m.holdAsk(ctx)
	if err != nil {
		return core.Card{}, err
	}
	defer release()
	edit, err := m.st.PreviewEdit(ctx, key, core.TextPatch{Subject: in.Subject, Summary: in.Summary, AC: in.AC})
	if err != nil {
		return core.Card{}, err
	}
	if err := m.askUser(ctx, by.Name, key, edit); err != nil {
		return core.Card{}, err
	}
	in.Key = key // the card the user saw: a short key may name several by now
	if ctx, err = m.rescope(ctx, "card_edit", in); err != nil {
		return core.Card{}, err
	}
	return m.st.EditCard(ctx, key, edit, by)
}
