// The tools that dispatch work and that a card's holder works it with.

package mcpapi

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/reqctx"
)

type agentKeyIn struct {
	Agent string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key   string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo  string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
}

// pickIn names the card to pick and the model the picking agent runs on.
type pickIn struct {
	agentKeyIn
	Model *string `json:"model,omitempty" jsonschema:"the model you run on, recorded with the pick; needed when the card or its step names a model"`
}

// holderKeyIn names a card a holder tool acts on, with the token of its pick.
type holderKeyIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
}

// holderTextIn is holderKeyIn with a comment.
type holderTextIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text" jsonschema:"comment recorded on the card"`
}

// cardCommentIn is holderTextIn with the token needed only by the card's holder.
type cardCommentIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token,omitempty" jsonschema:"the pick_token your card_pick returned; needed only while you hold the card, left out = a reply"`
	Text      string `json:"text" jsonschema:"comment recorded on the card"`
}

// cardBlockIn is holderTextIn with an optional block cause.
type cardBlockIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text" jsonschema:"comment recorded on the card"`
	Cause     string `json:"cause,omitempty" jsonschema:"why the card is blocked, one of: question (a question for a human), proposal (work proposed for a human to settle), gaps (a goal verification found unmet criteria), agent_failed (you could not finish the work), rules_change (the work changes .cardout.yaml and waits on a human to review and merge its pull request; the merge check marks the card merged once it lands); empty records unknown, any other value is invalid"`
}

type cardReleaseIn struct {
	Agent string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key   string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo  string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	Text  string `json:"text,omitempty" jsonschema:"optional comment recorded on the card"`
}

// holderReleaseIn is holderKeyIn with an optional comment.
type holderReleaseIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string `json:"text,omitempty" jsonschema:"optional comment recorded on the card"`
}

type cardStatusIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	To        string `json:"to" jsonschema:"next status: planning (from queued), processing or verifying"`
	Text      string `json:"text" jsonschema:"comment explaining the move"`
	// ChangesRequested hands a verifying card back after its pull request got "Request changes".
	ChangesRequested bool     `json:"changes_requested,omitempty" jsonschema:"true when a verifying card goes back to processing because its pull request got Request changes; counts a review round and blocks the card at blocked.max_review_rounds"`
	Skills           []string `json:"skills,omitempty" jsonschema:"the skills you ran in the step the card leaves, at most 50; when that step is enforced, all of its step.skills must be here, spelled the same; read when it leaves planning or processing, invalid with changes_requested"`
}

// cardPassIn is holderTextIn with the skills run in the verify step.
type cardPassIn struct {
	Agent     string   `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string   `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string   `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string   `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Text      string   `json:"text" jsonschema:"comment recorded on the card"`
	Skills    []string `json:"skills,omitempty" jsonschema:"the skills you ran in the verify step, at most 50; when that step is enforced, all of its step.skills must be here, spelled the same"`
}

// pickOut is the picked card with the token every holder tool on it must present; it is
// returned only here, once per pick.
type pickOut struct {
	core.Card
	PickToken string `json:"pick_token,omitempty" jsonschema:"present on every holder tool for this card while you hold it; absent when the pick came back blocked"`
}

type cardsOut struct {
	Cards []core.Card `json:"cards"`
}

type cardLinkIn struct {
	Agent     string `json:"agent" jsonschema:"your agent name (1..100 characters), recorded as the actor"`
	Key       string `json:"key" jsonschema:"card key, e.g. CO-1A2B3C4D-7, or its short form CO-7 with repo or when only one repository has card 7"`
	Repo      string `json:"repo,omitempty" jsonschema:"repository hash the short key CO-<ID> is in; optional"`
	PickToken string `json:"pick_token" jsonschema:"the pick_token your card_pick returned"`
	Branch    string `json:"branch,omitempty" jsonschema:"git branch the work is on; empty leaves it unchanged"`
	PR        string `json:"pr,omitempty" jsonschema:"pull request URL (http or https); empty leaves it unchanged"`
	// StackedOn is a pointer so an empty string (clear) differs from leaving it out (unchanged).
	StackedOn *string `json:"stacked_on,omitempty" jsonschema:"key of the card whose branch this card's branch is stacked on; an empty string clears it, leaving it out keeps it"`
	// DependsOn is a pointer so an empty list (clear) differs from leaving it out (unchanged).
	DependsOn *[]string `json:"depends_on,omitempty" jsonschema:"keys of the cards this card waits on before it is dispatched; replaces the list, an empty list clears it, leaving it out keeps it"`
}

// holderTool registers a tool that takes agent, key, pick_token and text and calls a holder method.
func holderTool(s *mcp.Server, m *mcpTools, name, desc string, fn func(context.Context, string, string, core.Actor) (core.Card, error)) {
	addTool(s, m, name, desc, func(ctx context.Context, in holderTextIn) (core.Card, error) {
		by, err := holderActor(in.Agent, in.PickToken)
		if err != nil {
			return core.Card{}, err
		}
		key, err := m.st.ResolveKey(ctx, in.Key, in.Repo)
		if err != nil {
			return core.Card{}, err
		}
		return fn(ctx, key, in.Text, by)
	})
}

