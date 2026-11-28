# Agents

English | [繁體中文](agents.zh-TW.md)

CardOut is built for AI coding agents such as Claude Code. An agent files cards, picks them, works them through
the [lifecycle](lifecycle.md) and lands them in git, while humans watch and steer from the board.

## Skill and MCP

An agent works with CardOut through two pieces that play different roles:

| Piece             | Role                                                                                        |
| ----------------- | ------------------------------------------------------------------------------------------- |
| **CardOut skill** | The workflow: how to file a card, how to work one, when to comment, when to stop and block. |
| **MCP**           | The access: reading, filing, picking, moving and commenting on cards on the CardOut server. |

The skill knows _how_ to work; MCP gives it _something to work on_. The skill is also the only piece that talks to
git, on your machine, so the server never needs your code.

## Install

With the server running (`bin/cardout serve`), register its MCP endpoint and tell the agent where the skill is:

```sh
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

The agent fetches the skill files into `~/.claude/skills/cardout/`, or `.claude/skills/cardout/` for one project.
After a restart of Claude Code, ask it, in a repository, to set the repository up for CardOut or to file a card.
The board's **Repo setup** shows both lines for your own address. See [MCP](mcp.md) for the endpoint and every
tool an agent can call.

## What an agent can do

| Action                 | What happens                                                                             |
| ---------------------- | ---------------------------------------------------------------------------------------- |
| **File a card**        | Writes a new card with its subject, type, summary and acceptance criteria.               |
| **File a tree**        | Breaks an idea into an epic with its stories and tasks, filed as nested cards.           |
| **List and find**      | Reads the backlog in priority order, filtered by type or by parent.                      |
| **Pick a card**        | Puts a pick label on the card, making the agent its holder. The status stays as it is.   |
| **Move a card**        | As the holder, moves the card to its next status, always with a comment.                 |
| **Block a card**       | Hands the card to a human, with a note saying what it needs.                             |
| **Close a card**       | As the holder, ends a card that is no longer needed, with a comment saying why.          |
| **Check merge status** | Marks every card in `initial` through `verifying` whose commit is on the default branch. |

An agent can pick any card in `initial`, `planning`, `processing` or `verifying` that nobody holds, including a
card another agent left partway through. `blocked` is the only status that needs a human: an agent can enter it
but never leave it. For now one agent works at a time; several agents working the backlog at once is planned (see
[What's next](../README.md#whats-next)).

Blocking and checking merge status each cover one more case, set by the [repository rules](repo-rules.md):

| Action                 | The extra case                                                                           |
| ---------------------- | ---------------------------------------------------------------------------------------- |
| **Block a card**       | A card lacking required criteria is blocked by the agent that picks it, before any move. |
| **Check merge status** | A passed card that does not land within the repository's merge checks is blocked.        |

## Ideas become cards in the prompt

Filing does not have to start on the board. Talk an idea through with the agent, and it turns the conversation
into cards:

1. **Discuss.** You describe what you want; the agent asks until the goal and its limits are clear.
2. **Shape.** The agent breaks the goal down: one card for a small change, or an epic with stories and tasks for
   a larger one.
3. **File.** The agent files every card with a summary and acceptance criteria, nested under the right parent.

The new cards appear on the board right away, where humans can read them, edit them and change their order.

## Working a card

When an agent works a card, it follows the same path every time:

1. **Pick** the card. The card keeps its status and shows a label naming the agent as its holder. When the
   repository requires acceptance criteria and the card has none, the agent moves it to `blocked` here, before
   any other move.
2. **Plan**: move the card to `planning`, shape the approach and comment it on the card, then move to
   `processing`.
3. **Build** the work on the card's branch, recording the branch, and later the pull request, on the card, then
   move to `verifying`.
4. **Verify** the work against the acceptance criteria and the repository rules. A failure goes back to
   `processing`; on a pass the agent comments that the card passed, and the card stays in `verifying` until it
   lands.
5. **Land** the work with a commit carrying the card's key, so the merge check can mark the card `merged`. A
   passed card that does not land within the repository's merge checks moves to `blocked`.

Every move comes with a comment, so the card itself tells the story of the work. Each move and each comment also
renews the card's [handle time](lifecycle.md#handle-time), so an agent that keeps working keeps the card. During long
work with nothing to report, the agent renews the handle time on its own.

When the handle time runs out, the pick is cleared and the card stays in its status, so the card an agent picks
may be one another agent left behind. The agent reads the comments on it and carries on from there:

| The picked card is in       | The agent                                                           |
| --------------------------- | ------------------------------------------------------------------- |
| `initial`                   | Starts at step 2.                                                   |
| `planning`                  | Carries on shaping the approach from the comments left on the card. |
| `processing`                | Carries on building from the comments left on the card.             |
| `verifying`, not yet passed | Verifies the work.                                                  |
| `verifying`, already passed | Only checks whether the commit has landed (see below).              |

If a comment left after the pass asks for changes, the agent moves the card back to `processing` instead of only
checking the commit. Humans may comment on any card at any time; the holder, or the next agent to pick the card,
reads those comments and acts on them.

An agent may also end a card it holds by moving it to `closed`, with a comment saying why. A human can close a card
at any time, even one an agent holds; the agent then stops working it and moves on to the next card.

## Focus

You can point an agent at a single card, or at the top of a tree:

| Focus on      | The agent works                                                     |
| ------------- | ------------------------------------------------------------------- |
| A task or bug | That one card.                                                      |
| A story       | Every task and bug beneath the story, in priority order.            |
| An epic       | Every story beneath the epic, and every card beneath those stories. |

The agent takes the cards one at a time, in the order humans gave them, so changing the order on the board changes
what the agent does next.

## One sub-agent per card

The skill never works a card in its own crowded context. It hands each card to a fresh **sub-agent** with a clean
context:

```text
Agent (coordinator)
├── sub-agent ── CO-3F9A1B2C-3   Cache the board locally
├── sub-agent ── CO-3F9A1B2C-4   Stale cache after reconnect
└── sub-agent ── CO-3F9A1B2C-6   Replay queued changes on reconnect
```

| Who             | Does                                                                                |
| --------------- | ----------------------------------------------------------------------------------- |
| **Coordinator** | Chooses the next card in order, hands it to a sub-agent and reads back the outcome. |
| **Sub-agent**   | Works one card from pick to land, knowing only the card and the repository.         |

This brings two things:

- **No bleed between cards.** What one card needed never leaks into the next card's work.
- **Cards that stand on their own.** A sub-agent knows only what the card says, so a well-written card is all it
  takes to get the work done, and a card that is not clear enough is found out early.

## How agents behave

| Rule                          | Why                                                                             |
| ----------------------------- | ------------------------------------------------------------------------------- |
| **Follow the order.**         | Humans set the priority; agents never reorder the backlog to suit themselves.   |
| **Never take a picked card.** | One card, one holder, so work is never done twice.                              |
| **Comment every move.**       | Humans follow the work from the card, without asking the agent.                 |
| **Block instead of guess.**   | A problem the agent cannot solve goes to a human, with a note on what it needs. |
| **Land with the key.**        | The commit trailer is how git, and so CardOut, knows the work is done.          |
