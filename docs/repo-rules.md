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

The rules in force are the ones in `.cardout.yaml` on the latest default branch. The CardOut server knows each
repository by its git URL and reads that file itself:

| When                     | What happens                                                                |
| ------------------------ | --------------------------------------------------------------------------- |
| **Register**             | The server reads the repository before it answers.                          |
| **Each skill run**       | The skill asks the server to sync (`repo_sync` in [MCP](mcp.md)).           |
| **Each merge check**     | The server re-reads the rules on its merge check schedule.                  |
| **Refresh on the board** | **Refresh rules** in **Repo setup**, or `POST /api/v1/repos/:hash/refresh`. |

How the server reads a repository depends on its host:

| Host           | How the server reads it                                                                            |
| -------------- | -------------------------------------------------------------------------------------------------- |
| **github.com** | The GitHub REST API. A private repository needs a GitHub access token set on the board.            |
| **Any other**  | The `git` binary over `https`, fetching only what it needs into a cache: no clone, no credentials. |

A non-GitHub host needs `git` installed on the server's machine, and only a public repository on it can be read.
Before each read the server resolves the host and refuses it as `unsupported` when any of its addresses is the
server's own machine (loopback or unspecified), link-local or a cloud metadata service (`169.254.169.254`,
`fd00:ec2::254`), or on a private network unless `CARDOUT_GIT_PRIVATE=1` (see
[Where your code is read](modes.md#where-your-code-is-read)); a host that does not
resolve is `network`. `git` then connects only to the addresses checked.
When the server cannot read a repository, the board shows it as unreadable with the reason, and the skill sends the
text of `.cardout.yaml` it read from the default branch instead. A rule on a branch that has not reached the default
branch is not in force yet.

### Rules kept local

A repository may keep `.cardout.yaml` off its remote, for example listed in `.gitignore`. When the default branch
has no `.cardout.yaml`, the server records that (`rulesFile: missing`) and an agent may send the copy in its working
tree instead:

| Default branch        | Rules in force                                                                            |
| --------------------- | ----------------------------------------------------------------------------------------- |
| **Has the file**      | That file, as always. Text an agent sends is ignored.                                     |
| **Has no file**       | The copy the last agent sent with `repo_sync` (`source: agent`); until then the defaults. |
| **File pushed later** | The pushed file takes over on the next read; the agent's copy is no longer used.          |

A merge check that finds no file keeps the agent's rules: the repository stays readable and the rules do not fall back
to the defaults. **Repo setup** shows the source of the rules in force (`remote` or `agent`), and for an agent's copy
the agent that sent it and when.

**Security.** In this mode the rules are not reviewed in git: any agent that can reach the server's MCP endpoint (in
service mode, anyone holding a valid bearer token) can replace them, `verify` commands and `skills` included, and
every later run follows them. Keep the file in the repository when the rules must go through review, and keep
`/mcp` behind its token.

### Home defaults

Rules shared by every repository you work, such as `agents.parallel`, `agents.skills`, `agents.language` or
`verify`, can live once in a global defaults file in the home directory of the machine the agent runs on (not the
CardOut server's): `~/.cardout.yaml`, else `~/.cardout.yml`. When both exist, the skill uses `~/.cardout.yaml` and
says the `.yml` one is ignored. The skill sends the file's text with every `repo_sync` (`defaults_yaml`), and each
repository's `.cardout.yaml` only writes what differs:

| Layer                                               | Wins over             |
| --------------------------------------------------- | --------------------- |
| **Built-in defaults**                               | Nothing.              |
| **Home defaults** (`~/.cardout.yaml`)               | The built-in defaults |
| **Repository** (`.cardout.yaml`, or the local copy) | Both                  |

- **Key by key.** Maps such as `agents` or `merge_check` merge level by level; a list such as `verify` or
  `agents.skills` replaces the whole list, it is never appended to. Each step of [`agents.steps`](#steps) is one unit
  too: a step the repository's file sets replaces the home file's whole step.
- **Opting out.** A repository's file with the top-level `inherit: false` takes no home defaults: only the built-in
  defaults and that file apply.
- **Format.** The home file is a `.cardout.yaml` v1 without `repo` and `inherit`. An invalid one is refused as
  `invalid` naming the file (`defaults_yaml`) and the key, and nothing changes.
- **One set per repository.** The board keeps the defaults the last `repo_sync` sent and applies them on every
  merge check too. A sync without `defaults_yaml` (no home file, or an older skill) clears them, so the rules are
  exactly the repository's again.
- **Sources.** `repo_sync` (when it was sent `defaults_yaml`) and **Repo setup** show where each key in force
  comes from: `built-in`, `home` or `repo`. **Repo setup** also names the agent that sent the home defaults.

The home defaults have the same security caveat as [rules kept local](#rules-kept-local): any agent that can reach
the server's MCP endpoint can send them, and only a repository with `inherit: false` is immune.

## What the rules cover

| Rule                     | What it decides                                                                           |
| ------------------------ | ----------------------------------------------------------------------------------------- |
| **Repository hash**      | The 8 hexadecimal characters in every card key, such as `3F9A1B2C` in `CO-3F9A1B2C-42`.   |
| **Default branch**       | The branch where a card's commit must land for the card to be `merged`.                   |
| **Commit trailer**       | How a commit names the card it delivers.                                                  |
| **Verification**         | The checks that must pass in `verifying`, on top of the card's acceptance criteria.       |
| **Retry limit**          | How many times verification may fail before the card is `blocked`.                        |
| **Missing criteria**     | Whether a card without acceptance criteria is `blocked` by the first agent to pick it.    |
| **Handle time**          | How long the holder may hold a card without acting on it before the pick is cleared.      |
| **Merge check interval** | The shortest time between the server's merge checks of a passed card, such as 15 minutes. |
| **Merge check limit**    | How many merge checks a passed card gets before it is `blocked`, such as 5.               |
| **Search visibility**    | Whether search engines may index the repository's public entry page. Private by default.  |
| **Parallel agents**      | How many sub-agents may work cards at the same time, such as 3. A run may use fewer.      |
| **Auto merge**           | Whether the agent merges a card's pull request itself once it passes, or leaves it.       |
| **Auto queue**           | Which queued cards `auto` takes: a person's only (`human`), or an agent's too (`any`).    |
| **Card language**        | The language agents write card text and comments in, such as `zh-TW`. Unset by default.   |
| **Required skills**      | The skills every sub-agent invokes, in order, to work a card. None by default.            |
| **Steps**                | Which agent and model plans, builds and verifies a card, and the skills each must run.    |
| **GitHub issue sync**    | What CardOut writes to the repository's GitHub issues. Only on linked ones by default.    |

The server generates the repository hash when the repository is registered, and it never changes. A card that
lacks required acceptance criteria is blocked before any work starts. When the handle time runs out, the card keeps
its status and any agent it is for can pick it again. When a human moves a card out of `blocked`, its merge check
count starts again.

See [Cards](cards.md) for card keys and [Lifecycle](lifecycle.md) for how these rules shape a card's path.

## The file format

`.cardout.yaml` is YAML, version 1. Only `version` is required; every other key falls back to its default:

```yaml
version: 1
inherit: true
repo:
  name: me/demo
git:
  default_branch: main
  trailer: Cardout
verify:
  - make test
blocked:
  max_retries: 3
  max_review_rounds: 3
  on_missing_ac: true
handle_time: 30m
merge_check:
  interval: 15m
  limit: 5
seo:
  visibility: private
agents:
  parallel: 3
  auto_merge: false
  merge_method: merge
  auto_queued_by: human
github:
  issue_sync: linked
```

| Key                          | Default   | Accepted values                                                          |
| ---------------------------- | --------- | ------------------------------------------------------------------------ |
| `version`                    | required  | `1`.                                                                     |
| `inherit`                    | `true`    | `false`: the [home defaults](#home-defaults) never apply.                |
| `repo.hash`                  | none      | Legacy and ignored: the board generates the hash from the git URL.       |
| `repo.name`                  | unchanged | 1..200 characters. When present, it renames the repository on the board. |
| `git.default_branch`         | `main`    | A git branch name: 1..200 of `A-Za-z0-9._/-`, no `..`.                   |
| `git.trailer`                | `Cardout` | 1..64 of `A-Z`, `a-z`, `0-9` and `-`.                                    |
| `verify`                     | none      | Up to 20 commands, each 1..1000 characters.                              |
| `blocked.max_retries`        | `3`       | 1..20 failed verifications before the card is `blocked`.                 |
| `blocked.max_review_rounds`  | `3`       | 1..20 pull request "Request changes" handbacks before it is `blocked`.   |
| `blocked.on_missing_ac`      | `true`    | `true` or `false`.                                                       |
| `handle_time`                | `30m`     | A duration in whole minutes, from `5m` to `24h`.                         |
| `merge_check.interval`       | `15m`     | A duration in whole minutes, from `1m` to `24h`.                         |
| `merge_check.limit`          | `5`       | 1..100 merge checks.                                                     |
| `seo.visibility`             | `private` | `public` or `private`.                                                   |
| `agents.parallel`            | `3`       | 1..8 sub-agents working cards at the same time.                          |
| `agents.auto_merge`          | `false`   | `true` or `false`.                                                       |
| `agents.merge_method`        | `merge`   | `merge`, `rebase` or `squash`.                                           |
| `agents.auto_queued_by`      | `human`   | `human` or `any`.                                                        |
| `agents.language`            | none      | A BCP 47 language tag, such as `en`, `ja` or `zh-TW`.                    |
| `agents.skills`              | none      | Up to 20 skill names, such as `wisdom:code`.                             |
| `agents.steps.<step>`        | none      | `<step>` is `plan`, `process` or `verify`; see [Steps](#steps).          |
| `agents.steps.<step>.agent`  | any       | The agent's name prefix: a letter, then letters, digits, `-`; up to 40.  |
| `agents.steps.<step>.model`  | any       | A letter or digit, then letters, digits, `. _ : / @ [ ] -`; up to 100.   |
| `agents.steps.<step>.skills` | none      | As `agents.skills`; `[]` means no skills.                                |
| `github.issue_sync`          | `linked`  | `off`, `linked` or `all`; see [GitHub issue sync](#github-issue-sync).   |

A commit delivering a card carries the trailer `<trailer>: <key>`, such as `Cardout: CO-3F9A1B2C-42`. Durations are
written like `45m` or `1h30m`.

The repository hash lives on the board, not in the repository: the server generates it from the git URL when the
repository is registered, and the URL alone says which repository the file belongs to. Nobody writes the hash into
`.cardout.yaml`. An older file that still carries `repo.hash` is read as before and the key is ignored.

The server reads the file strictly, at most 64 KiB: an unknown key or a value out of bounds is rejected as `invalid`,
and the rules in force stay as they were. A repository with no `.cardout.yaml` uses the defaults. A new handle time
applies at once, to cards already picked too.

A file that is not valid UTF-8 is rejected as `invalid` too, and so is one that would be expensive to parse: more than
500 YAML tokens (each key, value, bracket, dash, colon and comma is one; comments are free), more than 10 aliases
(`*name`), more than 100 blank lines in a row, or thousands of tabs or `<` characters on long lines. A file that sets
every key stays well below these limits; a deeply nested one exceeds them.

## Issue references

A card linked to a GitHub issue (its `issue` is set), imported from it or [created for the card](#github-issue-sync), is
referenced from both sides. Each of its commits also
carries `Refs: #<number>` in the same trailer block, or `Refs: <owner>/<repo>#<number>` when the issue lives in
another repository, and its pull request body names the card key and links the issue, so GitHub shows the commits
and the pull request on the issue. The colon matters: a bare `Refs #12` line in the block is not a trailer, and git
then reads no trailer from it at all. The merge check still looks only for `<trailer>: <key>`; `Refs:` does not
change when a card is `merged`. A card without an issue, or still waiting for one (`issuePending`), keeps the trailer
alone.

```text
feat(api): retry failed webhooks

Retry a failed delivery three times before giving up.

Refs: #12
Cardout: CO-3F9A1B2C-42
```

## GitHub issue sync

`github.issue_sync` decides what CardOut writes to the GitHub issues of a `github.com` repository:

```yaml
github:
  issue_sync: all
```

| Value              | What the server writes to GitHub                                                              |
| ------------------ | --------------------------------------------------------------------------------------------- |
| `off`              | Nothing.                                                                                      |
| `linked` (default) | The comments and the end (`merged` or `closed`) of each card linked to an issue, to that one. |
| `all`              | As `linked`, and an issue for each newly filed card, which is then linked to it.              |

Any other value is rejected as `invalid`. A repository without the key keeps `linked`, so upgrading changes nothing. The
sync goes one way: nothing on an issue ever changes a card. [Importing issues](api.md#github-issues) works in every mode.

**Before you turn on `all`:**

- **It publishes the card.** The issue holds the card's subject, summary and acceptance criteria, with its key and type,
  and its comments follow. On a public repository anyone can read them, so keep anything private out of its cards.
- **The token needs write access to issues**: the repository's own token, the sign-in it borrows, or the GitHub App.
- **Upgrade every server that reads the file first.** An older one refuses a file with the key (see
  [going back to a release before version 43](modes.md#storage)).

**Which cards get an issue.** Every card filed on the board, with the API or by an agent while `all` is in force, epics
and stories included. There is no backfill: a card filed before gets none, nor does one that a conversion wraps around
another, one imported from an issue (it has its own) or one brought in by a board or workspace import.

**The issue is made once.** It is written in the background from the card as it then is; a later edit of the card does
not change it. A very long text is cut, and the issue then says that the full text is on the card. Until the issue
exists the card shows **Waiting to be created** under **GitHub issue**. For pacing, failures and retries, see
[Creating issues](api.md#creating-issues).

**Changing the mode.** What happens on a card while the mode is `off` is never sent, not even once you leave `off`.
Leaving `all` drops the cards still waiting for an issue: they get none, also when you turn `all` on again. Issues already
created stay linked.

**Who can turn on `all`.** Only `.cardout.yaml` on the default branch, once the server reads it. Taking the key or the file
off the default branch ends `all` at the next read. From anywhere else `all` counts as `linked`:

- **The home defaults.** An `all` in the [home defaults](#home-defaults) never takes effect.
- **An agent's copy.** The text an agent sends, because the default branch has no file ([kept
  local](#rules-kept-local)) or the server cannot read the repository, never turns `all` on. It can keep an `all`
  already in force while the server cannot read the repository; once a read finds no file on the default branch, the
  mode falls back to `linked`.
- **An imported board.** A board or workspace import brings `all` in as `linked`, until the server next reads the file on
  the default branch.

## Auto merge

With `agents.auto_merge: false`, the default, the agent leaves a passed pull request open for a human to review
and merge. Turn it on to let agents land their own work:

```yaml
agents:
  auto_merge: true
```

An agent whose card then passes verification on a branch based on the default branch merges the card's pull
request itself, and the merge check marks the card `merged`. A card stacked on another card's unlanded branch still
waits for its base to land first. A pull request that changes `.cardout.yaml` or `.cardout.yml` always waits for a
human (see [A rules change waits for a human](lifecycle.md#a-rules-change-waits-for-a-human)). A repository without
the key keeps the default, so upgrading changes nothing until you opt in.

## Merge method

`agents.merge_method` decides how an agent lands a pull request on the default branch. The server returns it as
`mergeMethod`, and the agent picks the matching `gh pr merge` flag:

| Value             | What lands on the default branch                  | Command                    |
| ----------------- | ------------------------------------------------- | -------------------------- |
| `merge` (default) | A merge commit (no fast-forward) over the commits | `gh pr merge <n> --merge`  |
| `rebase`          | The branch's commits replayed, no merge commit    | `gh pr merge <n> --rebase` |
| `squash`          | One commit holding the whole pull request         | `gh pr merge <n> --squash` |

```yaml
agents:
  merge_method: squash
```

It decides only how the pull request lands. An agent may still rebase the card's own branch onto its base to settle
a conflict or a restack; it never rewrites the default branch. A merge commit and a rebase keep each commit's
trailer as written. A squash writes a new commit message, and GitHub fills it from the pull request title and its
commit list by default, so the agent sets the message itself (`--subject` and `--body`) to end with the
`<trailer>: <key>` line and, for a linked issue, the `Refs:` line. The merge check then finds the trailer as with
any other merge. A repository without the key keeps `merge`.

## Auto queue

`agents.auto_queued_by` decides which queued cards `/cardout auto` takes. The server returns it as `autoQueuedBy`,
and `auto` passes that value as `queued_by` to `card_wait`.

- `human`, the default: only cards whose latest `queue` event is a person's. A card an agent queued runs only on a
  manual goal, after its one confirmation.
- `any`: cards an agent queued too. Those cards are no longer confirmed by a person before `auto` works them. A
  manual goal still asks for its one confirmation.

```yaml
agents:
  auto_queued_by: any
```

Any other value is rejected as `invalid`. A repository without the key keeps `human`, so upgrading changes nothing
until you opt in.

## Card language

Agents write card text in whatever language they happen to use, so one board can mix languages. Set a language
to keep it to one:

```yaml
agents:
  language: zh-TW
```

The value is a BCP 47 language tag, such as `en`, `ja`, `pt-BR` or `zh-TW`; the server stores its canonical form,
so `zh-tw` reads as `zh-TW`, and rejects anything else, such as `zh_TW` or `Chinese`, as `invalid`. The skill then
makes every agent, the coordinator and each sub-agent, write card subjects, summaries, acceptance criteria and
comments in that language. Code, identifiers, file paths, commands, card keys and the commit trailer stay as they
are. **Repo setup** on the board shows the language under **Card language**. Without the key, agents keep writing in
the language of the conversation, as before.

## Required skills

Each agent builds a card its own way. List skills to make every card go through the same ones:

```yaml
agents:
  skills: [wisdom:code, wisdom:review, wisdom:commit]
```

Each entry is a skill name, 1..100 characters of letters, digits, `-`, `_`, `:` and `/`, such as `wisdom:code`; up
to 20 of them, each listed once. A value that is not a list, a bad name or a duplicate is rejected as `invalid`.
The list holds for every [step](#steps) that has no list of its own. The coordinator passes it in every sub-agent brief,
and each sub-agent invokes the skills in the listed order while it works its card, letting each one do the part it fits,
such as building, reviewing or committing. It records in a card comment which skills it ran; the server does not check
them. A sub-agent that cannot find a listed skill does not skip it: it blocks the card, naming the missing skill.
**Repo setup** on the board shows the list under **Required skills**.
Without the key, agents work cards as before. To name different skills for planning, building and verifying, or to
have the server insist on them, use [steps](#steps).

## Steps

A card goes through three steps, and each can name the agent, the model and the skills that work it. The three can
be three different agents, on different machines:

| Step      | While the card is                                                                              |
| --------- | ---------------------------------------------------------------------------------------------- |
| `plan`    | `queued` or `planning`, an [empty goal](cards.md#planning-an-empty-goal) included.             |
| `process` | `processing`.                                                                                  |
| `verify`  | `verifying`, until it passes; an epic's or story's goal verification too. Landing has no step. |

```yaml
agents:
  steps:
    plan:
      model: opus
      skills: [wisdom:architecture]
    process:
      model: sonnet
      skills: [wisdom:code, wisdom:commit]
    verify:
      agent: codex
      skills: [wisdom:review, wisdom:test]
```

**Before you set it.** Upgrade every server that reads the file to a release that knows the key first: an older one
refuses the whole file (see [going back to a release before version 42](modes.md#storage)). Then update the CardOut skill
of every agent. An older skill does not report the skills it ran, so its card cannot leave a step that lists some, and it
does not expect to lose a card to another agent. Name only agents you run: a step for one that is not running leaves its
cards waiting (see [what to do then](agents.md#when-a-card-waits-for-an-agent-that-is-not-running)).

Every key is optional. In its step, a card is offered to and picked by only an agent whose name starts with `agent`,
ignoring case, on a `model` that matches (see [the match](mcp.md#inputs)). When a card moves into a step for somebody
else, its holder's pick ends and the next agent finds the card through `card_wait`. `skills` lists what the agent runs,
in order, before the card leaves the step; the server refuses the move until the agent reports every one of them. The
report is the agent's word, not proof that a skill ran. See [MCP](mcp.md#steps) for the calls and their errors.

A card can carry steps of its own (`steps` in [MCP](mcp.md#filing-cards) and the [API](api.md#cards)). For each step,
who may pick the card comes from the first of these that names an agent or a model, and that one gives both: what it
leaves out is open to any.

1. The card's own setting for the step.
2. The card's own [agent and model](cards.md#agent-and-model), which cover every step.
3. The repository's setting for the step.

The skills are looked up on their own:

1. The list of the card's own setting for the step, `[]` included.
2. The repository's list for the step, `[]` included. It does not apply to an epic or story, as it is chosen for code,
   nor when the card itself says who works the step and its agent is not the one the repository names, as it is chosen
   for that agent's machine.
3. `agents.skills`, which the server does not enforce.

A few things about the file:

- **Write the steps as blocks**, as above. Inside braces an unquoted name with a colon is read as a map and refused:
  `verify: {skills: [wisdom:review]}` is `invalid`, `verify: {skills: ["wisdom:review"]}` is fine.
- **The [home file](#home-defaults)** may set steps too. An empty step in the repository's file, `verify: {}`, counts as
  set: it drops the home file's step and puts nothing in its place. A bare `verify:` sets nothing.
- **A bad value** is refused as `invalid`, naming the key, such as
  `agents.steps.plan.skills lists wisdom:code twice`.

A repository without `agents.steps`, and a card without `steps`, work as before.

## Search engines

`seo.visibility: public` lets search engines find the repository. The server then lists its entry page,
`/w/<slug>/r/<HASH>` (`<slug>` is the slug of the repository's workspace, `default` for the default one), in
`robots.txt`, `sitemap.xml` and `sitemap.txt`, and serves that page: the repository name and its card counts per
status, nothing else. The old `/r/<HASH>` answers `301` to it. A `private` repository, the default, stays out of
all three files and both paths answer `404`. With no public repository, `robots.txt` disallows everything.

Only `.cardout.yaml` on the default branch makes a repository public, once the server reads it. Taking the key or the
file off the default branch makes the repository `private` at the next read. A `public` in the [home
defaults](#home-defaults) never takes effect, and one in the text an agent sends ([kept local](#rules-kept-local)) only
keeps a repository public while the server cannot read it.

`private` is not access control: anyone who can reach the server's API sees every repository. To let search engines
reach the server at all, see [public mode](modes.md#public-mode).

## Setting up a repository

A repository is set up by registering its git URL, on the board (**Repo setup** → **Add repository** →
**Manual**) or by asking an agent to set the repository up for CardOut:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
```

The URL is `https://`, `ssh://` or `git@host:owner/repo`; local paths and `file://` are refused, and the server
stores it as `https://<host>/<path>`. A URL already on the board answers `conflict`, naming its hash. The server
generates the repository hash, reads the repository, and from then on every card for it carries that hash, in every
clone and on every machine.

A private GitHub repository needs a GitHub access token (a personal access token that can read the repository's
contents, and write its issues for the [issue sync](#github-issue-sync)). Enter it when you register, or later in
**Repo setup**. The server stores it encrypted with `CARDOUT_SECRET` (see [Modes](modes.md#credentials)) and the board
only shows whether one is set. Tokens are accepted for `github.com` only.

A fork that wants its own cards registers its own URL and gets its own repository hash, so its cards never collide
with the original's.

## Planned: changing rules from the board

Today the board's **Repo setup** shows the rules in force read-only; change a rule by editing `.cardout.yaml` and
landing it on the default branch. Editing a rule on the board is planned and not built yet. Because the file on the
default branch is the authority, a rule edited on the board will not take effect on its own: it will be committed to
`.cardout.yaml` and apply once that commit lands on the default branch.