// dispatchTools registers the tools that hand cards out: pick, queue, unqueue and wait.
func (m *mcpTools) dispatchTools(s *mcp.Server) {
	st := m.st

	addTool(s, m, "card_pick", "Pick a task or bug to work on, or a verifying epic or story to verify its goal; check the returned status, it may come back blocked. Its step says who the card is for now and the skills to run before it leaves that step. Keep the returned pick_token: every holder tool on the card needs it.",
		func(ctx context.Context, in pickIn) (pickOut, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return pickOut{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return pickOut{}, err
			}
			c, err := st.PickCard(ctx, key, in.Model, by)
			return pickOut{Card: c, PickToken: c.PickToken}, err
		})
	queueTool := func(name, desc string, fn func(context.Context, string, string, core.Actor) ([]core.Card, error)) {
		addTool(s, m, name, desc, func(ctx context.Context, in cardReleaseIn) (cardsOut, error) {
			by, err := agentActor(in.Agent)
			if err != nil {
				return cardsOut{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return cardsOut{}, err
			}
			cards, err := fn(ctx, key, in.Text, by)
			return cardsOut{Cards: cards}, err
		})
	}
	queueTool("card_queue", "Queue a task or bug (or every initial task/bug under an epic or story) so agents can pick it.", st.QueueCard)
	queueTool("card_unqueue", "Take queued cards back to initial.", st.UnqueueCard)
	addTool(s, m, "card_wait", "Wait until one of the repositories has an unpicked queued, planning, processing or verifying task or bug not in exclude and not waiting on its depends_on (by default only ones a person queued; with agent, only ones that agent may pick in the step they are in; with model, only ones an agent on that model may pick in it; with goals, also verifying epics and stories waiting for a goal verification; with plan, also queued or planning empty epics and stories, with no cards beneath them, waiting to be planned); returns them in rank order within each repository, interleaved across repositories by when each was last queued, or none on timeout or server drain.",
		m.wait)
}

// holderTools registers the tools the agent holding a card works it with; only card_comment
// also takes an agent that does not hold it.
func (m *mcpTools) holderTools(s *mcp.Server) {
	st := m.st

	addTool(s, m, "card_release", "Holder only. Give a card back without changing its status.",
		func(ctx context.Context, in holderReleaseIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			return st.ReleaseCard(ctx, key, in.Text, by)
		})
	addTool(s, m, "card_renew", "Holder only. Extend your lease on a card you are still working on.",
		func(ctx context.Context, in holderKeyIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			return st.RenewCard(ctx, key, by)
		})
	addTool(s, m, "card_status", "Holder only. Move a card you hold to its next status, with a comment. Name the skills you ran when it leaves planning or processing. When the next step is for another agent or model, the answer has handedOver true and your pick is over, whoever holds the card by then: push, card_link the branch and comment what the next agent needs before this call, and call nothing on the card after it.",
		func(ctx context.Context, in cardStatusIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			if in.ChangesRequested {
				if in.To != "processing" {
					return core.Card{}, reqctx.Invalid("changes_requested moves a verifying card to processing only")
				}
				if len(in.Skills) > 0 {
					return core.Card{}, reqctx.Invalid("skills cannot be reported with changes_requested")
				}
				return st.RequestChanges(ctx, key, in.Text, by)
			}
			if in.To == "verifying" {
				ctx = m.mc.ReadBase(ctx, key, "processing")
			}
			return st.SetStatus(ctx, key, in.To, in.Text, by, in.Skills...)
		})
	addTool(s, m, "card_link", "Holder only. Record the branch, pull request URL, stacked-on base card and/or the cards it depends on of a card you hold.",
		func(ctx context.Context, in cardLinkIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			branch, pr := core.NonEmpty(in.Branch), core.NonEmpty(in.PR)
			if branch == nil && pr == nil && in.StackedOn == nil && in.DependsOn == nil {
				return core.Card{}, reqctx.Invalid("branch, pr, stacked_on or depends_on is required")
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			var c core.Card
			if in.DependsOn != nil {
				if c, err = st.DependCard(ctx, key, *in.DependsOn, by); err != nil {
					return c, err
				}
			}
			if in.StackedOn != nil {
				if c, err = st.StackCard(ctx, key, in.StackedOn, by); err != nil {
					return c, err
				}
			}
			if branch != nil || pr != nil {
				return st.LinkCard(ctx, key, branch, pr, by)
			}
			return c, nil
		})
	addTool(s, m, "card_comment", "Add a comment to a card. pick_token is needed only while you hold the card; without it the text is a reply, on any card but a closed one, and the card's pick stays as it is. It is also posted to the card's linked GitHub issue, if any.",
		func(ctx context.Context, in cardCommentIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			if in.PickToken == "" {
				return st.Reply(ctx, key, in.Text, by)
			}
			return st.Comment(ctx, key, in.Text, by)
		})
	holderTool(s, m, "card_fail", "Holder only. Record a failed verification and send the card back to processing. When that step is for another agent or model, the answer has handedOver true and your pick is over: comment what the next agent needs before this call.", st.FailVerify)
	addTool(s, m, "card_pass", "Holder only. Record a passed verification, naming the skills you ran for it; a task or bug then waits for its merge check, an epic or story is merged.",
		func(ctx context.Context, in cardPassIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			return st.PassCard(ctx, key, in.Text, by, in.Skills...)
		})
	addTool(s, m, "card_block", "Holder only. Block a card you cannot finish, saying why, and drop it; a failed goal verification blocks its epic or story with the gaps. Optional cause: question, proposal, gaps, agent_failed or rules_change; empty records unknown.",
		func(ctx context.Context, in cardBlockIn) (core.Card, error) {
			by, err := holderActor(in.Agent, in.PickToken)
			if err != nil {
				return core.Card{}, err
			}
			key, err := m.st.ResolveKey(ctx, in.Key, in.Repo)
			if err != nil {
				return core.Card{}, err
			}
			return st.BlockCard(ctx, key, in.Text, in.Cause, by)
		})
	holderTool(s, m, "card_close", "Holder only. Close a card that will not be done, saying why.",
		func(ctx context.Context, key, text string, by core.Actor) (core.Card, error) {
			closed, err := m.mc.CloseCard(ctx, key, text, by)
			return closed.Card, err
		})
}
