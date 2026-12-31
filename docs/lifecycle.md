# Lifecycle

English | [繁體中文](lifecycle.zh-TW.md)

Every card moves through a fixed set of statuses, from the moment it is filed until its work lands in git or it
is no longer needed. The status tells everyone, at a glance, where a card stands and who it is waiting on.

## Lifecycle and the protocol

This page and the [protocol](protocol.md) cover the same cards from two sides:

| Page                    | What it settles                                                                   |
| ----------------------- | --------------------------------------------------------------------------------- |
| This page               | The statuses, the moves the server allows, what the board and the merge check do. |
| [Protocol](protocol.md) | What an agent does at each step: pick, plan, build, verify, land, plan a goal.    |

Where a section below describes an agent's steps, it is a summary for the people who watch the board, and it links
to the protocol section agents follow. When the two differ, the protocol is the rule for agents.

## The main flow

```text
┌─────────┐  queue   ┌────────┐  starts  ┌──────────┐  approach set  ┌────────────┐
│ initial │ <──────> │ queued │ ───────> │ planning │ ─────────────> │ processing │
└─────────┘ unqueue  └────────┘          └──────────┘                └────────────┘
                                                                        │     ^
                                                             work built │     │ fails, or a review
                                                                        │     │ asks for changes
                                                                        v     │
                                                  ┌────────┐  lands  ┌───────────┐
                                                  │ merged │ <────── │ verifying │
                                                  └────────┘         └───────────┘
```

| Status       | What is happening                                        | Waiting on                               |
| ------------ | -------------------------------------------------------- | ---------------------------------------- |
| `initial`    | Filed, and sitting in the backlog. No agent picks it.    | A human or an agent to queue it          |
| `queued`     | Approved for work, waiting in its priority order.        | The holder, or the next agent to pick it |
| `planning`   | The holder is shaping the approach.                      | The holder, or the next agent to pick it |
| `processing` | The holder is building the work on the card's branch.    | The holder, or the next agent to pick it |
| `verifying`  | The work is checked against the criteria and repo rules. | The holder, or the next agent to pick it |
| `merged`     | Its commit, carrying the card's key, has landed.         | Nobody                                   |

A card in `queued`, `planning`, `processing` or `verifying` is held by at most one agent. It waits on the holder,
or on the next agent to pick it when nobody holds it.

## Queueing a card

Queueing a card is the approval to work it: agents pick only cards in `queued` and past it, never in `initial`. A
new card lands in `initial`, so you decide what agents take on, and when.

