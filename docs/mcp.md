# MCP

English | [繁體中文](mcp.zh-TW.md)

The CardOut server speaks the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp`, so an agent such
as Claude Code can read, file, pick and move cards directly. The CardOut skill tells the agent _how_ to use these
tools; this page is the reference for the tools themselves. The order and rules for calling them, the same for every
agent, are the [protocol](protocol.md).

## Install

Start the server, then give the agent the skill and the MCP endpoint:

```sh
bin/cardout serve                                                   # http://127.0.0.1:8080
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp   # register the MCP server
```

Then tell the agent:

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

`GET /skill/` returns an install index in Markdown. It gives one `curl --create-dirs` command that fetches every
skill file under `/skill/cardout/` into `~/.claude/skills/cardout/` (for every project) or `.claude/skills/cardout/`
(for one project), then the `claude mcp add` line, then asks for a restart of Claude Code. Claude Code asks before
anything writes under `.claude/`, so you approve that one command once; if the agent cannot run it, it hands you the
command to run with `! <command>`. After the restart the agent has the `cardout` skill and the `mcp__cardout__*`
tools.

Use your own port when you serve on another address, such as `--listen 127.0.0.1:9000`. The board's **Repo setup**
shows both lines, ready to copy, for the address you opened it on.

### In service mode

In [service mode](modes.md#service-mode) `/mcp` and `/skill/` answer any machine, but only with a credential. With
GitHub sign-in on, register the public URL alone, then run `/mcp` in Claude Code and sign in from the browser (see
[Clients that sign in with OAuth](modes.md#clients-that-sign-in-with-oauth)):

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp
```

