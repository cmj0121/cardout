# Repository rules and setup

A repository's rules live in `.cardout.yaml` at its root. The copy on the **latest default branch** is the one in
force; a change on any other branch is not in force until it lands there. The board knows each repository by its
git URL and reads that copy itself.

## Find the repository

The repository's identity comes from its git URL alone. The board generates the hash from that URL and keeps it;
it is never written into `.cardout.yaml`, and a `repo.hash` an older file still carries is ignored.

1. Get the URL: `git remote get-url origin`. No `origin` remote: ask the user for the repository's git URL; local
   paths are not accepted.
2. Register: `mcp__cardout__repo_register` (`agent`, `url`, `name?`) with the URL from step 1.
   - Success: it returns the new repository with the hash the server generated.
   - `conflict` reading `repository <url> already exists as <HASH>`: the board has this URL already. Use the hash
     the error names.

Never invent a hash, and never send `rules_yaml` for any hash but the one step 2 returned or named. A fork that
wants its own cards registers its own URL.

## Refresh at every run

Only then call `mcp__cardout__repo_sync` (`agent`, `repo`) with the hash from finding the repository. The server
reads `.cardout.yaml` from the default branch. It returns `{repo, rules, source, rulesFile}`: `source` is `remote`
when the rules in force come from the default branch (or are the defaults) and `agent` when they come from text an
agent sent; `rulesFile` is `present` or `missing` (whether the default branch has `.cardout.yaml`), or `unknown`
when the server cannot read the repository.

Send `rules_yaml` only when the default branch has no `.cardout.yaml` ([rules kept local](#rules-kept-local)) or
when the server cannot read that registered repository: the call fails with
`invalid: rules_yaml is required` (its `repo.readStatus` is then `unreadable`). Then read the file from the
default branch, not the working tree, and send its text unchanged:

1. Find the default branch: `repo.defaultBranch`, else `git.default_branch` from the file, else the remote's HEAD
   (`git symbolic-ref --short refs/remotes/origin/HEAD`), else `main`.
2. `git fetch origin <branch>`, then `git show origin/<branch>:.cardout.yaml`.
3. Call `repo_sync` again with `rules_yaml`. When `readStatus` is `unreadable`, tell the user `repo.lastReadError`:
   until the server can read the repository, no merge check is counted.

## Rules kept local

A repository may keep `.cardout.yaml` off the remote, for example listed in `.gitignore`. When `repo_sync` answers
`rulesFile: missing`, look for `.cardout.yaml` at the root of the working tree (`git rev-parse --show-toplevel`):

- **Found:** call `repo_sync` again with its text, unchanged, as `rules_yaml`. The answer has `source: agent`; the
  server keeps those rules on every merge check until a `.cardout.yaml` is pushed to the default branch, which
  then takes over.
- **Not found:** carry on: the server applies the rules an agent sent earlier (`source: agent`), else the default
  rules.

With `rulesFile: present` the default branch's copy always wins, and the server ignores `rules_yaml`.

## Rules in force

Use `rules` for the rest of the run:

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
| `autoQueuedBy`         | `human` (default) or `any`: `queued_by` that `auto` passes.      |
| `language`             | Empty: unset; a tag such as `zh-TW`: the language of card text.  |
| `skills`               | Empty: none; else skills every sub-agent invokes, in order.      |

With `language` set, every agent writes card subjects, summaries, acceptance criteria and comments in it, and
keeps code, identifiers, keys and the commit trailer unchanged. With `skills` set, every sub-agent invokes each
listed skill, in order, while it works its card, and blocks the card when one is missing.

An `invalid` error names the bad field: report it to the user and do not work cards until the file on the default
branch is fixed. `mcp__cardout__repo_rules` (`repo`) reads the rules in force and the stored repository without
syncing or reading the repository.

## `.cardout.yaml` v1

Every key is optional except `version`. Unknown keys are rejected.

```yaml
version: 1 # must be 1
repo:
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
  auto_queued_by: human # default human; any: auto also takes cards an agent queued, without a person's confirmation
  language: zh-TW # default none; a language tag — agents write card text and comments in it
  skills: [wisdom:code, wisdom:review] # default none; up to 20 skill names of [A-Za-z0-9_:/-], invoked in order
```

For a new file write `version` and `repo.name`, plus any rule the user asked for; leave the rest to the
defaults. Add the repository's own test command under `verify` when there is an obvious one.
