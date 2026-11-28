---
name: cardout
description: >-
  Work with a CardOut board through the cardout MCP server. Use when the user wants to turn a discussion into
  cards (one card or an epic/story/task tree with acceptance criteria), work the CardOut backlog or a focused
  card, story or epic, set a repository up for CardOut, or see where cards stand.
---

# CardOut

CardOut tracks work as cards keyed `CO-<REPO-HASH>-<ID>`. The `mcp__cardout__*` tools give access to the board;
this skill is the workflow. The server knows each repository by its git URL: it generates the repository hash,
reads `.cardout.yaml` from the default branch itself, and runs the merge check that marks cards `merged`.

## Every run

1. **Repository.** Identify it by `git remote get-url origin`, never by the hash in a file alone: a file's hash is
   used only when `mcp__cardout__repo_rules` shows the board's repository under it has the same URL (a repository
   with no URL: stop and ask the user to add it on the board, never register a duplicate); otherwise register the
   URL with `mcp__cardout__repo_register` (`agent`, `url`), and on a `conflict` use the hash the error names. Never
   make up a hash. See [rules](references/rules.md#find-the-repository).
2. **Rules.** `mcp__cardout__repo_sync` (`agent`, `repo`) makes the server re-read `.cardout.yaml`. Send
   `rules_yaml` only when the server cannot read the repository. The returned rules (trailer, verify commands,
   retries, handle time, merge check) are the ones in force.
3. **Hash.** When `repo.rulesHash` is not `repo.hash`, the file needs the server's hash: it is written and committed
   on the work branch, never pushed to the default branch. See [rules](references/rules.md#keep-the-hash-in-the-file).
4. Then do what the user asked: file cards, or work cards.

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
[working a card](references/working-a-card.md), the card key, the repository hash, the rules, your agent name
and whether `.cardout.yaml` still needs the server's hash, then read back its one-line outcome before the next card.
Once one card's branch carries the hash commit, the next cards no longer need it.

The sub-agent takes the card through pick (`mcp__cardout__card_pick`), plan, build, verify, pass and land, with a
comment at every move. When it cannot go on without a human it blocks the card (`mcp__cardout__card_block`), and
when the card is no longer needed it closes it with the reason (`mcp__cardout__card_close`).

## Rules for every agent

- **Follow the order.** Never reorder the backlog.
- **Never take a picked card.** A `conflict` on pick means someone holds it: skip it.
- **Comment every move.** Every status change carries a comment: what was done, what comes next.
- **Block instead of guess.** A decision or access you lack goes to a human with `mcp__cardout__card_block`.
- **Land with the key.** The commit carries the trailer `<trailer>: CO-<REPO-HASH>-<ID>` (`Cardout` by default),
  with the server's hash from the first commit, even before `.cardout.yaml` carries it.
- **Verify before it lands.** Move a card to `verifying` before its final pull request merges. The server's merge
  check counts only commits that land after that move; it marks the card `merged`, so never check merges yourself.

Statuses, holder rules and which tool moves what: [lifecycle](references/lifecycle.md).