On a server shared by teams (see [Team service mode](modes.md#team-service-mode)) every member signs in this way and
picks, on the consent page, the workspace, the repositories and the access the agent gets. A member's agent token
from the board's **Tokens** tab works too, sent as `Authorization: Bearer` in place of the server's token below.

An agent's web fetch cannot sign in, so without a static token install the skill from a checkout of this repository
(`cp -R skill/cardout ~/.claude/skills/`), or, once `/mcp` is signed in, have the agent run the `skill_install`
command in `~/.claude/skills/cardout/` (see [Skill version](#skill-version)). With the optional static token, set
`CARDOUT_TOKEN` in the agent's environment to the server's token, then register the public URL with the header:

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp \
  --header "Authorization: Bearer $CARDOUT_TOKEN"
```

```text
Read https://cards.example.com/skill/ with the header "Authorization: Bearer $CARDOUT_TOKEN" and install CardOut.
```

The install index then names the public URL, and its `curl` and `claude mcp add` commands send the same header. It
never contains the token itself. Without the header, or with a wrong token, `/mcp` and `/skill/` answer
`401 unauthorized` with `WWW-Authenticate: Bearer` (with GitHub sign-in on, carrying `resource_metadata`, and
`error="invalid_token"` for a wrong token). OAuth
redirects only to loopback, so connectors that redirect to a web origin, such as those of claude.ai and the Claude
mobile apps, are not supported.

### Skill version

The server gives the skill it serves a version: the first 12 hex characters of a SHA-256 over every skill file's
path and content. It stays the same while the files do and changes when any skill file is added, removed, renamed
or edited. The install index shows it (`Skill version: <version>`), and its `curl` command also saves it as
`VERSION` next to `SKILL.md`, from `GET /skill/cardout/VERSION` (`text/plain`), so an installed skill carries the
version it was installed at. The `skill_version` tool returns the server's version.

The `skill_install` tool returns `{version, files, command}`: the same version, every file an install writes
(`VERSION` last), and one `sh` script that, run from the skill's directory (`cd <dir> && <command>`), writes every
skill file byte for byte and `VERSION`. Each file goes through a quoted heredoc, so nothing in it is expanded. The
script names no host and carries no token, so an agent signed in through OAuth, which holds no token of its own,
can update its skill through the MCP session alone, without reading `/skill/`.

At the start of every run the skill compares its `VERSION` with `skill_version`. When they differ, or the local
`VERSION` is missing (an install older than the check), it tells you a newer skill is available, with both
versions, and asks whether to update. When you agree, it runs the `skill_install` command once, so you approve a
single write (if that is refused, it shows you the line to run yourself); otherwise it goes on. Restart Claude Code
after the update. The install index's `curl` command still updates the skill too. When they match it says nothing.
When it cannot check (the server is unreachable or too old to have `skill_version`), it says the version could not
be confirmed and carries on.

### Skills per agent

The server serves a skill for each agent it knows, each with its own files, install index and version. Today they
are `claude`, the skill described above; `agent`, the agent-neutral instructions template `AGENTS.md` (with the
protocol it links to) that any MCP agent uses (see [Agents](agents.md#any-other-agent)); `codex`, that template
as the Codex CLI's `AGENTS.md` instructions, whose install also keeps a CardOut block in Codex's own `AGENTS.md`;
and `grok`, that template as a Grok Build skill (see [Agents](agents.md#grok)).

| Path                     | What it serves                                                                      |
| ------------------------ | ----------------------------------------------------------------------------------- |
| `GET /skill/`            | The Claude Code install index above, listing every agent and its `/skill/<agent>/`. |
| `GET /skill/<agent>/`    | That agent's own install index.                                                     |
| `GET /skill/<agent>/<f>` | That agent's skill file `<f>`, and `VERSION` its version.                           |
| `GET /skill/cardout/<f>` | The `claude` files, as before skills were served per agent.                         |

An unknown agent or file answers `404`. Each agent's version covers only its own files, so editing one agent's skill
never changes another's version; `codex` and `grok` are built from the `agent` template, so editing the template
changes all three.
Every path under `/skill/` follows the same access rule as `/skill/` itself (see [In service mode](#in-service-mode)).

`skill_version` and `skill_install` take an optional `agent`, such as `claude`, `agent`, `codex` or `grok`. Without it they
answer for `claude`, exactly as before; an agent the server does not serve answers `invalid`, naming the agents it
does.

## The endpoint

| Property      | Value                                                                                                |
| ------------- | ---------------------------------------------------------------------------------------------------- |
| **Path**      | `/mcp`, on the same address as the board and `/api/v1`.                                              |
| **Transport** | Streamable HTTP.                                                                                     |
| **Listener**  | Loopback only, as in standalone [mode](modes.md); any machine with a credential in service mode.     |
| **Guard**     | `Host`, and any `Origin`, must be the listen address or `127.0.0.1`, `localhost`, `::1` on its port. |
| **Identity**  | No sign-in. Every write tool takes `agent`, your agent name, recorded as the actor.                  |
| **Token**     | Service mode only: `Authorization: Bearer` with `CARDOUT_TOKEN` or an agent token, loopback too.     |

A request with any other `Host` or `Origin` is refused with `403 forbidden`, so a web page in your browser cannot
reach the tools. In [public mode](modes.md#public-mode) the `--public-url` host is accepted too, but `/mcp`
answers `404` to every client that is not on the same machine or that uses the public host. In service mode the
public host is accepted from any machine, and `/mcp` needs the bearer token or an agent token instead (an OAuth
access token is one). With an agent token every tool works in the token's workspace, on the repositories both the
token and its member reach; a read-only token, or one whose member only reads a repository, gets `forbidden` from
the tools that change something, and each event names the member beside `agent` (see
[API](api.md#agent-tokens)). A card key or repository hash of another workspace answers `not_found` from every tool,
as one that does not exist. Signing in with OAuth, the member chooses the token's workspace, repositories and access
on the consent page (see [Clients that sign in with OAuth](modes.md#clients-that-sign-in-with-oauth)). An older
skill that names a single `repo` works as before.

## Tools

Each tool returns its result as JSON. "Holder only" tools work only for the agent that holds a live pick on the card
(see [Lifecycle](lifecycle.md#picking-and-moving-cards)).

### Repositories

| Tool            | Who may call | What it does                                                                     |
| --------------- | ------------ | -------------------------------------------------------------------------------- |
| `repo_register` | Owner, admin | Registers a repository by git URL; the server generates its hash and reads it.   |
| `repo_sync`     | Any agent    | Re-reads `.cardout.yaml` on the default branch, or uses `rules_yaml` without it. |
| `repo_rules`    | Anyone       | Reads the rules in force and the stored repository, without reading it.          |

`repo_register` takes an `https://`, `ssh://` or `git@host:owner/repo` URL; local paths and `file://` are refused.
The server stores the canonical form, generates the 8-character hash, and reads the repository before it answers.
A URL the board already has returns `conflict: repository <url> already exists as <HASH>`, so an agent can use that
hash. Access tokens for private repositories are set on the board, never through MCP. With an agent token the
repository joins the token's workspace, and the URL is checked against that workspace's repositories alone; only an
owner's or admin's token with write access to every repository may register one, any other answers `forbidden`.
In service mode a registered repository is one of the new repositories the server [alerts](modes.md#alerts) the
CardOut admins of, when an alert channel is set.

On a server that [reviews new repositories](modes.md#reviewing-new-repositories), `repo_register` can answer the
repository with `review: "pending"`: it is stored but not read (`readStatus` `unknown`), and it waits for a CardOut
admin. Every agent token's registration waits, a CardOut admin's own included; the server's bearer token skips the
review. Tell the user that an admin has to approve it, and do not retry: registering the URL again answers
`conflict`. Until then, and for a `rejected` repository, `repo_sync`, `card_file`, `card_file_tree`, `card_queue`,
a `card_convert` that creates a card (one that wraps the card in a new one) and `card_pick` answer `not_approved`,
and `card_wait` leaves its cards out, also when it is named, so a coordinator idles instead of looping between a wait
and a refused pick. A `card_convert` that creates no card still works. `repo_rules`, `card_list` and `card_get` still
read it, and the holder of a card picked before the repository closed can still finish it.

`repo_sync` returns `{repo, rules, source, rulesFile}`, plus `sources` when it was sent `defaults_yaml`. When the
repository has a URL and the server can read it, the
server reads `.cardout.yaml` from the default branch itself. `rulesFile` says what it found:

- `present`: it applies that file, ignores `rules_yaml`, and returns `source: "remote"`.
- `missing`: it takes `rules_yaml` as the rules in force and returns `source: "agent"`. Without `rules_yaml`, it
  keeps the rules an agent sent earlier (`source: "agent"`), else applies the default rules (`source: "remote"`).
- `unknown`: it cannot read the repository (`repo.readStatus` is `unreadable`, or there is no URL); `rules_yaml` is
  required and it returns `source: "agent"`.

`rules_yaml` is at most 64 KiB. Rules an agent sent while the default branch has no file stay in force on every merge
check until a `.cardout.yaml` lands there; see [Rules kept local](repo-rules.md#rules-kept-local), which also covers
what this mode means for security.

Rules decide what every member's agents run on their own machines (`verify`, `skills`), so with an agent token only
an owner's or admin's may send `rules_yaml` or `defaults_yaml`; any other answers `forbidden`, and a member's sync
leaves the home defaults stored as they were. Rules an agent sends (`rules_yaml` or `defaults_yaml`) never make a
repository public: `seo.visibility: public` from them stays `private`. Only the default branch's `.cardout.yaml` can
make it public; `rules_yaml` can keep it so while the server cannot read the repository. Each change of the rules is
logged with the agent and the token's member, and written to the workspace's [audit log](api.md#audit-log)
(`rules.change`, and `repo.visibility` when it turns public or private).

`defaults_yaml` (at most 64 KiB) is the text of the agent machine's global defaults file, `~/.cardout.yaml` or
`~/.cardout.yml`. The server lays the built-in defaults, then `defaults_yaml`, then the repository's file (or
`rules_yaml`) over each other key by key: maps merge, a list replaces the whole list, and a repository file with
`inherit: false` takes no defaults. It keeps them for the repository's merge checks until the next `repo_sync`; a
sync without `defaults_yaml` clears them, so an older skill gets exactly the answer it always did. An invalid file is
refused with `invalid: defaults_yaml (...): <key> ...` and changes nothing. Stored defaults that a newer server no
longer accepts fail any other sync that would use them (one whose repository file does not set `inherit: false`) with
`invalid`, until an owner's or admin's `repo_sync` replaces them, or clears them by sending none. With `defaults_yaml`
sent, the answer also carries `sources`: for each key such as `agents.parallel`, where its value comes from, `built-in`,
`home` or `repo`. See [Home defaults](repo-rules.md#home-defaults).

`rules` carries every rule in force, `language` among them: the language tag agents write card text and comments
in (`agents.language`, such as `zh-TW`), or `""` when the repository sets none. See
[Repository rules](repo-rules.md#card-language). `skills` lists the skills every sub-agent invokes, in order, to
work a card (`agents.skills`, such as `["wisdom:code", "wisdom:review"]`), or `[]` when the repository sets none.
See [Repository rules](repo-rules.md#required-skills). `steps` holds the agent, model and skills of each step
(`agents.steps`), in the shape of a [card's own](#steps), and is left out when the repository sets none; an agent works
by the card's `step`, which is already resolved from it. `autoQueuedBy` is `human` or `any` (default `human`): the
`queued_by` that `auto` passes to `card_wait` (`agents.auto_queued_by`). `any` means a card an agent queued is no
longer confirmed by a person before `auto` works it; a manual goal still asks for its one confirmation. See
[Repository rules](repo-rules.md#auto-queue). `mergeMethod` is `merge`, `rebase` or `squash` (default `merge`): how an
agent lands a pull request (`agents.merge_method`). See [Repository rules](repo-rules.md#merge-method). `issueSync` is
`off`, `linked` or `all` (default `linked`): what the server writes to the repository's GitHub issues
(`github.issue_sync`). An `all` in `defaults_yaml` always counts as `linked`, and so does one in `rules_yaml` unless
`all` is already in force and the server cannot read the repository. See [Repository
rules](repo-rules.md#github-issue-sync).

`repo_rules` returns the rules in force with one more field, `repo`: the repository as the board stored it, and
`sources` (as in `repo_sync`) while home defaults apply. It does not read the repository, so an agent can check which
repository a hash belongs to (its `url`) before it syncs.

Each repository in a result carries `url`, `defaultBranch`, `readStatus` (`unknown`, `ok`, `unreadable` or
`no_url`), `lastReadError`, `lastReadAt` and `rulesHash`, the legacy `repo.hash` in the `.cardout.yaml` last read (null
when the file or the key is missing). It is informational only: the server's `hash` comes from the git URL, nothing
needs to write it into the file, and agents use the server's hash in trailers. `hasToken` says whether the server
holds a read token for it and `tokenSource` where that comes from (`none`, `repo` or `login`), never the token itself.
`needsRelink` is true for a repository a workspace import brought in with no token and no GitHub App installation,
until the server first reads it: tell the user to set a token or link the App in Repo setup.
`review` is `pending`, `approved` or `rejected`, a CardOut admin's decision on the repository; one that was never
reviewed is `approved`.
`rulesFile` is `present` or `missing`
from the last read (null before one), `rulesSource` is `remote` or `agent` for the rules in force (null before any
sync), and `rulesSyncedBy` and `rulesSyncedAt` name who synced them (an agent's name, or `merge-check` for the
server's own read) and when. `lastCheckAt` is the merge checker's
last read and `nextCheckAt` that time plus the rules' merge interval; both are null when the server never checked the
repository or cannot read it.

### Skill

| Tool            | Who may call | What it does                                                                   |
| --------------- | ------------ | ------------------------------------------------------------------------------ |
| `skill_version` | Anyone       | Returns `{version}`, the version of the skill this server serves at `/skill/`. |
| `skill_install` | Anyone       | Returns `{version, files, command}`: a script writing the skill; no token.     |

Both take an optional `agent` (default `claude`); an unknown one answers `invalid`. See
[Skill version](#skill-version) and [Skills per agent](#skills-per-agent).

### Run reports

| Tool         | Who may call | What it does                                                             |
| ------------ | ------------ | ------------------------------------------------------------------------ |
| `run_report` | Any agent    | Files a run's report on the board: why it ended, its text, each outcome. |

A coordinator holds no card, so it cannot comment on one; `run_report` is where it leaves its report when a run stops
or ends. It is not a holder tool and takes no `pick_token`. `run` names the run (at most 100 characters; the agent
name when left out), `reason` says why the run ended (1..1000 characters), and `text` is the report in Markdown (at
most 20000 characters). `cards` lists each card the run worked, at most 200, as `{key, outcome, reason?}`: `key`
must be a card key of the repository, `outcome` is 1..40 characters (such as `landed`, `passed`, `blocked`,
`closed`, `skipped` or `failed`) and `reason` at most 1000. A report over a limit returns `invalid`; an unknown
repository returns `not_found`.

It returns the stored report: `{id, repo, agent, run, reason, text, cards, at}`. The board keeps the newest 100
reports of each repository, drops older ones, and shows the newest below the Blocked and Closed lists (see
[Board](board.md#run-reports)); `GET /api/v1/repos/:hash/runs` lists them (see [Card API](api.md)).

### Reading cards

| Tool        | Who may call | What it does                                                           |
| ----------- | ------------ | ---------------------------------------------------------------------- |
| `card_list` | Anyone       | Lists repositories' cards in rank order, without their activity logs.  |
| `card_get`  | Anyone       | Reads one card with its activity log.                                  |
| `card_tree` | Anyone       | Reads a card and all of its descendants, without their activity logs.  |
| `card_wait` | Anyone       | Waits until a repository has a task or bug ready for an agent to pick. |

`parent` keeps only the direct children of that card key.

`card_list` and `card_wait` read the repositories named in `repo` and `repos`, together and without repeats; `repo`
alone works as before. Every card they return carries `repo`, its repository hash.

| Input                           | Repositories read                                                            |
| ------------------------------- | ---------------------------------------------------------------------------- |
| `repo`                          | That one, exactly as before.                                                 |
| `repos`, with or without `repo` | Those, at most 100: `repo` first, then `repos` in order.                     |
| Neither, or `repos` `[]`        | Every repository you can access: today all of the token's workspace.         |
| One you cannot access           | As an unknown one: `not_found` from `card_wait`, `invalid` from `card_list`. |

`card_list` returns each repository's cards in rank order, one repository after another. A `card_wait` that names
none also watches repositories registered while it waits.

`card_list` answers a page at a time: at most `limit` cards (1 to 1000, 500 when left out; anything else is
`invalid`), filling the page across the repositories in turn. When more may follow, its answer carries `next_cursor`;
call `card_list` again with the same `repo`, `repos` and filters and `cursor` set to it, until an answer comes without
one (that last page may be empty). The cursor is opaque: it names the repository the list stopped in and where, so a
card moved or removed meanwhile does not skip or repeat the others. A cursor the server did not write, or one naming a
repository the call does not read, is `invalid`; one naming a repository you cannot access is `not_found`.

Every card these tools return carries `issue`: `{number, url}` for a card linked to a GitHub issue, `null`
otherwise. An agent working such a card adds `Refs: #<number>` beside the trailer in each commit and names the
issue in its pull request; see [Repository rules](repo-rules.md#issue-references). A card waiting for the server to create
its issue has `issue` `null` and carries `issuePending` instead, with the last failure in its `sync` (see
[Creating issues](api.md#creating-issues)); it is worked as a card without an issue until `issue` is set.

Every card also carries `dependsOn`, the keys of the cards it depends on, `waitingOn`, those an `initial` or `queued`
card still waits on, and `closedDeps`, those of them closed having neither passed nor merged; each is `[]` when
empty (see [Dependencies](#dependencies)).

Every card also carries `step`, the [step](#steps) it is in with who may pick it now and the skills to run, `null` when
it is in none, and `steps`, its own settings per step, left out when it has none.

Every card also carries `routine`, `true` on a routine task, and `round`, the rounds it has finished, `0` until the
first ends (see [Routine tasks](#routine-tasks)).

Every card also carries `lastQueue`, its latest `queue` event as `{at, actor}`, left out when it was never queued,
and, while it is `blocked`, `lastBlock`, the event that blocked it as `{at, actor, text}`. A tool that returns one
card, such as `card_get`, also returns its `activity`; a tool that returns a list or a tree of cards (`card_list`,
`card_wait`, `card_tree`, `card_file_tree`, `card_queue`, `card_unqueue`) leaves `activity` out.

### Short keys

Every card also carries `shortKey`, its key without the repository hash: `CO-86` for `CO-3F9A1B2C-86`. Every tool
that takes `key` also takes the short form, with an optional `repo`, the repository hash:

| Input                              | Resolves to                                                           |
| ---------------------------------- | --------------------------------------------------------------------- |
| `CO-<ID>` and `repo`               | `CO-<repo>-<ID>`; `not_found` when that repository has no `<ID>`.     |
| `CO-<ID>`, in one repository       | That card's full key.                                                 |
| `CO-<ID>`, in several repositories | `invalid`, naming each candidate full key: pass `repo` or a full key. |
| `CO-<ID>`, in no repository        | `not_found`, as before.                                               |
| A full key `CO-<HASH>-<ID>`        | Itself; `repo` is ignored.                                            |

Short keys are only for tool inputs: `stacked_on`, `depends_on`, `parent` and `exclude` still take full keys, and
the [merge check](#merge-check) counts only a trailer with the full key, so `Cardout: CO-86` never merges a card.

`card_wait` returns `{cards}`: every unpicked task and bug in `queued`, `planning`, `processing` or `verifying` whose
key is not in `exclude` and whose `waitingOn` is empty, at once when there are any, else as soon as one appears.
Each repository's cards keep their rank order; across repositories they are interleaved by when each was last
queued (its latest `queue` event), earliest first, so one busy repository cannot fill the list. A single
repository's come in rank order, as before. It waits up to `timeout_seconds` (1..120, 60 by default); `exclude`
holds at most 500 keys. A coordinator that has nothing left to start calls it to idle until a human queues more
work. With `goals` `true` it also returns every unpicked `verifying` epic and story, waiting for its
[goal verification](cards.md#goal-verification), in rank order among the tasks and bugs; `queued_by` then looks at
the latest `queue` event of the tasks and bugs beneath it. Without `goals` it returns tasks and bugs only, as an
older skill expects. With `plan` `true` it also returns every unpicked
[empty goal](cards.md#planning-an-empty-goal), an epic or story with no cards beneath it, in `queued` or `planning`,
waiting to be planned, among the tasks and bugs; its own latest `queue` event places it across repositories and is
the one `queued_by` looks at, as for a task. Without `plan` it returns no empty goal, as an older skill expects.

| Input or case        | What happens                                                                                 |
| -------------------- | -------------------------------------------------------------------------------------------- |
| `queued_by` `human`  | The default: only cards whose latest `queue` event is a person's; no event, left out.        |
| `queued_by` `any`    | Cards queued by agents too.                                                                  |
| `agent` set          | Only cards whose [step](#steps) is for any agent, or for one that name starts with.          |
| `model` set          | Only cards whose step is for any model, or for one it matches as `card_pick` checks it.      |
| No `agent`, `model`  | Cards for any agent or model: the filter is off, and `card_pick` still checks both.          |
| Time runs out        | An empty list.                                                                               |
| The server stops     | An empty list at once, when it begins [stopping](modes.md#stopping).                         |
| Its token stops      | `not_found`: the agent token expired, was revoked, or its member was removed or deactivated. |
| 16 waits in progress | `busy: too many waiters`: the server holds at most 16 at once. Wait, then call again.        |
| Agent token's limit  | `busy: too many waiters`: at most 4 per agent token and 8 per workspace's tokens.            |

With `agent` and `model` set, a card worked by three agents is offered to each only while it is in that agent's step. A
card in no step, a passed one, goes by its own `agent` and `model`.

A wait checks its agent token before each read, so a token that stops working ends it with
`not_found: the agent token is no longer valid`, a [deactivated](modes.md#deactivating-a-user) user's at once.

`auto` passes `rules.autoQueuedBy` as `queued_by` (see [Auto queue](repo-rules.md#auto-queue)). With `any`, cards an
agent queued are no longer confirmed by a person before `auto` works them. A manual goal's confirmation is unchanged.

The `cardout_mcp_waiters` gauge in [`/metrics`](modes.md#metrics) counts the waits in progress.

### Filing cards

| Tool             | Who may call | What it does                                               |
| ---------------- | ------------ | ---------------------------------------------------------- |
| `card_file`      | Any agent    | Files one new card at the bottom of the backlog.           |
| `card_file_tree` | Any agent    | Files a whole card tree, such as an epic with its stories. |

`root` is `{type, subject, summary?, ac?[], ref?, for_agent?, model?, steps?, depends_on?[], routine?, children?[]}`,
and each child has the same shape, filed in order: the root, then its children in order, each before its own children.
`depends_on` names the tasks or bugs the new task or bug depends on: an existing card's key, or, for a card of the same
call, its `ref`. A `ref` is a label for this call only (a letter, then up to 31 letters, digits, `_` or `-`,
case-sensitive, not starting with `CO-`, unique in the call), neither stored nor returned. It resolves only to a card
filed earlier in the call, so list a card before any card that depends on it: a `ref` of a later card answers
`invalid`, and anything else that is not an existing card's key, such as an invented `<T1>`, answers `not_found`.
Filing stays all-or-none. A new card lands in `initial`, where no agent picks it until it is queued. A tree holds at
most 200 cards, 3 levels deep, and a card depends on at most 50 others. Each card must fit the hierarchy beneath its
parent, an epic only at the top level, a story beneath an epic, a task or bug beneath a story, or the call answers
`invalid` with the reason (see [Cards](cards.md#types-and-hierarchy)).

`for_agent` sets the card's `agent`, the agent name prefix that may pick it (`agent` already names the caller), and
`model` the model its sub-agent runs on (see [Cards](cards.md#agent-and-model)); empty leaves either unset. Every
card the tools return carries `agent` and `model`, `null` when unset.

`steps` sets who works each step of this one card and the skills it must run, in place of the repository's (see
[Steps](#steps)): `{plan?, process?, verify?}`, each `{agent?, model?, skills?[]}`. A bad value answers `invalid` naming
its key, such as `steps.plan.model`, and an unknown key is refused.

`routine` `true` files a [routine task](#routine-tasks); left out or `false`, a plain card. `routine` on an epic,
story or bug answers `invalid`, and nothing in the call is filed.

### Queueing cards

| Tool           | Who may call | What it does                                                               |
| -------------- | ------------ | -------------------------------------------------------------------------- |
| `card_queue`   | Any agent    | Moves an unpicked task, bug or empty goal from `initial` to `queued`.      |
| `card_unqueue` | Any agent    | Moves an unpicked task, bug or empty goal from `queued` back to `initial`. |

An empty goal, an epic or story with no cards beneath it, is queued and unqueued itself, like a task, so an agent can
pick it to plan it (see [Cards](cards.md#planning-an-empty-goal)). On an epic or story with cards beneath it, both act
on every unpicked task, bug and empty story beneath it, at any depth, in rank order: `card_queue` queues every `initial`
one, `card_unqueue` takes every `queued` one back. Both return `{cards}`, the cards they moved, and record a `queue` or
`unqueue` event on each, with `text` as its comment. A task, bug or empty goal in another status, or one somebody holds,
returns `forbidden`; an epic or story with nothing to move returns `invalid`. `card_queue` on an epic or story first
orders the cards it queues by their `depends_on` within that batch, in their own board positions, and returns them in
that order; a dependency cycle within the batch returns `invalid` and queues nothing (see
[Lifecycle](lifecycle.md#queueing-a-card)).
Humans do the same on the board or through `POST /api/v1/cards/:key/queue` and `/unqueue` (see
[Lifecycle](lifecycle.md#queueing-a-card)).

### Converting cards

| Tool           | Who may call | What it does                                                         |
| -------------- | ------------ | -------------------------------------------------------------------- |
| `card_convert` | Any agent    | Changes a card's type and reshapes the cards beneath it in one step. |

`card_convert` is the MCP form of [`POST /api/v1/cards/:key/convert`](api.md#converting-a-cards-type), with the same
`type` and `mode`, and `dry_run` for its `dryRun`; it answers the same errors and returns the same
`{key, repo, type, mode, dryRun, changes}`. It is not a holder tool and takes no `pick_token`: it answers `forbidden`
when the card or any card beneath it is picked, `processing`, `verifying` or `merged`. With `"dry_run": true` it
changes nothing and returns the `changes` the conversion would make. It writes, so an agent token needs write access
to the card's repository, even for a dry run. An agent converts a card only when a person asks for it, and shows them
the dry run's `changes` first (see the skill's `SKILL.md`).

### Editing cards

| Tool        | Who may call                | What it does                                                   |
| ----------- | --------------------------- | -------------------------------------------------------------- |
| `card_edit` | Any agent, the user accepts | Changes the subject, summary or acceptance criteria of a card. |

`card_edit` takes the new text of each field to change; `ac` replaces the whole list, and an empty `summary` or `ac`
clears it. It is not a holder tool and takes no `pick_token`: only an `initial` or `queued` card nobody holds can be
edited, and an epic or story only while every card beneath it, at any depth, is `initial`, `queued` or `closed` and
unpicked. Any other card answers `forbidden` before the user is asked; to say something there, [reply](#replying).

The server, not the agent, then asks the user to confirm, through MCP elicitation. The question names the card and the
agent, and shows each changed field before and after, or the current subject when that stays. It takes one or more pages,
asked one after another: the user ticks **OK** and accepts each, all within the same 2 minutes, and nothing is written
until the last is accepted. The first page not accepted ends the question:

| Answer                | What happens                                                                               |
| --------------------- | ------------------------------------------------------------------------------------------ |
| Tick and accept, all  | The card is written, with an `edit` event per changed field, its old text in a code block. |
| Accept without a tick | Nothing is written: `forbidden`, the **OK** box was not ticked.                            |
| Decline               | Nothing is written: `forbidden`, the user declined.                                        |
| Dismiss               | Nothing is written: `forbidden`, the user dismissed the question.                          |
| Not done in 2 minutes | Nothing is written: `forbidden`, the user did not answer or finish.                        |

After the last accept the server checks the agent's access and the card once more: a card whose text changed meanwhile
answers `conflict`, and one that was picked or started `forbidden`. After a call that failed or timed out, read the card
again before retrying.

Quoted rows start with a mark: `>` is a new line of the card's text, `>+` goes on with the row above after a space, and
`>-` goes on without one. A character that does not show, or a rare one of no reliable width, is written as its code
point, such as `[U+200B]`; so is Korean in decomposed form (NFD).

A question of more than 8 pages is refused with `invalid` before the user is asked. For one paragraph that is roughly
7,800 English or 3,960 Chinese characters, old and new text together. The old text counts too, so change one field per
call when both are long.

Only so many questions may wait for an answer at once: 64 server-wide, 4 per MCP session and, for agent tokens, 16 per
workspace and 4 per token. Past a cap `card_edit` answers `busy`, asks nobody and writes nothing: try again once an open
question is answered. A client that vanishes with a question open keeps its slot for up to 2 minutes. The limits of
`card_wait` are counted apart.

The MCP client must support form elicitation. Without it `card_edit` answers `forbidden`, and a person edits the card on
the board instead. The client must also show the description of a form field, as the text is there, and a terminal window
should be at least 80x30 to show a whole page.

What the confirmation does not protect against:

- **A client that answers by itself.** The server knows only that the client reported an acceptance, not that a person
  gave it.
- **The REST API.** `PATCH /api/v1/cards/:key` still edits a card without confirmation, a held one included, for an agent
  token that may write or `CARDOUT_TOKEN` in service mode, and by default for any local program in standalone mode (see
  [Sign-in is identity, not access control](modes.md#sign-in-is-identity-not-access-control)).
- **Hidden text.** Characters that do not show are marked, but Markdown and HTML are not escaped: a client that
  renders the question may hide part of it.

### Working a card

| Tool           | Who may call | What it does                                                                       |
| -------------- | ------------ | ---------------------------------------------------------------------------------- |
| `card_pick`    | Any agent    | Picks a task or bug in `queued` or past it, or an epic or story to plan or verify. |
| `card_release` | Holder only  | Gives the card back without changing its status.                                   |
| `card_renew`   | Holder only  | Extends your handle time on a card you are still working on.                       |
| `card_status`  | Holder only  | Moves the card to its next status, with a comment.                                 |
| `card_comment` | Any agent    | Adds the holder's comment; without a `pick_token`, a [reply](#replying).           |
| `card_link`    | Holder only  | Records the branch, pull request URL, stacked-on base and/or dependencies.         |
| `card_fail`    | Holder only  | Records a failed verification and sends the card back to `processing`.             |
| `card_pass`    | Holder only  | Records a passed verification; a task or bug waits for the merge check.            |
| `card_block`   | Holder only  | Blocks a card you cannot finish, saying why, and drops it.                         |
| `card_close`   | Holder only  | Closes a card that will not be done, saying why.                                   |

`card_status` takes `to` as the one next step from the card's status: `queued` → `planning` → `processing` →
`verifying`, or `verifying` → `processing`. Only a task or bug in `queued`, `planning`, `processing` or `verifying`
can be picked: picking an `initial` card returns `forbidden` (queue it first), so does picking a card whose `agent`
your name does not start with (`<key> is for <agent> agents`),
so does picking a card whose [step](#steps) is for another agent or model,
so does picking a `queued` card that still waits on a
dependency (`<key> waits on <deps>`), and when the repository requires
acceptance criteria, a `queued` card without any comes back `blocked`. An epic or story with cards beneath it takes
its status from them (see [Cards](cards.md#epic-and-story-status)), and is picked only while it is `verifying`, for its
[goal verification](cards.md#goal-verification): any other pick returns `forbidden`, and one without acceptance
criteria comes back `blocked` under the same rule. On such an epic or story `card_pass` with the evidence makes
it `merged` at once (no merge check), `card_block` with the gaps makes it `blocked`, and `card_status` and `card_fail`
answer `invalid`. When verification fails as many times as the repository's
`blocked.max_retries`, `card_fail` moves the card to `blocked` instead.

`card_status` with `changes_requested: true` hands a `verifying` card back after a reviewer asked for changes on its
pull request (`reviewDecision` `CHANGES_REQUESTED`): `to` must be `processing`, and any other `to` or status answers
`invalid`. The server counts a review round in the card's `reviewRounds`, apart from `verifyFailures`, and clears its
pass as any move back does; the round that reaches the repository's `blocked.max_review_rounds` moves the card to
`blocked` instead, with a note that the limit is reached, and drops the pick. A human unblocking the card sets both
counts to zero. A `merged` card is closed only by a human on
the board: no tool closes one, singly or in bulk, and `card_close` on it answers `forbidden` (see
[Lifecycle](lifecycle.md#closing-merged-cards)). Agents still merge their own pull requests when `autoMerge` is on.

An empty goal is picked in `queued` or `planning`, to be planned (see
[Lifecycle](lifecycle.md#planning-an-empty-goal)); the `agent` and acceptance criteria rules apply to it as to a
`queued` task. Its holder moves it with `card_status` only from `queued` to `planning`: `planning` → `processing`
answers `invalid`, because an empty goal is planned and filed, never built, and `card_pass` and `card_fail` are
refused too. `card_block` carries the task proposal in its `text`, as JSON that `card_file_tree` files as it is. A
human unblocks it to `queued`, which logs a `queue` event by that human, or to `initial`. Filing a card beneath it,
with `card_file` or `card_file_tree` and the goal as `parent`, ends the pick: the goal goes back to `initial` and
from then on takes its status from its cards. The holder therefore comments its summary first and files last, and a
card anyone else files beneath it ends its planning the same way.

#### Replying

An agent that does not hold a card answers on it with `card_comment` and no `pick_token`: on any card but a `closed` one,
which answers `forbidden`, whether or not someone else holds it. The text is logged as a `reply` event, and the card's
status, pick and handle time stay as they are. The holder still needs its `pick_token`: without it, `card_comment` answers
`forbidden`. A reply on a card linked to a GitHub issue, a `merged` card included, is posted to that issue as a
comment is, unless the repository's issue sync is `off` (see [Issue sync](api.md#issue-sync)).

### Steps

A card is in one of three steps, each of which can be for another agent, model and set of skills (see
[Repository rules](repo-rules.md#steps) for what they cover, how a repository sets them and which setting wins). The
card's `step` says what holds now:

| Field            | Holds                                                                                        |
| ---------------- | -------------------------------------------------------------------------------------------- |
| `name`           | `plan`, `process` or `verify`.                                                               |
| `agent`, `model` | Who may pick the card in this step; `null` for any.                                          |
| `source`         | Where they come from: `step` or `card` (the card's own), `rules` (the repository's) or `""`. |
| `skills`         | The skills to run in this step, in order; `[]` for none.                                     |
| `enforced`       | `true` when the card cannot leave the step until every one of `skills` is reported.          |

`step` is `null` for a card in any other status, one that has passed, and an epic or story `queued` only because its
cards are. A pick by somebody else is `forbidden`: `<key> is for <agent> agents in its <step> step`, or
`<key> is for model <model> in its <step> step`; when `source` is `card`, without the `in its <step> step`.

**Reporting skills.** `card_status` takes `skills`, the names of the skills you ran, as the card leaves `planning` or
`processing`, and `card_pass` as it passes. In an `enforced` step each of `step.skills` must be there, spelled the
same; more are welcome. Otherwise nothing moves and the answer is `invalid`: `<key> cannot leave its <step> step:
skills not reported: <a>, <b>; run them and name them in skills (update the CardOut skill if yours does not report
them)`.

A report holds at most 50 names and is logged on the card as a `link` event,
`Skills run in the <step> step: <a>, <b>`. `card_fail`, `card_block`, `card_close` and `card_release` need none,
nor does `queued` → `planning`. An empty epic or story ends its planning by filing its cards, not by a move, so its
skills are not checked, even when `enforced` is `true`. `skills` sent on `queued` → `planning`, or on `verifying` →
`processing` without `changes_requested`, is ignored and not logged. A `card_status` with `changes_requested` takes none
either: `skills` with it is `invalid`.

**Handing over.** When a move takes the card into a step for another agent or model and you are not it, the move also
ends your pick, and the card it returns has `handedOver` `true`; otherwise the field is left out. This can happen on
any `card_status` past `planning` and on `card_fail`, never on `card_pass`. Trust `handedOver`, not `pick`: the next
agent may have picked the card before you read the answer. Your `pick_token` is void from then on, so make the move
your last call: push, record the branch with `card_link`, comment what the next agent needs, then move. The card's log
says `Handed over: the <step> step is for <agent> agents on model <model>`, a `release` event by you, leaving out the
agent or the model when the step does not set it.

The next agent may be on another machine, so a card with no `branch` recorded is not handed over into `verifying`,
except a [routine task](#routine-tasks). The move answers `invalid` and changes nothing:
`<key> has no branch to hand over: push it and record it with card_link first`.

### Pick tokens

A successful `card_pick` returns the picked card with one more field, `pick_token`: the holder's proof of the pick.
It is the only time the server shows the token; it never appears in `card_get`, `card_list`, the REST API, the
board's events or the server log, and the server keeps only its hash. Every "Holder only" tool takes it as a required
`pick_token` input; `card_comment` takes it from the holder and is a [reply](#replying) without it. A call to a
"Holder only" tool without it is rejected as a bad input, and a wrong one answers `forbidden`, even under the holder's
agent name, so another session that reuses an agent name cannot act on the card. A pick that comes back `blocked`
carries no token.

The agent that picked keeps the token in its own context only: never in a card comment, a commit, a pull request, a
file or a message to another agent. Each pick issues a new token, and ending the pick (release, block, close,
a [handover](#steps),
`merged`, or the handle time running out) voids it. The CardOut skill's coordinator never picks and never passes a
token on: each sub-agent picks its own card and gets its own token.

**Upgrading.** A server and skill from before pick tokens must be upgraded together: an older skill sends no
`pick_token`, so every holder tool it calls is rejected. A card picked before the upgrade has no token, so its
holder cannot act on it: wait for its handle time to run out, then pick the card again and use the new token.
Humans on the board need no token.

### Merge check

There is no working merge tool: the server runs the merge check itself. When a card first moves to `verifying`, the
server records the default branch's head, and only commits that land after it count for the card; a card that comes
back to `verifying` keeps it. For each passed
card it reads the default branch at most every `merge_check.interval` for a commit carrying
`<trailer>: CO-<HASH>-<ID>`, marks the card `merged` when it finds one, and blocks it after `merge_check.limit`
checks without one. A pull request merged before the card reaches `verifying` is therefore missed. A check the
server cannot make, because the repository is unreadable, is not counted. These changes are recorded with the actor
`merge-check` of kind `system`.

| Tool           | Who may call | What it does                                                     |
| -------------- | ------------ | ---------------------------------------------------------------- |
| `merge_due`    | Anyone       | Removed: kept only so older skills get a clear error; see below. |
| `merge_report` | Anyone       | Removed: kept only so older skills get a clear error; see below. |

Both take any input and always answer
`invalid: the merge check now runs on the server; add this repository's URL on the board (Repo setup)`.

### Stacked cards

A card whose branch is built on another card's unlanded branch is stacked on it. `card_link` with `stacked_on` set
to the base card's key records that; an empty `stacked_on` clears it, and leaving it out keeps it. The base must be
another task or bug of the same repository, not `closed` and not a [routine task](#routine-tasks), and the stack
must not loop: a bad base returns
`invalid`, `not_found` or `cross_repo`. `card_get` and `card_list` return the base as `stackedOn` (`null` when
none). While the base is not `merged`, the merge check skips the stacked card and counts nothing; when the base
merges, the stacked card's checks start over. `card_close` on a base first looks for its key on the default
branch: when its work has landed, the cards stacked on it go on and the passed ones' checks start over; otherwise
they are blocked (see [Lifecycle](lifecycle.md#stacked-cards)).

### Dependencies

A task or bug that needs another card's work first depends on it. `card_file` and every `card_file_tree` node take
`depends_on`, a list of card keys (a `card_file_tree` node may also name the `ref` of a card filed earlier in the same
call, see [above](#filing-cards)); `card_link` with `depends_on` replaces the holder's card's list, an empty list
clears it, and leaving it out keeps it. Humans set it on the board or with `PATCH /api/v1/cards/:key` `dependsOn`.
Each key must name another task or bug of the same repository that is neither `closed` nor a
[routine task](#routine-tasks), and no chain of dependencies may loop: a bad one returns `invalid`, `not_found` or
`cross_repo`. Keys are upper-cased and repeats dropped.

A dependency is satisfied once it has passed (`verifying` with `passedAt`) or `merged`. Until then an `initial` or
`queued` card lists it in `waitingOn`: `card_wait` leaves the card out and `card_pick` answers `forbidden`, whatever
the card's rank. A dependency closed having neither passed nor merged never passes, so the card keeps waiting and
lists it in `closedDeps` until a human changes its dependencies; one closed after it passed or merged counts as done
(see [Lifecycle](lifecycle.md#dependencies)).

### Routine tasks

A routine task is a task worked again and again on the same card, one round at a time (see
[Lifecycle](lifecycle.md#routine-tasks)). `card_file` or a `card_file_tree` node with `routine` `true` files one;
a human marks or unmarks it on the board or with `PATCH /api/v1/cards/:key` `routine`.

- **A round** is worked like any task: `card_pick`, `card_status`, `card_pass`. It ends when the merge check finds
  its trailer (after the usual `merge` event), or at `card_pass` when the card has neither a branch nor a pull
  request. `card_pass` on such a card returns it already back in `initial`.
- **The reset** moves the card to `initial`, clears `branch`, `pr`, `passedAt`, `reviewRounds`, `verifyFailures`,
  `mergeChecks`, `mergeDueAt`, `verifyBase`, `stackedOn` and the pick, adds one to `round` and logs a
  `reinit` event. The pick token is void; the next round needs a human, or an agent at the user's request, to queue
  the card and a new pick.
- **Nothing waits on it.** `depends_on` or `stacked_on` naming a routine card answers `invalid`, so a coordinator
  never stacks a card on a routine card's branch: the next card of its group starts from `origin/<default>`.

### Inputs

A `?` marks an optional input and `[]` a list. `agent` is your agent name, 1..100 characters.
A name with a hidden, bidirectional or control character, or a space other than the plain one, is refused as `invalid`,
which names the character by its code point, such as `U+200B`. That includes an emoji built with a joiner or a variation
selector.

| Tool             | Input                                                                                            |
| ---------------- | ------------------------------------------------------------------------------------------------ |
| `repo_register`  | `agent`, `url`, `name?`                                                                          |
| `repo_sync`      | `agent`, `repo`, `rules_yaml?`, `defaults_yaml?`                                                 |
| `repo_rules`     | `repo`                                                                                           |
| `skill_version`  | none                                                                                             |
| `skill_install`  | none                                                                                             |
| `run_report`     | `agent`, `repo`, `run?`, `reason`, `text?`, `cards?[]`                                           |
| `card_list`      | `repo?`, `repos?[]`, `status?[]`, `type?[]`, `parent?`, `q?`, `limit?`, `cursor?`                |
| `card_get`       | `key`                                                                                            |
| `card_tree`      | `key`                                                                                            |
| `card_wait`      | `repo?`, `repos?[]`, `exclude?[]`, `timeout_seconds?`, `queued_by?`, `agent?`, `goals?`, `plan?` |
| `card_file`      | `agent`, `repo`, `type`, `subject`, `summary?`, `ac?[]`, `parent?`                               |
| `card_file_tree` | `agent`, `repo`, `parent?`, `root`                                                               |
| `card_queue`     | `agent`, `key`, `text?`                                                                          |
| `card_unqueue`   | `agent`, `key`, `text?`                                                                          |
| `card_convert`   | `agent`, `key`, `type`, `mode?`, `dry_run?`                                                      |
| `card_edit`      | `agent`, `key`, `subject?`, `summary?`, `ac?[]`                                                  |
| `card_pick`      | `agent`, `key`, `model?`                                                                         |
| `card_release`   | `agent`, `key`, `pick_token`, `text?`                                                            |
| `card_renew`     | `agent`, `key`, `pick_token`                                                                     |
| `card_status`    | `agent`, `key`, `pick_token`, `to`, `text`, `changes_requested?`, `skills?[]`                    |
| `card_comment`   | `agent`, `key`, `pick_token?`, `text`                                                            |
| `card_link`      | `agent`, `key`, `pick_token`, `branch?`, `pr?`, `stacked_on?`, `depends_on?[]`                   |
| `card_fail`      | `agent`, `key`, `pick_token`, `text`                                                             |
| `card_pass`      | `agent`, `key`, `pick_token`, `text`, `skills?[]`                                                |
| `card_block`     | `agent`, `key`, `pick_token`, `text`, `cause?`                                                   |
| `card_close`     | `agent`, `key`, `pick_token`, `text`                                                             |
| `merge_due`      | any, ignored                                                                                     |
| `merge_report`   | any, ignored                                                                                     |

`card_file` also takes `for_agent?`, `model?`, `steps?`, `depends_on?[]` and `routine?`, as each `card_file_tree` node
does.

`card_wait` also takes `model?`, the model the caller runs on (see the `card_wait` table above).

`card_block`'s `cause` is one of `question`, `proposal`, `gaps`, `agent_failed` or `rules_change`, and becomes the
card's `blockCause`; left out, it records `unknown`. The server's own causes and any other value answer `invalid` and
leave the card as it was. A card blocked with `rules_change` (its pull request changes `.cardout.yaml` and waits on a
human's review) stays in the merge check: once a commit with its trailer lands on the default branch after its
`verifyBase`, it is marked `merged` and its `blockCause` cleared. A card blocked with any other cause is not checked.

`card_pick` returns the card plus `pick_token`, which every holder tool above takes (see [Pick tokens](#pick-tokens)).
Its `model?` is the model the agent runs on: the server checks it like a card's `model`, keeps it in the card's
`pick.model` until the pick ends, and writes it into the `pick` event as `Picked (model <model>)`. When the card's
`model` is set, a pick without a `model?`, or with one that does not match, answers `forbidden` naming the card's
model. They match when, both in lower case and split into tokens on `- _ : / @ [ ]` (a `.` stays in its token), the
card's tokens appear in a row among the reported ones: `opus` matches `claude-opus-5-5` and `opus-5` matches
`claude-opus-5-5[1m]`, while `gpt-5` does not match `gpt-5.1`, and a card for `gpt-5-mini` is not picked on `gpt-5`.
`card_wait`'s `model?` is matched the same way. A `model?` that is not a valid model (a letter or digit, then letters,
digits and `. _ : / @ [ ] -`, up to 100 characters) answers `invalid` from both tools.

| Card's `model` | Reported `model?`      | Match | Why                                               |
| -------------- | ---------------------- | ----- | ------------------------------------------------- |
| unset          | anything, or none      | yes   | A card without `model` is for every model.        |
| `opus`         | `claude-opus-5-5`      | yes   | `opus` is one of the reported tokens.             |
| `Opus`         | `CLAUDE-OPUS-5-5`      | yes   | Both sides are compared in lower case.            |
| `opus-5`       | `claude-opus-5-5[1m]`  | yes   | `opus`, `5` appear in a row; `[1m]` adds a token. |
| `gpt-5`        | `gpt-5-mini`           | yes   | `gpt`, `5` appear in a row before `mini`.         |
| `o3`           | `o3-mini`              | yes   | `o3` is one of the reported tokens.               |
| `gpt-5.1`      | `openai/gpt-5.1-codex` | yes   | `gpt`, `5.1` appear in a row after `openai`.      |
| `grok-4`       | `xai:grok-4@latest`    | yes   | `:` and `@` split tokens too.                     |
| `opus`         | none                   | no    | A card with `model` needs a reported one.         |
| `gpt-5-mini`   | `gpt-5`                | no    | `mini` is missing from the reported tokens.       |
| `o3-mini`      | `o3`                   | no    | `mini` is missing from the reported tokens.       |
| `gpt-5`        | `gpt-5.1`              | no    | `.` stays in its token: `5` is not `5.1`.         |
| `grok-4`       | `grok-40`              | no    | A token matches whole: `4` is not `40`.           |
| `opus-5`       | `claude-5-opus`        | no    | The tokens must appear in the card's order.       |
| `sonnet`       | `claude-opus-5-5`      | no    | `sonnet` is not among the reported tokens.        |

The `model?` is what the agent says about itself: the server cannot see which model the agent runs on and takes the
value as given. A card's `model` routes work to the right sub-agent; it is not a security boundary, and an agent
on another model that reports a matching one can pick the card. To limit who may pick, use agent tokens and
repository grants (see [API](api.md#agent-tokens)).

Every tool above that takes `key` also takes `repo?`, the repository a short key `CO-<ID>` is in (see
[Short keys](#short-keys)).

`card_list` `q` matches cards whose subject or summary contains the text, ignoring case, up to 200 characters.

There is no tool to reorder or unblock a card: both are for humans, on the board or through the `/api/v1` REST API.
`card_edit` changes only a card's text, and only once the user accepts (see [Editing cards](#editing-cards)).

## Errors

A tool that fails returns a tool error whose text is `<code>: <message>`, such as
`forbidden: agent-1 does not hold CO-3F9A1B2C-7`.

| Code           | Meaning                                                                                            |
| -------------- | -------------------------------------------------------------------------------------------------- |
| `invalid`      | A bad input or move, bad rules, skills not reported, or no branch to hand over.                    |
| `not_found`    | No such repository or card.                                                                        |
| `forbidden`    | Not the holder, a wrong `pick_token`, a card or step not for you or not ready, or a closed parent. |
| `forbidden`    | `card_edit`: the user did not accept, or the client cannot ask.                                    |
| `conflict`     | Someone else holds the card, or the repository already exists.                                     |
| `conflict`     | `card_edit`: the card's text changed while the user was asked.                                     |
| `busy`         | Too many `card_wait` calls, or the repository is busy with another write; call again later.        |
| `busy`         | `card_edit`: too many questions wait for an answer; retry once one is answered.                    |
| `cross_repo`   | The cards belong to different repositories.                                                        |
| `not_approved` | The repository waits for a CardOut admin's approval, or was rejected by one.                       |
| `internal`     | An unexpected server error; the details are in the server log.                                     |
