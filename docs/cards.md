# Cards

English | [繁體中文](cards.zh-TW.md)

A **card** is the unit of work in CardOut. Everything a human asks for and everything an agent does is tracked on
a card.

## Keys

Every card has a key of the form `CO-<REPO-HASH>-<ID>`, such as `CO-3F9A1B2C-42`:

| Part          | Meaning                                                                |
| ------------- | ---------------------------------------------------------------------- |
| `CO`          | Marks the key as a CardOut card.                                       |
| `<REPO-HASH>` | 8 hexadecimal characters that identify the repository the card is for. |
| `<ID>`        | The card's number within that repository.                              |

One CardOut server can track cards for many repositories. The repository hash keeps their keys apart, so
`CO-3F9A1B2C-42` and `CO-B71C04DE-42` are two different cards, and a key copied into another repository's prompt
or commit still points at the right card. The server generates the repository hash once, when the repository is
registered by its git URL, and keeps it on the board rather than in the repository's [rules](repo-rules.md) file,
so it stays the same when the repository is renamed on the board.

The key is how humans and agents refer to a card everywhere: on the board, in a prompt, and in git history. A
commit that delivers a card carries its key, which is how CardOut knows the work has landed (see
[Lifecycle](lifecycle.md)).

A key never changes and is never reused, so a reference to `CO-3F9A1B2C-42` always means the same card.

## Types and hierarchy

Each card has one of four types:

| Type      | Use it for                                                 | Its parent       | Its children   |
| --------- | ---------------------------------------------------------- | ---------------- | -------------- |
| **Epic**  | A large goal that takes many pieces of work to reach.      | None: top-level  | Stories        |
| **Story** | A slice of an epic that someone can see or use.            | An epic, or none | Tasks and bugs |
| **Task**  | One concrete piece of work an agent can finish on its own. | A story, or none | None           |
| **Bug**   | Something that behaves wrongly and needs fixing.           | A story, or none | None           |

Cards nest under a parent, so a goal breaks down step by step:

```text
CO-3F9A1B2C-1   Epic   Offline mode
├── CO-3F9A1B2C-2   Story  Read cards without a connection
│   ├── CO-3F9A1B2C-3   Task   Cache the board locally
│   └── CO-3F9A1B2C-4   Bug    Stale cache after reconnect
└── CO-3F9A1B2C-5   Story  Queue changes while offline
    └── CO-3F9A1B2C-6   Task   Replay queued changes on reconnect
```

The tree is what lets an agent work a whole goal: point it at `CO-3F9A1B2C-1`, and it works through every card
beneath it.

The server enforces this hierarchy, so a tree is never deeper than epic, story, task. Filing a card (`card_file`,
`card_file_tree`, the REST API or the board) and changing a card's parent or type answer `invalid`, with the reason,
when the card would sit where its type may not: an epic beneath any card, a story beneath anything but an epic, a
task or bug beneath anything but a story, or a card whose new type its children may not sit beneath. In a
`card_file_tree`, every card is checked against the card above it, and the root against `parent`.

Cards filed before the server enforced the hierarchy are not moved. Each one that sits beneath a parent its type may
not carries the reason in `"hierarchyViolation"` (`null` for a card in its place), and the board marks it as
misplaced. Editing its subject, summary, acceptance criteria or any other field still works; only a change of its
parent or type is checked, and moving it to an allowed parent or to the top level clears the mark.

## Epic and story status

