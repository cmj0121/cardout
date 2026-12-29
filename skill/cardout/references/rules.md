# Repository rules and setup

A repository's rules live in `.cardout.yaml` at its root. The copy on the **latest default branch** is the one in
force; a change on any other branch is not in force until it lands there. The board knows each repository by its
git URL and reads that copy itself. The steps every run takes are the protocol's
[Repository and rules](protocol.md#repository-and-rules); this page gives their details.

## Find the repository

The rule is the protocol's [Repository and rules](protocol.md#repository-and-rules), step 1. A `repo.hash` an
older `.cardout.yaml` still carries is ignored.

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
reads `.cardout.yaml` from the default branch. It returns `{repo, rules, source, rulesFile}`, plus `sources` when
it was sent `defaults_yaml` ([home defaults](#home-defaults)): `source` is `remote`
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

## Home defaults

Settings shared by every repository an agent machine works, such as `agents.parallel`, `agents.skills`,
`agents.language` or `verify`, can live once in a global defaults file in the home directory of the machine the
agent runs on (never the CardOut server's): `~/.cardout.yaml`, else `~/.cardout.yml`. When both exist, use
`~/.cardout.yaml` and tell the user the `.yml` one is ignored.

- **Send it on every sync:** pass the file's text, unchanged, as `defaults_yaml` on every `repo_sync` call (also
  the one that sends `rules_yaml`). A sync without `defaults_yaml` clears the defaults an earlier sync sent, so
  with no home file the rules are exactly the repository's.
- **Merge:** the built-in defaults, then the home file, then the repository's `.cardout.yaml` (or the
  `rules_yaml` sent), each over the one before, key by key: maps such as `agents` merge level by level, and a
  list such as `verify` or `agents.skills` replaces the whole list, never appends to it. Each step of `agents.steps`
  is replaced whole too.
- **Opt out:** a repository's `.cardout.yaml` with the top-level `inherit: false` takes no home defaults: only
  the built-in defaults and the repository file apply.
- **Format:** the home file is a `.cardout.yaml` v1 without `repo` and `inherit`.
- **Sources:** with `defaults_yaml` sent, the answer carries `sources`, the source of each key in force:
  `built-in`, `home` or `repo`. The board's Rules show them too, so every agent and person sees which keys the
  home defaults set.
- **Errors:** an `invalid` error starting `defaults_yaml` is the home file; it names the key. Tell the user the
  file you read and the key, and do not work cards until it is fixed. The server changes nothing on that error.

## Rules in force

Use `rules` for the rest of the run:

| Field                  | Use                                                              |
| ---------------------- | ---------------------------------------------------------------- |
| `defaultBranch`        | Where a card's commit must land to be `merged`.                  |
| `trailer`              | The commit trailer key, as in `<trailer>: CO-<REPO-HASH>-<ID>`.  |
| `verify`               | Commands that must pass in `verifying`, on top of the card's AC. |
| `maxRetries`           | Failed verifications before the server blocks the card.          |
| `maxReviewRounds`      | "Request changes" handbacks before the server blocks the card.   |
| `onMissingAc`          | Whether a card without AC is blocked on its first pick.          |
| `handleTimeMinutes`    | How long a pick lives without a holder action.                   |
| `mergeIntervalMinutes` | Shortest time between the server's merge checks of a card.       |
| `mergeLimit`           | Merge checks a passed card gets before it is blocked.            |
| `visibility`           | `public` or `private`: whether search engines may index it.      |
| `parallel`             | Most sub-agents working cards at once; a run may use fewer.      |
| `autoMerge`            | Default false; true: after a pass the agent merges the PR.       |
| `mergeMethod`          | `merge` (default), `rebase` or `squash`: how a PR lands.         |
| `autoQueuedBy`         | `human` (default) or `any`: `queued_by` that `auto` passes.      |
| `language`             | Empty: unset; a tag such as `zh-TW`: the language of card text.  |
| `skills`               | Empty: none; else skills every sub-agent invokes, in order.      |
| `steps`                | Who works each step, on which model, with which skills.          |
| `issueSync`            | `off`, `linked` (default) or `all`; only the server acts on it.  |

`language` follows the protocol's [Card text](protocol.md#card-text) and `skills` its
[Repository and rules](protocol.md#repository-and-rules), step 4. Never resolve `steps` yourself: go by each card's
`step` ([Working a card](protocol.md#working-a-card)). An `invalid` error (step 3 there): report it to
the user; the fix is to the file on the default branch. `mcp__cardout__repo_rules` (`repo`) reads the rules in force
and the stored repository without syncing or reading the repository.

## `.cardout.yaml` v1

Every key is optional except `version`. Unknown keys are rejected.

```yaml
version: 1 # must be 1
inherit: true # default true; false: the home defaults never apply (only in a repository's file)
repo:
  name: cardout # optional; 1..200 characters
git:
  default_branch: main # default main; no whitespace
  trailer: Cardout # default Cardout; letters, digits and '-', up to 64
verify: # default none; up to 20 commands
  - make test
blocked:
  max_retries: 3 # default 3; 1..20
  max_review_rounds: 3 # default 3; 1..20: pull request "Request changes" before blocked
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
  merge_method: merge # default merge (a no-ff merge commit); rebase or squash: how a pull request lands
  auto_queued_by: human # default human; any: auto also takes cards an agent queued, without a person's confirmation
  language: zh-TW # default none; a language tag — agents write card text and comments in it
  skills: [wisdom:code, wisdom:review] # default none; up to 20 skill names of [A-Za-z0-9_:/-], invoked in order
  steps: # default none; plan, process and verify, each with any of agent, model and skills
    plan:
      model: opus
    verify:
      agent: codex
      skills: [wisdom:review, wisdom:test] # the card cannot leave the step until the agent reports them
github:
  issue_sync: linked # default linked, comments and ends go to a card's issue; off: nothing; all: new cards get one too
```

Write `steps` in this block form: inside `{ }` an unquoted skill name with a colon is refused. Add them only when the
user asks: a step for an agent nobody runs leaves its cards waiting.

Set `github.issue_sync: all` only when the user asks, and tell them first that on a public repository it publishes each
new card's subject, summary and acceptance criteria. Only the file on the default branch turns it on: in
`defaults_yaml` it always counts as `linked`, and in `rules_yaml` too unless `all` is already in force and the server
cannot read the repository. A card waiting for its issue has `issuePending` and no `issue`: commit without `Refs:`, and
never create the issue yourself.

For a new file write `version` and `repo.name`, plus any rule the user asked for; leave the rest to the
defaults. Add the repository's own test command under `verify` when there is an obvious one.
