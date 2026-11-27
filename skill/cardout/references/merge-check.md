# Merge check

Git is the only source of `merged`. A card in `initial` to `verifying` is merged when a commit carrying its key as
a trailer is on the default branch. Only the skill reads git, so run the check at every run, and whenever the user
asks for merge status.

## Steps

1. Ask what to look for: `mcp__cardout__merge_due` (`repo`) returns `due` (passed cards whose next check has come)
   and `open` (keys of every task and bug in `initial` to `verifying`).
2. Update the default branch: `git fetch origin <defaultBranch>` (skip without a remote).
3. Scan its history for the trailer from the rules (use `<defaultBranch>` instead of `origin/<defaultBranch>` when
   there is no remote):

   ```sh
   git log origin/<defaultBranch> --format='%(trailers:key=<trailer>,valueonly)'
   ```

   Each value is a key such as `CO-3F9A1B2C-42`. Compare keys ignoring case and surrounding spaces.

4. Build two lists:
   - `landed`: every key in `open` found in the scan.
   - `checked`: every key in `due` that is not in `landed`.
5. Report them: `mcp__cardout__merge_report` (`agent`, `repo`, `landed`, `checked`). Skip the call when both lists
   are empty.

## What the server does

| Result field | Meaning                                                                     |
| ------------ | --------------------------------------------------------------------------- |
| `merged`     | Landed cards, now `merged`.                                                 |
| `counted`    | Passed cards not landed yet; one check counted, next check set by interval. |
| `blocked`    | Passed cards that reached the merge check limit, now `blocked` for a human. |
| `skipped`    | Keys the check does not handle: `blocked`, `closed`, not due, epic/story.   |

Report the merged and blocked cards to the user in one line each. A card counted is not a problem: it waits for
its review or merge. Only checks you actually make are counted, so a card is never blocked while nobody checked.
