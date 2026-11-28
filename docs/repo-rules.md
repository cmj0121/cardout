# Repository rules

English | [繁體中文](repo-rules.zh-TW.md)

Every repository that works with CardOut has its own rules: how its cards are identified, how its work is
verified and when an agent must stop and hand a card to a human. These rules live in a file in the repository
itself, `.cardout.yaml`.

## Rules live with the code

`.cardout.yaml` is the authority for a repository's rules. Keeping it in the repository brings what the code
already has:

| Benefit       | What it means                                                                   |
| ------------- | ------------------------------------------------------------------------------- |
| **Versioned** | Every rule change is a commit, with its author and its reason.                  |
| **Reviewed**  | A rule change can go through the same review as any other change.               |
| **Shared**    | Everyone who clones the repository, human or agent, works under the same rules. |
| **Portable**  | Move the repository, and its rules and card identity move with it.              |

## Which rules are in force

The rules in force are the ones in `.cardout.yaml` on the latest default branch. Each time the CardOut skill runs,
it reads that file from the latest default branch, and the CardOut server refreshes its copy of the rules from what
the skill read.

| Part               | What it does                                                                    |
| ------------------ | ------------------------------------------------------------------------------- |
| **CardOut skill**  | Reads `.cardout.yaml` from the latest default branch. Only the skill reads git. |
| **CardOut server** | Keeps a copy of the rules and refreshes it from what the skill read.            |

The CardOut server never touches the repository. A rule on a branch that has not reached the default branch is not in
force yet.

## What the rules cover

| Rule                     | What it decides                                                                          |
| ------------------------ | ---------------------------------------------------------------------------------------- |
| **Repository hash**      | The 8 hexadecimal characters in every card key, such as `3F9A1B2C` in `CO-3F9A1B2C-42`.  |
| **Default branch**       | The branch where a card's commit must land for the card to be `merged`.                  |
| **Commit trailer**       | How a commit names the card it delivers.                                                 |
| **Verification**         | The checks that must pass in `verifying`, on top of the card's acceptance criteria.      |
| **Retry limit**          | How many times verification may fail before the card is `blocked`.                       |
| **Missing criteria**     | Whether a card without acceptance criteria is `blocked` by the first agent to pick it.   |
| **Handle time**          | How long the holder may hold a card without acting on it before the pick is cleared.     |
| **Merge check interval** | The shortest time between merge checks for a card that passed, for example 15 minutes.   |
| **Merge check limit**    | How many merge checks a passed card gets before it is `blocked`, such as 5.              |
| **Search visibility**    | Whether search engines may index the repository's public entry page. Private by default. |

The repository hash is created once and never changed. A card that lacks required acceptance criteria is blocked
before any work starts. When the handle time runs out, the card keeps its status and any agent can pick it again.
When a human moves a card out of `blocked`, its merge check count starts again.

See [Cards](cards.md) for card keys and [Lifecycle](lifecycle.md) for how these rules shape a card's path.

## The file format

`.cardout.yaml` is YAML, version 1. Only `version` and `repo.hash` are required; every other key falls back to its
default:

```yaml
version: 1
repo:
  hash: 3F9A1B2C
  name: me/demo
git:
  default_branch: main
  trailer: Cardout
verify:
  - make test
blocked:
  max_retries: 3
  on_missing_ac: true
handle_time: 30m
merge_check:
  interval: 15m
  limit: 5
seo:
  visibility: private
```

| Key                     | Default   | Accepted values                                                             |
| ----------------------- | --------- | --------------------------------------------------------------------------- |
| `version`               | required  | `1`.                                                                        |
| `repo.hash`             | required  | 8 hexadecimal characters of a registered repository; upper-cased when read. |
| `repo.name`             | unchanged | 1..200 characters. When present, it renames the repository on the board.    |
| `git.default_branch`    | `main`    | 1..200 characters, no whitespace.                                           |
| `git.trailer`           | `Cardout` | 1..64 of `A-Z`, `a-z`, `0-9` and `-`.                                       |
| `verify`                | none      | Up to 20 commands, each 1..1000 characters.                                 |
| `blocked.max_retries`   | `3`       | 1..20 failed verifications before the card is `blocked`.                    |
| `blocked.on_missing_ac` | `true`    | `true` or `false`.                                                          |
| `handle_time`           | `30m`     | A duration in whole minutes, from `5m` to `24h`.                            |
| `merge_check.interval`  | `15m`     | A duration in whole minutes, from `1m` to `24h`.                            |
| `merge_check.limit`     | `5`       | 1..100 merge checks.                                                        |
| `seo.visibility`        | `private` | `public` or `private`.                                                      |

A commit delivering a card carries the trailer `<trailer>: <key>`, such as `Cardout: CO-3F9A1B2C-42`. Durations are
written like `45m` or `1h30m`.

The skill sends the file's text, at most 64 KiB, to the server (`repo_sync` in [MCP](mcp.md)). The server reads it
strictly: an unknown key, a value out of bounds or a hash that is not registered is rejected as `invalid` or
`not_found`, and the rules in force stay as they were. A repository that has never been synced uses the defaults.
A new handle time applies at once, to cards already picked too.

## Search engines

`seo.visibility: public` lets search engines find the repository. The server then lists its entry page,
`/r/<HASH>`, in `robots.txt`, `sitemap.xml` and `sitemap.txt`, and serves that page: the repository name and its
card counts per status, nothing else. A `private` repository, the default, stays out of all three files and its
entry page answers `404`. With no public repository, `robots.txt` disallows everything.

Like every other rule, visibility changes only when the file on the default branch changes and the skill syncs it.
`private` is not access control: anyone who can reach the server's API sees every repository. To let search engines
reach the server at all, see [public mode](modes.md#public-mode).

## Setting up a repository

The first time a repository is set up for CardOut, the skill creates `.cardout.yaml` with a fresh repository hash
and sensible defaults, and commits it. The repository hash and the rules are in force once that setup commit is
on the default branch. From then on, every card for the repository carries that hash, in every clone and on every
machine.

A fork that wants its own cards gets a new repository hash, so its cards never collide with the original's.

## Changing rules from the board

Today the board's **Repo setup** shows the synced rules read-only; change a rule by editing `.cardout.yaml` and
landing it on the default branch. Editing rules from the board comes later and will work like this.

Rules can also be changed from the web board. Because the file on the default branch is the authority, a change
made on the board does not take effect on its own. It goes through the repository first:

```text
┌───────────┐  edit  ┌──────────────┐  read by  ┌───────────────┐  commits  ┌───────────────┐  lands  ┌────────────────┐
│ Web board │ ─────> │ Pending rule │ ────────> │ CardOut skill │ ────────> │ .cardout.yaml │ ──────> │ Default branch │
└───────────┘        └──────────────┘           └───────────────┘           └───────────────┘         └────────────────┘
```

1. **Edit.** A human changes a rule on the board. The board shows it as pending.
2. **Commit.** The next time the skill runs in the repository, it writes the pending change into `.cardout.yaml`
   and commits it. The rule stays pending.
3. **Land.** The commit that carries the change reaches the default branch.
4. **Apply.** The next time the skill runs, it reads the file from the latest default branch, the CardOut server
   refreshes its copy of the rules, and the board shows the rule as applied.

The board and the repository can never disagree for long: the board proposes, the default branch decides.
