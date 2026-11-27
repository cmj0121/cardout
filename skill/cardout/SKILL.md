---
name: cardout
description: >-
  Work with a CardOut board through the cardout MCP server. Use when the user wants to turn a discussion into
  cards (one card or an epic/story/task tree with acceptance criteria), work the CardOut backlog or a focused
  card, story or epic, set a repository up for CardOut, or check which cards have merged.
---

# CardOut

CardOut tracks work as cards keyed `CO-<REPO-HASH>-<ID>`. The `mcp__cardout__*` tools give access to the board;
this skill is the workflow, and the only part that reads git. The server never sees your code.

## Every run

1. **Rules.** Read `.cardout.yaml` from the latest default branch and send its text to
   `mcp__cardout__repo_sync`. The returned rules (trailer, verify commands, retries, handle time, merge check)
   are the ones in force. No file yet: set the repository up first. See [rules](references/rules.md).
2. **Merge check.** Report cards whose commit has landed. See [merge check](references/merge-check.md).
3. Then do what the user asked: file cards, or work cards.

Choose one agent name for the run (for example `claude-<short random id>`) and pass it as `agent` to every write
tool. The server records it as the holder of the cards you pick.

## Filing cards

Discuss until the goal and its limits are clear, then shape it: one task or bug for a small change, an epic with
stories and tasks for a larger one. Every card gets a one-line subject, a summary of what and why, and acceptance
criteria that each answer yes or no.

- One card: `mcp__cardout__card_file` (`repo`, `type`, `subject`, `summary`, `ac`, `parent?`).
- A tree: `mcp__cardout__card_file_tree` (`repo`, `parent?`, `root` with nested `children`).

New cards land at the bottom of their list. Humans set the order on the board; never reorder.

## Working cards

You are the **coordinator**. You choose the next card and hand it to a fresh sub-agent with a clean context; you
never work a card in your own context.

| Focus         | Cards to work, in board order                                               |
| ------------- | --------------------------------------------------------------------------- |
| A task or bug | That one card.                                                              |
| A story       | Every task and bug beneath it (`mcp__cardout__card_tree`).                  |
| An epic       | Every card beneath its stories, depth first (`card_tree`).                  |
| Nothing given | The backlog: `mcp__cardout__card_list`, task/bug, `initial` to `verifying`. |

Skip cards that are `blocked`, `merged`, `closed` or already picked. Take them one at a time, re-reading the order
before each, so a change on the board applies at once. For each card, start a sub-agent with the brief in
[working a card](references/working-a-card.md), the card key, the repository hash, the rules and your agent
name, then read back its one-line outcome before the next card.

The sub-agent takes the card through pick (`mcp__cardout__card_pick`), plan, build, verify, pass and land, with a
comment at every move. When it cannot go on without a human it blocks the card (`mcp__cardout__card_block`), and
when the card is no longer needed it closes it with the reason (`mcp__cardout__card_close`).

## Rules for every agent

- **Follow the order.** Never reorder the backlog.
- **Never take a picked card.** A `conflict` on pick means someone holds it: skip it.
- **Comment every move.** Every status change carries a comment: what was done, what comes next.
- **Block instead of guess.** A decision or access you lack goes to a human with `mcp__cardout__card_block`.
- **Land with the key.** The commit carries the trailer `<trailer>: CO-<REPO-HASH>-<ID>` (`Cardout` by default).

Statuses, holder rules and which tool moves what: [lifecycle](references/lifecycle.md).
