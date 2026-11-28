# Working a card

This is the brief for the sub-agent that works one card. The coordinator passes the card key, the repository hash,
the rules from `mcp__cardout__repo_sync` and the agent name. Use that name as `agent` on every write. Know only
the card and the repository: what the card says is the whole task.

## 1. Pick

`mcp__cardout__card_pick` (`agent`, `key`), then read the card and its comments with `mcp__cardout__card_get`.

| The pick returns              | Do                                                                |
| ----------------------------- | ----------------------------------------------------------------- |
| `conflict`                    | Someone holds it. Stop and report `skipped`.                      |
| The card `blocked`            | It lacks required acceptance criteria. Stop and report `blocked`. |
| `initial`                     | Go to step 2.                                                     |
| `planning`                    | Carry on shaping the approach from the comments; step 2.          |
| `processing`                  | Carry on building from the comments; step 3.                      |
| `verifying`, `passedAt` empty | Verify the work; step 4.                                          |
| `verifying`, `passedAt` set   | Already passed: see "Already passed" below.                       |

Read every comment, humans' included. A comment asking for changes comes before anything else.

## 2. Plan

`mcp__cardout__card_status` to `planning` with a comment that you are starting. Read the code the card touches,
shape the approach and write it as a comment (`mcp__cardout__card_comment`): what changes, where, and how each
acceptance criterion will be checked. Then `card_status` to `processing`.

## 3. Build

Work on a branch for the card, following the repository's conventions. Once the branch exists, record it with
`mcp__cardout__card_link` (`agent`, `key`, `branch`); when you open a pull request, call `card_link` again with its
URL as `pr`. Every commit for the card carries the trailer from the rules, on its own line at the end of the message:

```text
<trailer>: CO-<REPO-HASH>-<ID>
```

For example `Cardout: CO-3F9A1B2C-42` with the default trailer. Comment progress at milestones. During a long
build or test run, call `mcp__cardout__card_renew` before the handle time (`handleTimeMinutes`) runs out. When the
work is built, `card_status` to `verifying` with a comment on what was built and where (branch or pull request).

## 4. Verify

Check every acceptance criterion with a clear yes or no, and run every command in the rules' `verify` list.

- **Fail:** `mcp__cardout__card_fail` with what failed. The card goes back to `processing`: fix it and verify
  again. If the card comes back `blocked`, the retry limit is reached: stop and report `blocked`.
- **Pass:** `mcp__cardout__card_pass` with the evidence (criteria checked, commands run).

## 5. Land

Get the commit carrying the trailer onto the default branch the way the repository works: a merge, a pull request
or a direct push. Any way counts as long as the commit on the default branch carries the key; a squash keeps the
trailer only if its message does. Comment where the work lives, then `mcp__cardout__card_release`. The merge check
marks the card `merged` once the commit is on the default branch; a review may still ask for changes before that.

## Already passed

Look for comments after the pass. A comment asking for changes: `card_status` to `processing` with a comment
naming the request, and carry on from step 3. Otherwise do not redo the work: check whether the commit has landed
(see [merge check](merge-check.md)), comment what you found, and release the card.

## Stop instead of guessing

When the work needs a decision only a human can make, access you lack, or a card that is not clear enough,
`mcp__cardout__card_block` with what is needed so the human knows where to start. When the card is no longer
needed (already done elsewhere, superseded), `mcp__cardout__card_close` with why. A write that returns `forbidden`
means the card is no longer yours, often closed by a human: stop.

Never reorder cards, never pick a second card, never touch a card someone else holds.

## Report back

End with one line for the coordinator: the key, the outcome (`passed`, `blocked`, `closed`, `released`,
`skipped`) and the reason in a few words.
