# Lifecycle

```text
initial ──> queued ──> planning ──> processing ──> verifying ──> merged
                                        ^              │
                                        └── fails ─────┘
```

`queued` is the approval to work a card: a human or any agent queues it, and agents pick only from there. Off the
main flow: `blocked` (needs a human; an agent can enter it but never leave it) and `closed` (final, ends the
card). `merged` is final for agents (only a human on the board may close a merged card; `card_close` on one
answers `forbidden`), and comes only from git: the server's merge check reads the default branch
and marks a passed card `merged` once a commit with its key lands after the card moved to `verifying`. No tool sets
it.

## Epics and stories

An epic's or story's status is derived from its children: `initial`, `queued` while any child has started, `closed`
when every child is closed. Once every child has ended (`merged` or `closed`) and one merged, it is `verifying`, not
`merged`: its own acceptance criteria wait for a **goal verification**. A story verifies first; an epic is
`verifying` only once every story beneath it is `merged` or `closed`.

```text
children working ──> verifying ──(card_pass)──> merged
                        │  ^
               card_block  └── a card filed beneath it, then ends
                        v      (or a human unblocks to verifying)
                     blocked ──(human)──> merged or closed
```

- An epic or story with cards beneath it is picked only while it is `verifying`, for its goal verification (task
  `verify-goal`); any other pick returns `forbidden`. The pick, `pick_token`, `agent` prefix and `onMissingAc` work
  as for a task.
- `card_pass` with the evidence for each criterion makes it `merged`; no merge check runs for it.
- `card_block` makes it `blocked`, with the unmet criteria, their gaps and the proposed tasks in the text; nothing is
  filed automatically. `card_fail` and `card_status` on an epic or story answer `invalid`.
- Filing a card beneath a `verifying`, `blocked` or `merged` epic or story (or above it in the tree) reopens it: it
  derives its status from its children again, and is `verifying` once they have ended.
- A human may unblock a blocked epic or story to `verifying` or `merged`, or close it, after which nothing can be
  filed under it. An epic or story that was `merged` before goal verification existed stays `merged`.

## Empty goals

An epic or story with no cards beneath it at all (a closed card counts) is an **empty goal**: it keeps the status
it was given, `initial`, `queued`, `planning`, `blocked` or `closed`, and is planned and filed, never built.

```text
initial ──> queued ──> planning ──(card_block, proposal)──> blocked ──(human)──> queued or initial
                          │
                          └──(card_file_tree beneath it)──> initial, then follows its cards
```

- It is queued and unqueued like a task, and picked in `queued` or `planning` for its planning (task `plan-goal`).
  The holder moves it with `card_status` only from `queued` to `planning`; `processing` answers `invalid`, and
  `card_pass` and `card_fail` are refused.
- Which pass it is on is read from the activity: when the goal's latest `block` event is followed by a `queue`
  event by a human, the holder files the tasks the discussion settled (or, if the comments leave a question open,
  blocks again with a revised proposal); otherwise it proposes the tasks as `card_file_tree` JSON and blocks.
- A human unblocks it to `queued`, which logs a `queue` event by that human, or to `initial`.
- Filing a card beneath it, by anyone, resets it to `initial` and drops its pick: the holder comments its summary
  first, files last, and does not touch the goal again.

## Picking and holding

- `mcp__cardout__card_pick` makes you the **holder** of a task or bug in `queued` to `verifying`, or of a
  `verifying` epic or story, or of an empty goal in `queued` or `planning`, that nobody holds.
  The status does not change; an `initial` card returns `forbidden` (queue it first). A `conflict` means someone
  holds it: skip the card. A card whose `agent` is set is only for agents whose name starts with it; any other pick
  returns `forbidden` (`<key> is for <agent> agents`): skip the card.
- A successful pick returns a `pick_token`, the holder's proof. Every holder tool takes it as `pick_token`; a missing
  or wrong one answers `forbidden`, even under the holder's agent name. Keep it only in the context of the agent that
  picked: never in card text, a commit, a pull request, a file or a message, and never pass it to another agent. Each
  pick issues a new token; ending the pick (release, block, close, merge, expiry) voids it.
- A pick made before the server issued pick tokens has none, so no holder tool works on it: wait for its handle time
  to run out, then pick the card again and use the new token.
- A card whose `dependsOn` names cards that have neither passed (`verifying` with `passedAt`) nor `merged` lists
  them in `waitingOn` while it is `initial` or `queued`: its pick returns `forbidden` (`<key> waits on <deps>`) and
  `mcp__cardout__card_wait` leaves it out, whatever its rank. A closed dependency (`closedDeps`) keeps it waiting
  until a human changes its dependencies. `depends_on` is set on `card_file`, `card_file_tree` or `card_link`.
- When the rules require acceptance criteria and the card in `queued` has none, the pick returns the card
  `blocked` and you hold nothing. Move on.
- The holder's first move is `queued` → `planning`. Only the holder moves the card or comments on it as its
  worker. Every holder move and comment renews the pick.
- A pick expires after the handle time with no holder action. The card keeps its status, and any agent may pick it
  and carry on from its comments. After expiry your writes return `forbidden`.
- A human may close any card at any time. A write that returns `forbidden` on a card you were working: read it with
  `mcp__cardout__card_get`; if it is `closed` or no longer yours, stop working it.

## Which tool moves what

Every `holder` tool also takes the `pick_token` from your pick.

Queueing an epic or story orders the cards it queues by their `depends_on` within that batch, in the batch's own
board positions, logging a `reorder` event on each card that moves; a dependency cycle within the batch returns
`invalid` naming its keys and queues nothing. Queueing one task or bug never reorders.