Only tasks and bugs are worked directly. An epic or story takes its status from its children, worked out each time
the card is read; one with no children yet is an empty goal and keeps its own status (see
[Planning an empty goal](#planning-an-empty-goal)):

| Children                                        | The epic or story reads |
| ----------------------------------------------- | ----------------------- |
| All `initial`                                   | `initial`               |
| Any child past `initial`, not all of them done  | `queued`                |
| All `merged` or `closed`, at least one `merged` | `verifying`             |
| All `closed`                                    | `closed`                |

A child that is itself a story counts with its own derived status, so an epic follows its stories, and the stories
follow their tasks and bugs. A card whose status is derived shows `"derived": true` in the API.

### Goal verification

An epic's or story's own acceptance criteria are its goal, and finishing its cards does not prove them. So once
every child has ended with one merged it reads `verifying`, and an agent verifies the goal: it picks the epic or
story (only a `verifying` one can be picked, besides an empty goal queued for planning; any other pick is `forbidden`),
checks each of its acceptance criteria
against the merged work, the code and the docs, and writes no code.

- **Every criterion met:** the agent passes it with the evidence for each criterion, and it is `merged`.
- **A gap:** the agent blocks it. The block lists each unmet criterion and what is missing, and proposes the cards to
  close each gap, stories beneath an epic or tasks beneath a story (subject, summary, acceptance criteria,
  `depends_on`), as JSON that `card_file_tree` files as it is. A `depends_on` entry names an existing card's key or
  the `ref` of a card listed earlier in the proposal, never an invented placeholder such as `<T1>`.
  Nothing is filed for you: you decide. Filing a card beneath it reopens it, and when the new cards have ended it is
  `verifying` again. You can also unblock it on the board, to `verifying` for another check or to `merged` to accept
  it as it is, or close it.

A story is verified before its epic: an epic is `verifying` only once every story beneath it is `merged` or
`closed`. An epic or story that was `merged` before goal verification existed stays `merged`.

An epic or story is never worked like a task: no agent moves its status except through the goal verification, or,
for an empty goal, through its planning below. You can still order it among its siblings, and a human can still
close one that is no longer needed.
A closed epic or story stays `closed` whatever its children do, and no card can be filed or moved under it, nor
under a closed task or bug.

### Planning an empty goal

An empty goal is an epic or story with no cards beneath it at all; a closed card beneath it still counts, so a goal
whose cards are all closed is not empty. Its status is the one it was given, not derived: `initial`, `queued`,
`planning`, `blocked` or `closed`. You can queue it like a task, and an agent picks it to plan it: an empty epic
into stories, each with its tasks and bugs, and an empty story into tasks and bugs, as the hierarchy allows. It is
planned and filed, never built, in two passes, with your discussion between them:

1. **The agent proposes.** It moves the goal to `planning`, reads its whole activity and always blocks it first,
   with the cards it would file (subject, summary, acceptance criteria, `depends_on`) as JSON that
   `card_file_tree` files as it is. A card that another proposed card depends on is listed before it and named in
   its `depends_on` by its `ref`, never by an invented placeholder such as `<T1>`.
2. **You discuss and queue it again.** Talk the proposal through in comments, then unblock it to `queued`, or to
   `initial` and queue it later.
3. **The agent files.** Seeing your queue after its latest block, it comments its summary and files the tasks the
   discussion settled beneath the goal, one `card_file_tree` call per root, back to back. When the comments still
   leave a question open, it blocks again with a revised proposal instead.

Filing a card beneath an empty goal ends the pick: the goal goes back to `initial` and from then on follows its
cards like any other epic or story, through to goal verification. The exact rules, such as how the agent tells the
two passes apart, are in [Lifecycle](lifecycle.md#planning-an-empty-goal).

## Fields

| Field                   | What it holds                           | Written well when                               |
| ----------------------- | --------------------------------------- | ----------------------------------------------- |
| **Subject**             | A one-line title.                       | It reads clearly in a list, without opening it. |
| **Type**                | Epic, story, task or bug.               | It matches the size of the work.                |
| **Summary**             | What the work is and why it matters.    | Someone new to the card understands the intent. |
| **Acceptance criteria** | The conditions that make the card done. | Each one can be checked with a clear yes or no. |

A subject is at most 200 characters and a summary 20,000; a card holds up to 100 acceptance criteria of up to 1,000
characters each.

Acceptance criteria are what the work on a card is checked against in `verifying`, by the holder, with humans
taking part through review comments. That check is the normal path before the work lands. A repository can require
acceptance criteria, so that a card without them goes to a human before any work starts (see
[Repository rules](repo-rules.md)).

Alongside its fields, every card keeps:

| Record           | What it shows                                                                |
| ---------------- | ---------------------------------------------------------------------------- |
| **Branch or PR** | Where the work for the card lives while it is being built.                   |
| **GitHub issue** | The issue the card is linked to, imported from it or created for the card.   |
| **Dependencies** | The cards it [waits on](lifecycle.md#dependencies) before an agent picks it. |
| **Activity log** | Every change to the card: who filed it, each status, each note left.         |

The holder records the branch and pull request as it works, and a human can set or clear them from the board.

## Agent and model

Two optional fields say who works a task or bug, and on what. Both are empty on a new card unless set, and an empty
field changes nothing: any agent may pick the card, on the model its coordinator chooses, unless the repository or the
card sets [steps](#steps).

- **Agent**: the kind of agent that may pick the card, as a prefix of its name, such as `claude` or `codex`. A
  letter, then letters, digits and `-`, up to 40 characters, stored in lower case.
- **Model**: the model the sub-agent working the card runs on, such as `opus`, `sonnet` or a full model ID. A letter
  or digit, then letters, digits and `. _ : / @ [ ] -`, up to 100 characters.

A human sets or clears them on the board, in the new card form and the card's edit form; an agent can set them
when it files a card (see [MCP](mcp.md#filing-cards)). The card detail and the board tile show them when they are
set. A bad value is refused, with the reason beside the field.

When **Agent** is set, the server refuses a pick by an agent whose name does not start with it, ignoring case: a
card for `codex` is picked by `codex-1`, not by `claude-a1b2-3`. A coordinator leaves such a card to its own kind of
agent and says so in its report. When **Model** is set, the server refuses a pick that does not report a matching
model (see [MCP](mcp.md#inputs) for the rule): a card for `opus` is picked on `claude-opus-5-5`,
not on `claude-sonnet-4-5`. The coordinator starts the card's sub-agent on that model.

The activity log is the card's story. Anyone can open a card and see how it got to where it is.

## Steps

A card goes through three steps: **plan** (`queued`, `planning`), **process** (`processing`) and **verify**
(`verifying`, until it passes). Each step can have its own agent, model and skills, so one agent can plan a card, another
build it and a third check it. [Agents](agents.md#a-card-worked-by-several-agents) follows one card through three agents.

A repository sets steps for all its cards in `agents.steps` (see [Repository rules](repo-rules.md#steps)). A card can
set its own, for any step: a human under **Agent, model and skills per step** on the board, or an agent with `steps` when
it files the card (see [MCP](mcp.md#filing-cards)).

For each step, the first of these that names an agent or a model wins, and gives both. What it leaves out is open to any:

1. The card's own setting for the step.
2. The card's own **Agent** and **Model**.
3. The repository's setting for the step.

Say the repository plans on `opus`, processes on `sonnet` and verifies with `codex`:

| The card sets                         | Plan           | Process              | Verify         |
| ------------------------------------- | -------------- | -------------------- | -------------- |
| Nothing                               | Any on `opus`  | Any on `sonnet`      | `codex`        |
| **Model** `haiku`                     | Any on `haiku` | Any on `haiku`       | Any on `haiku` |
| Agent `grok` for process              | Any on `opus`  | `grok`, on any model | `codex`        |
| **Model** `haiku`, `codex` for verify | Any on `haiku` | Any on `haiku`       | `codex`        |

Skills are looked up on their own. The card's list for the step wins, an empty one included, then the repository's. The
repository's list is left out for an epic or story, and when the card itself names the agent or model and its agent is not
the one the repository names. Then `agents.skills` is used, which the server does not enforce. An enforced skill must be
reported before the card leaves the step.

When a card stays in a step because nobody runs its agent, see
[When a card waits for an agent that is not running](agents.md#when-a-card-waits-for-an-agent-that-is-not-running).

## Routine tasks

A task can be marked **routine**: a recurring job, such as handling the week's Dependabot pull requests, worked on
the same card round after round instead of on a new card each time.

| Field     | What it holds                                                  |
| --------- | -------------------------------------------------------------- |
| `routine` | `true` on a routine task. Only a task may be routine.          |
| `round`   | How many rounds it has finished, `0` until the first one ends. |

A human ticks **Routine task** in the new card form or the card's edit form, which allow it only on a task; an agent
sets `routine` when it files a card (see [MCP](mcp.md#filing-cards)). The board tile shows `↻ N`, the round it is on,
and the card detail says how many rounds are done.

Each time a round ends (its commit lands, or it passes with neither a branch nor a pull request), the card goes back
to `initial`, ready for a human to queue the next round, and logs a `reinit` event. Close the card to stop the
routine. No card may depend on a routine task or be stacked on one. The exact rules are in
[Lifecycle](lifecycle.md#routine-tasks).

## Filing cards

Cards can be filed in three ways, and all produce the same kind of card:

| Way             | How it works                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------- |
| **Web board**   | A human writes the card directly, choosing its type, parent and place in the list.              |
| **In a prompt** | A human discusses an idea with an agent, and the agent files the card, or a whole tree of them. |
| **From GitHub** | A signed-in human imports the repository's open GitHub issues from **Repo setup**.              |

When an agent files cards from a prompt, it writes the summary and acceptance criteria for each one, so every card
is ready to be worked.

An imported issue becomes an `initial` card linked to its issue: the title is its subject, the body its summary,
and a `bug` label makes it a bug, anything else a task. It has no acceptance criteria yet, so add them before you
queue it. Importing again skips every issue a card already links to. From then on the card's comments and replies, and its
move to `merged` or `closed`, are written back to the issue, unless the repository turns that off. See
[Card API](api.md#github-issues).

The other way round, a repository can have CardOut create a GitHub issue for every new card, with
`github.issue_sync: all`. On a public repository that publishes the card's text; see
[GitHub issue sync](repo-rules.md#github-issue-sync).

## Priority by ordering

CardOut has no priority labels. The order of the list is the priority: a card higher in the list is worked
before a card lower down.

- **Siblings are ordered among themselves.** The stories of an epic have their own order, and so do the tasks of
  a story.
- **Humans set the order.** Dragging a card up on the board moves it ahead of the cards below it.
- **Agents follow the order.** When an agent works a tree, it takes the cards in the order humans gave them.

One ordered list leaves no room for two cards that are both "highest priority". Something is always first.

## Finding cards

The board filters cards by type, so you can look at only the epics for the big picture, or only the bugs for
what needs fixing. Within a filter, cards keep their order.

## Exporting cards

Cards export to CSV at any time, with their fields, status and parent. The file opens in any spreadsheet and
imports into other tools.
