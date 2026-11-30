# Repository rules and setup

A repository's rules live in `.cardout.yaml` at its root. The copy on the **latest default branch** is the one in
force; a change on any other branch is not in force until it lands there. The board knows each repository by its
git URL and reads that copy itself.

## Find the repository

The repository's identity comes from its git URL, never from the hash in a file: a fork or a copy may carry another
repository's `repo.hash`.

1. Get the URL: `git remote get-url origin`. No `origin` remote: ask the user for the repository's git URL; local
   paths are not accepted.
2. When the default branch's `.cardout.yaml` names a `repo.hash`, look it up read-only:
   `mcp__cardout__repo_rules` (`repo`) returns the rules and `repo`, the repository as the board stored it.
   - `not_found`: the hash is not a repository on this board. Ignore it; go to step 3.
   - `repo.url` is the same repository as `origin`: use that hash, even when `repo.readStatus` is `unreadable`, and
     skip step 3. Compare the host (lower case) and the path without a trailing `.git` or `/` (on GitHub, ignoring
     case), whatever the form (`git@host:owner/repo` or the web address).
   - `repo.url` is null: a repository registered before URLs. Do not register a duplicate and do not use it. Stop
     and ask the user to add this repository's URL on the board (Repo setup → Add repository URL), then run again.
   - `repo.url` is another repository (a fork or a copy): ignore the hash; go to step 3.
3. Register: `mcp__cardout__repo_register` (`agent`, `url`, `name?`) with the URL from step 1.
   - Success: it returns the new repository with the hash the server generated.
   - `conflict` reading `repository <url> already exists as <HASH>`: the board has this URL already. Use the hash
     the error names.

Never invent a hash, and never send `rules_yaml` for a hash taken from the file alone: only for the repository
whose URL matched in step 2 or that step 3 named. A fork that wants its own cards registers its own URL.

## Refresh at every run

Only then call `mcp__cardout__repo_sync` (`agent`, `repo`) with the hash from finding the repository. The server
reads `.cardout.yaml` from the default branch. It returns `{repo, rules, source}`: `source` is `remote` when the
server read the repository and `agent` when it used your text.

Send `rules_yaml` only when the server cannot read that URL-confirmed repository: the call fails with
`invalid: rules_yaml is required` (its `repo.readStatus` is then `unreadable`). Then read the file from the
default branch, not the working tree, and send its text unchanged:

1. Find the default branch: `repo.defaultBranch`, else `git.default_branch` from the file, else the remote's HEAD
   (`git symbolic-ref --short refs/remotes/origin/HEAD`), else `main`.
2. `git fetch origin <branch>`, then `git show origin/<branch>:.cardout.yaml`.
3. Call `repo_sync` again with `rules_yaml`. When `readStatus` is `unreadable`, tell the user `repo.lastReadError`:
   until the server can read the repository, no merge check is counted.

A missing file is fine: the server applies the default rules. Use `rules` for the rest of the run:

| Field                  | Use                                                              |
| ---------------------- | ---------------------------------------------------------------- |
| `defaultBranch`        | Where a card's commit must land to be `merged`.                  |
| `trailer`              | The commit trailer key, as in `<trailer>: CO-<REPO-HASH>-<ID>`.  |
| `verify`               | Commands that must pass in `verifying`, on top of the card's AC. |
| `maxRetries`           | Failed verifications before the server blocks the card.          |
| `onMissingAc`          | Whether a card without AC is blocked on its first pick.          |
| `handleTimeMinutes`    | How long a pick lives without a holder action.                   |
| `mergeIntervalMinutes` | Shortest time between the server's merge checks of a card.       |
| `mergeLimit`           | Merge checks a passed card gets before it is blocked.            |
| `visibility`           | `public` or `private`: whether search engines may index it.      |
| `parallel`             | Most sub-agents working cards at once; a run may use fewer.      |
| `autoMerge`            | Default false; true: after a pass the agent merges the PR.       |

An `invalid` error names the bad field: report it to the user and do not work cards until the file on the default
branch is fixed. `mcp__cardout__repo_rules` (`repo`) reads the rules in force and the stored repository without
syncing or reading the repository.

## Keep the hash in the file

`repo.rulesHash` is the `repo.hash` in the default branch's `.cardout.yaml` (null when there is no file or no hash).
When it is not `repo.hash`, the file must carry the server's hash:

1. Work on the current work branch: a card's branch. Never commit to or push the default branch; when you are on
   it, leave the change for the first card's branch, or, when the user only asked for setup, create a branch for
   it and open a pull request.
2. Read `.cardout.yaml` on that branch. It already has `repo.hash: <HASH>` with the server's hash: skip the rest.
3. Otherwise set `repo.hash: <HASH>`, keeping every other line. A new file gets `version: 1`, `repo.hash` and
   `repo.name` (template below).
4. Commit it on that branch with the repository's usual commit style, carrying the card's trailer when it is a
   card's branch. It reaches the default branch with that branch's pull request.

Use the server's hash in trailers from the first commit; the file catching up later changes nothing on the board.

## `.cardout.yaml` v1

Every key is optional except `version`. Unknown keys are rejected.

```yaml
version: 1 # must be 1
repo:
  hash: 3F9A1B2C # 8 hex characters; the server's hash for this repository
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
agents:
  parallel: 3 # default 3; 1..8 — sub-agents working cards at the same time
  auto_merge: false # default false, a passed pull request waits for review; true: the agent merges it
```

For a new file write `version`, `repo.hash` and `repo.name`, plus any rule the user asked for; leave the rest to the
defaults. Add the repository's own test command under `verify` when there is an obvious one.