| Tool                         | Who       | Effect                                                                 |
| ---------------------------- | --------- | ---------------------------------------------------------------------- |
| `mcp__cardout__card_queue`   | any agent | `initial` → `queued`; on an epic/story, every `initial` task/bug.      |
|                              |           | An empty goal: itself.                                                 |
| `mcp__cardout__card_unqueue` | any agent | Unpicked `queued` → `initial`; on an epic/story, every such task/bug.  |
|                              |           | An empty goal: itself.                                                 |
| `mcp__cardout__card_pick`    | any agent | Hold the card. Status unchanged (or `blocked` for missing AC).         |
| `mcp__cardout__card_status`  | holder    | Next status with a comment; back to `processing` on a change request.  |
| `mcp__cardout__card_comment` | holder    | Leave a work note. Renews the pick.                                    |
| `mcp__cardout__card_renew`   | holder    | Renew the pick without a move or comment.                              |
| `mcp__cardout__card_fail`    | holder    | Verification failed: back to `processing`; `blocked` at `maxRetries`.  |
| `mcp__cardout__card_status`  | holder    | With `changes_requested` `true`: `verifying` → `processing` after a    |
| (`changes_requested`)        |           | review asked for changes; `blocked` at `maxReviewRounds`.              |
| `mcp__cardout__card_pass`    | holder    | Verification passed. Stays `verifying`; the server's merge check runs. |
|                              |           | An epic or story: `merged`.                                            |
| `mcp__cardout__card_block`   | holder    | Hand the card to a human with what it needs. Clears the pick.          |
|                              |           | Optional `cause`: see [Block cause](#block-cause).                     |
| `mcp__cardout__card_close`   | holder    | End a card that is no longer needed, saying why. Clears the pick.      |
| `mcp__cardout__card_release` | holder    | Let go of the card, with an optional note. Status unchanged.           |
| `mcp__cardout__card_link`    | holder    | Record the branch, pull request, `stacked_on` base and `depends_on`.   |

Reading needs no holder: `mcp__cardout__card_list` (`repo`, `status?`, `type?`, `parent?`, in board order),
`mcp__cardout__card_get` (`key`, with activity and comments), `mcp__cardout__card_tree` (`key`),
`mcp__cardout__card_wait` (`repo`, `exclude?`, `timeout_seconds?`: waits up to 120 s for unpicked `queued` to
`verifying` tasks and bugs not in `exclude`; with `goals` `true` also unpicked `verifying` epics and stories; with
`plan` `true` also unpicked empty goals in `queued` or `planning`; an empty list on timeout).
`auto` passes `timeout_seconds` 25: the MCP client times out on 60 or more.

There is no tool to reorder, unblock or edit a card: those are for humans on the board.

## Merge check

The server runs it; no agent reports merges.

- When a card moves to `verifying`, the server records the default branch's head. Only commits that reach the
  default branch after that point count for the card, so earlier pull requests for the same card do not.
- After `card_pass`, the server reads the default branch every `mergeIntervalMinutes` for a commit carrying
  `<trailer>: CO-<REPO-HASH>-<ID>`. Found: the card is `merged`. Not found after `mergeLimit` checks: `blocked`.
- A pull request that merges before the card reaches `verifying` is missed, and the card ends up `blocked`. Move to
  `verifying` first, then merge.
- When the server cannot read the repository (`repo.readStatus` is `unreadable`), no check is counted and the card
  waits; the board shows the repository as unreadable.

## Review changes

A reviewer may ask for changes on a passed card's pull request (`reviewDecision` `CHANGES_REQUESTED`). Its holder
hands the card back instead of changing the work in place: `card_status` to `processing` with `changes_requested`
`true`, then `card_release` (`references/working-a-card.md`, Hand back). The server counts it in the card's
`reviewRounds`, apart from its failed verifications (`verifyFailures`); the round that reaches `maxReviewRounds`
blocks the card instead, saying the limit is reached. A human unblocking the card sets both counts back to zero.
The next agent that picks the card reads the reviews and makes the changes on the same branch and pull request.

## Block cause

A blocked card stores why it waits on a human, as its `blockCause`. An agent's `mcp__cardout__card_block` sends
`cause` `question`, `proposal`, `gaps`, `agent_failed` or `rules_change`; which one is in
`references/working-a-card.md`, Block cause. A block without `cause` records `unknown`. The server sets
`retry_limit`, `merge_limit`, `review_limit`,
`missing_ac` and `base_closed` itself, when its own rules block a card; an agent never sends them, and the block
answers `invalid` for them or any other value. A card blocked with `rules_change` stays in the merge check, which
marks it `merged` once its trailer lands after its `verifyBase`.

## Errors

A tool error reads `<code>: <message>`:

| Code         | Meaning                                                  | Do                                   |
| ------------ | -------------------------------------------------------- | ------------------------------------ |
| `invalid`    | A bad input or a move the lifecycle does not allow.      | Fix the call; do not retry blindly.  |
| `not_found`  | No such repository or card.                              | Check the key and repository hash.   |
| `forbidden`  | Not the holder, not queued, closed parent, an epic/story | Re-read the card; stop if not yours. |
|              | that is not `verifying` nor an empty goal to plan.       |                                      |
| `conflict`   | Someone holds the card, or the repository URL exists.    | Skip the card; use the named repo.   |
| `cross_repo` | A parent from another repository.                        | Use a parent in the same repository. |

On a holder tool, `forbidden` also means a wrong `pick_token`: send the one your pick returned, unchanged.
