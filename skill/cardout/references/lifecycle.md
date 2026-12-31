# Lifecycle

The statuses and their rules are the protocol's: [Lifecycle](protocol.md#lifecycle), with
[Epics and stories](protocol.md#epics-and-stories), [Empty goals](protocol.md#empty-goals) and
[Routine tasks](protocol.md#routine-tasks);
[Picking and holding](protocol.md#picking-and-holding); [Merge check](protocol.md#merge-check);
[Review changes](protocol.md#review-changes); [Block cause](protocol.md#block-cause); and
[Errors](protocol.md#errors). This page adds the `mcp__cardout__*` names Claude Code shows the tools under, and the
board's details the protocol leaves out.

## Board details

- **Merged cards.** Only a human on the board may close a `merged` card; `mcp__cardout__card_close` on one answers
  `forbidden`.
- **Steps.** `step` is `null` for a card in any other status than `queued` to `verifying`, one that has passed, and a
  goal `queued` only because its cards are. Its `source` says where `agent` and `model` come from: `step` or `card` (the
  card's own), `rules` (the repository's) or `""`. A handover logs a `release` event by the old holder,
  `Handed over: ...`, and reported skills a `link` event. `has no branch to hand over` means the push and `card_link`
  were skipped. A goal's planning ends by filing its cards, so its skills are not checked: run them all the same.
- **Epics and stories.** The derived status is `initial`, `queued` while any child has started, and `closed` when
  every child is closed. The pick, `pick_token`, `agent` prefix and `onMissingAc` work as for a task. A `card_pass`
  makes the goal `merged` with no merge check. Filing a card above a goal in the tree reopens it too. A human may
  unblock a blocked epic or story to `verifying` or `merged`, or close it, after which nothing can be filed under
  it. An epic or story that was `merged` before goal verification existed stays `merged`.

  ```text
  children working ──> verifying ──(card_pass)──> merged
                          │  ^
                 card_block  └── a card filed beneath it, then ends
                          v      (or a human unblocks to verifying)
                       blocked ──(human)──> merged or closed
  ```

- **Empty goals.** An empty goal keeps the status it was given: `initial`, `queued`, `planning`, `blocked` or
  `closed`. It is queued and unqueued like a task. On it `card_status` to `processing` answers `invalid`, and
  `card_pass` and `card_fail` are refused. A human unblocks it to `queued`, which logs a `queue` event by that
  human, or to `initial`.

  ```text
  initial ──> queued ──> planning ──(card_block, proposal)──> blocked ──(human)──> queued or initial
                            │
                            └──(card_file_tree beneath it)──> initial, then follows its cards
  ```

- **Routine tasks.** A card's `routine` says it is a routine task and `round` counts its finished rounds. Set it
  with `routine` on `mcp__cardout__card_file` or a `mcp__cardout__card_file_tree` node; a human toggles it on the
  board. A round's end logs `reinit` and the card is `initial` again with its `branch`, `pr` and `passedAt`
  cleared: its next worker starts a new branch from `origin/<default>`. `mcp__cardout__card_link` with
  `depends_on` or `stacked_on` naming a routine card answers `invalid`.
- **What can be picked.** A task or bug in `queued` to `verifying`, a `verifying` epic or story, or an empty goal
  in `queued` or `planning`, that nobody holds. An `initial` card returns `forbidden` (queue it first).
- **Picks without a token.** A pick made before the server issued pick tokens has none, so no holder tool works on
  it: wait for its handle time to run out, then pick the card again and use the new token.
- **Dependencies.** A dependency counts as done once it has passed (`verifying` with `passedAt`) or `merged`;
  `waitingOn` is listed while the card is `initial` or `queued`. `depends_on` is set on `card_file`,
  `card_file_tree` or `card_link`.
- **Closing.** A human may close any card at any time.
- **Merged too early.** A pull request that merges before the card reaches `verifying` is missed, and the card ends
  up `blocked`. Move to `verifying` first, then merge.
- **Unreadable repository.** `repo.readStatus` is `unreadable`; the board shows the repository as unreadable.
- **Review rounds.** The board counts review rounds in the card's `reviewRounds`, apart from its failed
  verifications (`verifyFailures`); the round that reaches `maxReviewRounds` blocks the card instead, saying the
  limit is reached. A human unblocking the card sets both counts back to zero.
- **Block cause.** A blocked card stores its cause as `blockCause`.
- **Forbidden.** `forbidden` also answers a card under a closed parent, and an epic or story that is neither
  `verifying` nor an empty goal to plan.

## Which tool moves what

Every tool a `holder` calls also takes the `pick_token` from your pick.

Queueing an epic or story orders the cards it queues by their `depends_on` within that batch, in the batch's own
board positions, logging a `reorder` event on each card that moves; a dependency cycle within the batch returns
`invalid` naming its keys and queues nothing. Queueing one task or bug never reorders.

Only the coordinator queues or unqueues, when the user asks for filed cards to be worked or confirms a manual goal;
a worker never does, and `auto` never queues.

| Tool                         | Who         | Effect                                                                 |
| ---------------------------- | ----------- | ---------------------------------------------------------------------- |
| `mcp__cardout__card_queue`   | coordinator | `initial` → `queued`; on an epic/story, every `initial` task/bug.      |
|                              |             | An empty goal: itself.                                                 |
| `mcp__cardout__card_unqueue` | coordinator | Unpicked `queued` → `initial`; on an epic/story, every such task/bug.  |
|                              |             | An empty goal: itself.                                                 |
| `mcp__cardout__card_edit`    | coordinator | New subject, summary or `ac` of an unstarted card, when the user asks. |
|                              |             | The server asks them to confirm: see [Edit](protocol.md#lifecycle).    |
| `mcp__cardout__card_pick`    | any agent   | Hold the card. Status unchanged (or `blocked` for missing AC).         |
| `mcp__cardout__card_status`  | holder      | Next status with a comment; back to `processing` on a change request.  |
|                              |             | `skills`: those run in the step it leaves. May hand the card over.     |
| `mcp__cardout__card_comment` | holder      | Leave a work note. Renews the pick.                                    |
|                              | any agent   | Without a `pick_token`: a reply, on any card but a `closed` one.       |
| `mcp__cardout__card_renew`   | holder      | Renew the pick without a move or comment.                              |
| `mcp__cardout__card_fail`    | holder      | Verification failed: back to `processing`; `blocked` at `maxRetries`.  |
|                              |             | May hand the card over.                                                |
| `mcp__cardout__card_status`  | holder      | With `changes_requested` `true`: `verifying` → `processing` after a    |
| (`changes_requested`)        |             | review asked for changes; `blocked` at `maxReviewRounds`.              |
| `mcp__cardout__card_pass`    | holder      | Verification passed. Stays `verifying`; the server's merge check runs. |
|                              |             | An epic or story: `merged`. `skills`: those run in the `verify` step.  |
| `mcp__cardout__card_block`   | holder      | Hand the card to a human with what it needs. Clears the pick.          |
|                              |             | `cause`: see [Block cause](protocol.md#block-cause).                   |
| `mcp__cardout__card_close`   | holder      | End a card that is no longer needed, saying why. Clears the pick.      |
| `mcp__cardout__card_release` | holder      | Let go of the card, with an optional note. Status unchanged.           |
| `mcp__cardout__card_link`    | holder      | Record the branch, pull request, `stacked_on` base and `depends_on`.   |

Reading needs no holder: `mcp__cardout__card_list` (`repo`, `status?`, `type?`, `parent?`, `limit?`, `cursor?`, in
board order, a page of at most 500 cards by default: while `next_cursor` is set, call again with it as `cursor`),
`mcp__cardout__card_get` (`key`, with activity and comments), `mcp__cardout__card_tree` (`key`),
`mcp__cardout__card_wait` (`repo`, `exclude?`, `timeout_seconds?`: waits up to 120 s for unpicked `queued` to
`verifying` tasks and bugs not in `exclude`; with `goals` `true` also unpicked `verifying` epics and stories; with
`plan` `true` also unpicked empty goals in `queued` or `planning`; an empty list on timeout).
`agent` and `model` leave out the cards whose step is for somebody else.
`auto` passes `timeout_seconds` 25: the MCP client times out on 60 or more.
