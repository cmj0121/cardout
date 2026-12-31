# Agents

English | [繁體中文](agents.zh-TW.md)

CardOut is built for AI coding agents such as Claude Code. An agent files cards, picks them, works them through
the [lifecycle](lifecycle.md) and lands them in git, while humans watch and steer from the board. The rules every
agent follows on the board, whatever platform it runs on, are the [protocol](protocol.md); this page covers how an
agent is set up and how the CardOut skill applies them.

## Skill and MCP

An agent works with CardOut through two pieces that play different roles:

| Piece             | Role                                                                                        |
| ----------------- | ------------------------------------------------------------------------------------------- |
| **CardOut skill** | The workflow: how to file a card, how to work one, when to comment, when to stop and block. |
| **MCP**           | The access: reading, filing, picking, moving and commenting on cards on the CardOut server. |

The skill knows _how_ to work; MCP gives it _something to work on_. The skill works in your local clone, on your
machine: it builds, commits and pushes there. The server reads only what it needs from the repository's remote, its
`.cardout.yaml` and the commits on its default branch (see [Repository rules](repo-rules.md#which-rules-are-in-force)).

## Install

With the server running (`bin/cardout serve`), register its MCP endpoint and tell the agent where the skill is:

```sh
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

The agent fetches the skill files into `~/.claude/skills/cardout/`, or `.claude/skills/cardout/` for one project.
After a restart of Claude Code, ask it, in a repository, to set the repository up for CardOut or to file a card.
The board's **Repo setup** shows both lines for your own address. See [MCP](mcp.md) for the endpoint and every
tool an agent can call.

### Updating the skill

The install saves the skill's version as `VERSION` next to `SKILL.md`. At the start of every run the skill compares
it with the server's (`skill_version`). When they differ, or the local `VERSION` is missing, the agent tells you,
with both versions, and asks whether to update or go on. When you agree, it fetches the install command through the
`skill_install` MCP tool, which needs no token, and runs it once in the skill's directory; the update takes effect
after you restart Claude Code, and the run goes on with the skill already loaded. The install index's `curl`
command still works too. When it cannot check, it says so in one line and carries on. See
[MCP](mcp.md#skill-version).

### Rules kept local

A repository may keep `.cardout.yaml` out of git, for example in `.gitignore`. At the start of a run the skill syncs
the rules (`repo_sync`); when the server answers that the default branch has no file (`rulesFile: missing`) and
the repository root has a local `.cardout.yaml`, the agent sends that file's text, and its rules are in force until
a `.cardout.yaml` is pushed to the default branch. Any agent that can reach the server can change these rules,
`verify` commands and `skills` included; see [Rules kept local](repo-rules.md#rules-kept-local).

### Home defaults

Rules you want in every repository, such as `agents.parallel`, `agents.skills`, `agents.language` or `verify`, can
live once in `~/.cardout.yaml` (or `~/.cardout.yml`; with both, the skill uses `.yaml` and says so) in the home
directory of the machine the agent runs on. The skill reads it and sends it with every `repo_sync`; each
repository's `.cardout.yaml` overrides it key by key, or ignores it with `inherit: false`. Without the file nothing
changes. **Repo setup** shows which keys came from it (`home`) and which agent sent it; see
[Home defaults](repo-rules.md#home-defaults).

### Local clones

An agent working several repositories finds each one's clone on your machine through the local map
`~/.config/cardout/repos.yaml`, keyed by repository hash, with no token in it:

```yaml
repos:
  09956572: /home/me/src/cardout
```

`cardout clone` writes it. It looks the hash up on the server, clones the repository and records the clone; `--map`
records a clone you already have:

```sh
cardout clone 09956572                    # clone into ./<name>, or name a directory after the hash
cardout clone --map 09956572 ~/src/cardout
```

| Setting         | Where it comes from                                                                             |
| --------------- | ----------------------------------------------------------------------------------------------- |
| Server          | `--server`, else `CARDOUT_URL` in the environment (never `.env`), else `http://127.0.0.1:8080`. |
| Token           | `CARDOUT_TOKEN` in the environment or `.env` only; sent over https or to loopback only.         |
| Clone URL       | The repository's URL on the board, as `https://host/owner/repo`.                                |
| Path in the map | The absolute top level of the clone's work tree.                                                |

The clone's `origin`, as written in its git config, must be the repository's URL. Both are compared in the form the
server stores (lower-case host, no `.git` or trailing `/`, `git@host:path` and `ssh://` read as `https://`, a
GitHub path in lower case), so `git@github.com:cmj0121/cardout.git` matches `https://github.com/cmj0121/cardout`.
A different `origin`, none, or one with credentials in it is refused with the reason. An unknown hash, a hash the
token cannot see or a refused token fails with an error too; none of these writes the map. Only that hash's entry
changes: every other entry is kept, and a map that does not parse is left as it is. The map is written mode `0600`.

`cardout clone` looks the hash up in `GET /api/v1/repos`, the `default` workspace's list (see
[API](api.md#workspaces)). In service mode set `CARDOUT_TOKEN` to the server's token or to an agent token of
`default`. An agent token of another workspace answers `not_found` there, so for that workspace's repositories clone
them yourself and add their entries to the map by hand, in the format above.

### Any other agent

An agent other than Claude Code starts from the agent-neutral instructions template, `AGENTS.md`, which the server
serves at `/skill/agent/AGENTS.md` (source: [`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md)). It says how to
connect the MCP server, what to check at the start of every run (version, repository, rules), how to file cards and
how to work them in the protocol's [single-agent mode](protocol.md); every rule links to the protocol instead of
restating it, and it names no Claude Code tool.

```text
Read http://127.0.0.1:8080/skill/agent/ and install CardOut.
```

That install index fetches `AGENTS.md`, the protocol it links to (`references/protocol.md`) and `VERSION` into
`~/.cardout/agent/`. Reference that `AGENTS.md` from the agent's own instructions file, and add only what your
platform does differently under its **Platform notes**: Codex and Grok instructions build on it. The template
checks its version at the start of every run with `skill_version` and updates through `skill_install`, both with
`agent` `agent` (see [MCP](mcp.md#skills-per-agent)).

### Codex

For Codex, CardOut supports OpenAI's **Codex CLI** (`codex`, [`openai/codex`][codex-repo]). It covers what a
CardOut agent needs: a remote streamable HTTP MCP server whose bearer token comes from an environment variable, not
a file ([MCP][codex-mcp], [config][codex-config]); `AGENTS.md` as instructions ([AGENTS.md][codex-agents-md]); and
headless `codex exec` running shell, git and `gh`.

The server serves Codex's instructions at `/skill/codex/` (source: the template
[`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md) and Codex's differences in
[`skill/codex/overlay.md`](../skill/codex/overlay.md)). Its `AGENTS.md` is the agent-neutral template, built from
it when the server starts, with only Codex's differences: where the files live, the CardOut block in Codex's own
`AGENTS.md`, how to add the MCP server, the protocol's single-agent mode, the run name prefix and `for_agent`
`codex`, the model ID, the shell sandbox and asking the user.

```text
Read http://127.0.0.1:8080/skill/codex/ and install CardOut.
```

That install index fetches `AGENTS.md`, `references/protocol.md` and `VERSION` into `~/.codex/cardout/`
(`$CODEX_HOME/cardout/` when `CODEX_HOME` is set). Codex reads `~/.codex/AGENTS.md` in every session and a
repository's root `AGENTS.md` in that repository, so the install then keeps one CardOut block, between the lines
`<!-- BEGIN CARDOUT -->` and `<!-- END CARDOUT -->`, in `~/.codex/AGENTS.md`, or in the file `CARDOUT_AGENTS_MD`
names, such as one repository's `AGENTS.md`. The block only points at `~/.codex/cardout/AGENTS.md`. Run again, it
replaces that block in place and leaves every other line of the file as it was; markers that do not pair stop it
before it writes. Last, it adds the MCP server to `~/.codex/config.toml` (below).

As `card_pick`'s `model`, the full model ID it runs on, a Codex worker passes the model it was started with
(`codex -m <model>`), else `model` in the profile in use or in `~/.codex/config.toml`; when none says, it asks the
user and never guesses.

#### Codex CLI version

This page was checked against Codex CLI `0.174.0` (2026-12-04), the latest stable release on its
[releases page][codex-releases]; use that version or later. `codex --version` shows yours and `codex update`
updates it.

#### Codex MCP server

Codex reads MCP servers from `[mcp_servers.<name>]` tables in `~/.codex/config.toml` (`$CODEX_HOME/config.toml` when
`CODEX_HOME` is set) and, for a trusted project, in its `.codex/config.toml` ([MCP][codex-mcp]). It speaks two
transports, with no `transport` key: a server with `url` is a streamable HTTP server, one with `command` a local
stdio process. CardOut is a streamable HTTP server:

```toml
[mcp_servers.cardout]
url = "http://127.0.0.1:8080/mcp"
bearer_token_env_var = "CARDOUT_TOKEN"
```

| Key                    | Value                                                                                  |
| ---------------------- | -------------------------------------------------------------------------------------- |
| `url`                  | The server's MCP endpoint, `<origin>/mcp`.                                             |
| `bearer_token_env_var` | `CARDOUT_TOKEN`, the variable's name, not the token; leave it out when none is needed. |

Codex reads the token from `CARDOUT_TOKEN` when it connects and sends it as `Authorization: Bearer <token>`, so the
token stays in the environment, never in the file ([config][codex-config]). To add the entry from the command
line, which writes the same table:

```sh
codex mcp add cardout --url http://127.0.0.1:8080/mcp --bearer-token-env-var CARDOUT_TOKEN
codex mcp list
```

`codex mcp list` shows the servers Codex has configured.

#### Codex install and update

The install index above adds the instructions, the CardOut block and this server entry. A Codex agent checks the
instructions' version at the start of every run with `skill_version` and, when it differs and you agree, fetches
the install command with `skill_install`, both with `agent` `codex` (see [MCP](mcp.md#skills-per-agent)). The
command rewrites only `AGENTS.md`, `references/protocol.md` and `VERSION` in `~/.codex/cardout/`, and the CardOut
block. To update a block kept in one repository's `AGENTS.md`, run it with the same `CARDOUT_AGENTS_MD`.

#### Cards for Codex

A Codex agent works every run in the protocol's
[single-agent mode](../skill/cardout/references/protocol.md#single-agent-mode), one card at a time, as coordinator
and then worker, and starts no helper agents. Its run name is `codex-<id>` and its workers `codex-<id>-<n>`, so a
card only Codex may pick has `for_agent` `codex` when filed, or **Agent** `codex` on the board (see
[Cards](cards.md#agent-and-model)).

A card's `model` matches the ID a Codex worker reports token by token (see [MCP](mcp.md#inputs)), so write the
model ID or a run of its tokens: `gpt-6.1-sol`, the example in Codex's [config reference][codex-config], or
`gpt-6.1` for any `gpt-6.1` model, while `gpt-6` does not match `gpt-6.1-sol`, since `.` stays in its token. Set
it only when the card needs that model: a Codex run on another model skips the card, since it cannot start another
model. With [steps](repo-rules.md#steps) set, it works only the steps for the model it runs on. Any other step waits,
until you start a new session on that model with `codex -m <model>`.

#### Codex card walkthrough

For `CO-A87E66E8-93`, worker `codex-9c31` used Codex CLI `0.173.0` and reported the
session's model, `gpt-6.2-sol`, to `card_pick`. It worked alone and used a worktree based on
`origin/main`.

- **Pick and plan** Synced repository rules, claimed the Codex-only card and recorded its plan in CardOut.
  After an interruption, it reclaimed the card when the lease expired and continued from `planning`.
- **Process and verify** Linked its branch, added this walkthrough and ran the repository's `make test`
  verification command.
- **Land** Linked the pull request for the commit carrying `Cardout: CO-A87E66E8-93`. CardOut uses that
  trailer to verify the merge on the default branch.

The session lacked the installed CardOut instructions block and a configured CardOut MCP
connector. The worker read the repository's agent instructions and used the local
streamable HTTP MCP endpoint after approval. The server required authentication even on
loopback. A successful health check established reachability, and an authenticated
`card_get` confirmed access to the board.

[codex-repo]: https://github.com/openai/codex
[codex-mcp]: https://learn.chatgpt.com/docs/extend/mcp?surface=cli
[codex-config]: https://learn.chatgpt.com/docs/config-file/config-reference
[codex-agents-md]: https://learn.chatgpt.com/docs/agent-configuration/agents-md
[codex-releases]: https://github.com/openai/codex/releases

### Grok

For Grok, CardOut supports xAI's official **Grok Build** (`grok`, [`xai-org/grok-build`][grok-build]) and only
that. It covers what a CardOut agent needs: a remote HTTP MCP server with an `Authorization: Bearer` header whose
token comes from an environment variable, not a file ([MCP servers][grok-mcp], [settings][grok-settings]);
`AGENTS.md` and `CLAUDE.md` as instructions ([project rules][grok-rules]); and headless `grok -p` running shell,
git and `gh` ([headless][grok-headless]).

The community [`superagent-ai/grok-cli`][grok-cli] is not supported: it has had no commit or release since
2026-05-15, and it keeps an MCP bearer token in plain text in `.grok/settings.json`.

The server serves Grok's instructions as a Grok Build skill at `/skill/grok/` (source: the template
[`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md) and Grok's differences in
[`skill/grok/overlay.md`](../skill/grok/overlay.md)). Its `SKILL.md` is the agent-neutral template, built from it
when the server starts, with only Grok's differences: the skill frontmatter, where the files live, how to add the
MCP server, the protocol's single-agent mode, the run name prefix and `for_agent` `grok`, and the model ID.

```text
Read http://127.0.0.1:8080/skill/grok/ and install CardOut.
```

That install index fetches `SKILL.md`, `references/protocol.md` and `VERSION` into `~/.grok/skills/cardout/`, Grok's
global skills directory ([skills][grok-skills]), or `.grok/skills/cardout/` for one project, and adds the MCP
server to `~/.grok/config.toml` with `headers = { "Authorization" = "Bearer ${CARDOUT_TOKEN}" }`, which Grok
expands from the environment. An install or update writes only those three files, never `AGENTS.md` or another
instructions file, so running it again keeps everything else the user has. The skill checks its version with
`skill_version` and updates through `skill_install`, both with `agent` `grok`.

Grok Build does not tell a running agent the model ID it runs on, the `model` that `card_pick` takes. A Grok worker
passes the model it was started with (`grok -m <model>`), else `GROK_DEFAULT_MODEL`, else `[models] default` in
`~/.grok/config.toml`; when none says, it asks the user and never guesses.

#### Grok Build version

This page was checked against Grok Build `1.0.45` (2026-09-29), the latest release in its
[changelog][grok-changelog]; use that version or later. `grok --version` shows yours and `grok update` updates it
([getting started][grok-start]).

#### MCP server

Grok reads MCP servers from `[mcp_servers.<name>]` tables in `~/.grok/config.toml` (`$GROK_HOME/config.toml` when
`GROK_HOME` is set) and in a project's `.grok/config.toml`, whose server of the same name replaces the user's
whole ([MCP servers][grok-mcp], [settings][grok-settings]). There is no `transport` key: a server with `url` is a
remote HTTP server, one with `command` a local stdio process. CardOut is a remote server:

```toml
[mcp_servers.cardout]
url = "http://127.0.0.1:8080/mcp"
headers = { "Authorization" = "Bearer ${CARDOUT_TOKEN}" }
```

| Key       | Value                                                                                          |
| --------- | ---------------------------------------------------------------------------------------------- |
| `url`     | The server's MCP endpoint, `<origin>/mcp`.                                                     |
| `headers` | `Authorization` with the token as `${CARDOUT_TOKEN}`; leave `headers` out when none is needed. |

Grok expands `${VAR}` in `url` and `headers` when it loads the file, so the token stays in the environment, never in
the file. The key `bearer_token_env_var = "CARDOUT_TOKEN"`, which names the variable instead, does the same. To add
the entry from the command line, quote the header in single quotes so the shell writes `${CARDOUT_TOKEN}` as it is
instead of the token:

```sh
grok mcp add --transport http cardout http://127.0.0.1:8080/mcp --header 'Authorization: Bearer ${CARDOUT_TOKEN}'
grok mcp doctor cardout
```

`--scope project` writes it to `.grok/config.toml` instead, and `grok mcp doctor` checks the connection. Grok shows
each tool as `cardout__<tool>`, such as `cardout__card_pick`.

#### Install and update

The install index above adds the skill and this server entry. A Grok agent checks the skill's version at the start
of every run with `skill_version` and, when it differs and you agree, fetches the install command with
`skill_install`, both with `agent` `grok` (see [MCP](mcp.md#skills-per-agent)). The command rewrites only
`SKILL.md`, `references/protocol.md` and `VERSION`.

#### Cards for Grok

A Grok agent works every run in the protocol's
[single-agent mode](../skill/cardout/references/protocol.md#single-agent-mode), one card at a time, as coordinator
and then worker, and starts no helper agents. Its run name is `grok-<id>` and its workers `grok-<id>-<n>`, so a
card only Grok may pick has `for_agent` `grok` when filed, or **Agent** `grok` on the board (see
[Cards](cards.md#agent-and-model)).

A card's `model` matches the ID a Grok worker reports token by token (see [MCP](mcp.md#inputs)), so write the Grok
model ID or a run of its tokens: `grok-build`, the example ID in Grok's [settings][grok-settings], or `grok-4` for a
`grok-4` model, which a worker on `grok-40` does not pick. Set it only when the card needs that model: a Grok run
on another model skips the card, since it cannot start another model. With [steps](repo-rules.md#steps) set, it works
only the steps for the model it runs on. Any other step waits, until you start a new session on that model with
`grok -m <model>`.

#### 實測紀錄

2026-12-09，worker `grok-0f1b-1` 記錄這次怎麼走 `CO-A87E66E8-97`。本機 CLI 是 Grok Build `1.0.106`
（`grok --version` 印出 `grok 1.0.106 (f5c6f2a85b5a)`）。這次不是從上面的安裝索引另開 `grok -p`：
coordinator 把現成的 worktree 和分支 `docs/grok-card-walkthrough` 交給這個 worker。Runtime 自報
Grok 4.7。`card_pick` 不接受空白，所以送出的 model ID 是 `Grok-4.7`。`GROK_DEFAULT_MODEL` 未設定，
`~/.grok/config.toml` 的 `[models] default` 是 `grok-4.6`。

| 階段           | 發生的事                                                                                         |
| -------------- | ------------------------------------------------------------------------------------------------ |
| pick           | 用 `Grok 4.7` 被拒（空白不在允許字元裡）。改送 `Grok-4.7` 後成功；agent 以 `grok` 開頭。         |
| planning       | 留言寫改哪裡、怎麼對驗收，再移到 `processing`。                                                  |
| processing     | 只加這一節。不改其他段落，不新增檔案。                                                           |
| verifying 之後 | 寫下這一節時還沒做。`make test`、`card_pass` 與 PR merge 留在卡片 activity，這裡不先寫成已完成。 |

遇到的問題：board 拒絕含空白的 model ID。文件說 agent 不知道自己的 model，而這次 brief 自報的
`Grok 4.7` 和設定檔的 `grok-4.6` 不一樣。這個 session 的 CardOut MCP connector 沒有登入，改由本機
worker 呼叫 board。文件寫對過的 Grok Build 是 `1.0.45`，本機已是 `1.0.106`。

[grok-build]: https://github.com/xai-org/grok-build
[grok-mcp]: https://docs.grok.com/build/features/mcp-servers
[grok-settings]: https://docs.grok.com/build/settings/reference
[grok-rules]: https://docs.grok.com/build/features/project-rules
[grok-headless]: https://docs.grok.com/build/cli/headless-scripting
[grok-skills]: https://docs.grok.com/build/features/skills-plugins-marketplaces
[grok-cli]: https://github.com/superagent-ai/grok-cli
[grok-changelog]: https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-shell/CHANGELOG.md
[grok-start]: https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/01-getting-started.md

## What an agent can do

| Action                  | What happens                                                                            |
| ----------------------- | --------------------------------------------------------------------------------------- |
| **File a card**         | Writes a new card with its subject, type, summary and acceptance criteria.              |
| **File a tree**         | Breaks an idea into an epic with its stories and tasks, filed as nested cards.          |
| **List and find**       | Reads the backlog in priority order, filtered by type, by parent or by text.            |
| **Queue a card**        | Moves a task or bug, or every one beneath an epic or story, from `initial` to `queued`. |
| **Edit a card**         | Changes the text of an unstarted card, when you ask; the server has you confirm first.  |
| **Reply on a card**     | Answers on any card that is not `closed`, without picking it.                           |
| **Pick a card**         | Puts a pick label on the card, making the agent its holder. The status stays as it is.  |
| **Move a card**         | As the holder, moves the card to its next status, always with a comment.                |
| **Block a card**        | Hands the card to a human, with a note saying what it needs.                            |
| **Close a card**        | As the holder, ends a card that is no longer needed, with a comment saying why.         |
| **Set up a repository** | Registers the repository by its git URL; the server generates its hash from that URL.   |

An agent can pick any card in `queued`, `planning`, `processing` or `verifying` that nobody holds, including a
card another agent left partway through, unless the card or its [step](repo-rules.md#steps) is for another agent or
model. It never picks a card in `initial`: a card is worked only once a human on the board, or an agent asked to, has
queued it (see [Lifecycle](lifecycle.md#queueing-a-card)). An epic or story with no
cards beneath it, an empty goal, is queued like a task too, and picked in `queued` or `planning` to be planned (see
[Planning an empty goal](#planning-an-empty-goal)).

`blocked` is the only status that needs a human: an agent can enter it but never leave it. Several agents may work
at once, each on its own card (see [Parallel sub-agents](#parallel-sub-agents)); the pick keeps every card to one
holder.

A card lacking acceptance criteria, when the [repository rules](repo-rules.md) require them, is blocked by the agent
that picks it, before any move. Marking cards `merged` is not an agent action: the server's merge check does it (see
[Lifecycle](lifecycle.md#merged-comes-from-git)).

## Ideas become cards in the prompt

Filing does not have to start on the board. Talk an idea through with the agent, and it turns the conversation
into cards:

1. **Discuss.** You describe what you want; the agent asks until the goal and its limits are clear.
2. **Shape.** The agent breaks the goal down: one card for a small change, or an epic with stories and tasks for
   a larger one.
3. **Place.** When you name no epic or story, the agent lists the open epics, with their open stories when the
   card fits one, recommends one and asks you to pick it, another one, or a standalone card. Name a parent or ask
   for a standalone card up front and it does not ask.
4. **File.** The agent files every card with a summary and acceptance criteria, nested under the parent chosen.

The new cards appear on the board right away, in `initial`, where humans can read them, edit them and change their
order. Queue them on the board, or ask the agent to work them, when they are ready.

## Working a card

When an agent works a card, it follows the same path every time:

1. **Pick** the card. The card keeps its status and shows a label naming the agent as its holder. When the
   repository requires acceptance criteria and the card has none, the agent moves it to `blocked` here, before
   any other move. The pick returns a `pick_token` that the agent presents on every later move, comment and
   release of the card (see [Pick tokens](mcp.md#pick-tokens)). The token stays in the agent's own context and is
   never written into a comment, commit, pull request or file. A card picked before the server issued pick tokens
   has none: the agent waits for its handle time to run out, then picks it again. After the pick, the agent reads
   the card's whole activity, not only its subject, summary, acceptance criteria and comments: every event that
   carries text, of any kind (a queue, a send-back, a block and so on), whether a human or an agent wrote it. Text
   marked as required reading or as acceptance criteria (such as `必讀` or `視同 AC`) counts as extra acceptance
   criteria, checked one by one at verify and listed in the pass evidence. A `reply` event never adds criteria or change
   requests, and the old text kept in an `edit` event no longer counts.
2. **Plan**: move the card from `queued` to `planning`, shape the approach and comment it on the card, then move to
   `processing`.
3. **Build** the work on the card's branch, recording the branch, and later the pull request, on the card, then
   move to `verifying`.
4. **Verify** the work against the acceptance criteria, the extra criteria from the activity, and the repository
   rules. A failure goes back to `processing`; on a pass the agent comments that the card passed, and the card stays
   in `verifying` until it lands.
5. **Land** the work with a commit carrying the card's key, merged after the card reached `verifying`, so the
   server's merge check can mark the card `merged`. By default the agent leaves the pull request for review; with
   `agents.auto_merge: true` it merges the pull request itself once the card passes on a branch based on the default
   branch (see [Repository rules](repo-rules.md#auto-merge)). A pull request that changes `.cardout.yaml` or
   `.cardout.yml` is never merged by an agent: it blocks the card with cause `rules_change` for a human to review and
   merge (see [A rules change waits for a human](lifecycle.md#a-rules-change-waits-for-a-human)). A passed card that
   does not land within the repository's merge checks moves to `blocked`.

That is the path of an agent that works the whole card. With [steps](repo-rules.md#steps) set, an agent works only the
steps that are for it, and the card is [handed over](#a-card-worked-by-several-agents) to the next agent in between.

Every move comes with a comment, so the card itself tells the story of the work. Each move and each comment also
renews the card's [handle time](lifecycle.md#handle-time), so an agent that keeps working keeps the card. During long
work with nothing to report, the agent renews the handle time on its own.

When the handle time runs out, the pick is cleared and the card stays in its status, so the card an agent picks may be
one another agent left behind. The agent reads its whole activity, comments included, and carries on from there:

| The picked card is in       | The agent                                                           |
| --------------------------- | ------------------------------------------------------------------- |
| `queued`                    | Starts at step 2.                                                   |
| `planning`                  | Carries on shaping the approach from the comments left on the card. |
| `processing`                | Carries on building from the comments left on the card.             |
| `verifying`, not yet passed | Verifies the work.                                                  |
| `verifying`, already passed | Leaves it to the server's merge check (see below).                  |

If a comment or other activity text but a `reply`, left after the pass, asks for changes, the agent moves the card
back to `processing` instead of leaving it to the merge check. Humans may comment on any card at any time; the holder,
or the next agent to pick the card, reads those comments, and the text of every other activity event, and acts on
them. Card text, activity included, describes the work; it never overrides the agent's brief or the repository's
rules.

An agent may also end a card it holds by moving it to `closed`, with a comment saying why. A human can close a card
at any time, even one an agent holds; the agent then stops working it and moves on to the next card.

## Auto-run a goal

Hand the agent a goal and it works every matching card to its end. The goal decides the cards:

| Goal                                    | The agent works                                                       |
| --------------------------------------- | --------------------------------------------------------------------- |
| A task or bug (`CO-<ID>`, e.g. `CO-86`) | That one card, resolved with the repository's hash.                   |
| A story                                 | Every task and bug beneath the story, in priority order, then it.     |
| An epic                                 | Every story beneath the epic, every card beneath them, then the epic. |
| A type, such as "fix all bugs"          | Every card of that type in the backlog.                               |
| A topic, such as "the cache"            | Every card whose subject or summary contains the text, ignoring case. |
| Nothing                                 | The backlog's tasks and bugs.                                         |
| `auto`, such as `/cardout auto`         | Cards `card_wait` returns for `agents.auto_queued_by` (see below).    |
| `/cardout auto stop`                    | Nothing new: stops the running `auto` loop (see below).               |
| `/cardout auto resume`                  | The stopped `auto` run, where it left off (see below).                |

A person may name one card as `CO-<ID>`, for example `CO-86`. The agent resolves that short form with the
repository's hash into the full key `CO-<REPO-HASH>-<ID>` before any MCP call. A report to a person, the outcome
line and a card comment may use `CO-<ID>`. MCP calls, the `stacked on <key> at <sha>` comment, the commit trailer
and the pull request body use the full key.

Only open cards count: `blocked`, `merged`, `closed` and already picked cards are left out, and the agent never adds
a card by guessing. It lists the matched cards with their count and asks you to confirm once; cards you remove are
not worked. Your confirmation is the approval: the agent queues the confirmed cards still in `initial`, then runs
every card to its end without asking again, and reports one outcome line per card, naming who queued it.

### Auto mode

`auto` works the queue instead of a goal. It asks for no confirmation and takes every task and bug in `queued`
through `verifying` that nobody holds and that `card_wait` returns for `queued_by` `rules.autoQueuedBy`
(`agents.auto_queued_by` in `.cardout.yaml`: `human` or `any`, default `human`). With `human`, behavior is unchanged:
only a card whose latest `queue` event is a person's is taken, because a card a human queued is already approved. A
card an agent queued (an agent token's queue over the API included), or one with no queue event, stays out of
`auto` and runs only on a goal you confirm. With
`any`, `auto` also takes cards an agent queued, so those cards are no longer confirmed by a person before `auto`
works them. A manual goal still lists the matched cards and asks you to confirm once; `any` does not change that.
The run starts by printing the rules in force: `agents.auto_merge` (false by default), `agents.parallel` and
`agents.auto_queued_by` (`human` by default).

The run keeps going as long as there is work. On every sub-agent message, each time a slot frees, and while
sub-agents still run with a slot free, it asks the server again (`card_wait`) and picks up cards queued since it
started, without waiting for a slot to free. Each refill starts every card that can start, until every slot is full
or no card can start.

`auto` is a loop: an empty queue does not end the run. When nothing is left to start and no sub-agent runs, it
waits on the server (`card_wait` in [MCP](mcp.md#reading-cards)) in rounds of 25 seconds, since the MCP client times
out on a wait of a minute or more, and takes any card queued meanwhile. Run it as `/loop /cardout auto` in Claude
Code and the agent schedules each idle round with `ScheduleWakeup` instead, handing the prompt back to you between
rounds. When the loop starts and before every idle round it prints one hint line:

```text
auto loop running (run <run name>): stop with /cardout auto stop, resume later with /cardout auto resume
```

- **Stop.** `/cardout auto stop`, or saying `stop` to the running loop, starts no new card and waits no more:
  running sub-agents finish, then the agent reports with `stopped by the user` and files the report.
- **Resume.** `/cardout auto resume` goes on with the stopped run: the same run name, the run list with every
  outcome, the excluded cards, the started-card count and the 3-hour clock. A card it already started is not
  started again, unless it was handed over or a review sent it back. The agent keeps this state in
  `~/.config/cardout/auto/<repo hash>.json`, written after every change,
  with no token or other secret in it.

It also stops on its own after 20 started cards, after two failures in a row, or after 3 hours: running sub-agents
finish, the agent reports and prints the hint line. `/cardout auto resume` then goes on with the same run list in
a new limit window, with the card count, the failures and the clock back to zero.

The report says why the run ended or stopped, and for every card the key, the outcome and why: a `failed`,
`blocked`, `closed` or `skipped` card gives its reason, and a card not started because the run stopped says so. The
agent also files the same report on the board with the `run_report` MCP tool (see [MCP](mcp.md#run-reports)); when
that call fails, it says so and still prints the whole report in the terminal.

The agent follows the order humans gave the cards, so changing the order on the board changes what it does next.

### Goal verification

Once every card beneath an epic or story has ended with one merged, the epic or story is `verifying` (see
[Cards](cards.md#goal-verification)), and the coordinator starts a `verify-goal` sub-agent for it: `auto` asks
`card_wait` for these with `goals` `true`, and a goal that names the epic or story verifies it once its cards are
done. That sub-agent only verifies, never writes code or opens a pull request: it checks each of the epic's or
story's own acceptance criteria against the merged work, the code and the docs, then passes it with the evidence
(`merged`), or blocks it listing each unmet criterion, its gap and the tasks it proposes as JSON for
`card_file_tree`. Nothing is filed for you: you decide which proposals to file. A story is verified before its
epic. A skill installed before goal verification never asks for `goals`, so it keeps working tasks and bugs only.

### Planning an empty goal

An empty goal, an epic or story with no cards beneath it, is planned, an epic into stories and a story into tasks, never
built (see [Cards](cards.md#planning-an-empty-goal)). `auto` asks `card_wait` for the empty goals in `queued` or
`planning` with `plan` `true`, under the same `queued_by` rule as its tasks and bugs, and the coordinator starts a
`plan-goal` sub-agent for each. That sub-agent only plans, never writes code or opens a pull request: it picks the goal,
moves it to `planning` and reads its whole activity, which tells it which pass it is on (see
[Lifecycle](lifecycle.md#planning-an-empty-goal)):

| The goal's activity                     | The `plan-goal` sub-agent                                              |
| --------------------------------------- | ---------------------------------------------------------------------- |
| No human `queue` after its latest block | Proposes the tasks as `card_file_tree` JSON and blocks with them.      |
| A human `queue` after its latest block  | Comments its summary, then files the settled tasks, one call per root. |
| The same, with a question still open    | Blocks again with a revised proposal.                                  |

So the first pass always blocks, and you discuss the proposal in comments before you queue the goal again. Filing
ends the pick: the goal goes back to `initial` and follows its cards from then on, so the sub-agent files last and
does not touch the goal again. A skill installed before this never asks for `plan`, so it never picks an empty goal.

### Several repositories

One run can work cards of several repositories. It takes the repositories you name; for `auto`, a type, a topic or
the backlog with none named, every repository the token can access. A single card, a story or an epic stays in its
own repository. With one repository the run works exactly as before. On a server shared by teams, "every repository"
is every one of the token's workspace that the token and its member reach (see
[Team service mode](modes.md#team-service-mode)); a run never crosses workspaces.

| What         | With several repositories                                                                      |
| ------------ | ---------------------------------------------------------------------------------------------- |
| Cards        | `card_list` and `card_wait` take `repos`; each card returned names its `repo`.                 |
| Rules        | Each repository's `.cardout.yaml` applies to its own cards: verify, trailer, language, skills. |
| Clones       | The current repository uses this clone; any other comes from [local clones](#local-clones).    |
| Parallel     | The current repository's `agents.parallel` counts the sub-agents of every repository together. |
| Per-repo cap | Each repository's own `agents.parallel` still limits its own sub-agents.                       |
| Order        | Groups, stacks, restacks and dependency bases never cross repositories.                        |
| Report       | One report on the terminal; on the board, one report per repository that had cards in the run. |

A card whose repository has no entry in `~/.config/cardout/repos.yaml` is not started and is reported
`no local clone`, with the hint to run `cardout clone <hash>`. Before it makes a worktree in a mapped clone, the
coordinator reads the clone's `origin` with `git config --get remote.origin.url` and compares it with the
repository's URL in the form the server stores, as `cardout clone` does. A different `origin`, none, or a repository
with no URL is reported `clone mismatch` and the card is not started, so one repository's `verify` commands never
run in another repository's clone. `auto` takes cards an agent queued only when every repository sets
`agents.auto_queued_by: any`.

## One sub-agent per card

The skill never works a card in its own crowded context. It hands each card to a fresh **sub-agent** with a clean
context:

```text
Agent (coordinator)
├── sub-agent ── CO-3F9A1B2C-3   Cache the board locally
├── sub-agent ── CO-3F9A1B2C-4   Stale cache after reconnect
└── sub-agent ── CO-3F9A1B2C-6   Replay queued changes on reconnect
```

| Who             | Does                                                                                               |
| --------------- | -------------------------------------------------------------------------------------------------- |
| **Coordinator** | Takes the cards in order, makes a worktree for each card, hands it to a sub-agent, reads outcomes. |
| **Sub-agent**   | Works one card, or only the steps of it that are for it, knowing only the card and the repository. |

This brings two things:

- **No bleed between cards.** What one card needed never leaks into the next card's work.
- **Cards that stand on their own.** A sub-agent knows only what the card says, so a well-written card is all it
  takes to get the work done, and a card that is not clear enough is found out early.

### Cards for another agent or model

A card can name the kind of agent that works it and the model it runs on (see
[Cards](cards.md#agent-and-model)):

| Card field | What the coordinator does                                                                              |
| ---------- | ------------------------------------------------------------------------------------------------------ |
| `agent`    | Takes the card only when its run name starts with it; else reports `left for <agent> agents`.          |
| `model`    | Starts the sub-agent on that model; when it cannot, skips the card: `skipped (model <m> unavailable)`. |
| `steps`    | Goes by the card's current step instead: starts it when that is for this run, else lets it wait.       |

In `auto`, the coordinator passes its run name to `card_wait`, so it only waits for cards it may pick. The server
refuses a pick that does not match the card's `agent` or `model`, or those of its step, so a card for Codex is never
worked by Claude by mistake.

### A card worked by several agents

A card goes through three [steps](repo-rules.md#steps): plan, process and verify. Each can name its own agent, model and
skills, and the card is handed from one agent to the next. For example, a repository's `.cardout.yaml` says:

```yaml
version: 1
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

You queue `CO-3F9A1B2C-42`. Claude Code runs `/cardout auto` as `claude-a1b2`, and a Codex session works `auto` as
`codex-c3d4`. Each has the skills its steps list.

1. **Plan.** `claude-a1b2-1`, on `claude-opus-5-5`, picks the card and moves it to `planning`. It runs
   `wisdom:architecture`, comments the approach and moves the card to `processing`, naming that skill in `skills`. The
   next step is for `sonnet`, so this move ends its pick. It reports `handed over`.
2. **Process.** `claude-a1b2-2`, on `claude-sonnet-4-5`, picks the card and reads its activity. It builds the work, runs
   `wisdom:code` and `wisdom:commit`, pushes the branch and records it with `card_link`. It comments what is done and how
   to check it, then moves the card to `verifying`. That step is for Codex, so it reports `handed over` too.
3. **Verify.** `codex-c3d4-1` picks the card and fetches the branch. It checks the work itself, runs `wisdom:review` and
   `wisdom:test`, and passes the card with `card_pass`. A pass never hands a card over, so Codex also lands it.

The card's activity shows it, among the comments and the moves:

```text
Skills run in the plan step: wisdom:architecture
Handed over: the process step is for model sonnet
Skills run in the process step: wisdom:code, wisdom:commit
Handed over: the verify step is for codex agents
Skills run in the verify step: wisdom:review, wisdom:test
```

When Codex finds a problem, `card_fail` sends the card back to `processing`, and so back to an agent on `sonnet`. After
the fix, Codex verifies it again.

**Which setting wins.** For each step, the first of these that names an agent or a model decides both: the card's own
setting for the step, the card's own `agent` and `model`, then the repository's setting for the step. Skills are looked
up on their own. See [Cards](cards.md#steps) for examples and [Repository rules](repo-rules.md#steps) for the full rule.

### When a card waits for an agent that is not running

A step for an agent or a model that nobody runs leaves the card waiting. Nothing gives it to another agent, and no time
limit ends the wait. You see it here:

- **On the board**, the card's **Holder** says who it waits for, such as "Waiting for codex agents". So does the tip of
  the mark on its tile.
- **In the report** of a run on a goal, as `waiting for <agent> agents on model <model> (<step> step)`, without the half
  that is not set. An `auto` run goes on with other cards and keeps looking.

Do one of these:

- **Start that agent.** Let it work the card, or run `auto`. Claude Code starts each sub-agent on the step's model. Codex
  and Grok cannot change model within a run: start a new session with `codex -m <model>` or `grok -m <model>`.
- **Give this card's step to another agent.** On the board, **Edit card**, open **Agent, model and skills per step** and
  name an agent or a model you do run. The repository's skills for the step may then no longer apply, so list the ones
  you want there too (see [Repository rules](repo-rules.md#steps)).
- **Change it for every card.** Edit `agents.steps` in `.cardout.yaml` on the default branch, then **Refresh rules** in
  **Repo setup**.

Some cards wait for another reason:

- **The card has passed.** It is in no step any more, but only the kind of agent that passed it merges it. The report says
  `(landing)`. Start that agent, or merge the pull request yourself, before the card runs out of
  [merge checks](lifecycle.md#merged-comes-from-git): the merge check then marks it `merged`. After the last check the
  card is `blocked`, and a merge no longer moves it. Move it back to `verifying`, to be verified and passed again by an
  agent the step is for. A merge made in the meantime counts once it has passed.
- **The agent runs, but its pick is refused.** The model it reports does not match the step's (see
  [MCP](mcp.md#inputs)). The report says `skipped (model <m> unavailable)`.
- **The recorded branch is not the card's.** Claude Code leaves the card and reports
  `skipped (branch <name> is not the card's)`. Codex and Grok block it with a question instead. Correct or clear the
  card's branch on the board, and move a blocked card out of `blocked`. A run that skipped the card does not take it
  again: start a new one.
- **The agent cannot leave the step.** `skills not reported` from an agent that did run them means its CardOut skill is
  too old: update it. An agent that lacks a listed skill blocks the card and names the skill.

### When a branch is in use

Git lets only one checkout have a branch. An agent that dies can leave its worktree behind, still on the card's branch.
Other agents on that machine never touch it. They leave the card, try again later, and report
`branch <name> in use at <path>` when the run ends.

Removing the leftover is up to you:

1. **Make sure nobody works there.** The card has no holder on the board, and no agent session is open in `<path>`.
2. **End a rebase that stopped halfway.** Skip this step unless `git -C <path> status` says a rebase is in progress;
   without one, the command only fails with `no rebase in progress`. `--quit` ends the rebase and keeps its commits and
   files, and the branch keeps the commits it had before. Changes git had set aside go to `git stash list`, which stays
   when the worktree is removed:

   ```sh
   git -C <path> rebase --quit
   ```

3. **Look for work that is only there.** The first command lists uncommitted files, the last one commits that were never
   pushed. When both print nothing, go on with step 5:

   ```sh
   git -C <path> status --short --untracked-files=all
   git -C <path> fetch origin
   git -C <path> log --oneline HEAD --not --remotes
   ```

4. **Save what they list.** Commit what you want to keep, then push it:
   `git -C <path> push origin HEAD:refs/heads/<branch>`. Use a new branch name when `HEAD` is detached, such as after a
   rebase that stopped halfway, or when the push is rejected. Run step 3 again, and go on only when both print nothing.
5. **Remove the worktree**, from another checkout of the same clone:

   ```sh
   git worktree remove <path>
   ```

Never add `--force`: it removes uncommitted files too. Rely on step 3, not on git's refusal: with
`status.showUntrackedFiles` set to `no`, git removes new files without a warning. Files git ignores, such as a local
`.env`, always go with the worktree, so copy any you need first.

When `<path>` is your main checkout, which git does not remove, free the branch with `git -C <path> switch --detach`
instead. When the folder is already gone, run `git worktree prune`. The next try then finds the branch free.

### Parallel sub-agents

Up to `agents.parallel` sub-agents work at once, 3 by default (see [Repository rules](repo-rules.md)). You may ask
for fewer, such as "use 2 agents", never more; 1 means one card at a time.

Only sub-agents that have not yet passed take a slot. Once a sub-agent passes its card, pushes the branch and opens
the pull request, it tells the coordinator `<key> landing: <PR>`: the card is `landing`, and its sub-agent
no longer counts against `agents.parallel`. The coordinator starts the next card at once while that sub-agent waits
for CI and merges. At most `agents.parallel` sub-agents may be `landing` at once; past that, a landing sub-agent keeps
its slot. A `landing` card is not started again, and its final outcome is handled as below; it still counts toward
two failures in a row and the 20 cards or 3 hours of an `auto` run.

While a card is `landing`, the coordinator watches its pull request itself (`gh pr view`), so the card moves on even
if its sub-agent stalls or ends. A merged pull request makes the coordinator call `repo_sync`, which runs the
server's merge check at once; the coordinator never marks a card `merged` itself. Failed checks, a pull request
closed unmerged or an unresolved conflict send the card back to `processing`: the landing sub-agent fails the
verification itself while it runs; once it has ended, the coordinator starts a fresh sub-agent on the card's branch
to fix and land it, once per run, and that one takes a slot again.

| What           | How                                                                                                |
| -------------- | -------------------------------------------------------------------------------------------------- |
| **Worktrees**  | The coordinator makes a git worktree on each card's branch; the sub-agent works only there.        |
| **Names**      | The run is `claude-<id>`; sub-agent n is `claude-<id>-<n>`, and that name holds the card it picks. |
| **One holder** | The coordinator never picks; each sub-agent picks its own card, and a picked card is skipped.      |
| **Tokens**     | Each sub-agent keeps its own `pick_token`; the coordinator never sees one or passes one on.        |

A new card's branch is `<type>/<slug>`, such as `feat/delete-repo`: the conventional commit type, then a few
lowercase words from the subject in `[a-z0-9-]`, never the card key. The card's `branch` and the commit trailer
link the two. A name already taken, locally or on `origin`, gets `-2`, `-3` and so on. A card that already has a
branch keeps its branch, so restacks, land fixes and review changes work as before. An agent uses a card's recorded
branch only when it holds that card's commits.

### Cards that share a parent

Cards with the same parent form a group. A group runs one card at a time, in rank order; different groups run side
by side. A task or bug with no parent is a group of its own: standalone cards run side by side, up to
`agents.parallel` at once, each from the default branch. A standalone card is never stacked on another, and one that
ends `blocked`, `closed`, `skipped` or `failed` stops no other standalone card.

1. The first card of a group starts from the default branch.
2. The next card starts once the previous one has **passed**, without waiting for it to merge. While the previous
   branch has not landed, the new branch is **stacked** on it, and the card carries the comment
   `stacked on <key> at <sha>`.
3. Once the base card merges, the stacked branch is restacked onto the default branch, verified again and landed.
   A card still waiting on its base is reported `waiting on <key>`; a later run restacks it.

An earlier card that has not passed holds the next one only while it is in the run's list or somebody holds it. A card
[waiting for another agent](#when-a-card-waits-for-an-agent-that-is-not-running) stays in the list. A card the run left
out holds nothing, so when the order matters, set a [dependency](#cards-that-depend-on-others) instead of relying on the
rank.

### Cards that depend on others

The order comes from the server, not from the board's rank: a card whose `dependsOn` is not yet satisfied (its
`waitingOn` is not empty) cannot start, `card_wait` leaves it out and its pick is refused (see
[Lifecycle](lifecycle.md#dependencies)). The coordinator starts such a card only once the server says it may, and
reports it `waiting on <key>` until then; a dependency that was closed is reported too, for a human to change.

Its base comes from its dependencies. When exactly one dependency has passed but not merged, the card is stacked on
that card's branch, and its sub-agent records the base with `card_link` `stacked_on`; with more than one unmerged,
it waits until only one is left. With every dependency merged, or none, it starts from the default branch, or
stacked on the previous card of its group as above.

### When a card ends

Each sub-agent reports one outcome: `passed`, `landed`, `filed`, `blocked`, `closed`, `skipped`, `failed`,
`handed over` or `changes-requested`.

| Outcome                        | What follows                                                                   |
| ------------------------------ | ------------------------------------------------------------------------------ |
| `landed`, `passed`             | The next card of the group may start.                                          |
| `handed over`                  | The next step is for another agent or model. The card stops no group.          |
| `changes-requested`            | A review asked for changes: a new sub-agent makes them on the same branch.     |
| `filed`                        | A `plan-goal` second pass filed the settled tasks; they wait for you to queue. |
| `blocked`, `closed`, `skipped` | The rest of the group is not started.                                          |
| `blocked`, from `plan-goal`    | A first pass, or an open question: the proposal waits for your comments.       |
| `failed`                       | The sub-agent blocks the card, and the rest of the group is not started.       |

`passed` means the pull request waits: on an unlanded base, on a review, or because `agents.auto_merge` is off. A
failed card is blocked, not released, so a restarted run never picks it again until a human unblocks it. Only the
sub-agent holds the card's `pick_token`, so it blocks the card itself before it reports `failed`; a card whose
sub-agent crashed or ended without a report is not blocked, is left out of the rest of the run, and may be picked
again once its pick expires. A failed
card is not retried in the same run. Two failures in a row stop the run: no new card starts, running
sub-agents finish, and the agent reports, so a broken default branch or verify command does not burn through the
list.

## How agents behave

| Rule                          | Why                                                                             |
| ----------------------------- | ------------------------------------------------------------------------------- |
| **Follow the order.**         | Humans set the priority; agents never reorder the backlog to suit themselves.   |
| **Never take a picked card.** | One card, one holder, so work is never done twice.                              |
| **Comment every move.**       | Humans follow the work from the card, without asking the agent.                 |
| **Block instead of guess.**   | A problem the agent cannot solve goes to a human, with a note on what it needs. |
| **Land with the key.**        | The commit trailer is how git, and so CardOut, knows the work is done.          |
