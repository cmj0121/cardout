# Lifecycle

English | [繁體中文](lifecycle.zh-TW.md)

Every card moves through a fixed set of statuses, from the moment it is filed until its work lands in git or it
is no longer needed. The status tells everyone, at a glance, where a card stands and who it is waiting on.

## The main flow

```text
┌─────────┐   starts   ┌──────────┐  approach set  ┌────────────┐  work built  ┌───────────┐  lands  ┌────────┐
│ initial │ ─────────> │ planning │ ─────────────> │ processing │ ───────────> │ verifying │ ──────> │ merged │
└─────────┘            └──────────┘                └────────────┘ <─────────── └───────────┘         └────────┘
                                                                     fails
```

| Status       | What is happening                                        | Waiting on                               |
| ------------ | -------------------------------------------------------- | ---------------------------------------- |
| `initial`    | Filed, and sitting in the backlog in its priority order. | The holder, or the next agent to pick it |
| `planning`   | The holder is shaping the approach.                      | The holder, or the next agent to pick it |
| `processing` | The holder is building the work on the card's branch.    | The holder, or the next agent to pick it |
| `verifying`  | The work is checked against the criteria and repo rules. | The holder, or the next agent to pick it |
| `merged`     | Its commit, carrying the card's key, has landed.         | Nobody                                   |

A card in `initial`, `planning`, `processing` or `verifying` is held by at most one agent. It waits on the holder,
or on the next agent to pick it when nobody holds it.

## Off the main flow

Two more statuses sit outside the main flow:

| Status    | What it means                                 | Who sets it                    | Way out              |
| --------- | --------------------------------------------- | ------------------------------ | -------------------- |
| `blocked` | The card cannot move forward without a human. | The holder, or the merge check | A human moves it out |
| `closed`  | The card ends unmerged: no longer needed.     | A human, or the holder         | None: it is final    |

`blocked` is the only status that needs a human. Everything else an agent can do: plan, build, verify and close.
The check in `verifying` is done by the holder. Humans take part through review comments: anyone may comment on a
card at any time, and the holder, or the next agent to pick the card, reads the comments and moves the card.

`merged` and `closed` are both final. A card that reaches either one stays there, and its activity log keeps the
full record of how it got there.

## Transitions

| From                          | To           | When                                                               |
| ----------------------------- | ------------ | ------------------------------------------------------------------ |
| `initial`                     | `planning`   | The holder starts shaping the approach.                            |
| `planning`                    | `processing` | The holder has settled on an approach.                             |
| `processing`                  | `verifying`  | The holder has built the work.                                     |
| `verifying`                   | `processing` | Verification fails, and the holder goes back to fix the work.      |
| `verifying`, passed           | `merged`     | The merge check finds a commit carrying the card's key.            |
| `initial`                     | `blocked`    | The repository requires acceptance criteria and the card has none. |
| `initial` through `verifying` | `blocked`    | The holder cannot go on alone, following the repo rules.           |
| `verifying`                   | `blocked`    | The card passed, but the last merge check still finds no commit.   |
| `blocked`                     | any status   | A human resolves it, comments and moves it; never to `merged`.     |
| any status except `merged`    | `closed`     | A human, or the holder, ends it with a comment saying why.         |

A card that lacks required acceptance criteria is blocked by the first agent to pick it, before any work starts.

A human can close a card at any time, from any status except `merged`, when it is no longer needed. That includes a
card an agent holds: the pick is cleared, and the former holder stops working the card.

Every transition is written to the card's activity log, with who made it and why.

## Picking and moving cards

An agent **picks** a card to hold it. Picking does not change the card's status: the card stays where it is and
shows a label, "picked at `<time>` by `<agent>`". The agent named on the label is the card's **holder**.

| Status                                           | Pick                                              |
| ------------------------------------------------ | ------------------------------------------------- |
| `initial`, `planning`, `processing`, `verifying` | Any agent can pick the card when nobody holds it. |
| `blocked`, `merged`, `closed`                    | The card carries no pick.                         |

