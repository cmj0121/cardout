# Repository rules and setup

A repository's rules live in `.cardout.yaml` at its root. The copy on the **latest default branch** is the one in
force; a change on any other branch is not in force until it lands there.

## Refresh at every run

1. Find the default branch: `git.default_branch` from the file you last saw, else the remote's HEAD
   (`git symbolic-ref --short refs/remotes/origin/HEAD`), else `main`.
2. Update it: `git fetch origin <branch>` (skip when there is no remote).
3. Read the file from it, not from the working tree: `git show origin/<branch>:.cardout.yaml` (or
   `git show <branch>:.cardout.yaml` without a remote).
4. Send the text, unchanged, as `rules_yaml` to `mcp__cardout__repo_sync` with your `agent` name.

`repo_sync` returns `{repo, rules}`. Use `rules` for the rest of the run:

| Field                  | Use                                                              |
| ---------------------- | ---------------------------------------------------------------- |
| `defaultBranch`        | Where a card's commit must land to be `merged`.                  |
| `trailer`              | The commit trailer key, as in `<trailer>: CO-<REPO-HASH>-<ID>`.  |
| `verify`               | Commands that must pass in `verifying`, on top of the card's AC. |
| `maxRetries`           | Failed verifications before the server blocks the card.          |
| `onMissingAc`          | Whether a card without AC is blocked on its first pick.          |
| `handleTimeMinutes`    | How long a pick lives without a holder action.                   |
| `mergeIntervalMinutes` | Shortest time between merge checks of a passed card.             |
| `mergeLimit`           | Merge checks a passed card gets before it is blocked.            |
| `visibility`           | `public` or `private`: whether search engines may index it.      |

An `invalid` error names the bad field: report it to the user and do not work cards until the file on the default
branch is fixed. `mcp__cardout__repo_rules` (`repo`) reads the rules in force without syncing.

## First-time setup

When the default branch has no `.cardout.yaml`:

1. Register the repository: `mcp__cardout__repo_register` with `agent` and `name` (the repository's name). Leave
   `hash` empty to get a fresh one; pass the old hash only to re-register a repository that already has one.
2. Write `.cardout.yaml` with the returned hash (template below).
3. Commit it with the repository's usual commit style and get it onto the default branch (push or pull request,
   as the repository works).
4. Once the commit is on the default branch, run `repo_sync` as above. Until then the server applies the default
   rules, and the repository hash is already usable for filing cards.

A fork that wants its own cards registers a new hash; it never reuses the original's.

## `.cardout.yaml` v1

Every key is optional except `version` and `repo.hash`. Unknown keys are rejected.

```yaml
version: 1 # must be 1
repo:
  hash: 3F9A1B2C # 8 hex characters, from repo_register
  name: cardout # optional; 1..200 characters
git:
  default_branch: main # default main; no whitespace
  trailer: Cardout # default Cardout; letters, digits and '-', up to 64
verify: # default none; up to 20 commands
  - make test
blocked:
  max_retries: 3 # default 3; 1..20
  on_missing_ac: true # default true
handle_time: 30m # default 30m; whole minutes, 5m..24h
merge_check:
  interval: 15m # default 15m; whole minutes, 1m..24h
  limit: 5 # default 5; 1..100
seo:
  visibility: private # default private; public or private
```

For a new repository write `version`, `repo.hash` and `repo.name`, plus any rule the user asked for; leave the
rest to the defaults. Add the repository's own test command under `verify` when there is an obvious one.