| Who        | Queue or unqueue                                                                               |
| ---------- | ---------------------------------------------------------------------------------------------- |
| A human    | **Queue** or **Unqueue** in a tile's `⋯` menu or in the card detail, on the board.             |
| An agent   | `card_queue` or `card_unqueue` over [MCP](mcp.md#queueing-cards).                              |
| Any client | `POST /api/v1/cards/:key/queue` or `POST /api/v1/cards/:key/unqueue`, with an optional `text`. |

Queue moves a task or bug from `initial` to `queued`; unqueue moves it back. An epic or story with no cards beneath it,
closed ones included, is an **empty goal**: it queues and unqueues the same way, to be planned into stories or tasks
(see [Planning an empty goal](#planning-an-empty-goal)). Only a card nobody holds moves. Queue an epic or story that has
cards beneath it and every `initial` task, bug and empty story beneath it, at any depth, is queued in board order;
unqueue it and every unpicked `queued` one of them goes back to `initial`. Once the holder takes a card to `planning`,
it can no longer be unqueued: close it instead.

Queueing an epic or story also orders the cards it queues by their `depends_on`, so the queue follows the order the
work can be done in:

- Each card goes after the cards of the same batch it depends on, across stories under one epic too. Cards with no
  dependency between them keep their board order; a dependency outside the batch (merged, in another story, or not
  queued this time) does not change the order.
- The batch reuses its own board positions: no other card on the board moves. Each card that moves gets a `reorder`
  event, `Ordered by depends_on when queuing <key>`, and the board shows the new order at once.
- A dependency cycle within the batch returns `invalid`, naming the keys in the cycle
  (`dependency cycle: <a> -> <b> -> <a>`), and queues nothing.

Queueing a single task or bug never reorders anything.

Each move is written to the card's activity log as a `queue` or `unqueue` event, naming who queued it. Who queued
a card matters: an [`auto` run](agents.md#auto-mode) takes only cards a human queued last, while a card an agent
queued runs only on a goal a human confirmed.

Upgrading from a release without `queued` leaves every unpicked card that was in `initial` there, so agents stop
picking them: queue the ones agents should work. A card an agent held while in `initial` moves to `queued`, and cards
already in `planning` or later carry on as before.

## Off the main flow

Two more statuses sit outside the main flow:

| Status    | What it means                                 | Who sets it                    | Way out              |
| --------- | --------------------------------------------- | ------------------------------ | -------------------- |
| `blocked` | The card cannot move forward without a human. | The holder, or the merge check | A human moves it out |
| `closed`  | The card ends: no longer needed, or cleared.  | A human, or the holder         | None: it is final    |

`blocked` is the only status that needs a human. Everything else an agent can do: plan, build, verify and close.
The check in `verifying` is done by the holder. Humans take part through review comments: anyone may comment on a
card at any time, and the holder, or the next agent to pick the card, reads the comments and moves the card.

`closed` is final: a card that reaches it stays there. `merged` is final for agents and the merge check: only a
human on the board can move a merged card on, to `closed`, to clear finished work off the board (see
[Closing merged cards](#closing-merged-cards)). Either way the activity log keeps the full record of how the card
got there, its `merge` event included, so a `closed` card no longer always means it ended unmerged.

## Transitions

| From                           | To           | When                                                               |
| ------------------------------ | ------------ | ------------------------------------------------------------------ |
| `initial`                      | `queued`     | A human or an agent queues the card, or an epic or story above it. |
| `queued`                       | `initial`    | A human or an agent unqueues it, while nobody holds it.            |
| `queued`                       | `planning`   | The holder starts shaping the approach, or planning an empty goal. |
| `planning`                     | `processing` | The holder of a task or bug has settled on an approach.            |
| `processing`                   | `verifying`  | The holder has built the work.                                     |
| `verifying`                    | `processing` | Verification fails, and the work goes back to be fixed.            |
| `verifying`                    | `processing` | A review asks for changes, and the holder hands the card back.     |
| `verifying`, passed            | `merged`     | The merge check finds a commit carrying the card's key.            |
| `merged`, a routine task       | `initial`    | Right after the `merge` event: the round ends, `reinit` is logged. |
| `verifying`, a routine task    | `initial`    | It passes with neither a branch nor a pull request.                |
| `queued`                       | `blocked`    | The repository requires acceptance criteria and the card has none. |
| `queued` through `verifying`   | `blocked`    | The holder cannot go on alone, following the repo rules.           |
| `verifying`                    | `blocked`    | Verification fails as many times as the repository allows.         |
| `verifying`                    | `blocked`    | Reviews ask for changes as many times as the repository allows.    |
| `verifying`                    | `blocked`    | The card passed, but the last merge check still finds no commit.   |
| `initial` through `verifying`  | `blocked`    | Its base closes before the merge check sees the base land.         |
| `planning`, an empty goal      | `blocked`    | The holder proposes the goal's tasks, or revises its proposal.     |
| `blocked`                      | any status   | A human resolves it, comments and moves it; never to `merged`.     |
| `blocked`, `rules_change`      | `merged`     | A human merged its pull request, and the merge check finds it.     |
| `blocked`, an empty goal       | `queued`     | A human unblocks it, which logs a `queue` event by the human.      |
| `blocked`, an empty goal       | `initial`    | A human unblocks it, to queue it later.                            |
| an empty goal, not `closed`    | `initial`    | A card is filed beneath it; its status then follows its cards.     |
| an epic or story, not `closed` | `initial`    | Its last card is moved away, and it becomes an empty goal.         |
| any status except `merged`     | `closed`     | A human, or the holder, ends it with a comment saying why.         |
| `merged`                       | `closed`     | A human on the board closes it, alone or with every merged card.   |

A card that lacks required acceptance criteria is blocked by the first agent to pick it, before any work starts.

A human can close a card at any time, from any status, when it is no longer needed. That includes a card an agent
holds: the pick is cleared, and the former holder stops working the card. Only a human closes a `merged` card.

## Closing merged cards

The Merged column fills up with finished cards. A human clears them off the board in two ways:

| How               | What it does                                                                        |
| ----------------- | ----------------------------------------------------------------------------------- |
| One card          | **Close** in its tile menu or detail, with a reason, or a drop on the Closed link.  |
| Every merged card | The archive button in the Merged column's header, shown while the column has cards. |

The confirm says how many cards it will close; **Cancel** or `Esc` changes nothing. **Close** closes every merged
card of the repository, epics and stories whose status is `merged` included, whatever the board's type filter
shows, and the column empties as the change arrives. Over the API the bulk close is
`POST /api/v1/repos/:hash/merged/close` (see [API](api.md)).

Each closed card keeps its `merge` event and gains a `close` event naming the human. Only a human can do either:

- No MCP tool closes a merged card or runs the bulk close, and `card_close` on a merged card answers `forbidden`.
- The server refuses both from an agent, an MCP caller or the merge check, whatever route they take.

This limit covers only closing merged cards. Agents still merge their own pull requests when the repository's
`autoMerge` is on, and the merge check still marks those cards `merged`, exactly as before.

Every transition is written to the card's activity log, with who made it and why.

## Picking and moving cards

An agent **picks** a card to hold it. Picking does not change the card's status: the card stays where it is and
shows a label, "picked at `<time>` by `<agent>`". The agent named on the label is the card's **holder**.

| Status                                          | Pick                                             |
| ----------------------------------------------- | ------------------------------------------------ |
| `queued`, `planning`, `processing`, `verifying` | Any agent the card is for, when nobody holds it. |
| `queued`, `planning`, an empty goal             | The same, to plan it.                            |
| `queued`, waiting on a dependency               | No agent picks it until its dependencies pass.   |
| `initial`                                       | No agent picks it: queue it first.               |
| `blocked`, `merged`, `closed`                   | The card carries no pick.                        |

A card is for any agent, unless the card or its [step](#steps-and-handover) names an agent or a model.

Tasks and bugs are picked to be worked. An epic or story with cards beneath it is picked only while it is
`verifying`, to verify its goal, its own acceptance criteria: its status is otherwise worked out from its children
each time it is read, unless a human closed it (see [Cards](cards.md#goal-verification)). The agent passes it
(`merged`) or blocks it with the gaps and the tasks it proposes; it never moves it any other way. An empty goal has
no children to work its status out from, so it keeps the status it was given, and is picked in `queued` or
`planning` to be planned, as below.

### Planning an empty goal

An empty goal is planned and filed, never built: its status is only ever `initial`, `queued`, `planning`, `blocked`
or `closed`. The agent that picks it moves it from `queued` to `planning` and reads its whole activity. Whether to
propose or to file is read from that activity, not judged:

- **No human queue since the last block.** On the first pass, or when the goal was never blocked, the agent proposes
  the tasks it would file and blocks the goal with that proposal in the block comment. It always blocks with a
  proposal before it files anything.
- **A human queued it after its latest block.** The goal's latest `block` event is followed by a `queue` event made
  by a human. After it comments its summary, the agent files the tasks the discussion in the comments settled: one
  `card_file_tree` call per root of the settled proposal, back to back with nothing in between, each with the goal
  as its `parent`; the first call ends its pick. When the comments still leave a question open, it blocks again with
  a revised proposal instead.

Between the passes, a human discusses the proposal in comments and queues the goal again: either unblock it to
`queued`, which logs a `queue` event by that human, or unblock it to `initial` and queue it later. An empty goal
leaves `blocked` only for `queued` or `initial`.

Filing a card beneath an empty goal ends its pick: its stored status goes back to `initial` and, from then on, its
status follows its cards like any other epic or story. The holder therefore files last and does not touch the goal
again. A card filed beneath it by anyone else, a human or another agent, ends its planning the same way.
The agent's steps are the protocol's [Goal planning](../skill/cardout/references/protocol.md#goal-planning).

The other way round, an epic or story whose last card is moved to another parent becomes an empty goal: its status
resets to `initial`, unless it is `closed`, and it is queued again to be planned.

One card has one holder. Only the holder moves the card to another status and leaves work comments on it, so the
holder is the one who takes a card from `queued` to `planning` when it starts shaping the approach. Five moves
need no holder:

| Move                                                                               | Made by              |
| ---------------------------------------------------------------------------------- | -------------------- |
| Queue or unqueue a card nobody holds                                               | A human or agent     |
| Close a card, at any time                                                          | A human              |
| Move a card out of `blocked`                                                       | A human              |
| File a card beneath an empty goal, which resets it to `initial` and drops its pick | A human or any agent |
| Mark a card `merged`, or `blocked` when a passed card never lands                  | The merge check      |

Two writes that move nothing need no holder either. Any agent may [reply](mcp.md#replying) on a card that is not
`closed`, which leaves its pick and handle time alone. An agent may also change the subject, summary or acceptance criteria
of an `initial` or `queued` card nobody holds, once the user accepts the change (see [Editing cards](mcp.md#editing-cards)).

Moving a card to `blocked`, and reaching `merged` or `closed`, clears the pick. So does a
[handover](#steps-and-handover).

A pick also hands the agent a `pick_token`, shown only once. The holder presents it on every move, comment, renewal
and release of the card; without it, or with a wrong one, the move is refused, so a second session that reuses the
agent's name cannot act as the holder. Clearing the pick voids the token, and the next pick issues a new one. A card
picked before the server issued pick tokens has none, so after an upgrade its holder cannot act on it: wait for its
handle time to run out, then pick the card again (see [Pick tokens](mcp.md#pick-tokens)). Humans on the board need no
token. How an agent picks, holds and renews a card is the protocol's
[Picking and holding](../skill/cardout/references/protocol.md#picking-and-holding).

Each time the holder moves a card to a new status, it **leaves a comment** on the card: what it did and what comes
next. The comments make the activity log readable as a story, so a human can follow the work without asking the
agent, and the next agent to pick the card can carry on from where the last one stopped.

### Steps and handover

The repository or the card can say which agent and model work each [step](cards.md#steps) of a card. The statuses and the
moves stay the same. What changes is who may pick the card, and who holds it after a move:

| Move                             | Skills checked     | Who holds the card afterwards                     |
| -------------------------------- | ------------------ | ------------------------------------------------- |
| `queued` to `planning`           | None               | The same agent: both are the plan step.           |
| `planning` to `processing`       | The plan step's    | The same agent, or nobody when it is handed over. |
| `processing` to `verifying`      | The process step's | The same agent, or nobody when it is handed over. |
| `verifying` back to `processing` | None               | The same agent, or nobody when it is handed over. |
| `verifying`, the card passes     | The verify step's  | The same agent, which lands it.                   |

- **A handover** happens when a move takes the card into a step for another agent or model, and the holder does not match
  it. The move ends the holder's pick, and the activity log says so, such as
  `Handed over: the verify step is for codex agents`. The next agent finds the card in its own queue and picks it.
- **The branch travels with the card.** The next agent may be on another machine. So a card with no recorded branch is not
  handed over into `verifying`, except a [routine task](#routine-tasks): the move is refused until the holder pushes the
  branch and records it.
- **Skills are checked on the way out.** When a step lists skills, the server refuses to let the card leave it until the
  agent reports every one of them. Failing, blocking, closing and releasing a card need no skills.
- **A passed card is in no step.** The agent that passed it lands it.
- **Nobody is assigned instead.** A card whose step is for an agent that is not running stays where it is, with no holder
  and no time limit. See
  [what to do then](agents.md#when-a-card-waits-for-an-agent-that-is-not-running).

A worked example is in [Agents](agents.md#a-card-worked-by-several-agents), and the exact calls and errors are in
[MCP](mcp.md#steps). What an agent does at a handover is the protocol's
[Working a card](../skill/cardout/references/protocol.md#working-a-card).

## Dependencies

A task or bug can **depend on** other tasks or bugs of the same repository: its `dependsOn` lists their keys. The
server dispatches cards by these dependencies, not by rank, so a card a human dragged above the card it needs still
waits for it.

- **When a dependency counts as done.** A dependency is satisfied once it has **passed** (`verifying` with
  `passedAt`) or `merged`. Passed is enough because the next card can be stacked on its unlanded branch (see
  [Stacked cards](#stacked-cards)); the merge check then waits for the base.
- **What waits.** An `initial` or `queued` card with an unsatisfied dependency shows it in `waitingOn`. `card_wait`
  leaves such a card out, and picking it answers `forbidden` (`<key> waits on <deps>`). A card that has already
  started (`planning` or later) is not held back. The board's [Dependencies view](board.md#dependencies-view) draws
  what waits on what.
- **A closed dependency.** Closed having neither passed nor merged, it never passes, so the card keeps waiting in
  `queued` and is never dispatched; the card lists it in `closedDeps`, and the board shows the reason. A human
  removes or replaces the dependency. A dependency closed after it passed or merged, such as by the board's "Close
  all merged cards", is done and no longer holds the card back.
- **Setting it.** On filing (`card_file`, each `card_file_tree` node), by the holder with `card_link`
  `depends_on`, or by a human on the board's card edit form or `PATCH` `dependsOn`. Each dependency must exist, be in
  the same repository, be another task or bug, not be `closed` or a [routine task](#routine-tasks), and no chain of
  dependencies may loop. A card has at
  most 50, and those of a `merged` or `closed` card no longer change.

`dependsOn` decides **when** a card is dispatched; `stackedOn` records **what git base** its branch is built on.
The coordinator derives the base from the dependencies: a card whose one unmerged dependency has passed is stacked on
it, and the holder records that with `card_link` `stacked_on` (see the protocol's
[Base from dependencies](../skill/cardout/references/protocol.md#base-from-dependencies)).

## Routine tasks

A **routine task** is a recurring job, such as handling the week's Dependabot pull requests: one card that is worked
again and again, one round at a time, instead of a new card each week. Its `routine` is `true`, and `round` counts the
rounds it has finished so far.

```text
initial ──> queued ──> ... ──> verifying ──card_pass──> passed ──merge check──> merged
   ^                                                      │                       │
   │                                            no branch, no PR                  │
   └───────────────── reinit, round + 1 <─────────────────┴───────────────────────┘
```

- **Only a task.** Mark it when you file it (the board's create form, `routine` on `POST /api/v1/repos/:hash/cards`,
  `card_file` or a `card_file_tree` node) or later (the card edit form, `PATCH /api/v1/cards/:key`). `routine` on an
  epic, story or bug, or a change of type on a routine card, answers `invalid`. No status or board column is added.
- **A round** runs the main flow like any task: queued, picked, planned, built, verified and passed. It ends when the
  merge check finds its commit, after the usual `merge` event, or at `card_pass` when the card has neither a branch
  nor a pull request (a round that changed nothing in git).
- **Starting over.** When a round ends, the server moves the card back to `initial` and clears what the round left
  behind: `branch`, `pr`, `passedAt`, `reviewRounds`, `verifyFailures`, `mergeChecks`, `verifyBase`, `stackedOn`
  and the pick. It logs a `reinit` event and adds one to `round`. The activity log stays on the same card, so every
  round's history is in one place.
- **The next round** starts when a human queues the card again; there is no re-init button. To stop the routine,
  close the card.
- **Nothing waits on it.** A routine card never stays `merged`, so a card waiting on it would wait forever:
  `depends_on` or `stacked_on` naming a routine card answers `invalid`, and a card another card depends on or is
  stacked on cannot be made routine. A coordinator therefore never stacks the next card of a group on a routine
  card's branch: that card starts from a fresh `origin/<default>` once the routine card has passed.
- **Its parent.** An epic's or story's status counts a routine card like any task: `queued` while a round runs, and
  `initial` between rounds once every other card beneath it is `merged` or `closed`. While a routine card is open,
  its parent never reaches `verifying` or `merged`; when every card beneath it is closed, the parent is `closed`.

How an agent works a round is the protocol's
[Routine tasks](../skill/cardout/references/protocol.md#routine-tasks).

## Handle time

A picked card has a **handle time**: how long the holder may hold it without acting on it. Every move and every
comment by the holder renews the handle time, so an agent that keeps working keeps the card. Each repository sets
its own handle time in its [repository rules](repo-rules.md), 30 minutes by default.

Long work, such as a slow build or test run, may go a while without a move or a comment. The holder then renews
the handle time on its own (`card_renew` in [MCP](mcp.md)), without touching the card's status. A holder that wants
to stop early gives the card back (`card_release`), and the card stays in its status for the next agent.

When the handle time runs out, CardOut clears the pick label:

| What             | After the handle time runs out                                        |
| ---------------- | --------------------------------------------------------------------- |
| **Status**       | Unchanged: the card stays in the status it is in.                     |
| **Pick label**   | Cleared, with no event in the activity log.                           |
| **Former agent** | No longer the holder: it cannot move the card or comment as one.      |
| **Next agent**   | Any agent the card is for can pick it and carry on from the comments. |

No card stays stuck behind an agent that stopped, crashed or lost its connection, so nothing in the backlog
starves. Several agents may work at once, each on its own card; the pick keeps every card to one holder, and the
pick and the handle time let a later session take over a card that an agent left behind.

## Merged comes from git

Git is the single source of truth for `merged`, and the CardOut server checks it. A card becomes `merged` when it
passed verification in `verifying` and a commit carrying its key as a commit trailer, such as
`Cardout: CO-3F9A1B2C-42`, has since landed on the repository's default branch.

- **The server checks, not the agent.** The server reads the default branch itself, the same way it reads the
  [repository rules](repo-rules.md#which-rules-are-in-force), and marks the card. No agent reports merges.
- **Only commits after `verifying` count.** When a card first moves to `verifying`, the server records the default
  branch's head. Only a commit that lands after that point counts for the card, so an earlier pull request for the
  same card does not. Move a card to `verifying` before its work is merged; a pull request merged before then is
  missed, and the card ends up `blocked`. A card that comes back to `verifying`, after a failed verification, review
  changes or a human unblocking it, keeps that point, so a commit that landed in between still counts. A routine
  task's next round records a new one.
- **Any way of merging works.** A direct push, a merged pull request or a squash all count, as long as the commit
  on the default branch carries the key.
- **Only passed cards are checked.** A card in `initial`, `queued`, `planning` or `processing`, or in `verifying`
  before it passed, is never marked `merged`, even when its commit has landed. A `closed` card is never handled
  again, and a `blocked` card waits for a human, except one blocked with cause `rules_change` (see
  [A rules change waits for a human](#a-rules-change-waits-for-a-human)).

Passing verification does not make a card merged. The holder comments that the card passed, and the card stays in
`verifying` until its commit is on the default branch, which leaves room for a review, by a human or another
agent, before the work lands. A reviewer who wants changes says so in a comment, and the holder moves the card back
to `processing`. If the pick expires in the meantime, the next agent to pick the card reads the comments: when no
change was asked for since the pass, it leaves the card to the merge check and does not redo work that already
passed.

A card that passed does not wait forever. The server checks it a limited number of times, at most once per
interval, and both come from the [repository rules](repo-rules.md): for example at most every 15 minutes, 5 times.
A check the server cannot make, because it cannot read the repository, is not counted, so a card is never blocked
while nobody could check it; the board shows the repository as unreadable instead. When a human moves a card out of
`blocked`, its pass, its check count, its failed verifications and its review rounds are cleared, so a card
returned to `verifying` is verified and passed again, then gets the full number of checks.

| Merge check result                 | What happens to the card                                                       |
| ---------------------------------- | ------------------------------------------------------------------------------ |
| The commit has landed              | The card becomes `merged`.                                                     |
| The last check still finds nothing | The card moves to `blocked`, with a comment saying it passed but never landed. |

The merge check's changes are written to the activity log as the system actor `merge-check`. A card that never
lands is handed to a human the same way a card whose verification keeps failing is. What an agent does around the
merge check is the protocol's [Merge check](../skill/cardout/references/protocol.md#merge-check).

### Stacked cards

A card can be stacked on another task or bug of the same repository when its branch is built on that card's branch
before it lands, never on a [routine task](#routine-tasks). The holder records the base with `card_link`
`stacked_on`, and the card shows it as `stackedOn`; the board's card view links to the base.

- **The merge check waits for the base.** While the base is not `merged`, the stacked card is not checked, counts no
  check and its next check does not move, however long the base takes to land. The board marks the merge check as
  paused.
- **The count starts over.** When the base becomes `merged`, every passed card stacked on it gets the full number of
  checks again, starting at once.
- **A landed base does not block.** When the base is closed, or unblocked to `closed`, the server first reads the
  default branch for a commit carrying the base's key, from the base's creation on, whatever its `verifyBase`. When
  one is there, the base's work has landed: the open cards stacked on it go on, and the passed ones start their
  merge checks over at once, as when the base merges.
- **A base closed before it lands blocks.** Otherwise, or when the default branch cannot be read, the open cards
  stacked on it move to `blocked` with cause `base_closed` and a comment naming the base and saying the board did
  not see it land on the default branch; nothing is rebased for them. On the Blocked page, a human clears such a
  card's stack and unblocks it with one reply, or closes it.

The old tip of the base branch, which a rebase needs, stays in the stacked card's `stacked on <key> at <sha>`
comment: `stackedOn` names the base card, not a commit. How an agent stacks and restacks a card is the protocol's
[Stack and restack](../skill/cardout/references/protocol.md#stack-and-restack).

### A rules change waits for a human

A pull request that changes `.cardout.yaml` or `.cardout.yml` never lands by an agent, even with `agents.auto_merge`
on. Before it merges, the agent runs the skill's rules file guard; when the guard finds a rules file (or cannot read
the whole file list), the agent leaves the pull request open and blocks the card with cause `rules_change`. With a
GitHub App, its `cardout/guard` commit status also fails on that pull request (see
[Rules file guard](modes.md#rules-file-guard)). The agent's guard is the protocol's
[Rules file guard](../skill/cardout/references/protocol.md#rules-file-guard).

1. The card shows on the Blocked page under **Needs a decision**, labeled **Rules change to review**, with the
   agent's note naming each rules file the pull request changes.
2. A human reviews the pull request on GitHub and, when the change is wanted, merges it there; with `cardout/guard`
   required, that takes a bypass.
3. The merge check keeps checking a card blocked with `rules_change` on every check, without counting checks. Once a
   commit carrying its key lands on the default branch after its `verifyBase`, it marks the card `merged` and clears
   its `blockCause`. Nobody moves the card by hand.

A human who does not want the change closes the pull request and closes the card, or moves it out of `blocked` to
have it reworked. A card blocked with any other cause is not checked.

## Review asks for changes

A reviewer, a person or a pull request checker, may ask for changes on a passed card's pull request ("Request
changes", `reviewDecision` `CHANGES_REQUESTED`). The agent does not change the work in place: it hands the card
back. It comments on the card, moves it from `verifying` to `processing` with `card_status` and `changes_requested`
(see [MCP](mcp.md)), and releases it, unless the move already [handed it over](#steps-and-handover). The next agent
to pick it reads the reviews and makes the changes on the same branch and pull request, then verifies and passes it
again. The agent's steps are the protocol's
[Review changes](../skill/cardout/references/protocol.md#review-changes).

The server counts these hand-backs in the card's `reviewRounds`, apart from its failed verifications. The round that
reaches the repository's `blocked.max_review_rounds` (default 3, see [Repository rules](repo-rules.md)) moves the
card to `blocked` instead, with a comment saying the limit is reached, so a human decides what happens next.
Agents detect reviews themselves; the server does not read them.

## Blocked always needs a human

`blocked` is the one status an agent can enter but never leave. Only a human takes a card out of it: the human
moves the card to any status except `merged` and leaves a comment. A blocked epic or story with cards beneath it
failed its goal verification: the human moves it to `verifying` for another check or to `merged` to accept it, files
the tasks that close its gaps beneath it (it reopens, and is `verifying` again once they have ended), or closes it. A
blocked empty goal waits on its task proposal: the human moves it to `queued` or `initial` (see
[Planning an empty goal](#planning-an-empty-goal)), or closes it.

An agent holding a card may move it to `blocked` from `queued`, `planning`, `processing` or `verifying`, and the
merge check moves a passed card there when it never lands. The pick is cleared either way. A card becomes blocked
when:

| Reason                         | Example                                                                           |
| ------------------------------ | --------------------------------------------------------------------------------- |
| **Verification keeps failing** | The work fails verification as many times as the repository allows.               |
| **The work never lands**       | The card passed verification, but the last merge check still finds no commit.     |
| **Reviews ask for changes**    | Its pull request got "Request changes" as many times as the repository allows.    |
| **The card is incomplete**     | The repository requires acceptance criteria, and the card has none.               |
| **The agent needs a decision** | The work depends on a choice only a human can make, or on access the agent lacks. |
| **The rules file changes**     | Its pull request changes the rules file, so a human must review it.               |

The repository decides which of these rules apply and how strict they are (see [Repository rules](repo-rules.md)).
The agent follows those rules and sets `blocked` itself, leaving a note in the activity log saying what it needs,
so the human who takes the card on knows where to start. The cause each block sends is the protocol's
[Block cause](../skill/cardout/references/protocol.md#block-cause).

There is no other way out. A blocked card stays `blocked` even when a commit carrying its key lands on the default
branch, except a card blocked with `rules_change`, which the merge check marks `merged` once a human lands its pull
request (see [A rules change waits for a human](#a-rules-change-waits-for-a-human)). A human who moves it back to
`verifying` starts it over there: the server keeps the default branch's head it recorded when the card first
entered `verifying`, and once the card passes again, a commit that landed after that point marks it `merged`, even
one that landed while the card was blocked.

This keeps agents honest: when an agent cannot solve a problem, it stops and asks instead of guessing its way
past it.