Only tasks and bugs are picked. An epic or story is never picked or held: its status is worked out from its
children each time it is read, unless a human closed it (see [Cards](cards.md#epic-and-story-status)).

One card has one holder. Only the holder moves the card to another status and leaves work comments on it, so the
holder is the one who takes a card from `initial` to `planning` when it starts shaping the approach. Three moves
need no holder:

| Move                                                              | Made by         |
| ----------------------------------------------------------------- | --------------- |
| Close a card, at any time                                         | A human         |
| Move a card out of `blocked`                                      | A human         |
| Mark a card `merged`, or `blocked` when a passed card never lands | The merge check |

Moving a card to `blocked`, and reaching `merged` or `closed`, clears the pick.

Each time the holder moves a card to a new status, it **leaves a comment** on the card: what it did and what comes
next. The comments make the activity log readable as a story, so a human can follow the work without asking the
agent, and the next agent to pick the card can carry on from where the last one stopped.

## Handle time

A picked card has a **handle time**: how long the holder may hold it without acting on it. Every move and every
comment by the holder renews the handle time, so an agent that keeps working keeps the card. Each repository sets
its own handle time in its [repository rules](repo-rules.md), 30 minutes by default.

Long work, such as a slow build or test run, may go a while without a move or a comment. The holder then renews
the handle time on its own (`card_renew` in [MCP](mcp.md)), without touching the card's status. A holder that wants
to stop early gives the card back (`card_release`), and the card stays in its status for the next agent.

When the handle time runs out, CardOut clears the pick label:

| What             | After the handle time runs out                                         |
| ---------------- | ---------------------------------------------------------------------- |
| **Status**       | Unchanged: the card stays in the status it is in.                      |
| **Pick label**   | Cleared, and the clearing is written to the activity log.              |
| **Former agent** | No longer the holder: it cannot move the card or comment as one.       |
| **Next agent**   | Any agent can pick the card and carry on from the comments left on it. |

No card stays stuck behind an agent that stopped, crashed or lost its connection, so nothing in the backlog
starves. Several agents may work at once, each on its own card; the pick keeps every card to one holder, and the
pick and the handle time let a later session take over a card that an agent left behind.

## Merged comes from git

Git is the single source of truth for `merged`, and the CardOut server checks it. A card becomes `merged` when it
passed verification in `verifying` and a commit carrying its key as a commit trailer, such as
`Cardout: CO-3F9A1B2C-42`, has since landed on the repository's default branch.

- **The server checks, not the agent.** The server reads the default branch itself, the same way it reads the
  [repository rules](repo-rules.md#which-rules-are-in-force), and marks the card. No agent reports merges.
- **Only commits after `verifying` count.** When a card moves to `verifying`, the server records the default
  branch's head. Only a commit that lands after that point counts for the card, so an earlier pull request for the
  same card does not. Move a card to `verifying` before its work is merged; a pull request merged before then is
  missed, and the card ends up `blocked`.
- **Any way of merging works.** A direct push, a merged pull request or a squash all count, as long as the commit
  on the default branch carries the key.
- **Only passed cards are checked.** A card in `initial`, `planning` or `processing`, or in `verifying` before it
  passed, is never marked `merged`, even when its commit has landed. A `closed` card is never handled again, and a
  `blocked` card waits for a human.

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
`blocked`, its pass and its check count are cleared, so a card returned to `verifying` is verified and passed
again, then gets the full number of checks.

| Merge check result                 | What happens to the card                                                       |
| ---------------------------------- | ------------------------------------------------------------------------------ |
| The commit has landed              | The card becomes `merged`.                                                     |
| The last check still finds nothing | The card moves to `blocked`, with a comment saying it passed but never landed. |

The merge check's changes are written to the activity log as the system actor `merge-check`. A card that never
lands is handed to a human the same way a card whose verification keeps failing is.

## Blocked always needs a human

`blocked` is the one status an agent can enter but never leave. Only a human takes a card out of it: the human
moves the card to any status except `merged` and leaves a comment.

An agent holding a card may move it to `blocked` from `initial`, `planning`, `processing` or `verifying`, and the
merge check moves a passed card there when it never lands. The pick is cleared either way. A card becomes blocked
when:

| Reason                         | Example                                                                           |
| ------------------------------ | --------------------------------------------------------------------------------- |
| **Verification keeps failing** | The work fails verification more times than the repository allows.                |
| **The work never lands**       | The card passed verification, but the last merge check still finds no commit.     |
| **The card is incomplete**     | The repository requires acceptance criteria, and the card has none.               |
| **The agent needs a decision** | The work depends on a choice only a human can make, or on access the agent lacks. |

The repository decides which of these rules apply and how strict they are (see [Repository rules](repo-rules.md)).
The agent follows those rules and sets `blocked` itself, leaving a note in the activity log saying what it needs,
so the human who takes the card on knows where to start.

There is no other way out. A blocked card stays `blocked` even when a commit carrying its key lands on the default
branch. A human who moves it back to `verifying` starts it over there: the server records the default branch's head
again, and once the card passes again, a commit that lands after that point marks it `merged`.

This keeps agents honest: when an agent cannot solve a problem, it stops and asks instead of guessing its way
past it.
