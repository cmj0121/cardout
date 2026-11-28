# Lifecycle

```text
initial ──> planning ──> processing ──> verifying ──> merged
                              ^              │
                              └── fails ─────┘
```

Off the main flow: `blocked` (needs a human; an agent can enter it but never leave it) and `closed` (final, ends the
card unmerged). `merged` is final too, and comes only from git through the merge check.

## Epics and stories

Only tasks and bugs are picked and moved. An epic's or story's status is derived from its children; picking one
returns `forbidden`. A human may close an epic or story, after which nothing can be filed under it.

## Picking and holding

- `mcp__cardout__card_pick` makes you the **holder** of a task or bug in `initial` to `verifying` that nobody holds.
  The status does not change. A `conflict` means someone holds it: skip the card.
- When the rules require acceptance criteria and the card in `initial` has none, the pick returns the card
  `blocked` and you hold nothing. Move on.
- Only the holder moves the card or comments on it as its worker. Every holder move and comment renews the pick.
- A pick expires after the handle time with no holder action. The card keeps its status, and any agent may pick it
  and carry on from its comments. After expiry your writes return `forbidden`.
- A human may close any card at any time. A write that returns `forbidden` on a card you were working: read it with
  `mcp__cardout__card_get`; if it is `closed` or no longer yours, stop working it.

## Which tool moves what

| Tool                         | Who       | Effect                                                                 |
| ---------------------------- | --------- | ---------------------------------------------------------------------- |
| `mcp__cardout__card_pick`    | any agent | Hold the card. Status unchanged (or `blocked` for missing AC).         |
| `mcp__cardout__card_status`  | holder    | Next status with a comment; back to `processing` on a change request.  |
| `mcp__cardout__card_comment` | holder    | Leave a work note. Renews the pick.                                    |
| `mcp__cardout__card_renew`   | holder    | Renew the pick without a move or comment.                              |
| `mcp__cardout__card_fail`    | holder    | Verification failed: back to `processing`; `blocked` at `maxRetries`.  |
| `mcp__cardout__card_pass`    | holder    | Verification passed. Stays `verifying`; starts the merge check clock.  |
| `mcp__cardout__card_block`   | holder    | Hand the card to a human with what it needs. Clears the pick.          |
| `mcp__cardout__card_close`   | holder    | End a card that is no longer needed, saying why. Clears the pick.      |
| `mcp__cardout__card_release` | holder    | Let go of the card, with an optional note. Status unchanged.           |
| `mcp__cardout__merge_report` | any agent | Mark landed cards `merged`; count a check for passed cards not landed. |

Reading needs no holder: `mcp__cardout__card_list` (`repo`, `status?`, `type?`, `parent?`, in board order),
`mcp__cardout__card_get` (`key`, with activity and comments), `mcp__cardout__card_tree` (`key`).

There is no tool to reorder, unblock or edit a card: those are for humans on the board.

## Errors

A tool error reads `<code>: <message>`:

| Code         | Meaning                                                  | Do                                   |
| ------------ | -------------------------------------------------------- | ------------------------------------ |
| `invalid`    | A bad input or a move the lifecycle does not allow.      | Fix the call; do not retry blindly.  |
| `not_found`  | No such repository or card.                              | Check the key and repository hash.   |
| `forbidden`  | Not the holder, an epic/story, or under a closed parent. | Re-read the card; stop if not yours. |
| `conflict`   | Someone else holds the card.                             | Skip it.                             |
| `cross_repo` | A parent from another repository.                        | Use a parent in the same repository. |
