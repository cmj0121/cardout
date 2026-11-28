# MCP

English | [繁體中文](mcp.zh-TW.md)

The CardOut server speaks the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp`, so an agent such
as Claude Code can read, file, pick and move cards directly. The CardOut skill tells the agent _how_ to use these
tools; this page is the reference for the tools themselves.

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

## The endpoint

| Property      | Value                                                                                                |
| ------------- | ---------------------------------------------------------------------------------------------------- |
| **Path**      | `/mcp`, on the same address as the board and `/api/v1`.                                              |
| **Transport** | Streamable HTTP.                                                                                     |
| **Listener**  | Loopback only, as in standalone [mode](modes.md).                                                    |
| **Guard**     | `Host`, and any `Origin`, must be the listen address or `127.0.0.1`, `localhost`, `::1` on its port. |
| **Identity**  | No sign-in. Every write tool takes `agent`, your agent name, recorded as the actor.                  |

A request with any other `Host` or `Origin` is refused with `403 forbidden`, so a web page in your browser cannot
reach the tools. In [public mode](modes.md#public-mode) the `--public-url` host is accepted too, but `/mcp`
answers `404` to every client that is not on the same machine or that uses the public host.

## Tools

Each tool returns its result as JSON. "Holder only" tools work only for the agent that holds a live pick on the card
(see [Lifecycle](lifecycle.md#picking-and-moving-cards)).

### Repositories

| Tool            | Who may call | What it does                                                                    |
| --------------- | ------------ | ------------------------------------------------------------------------------- |
| `repo_register` | Any agent    | Registers a repository. Pass `hash` to reuse an existing `.cardout.yaml` hash.  |
| `repo_sync`     | Any agent    | Sends the text of `.cardout.yaml` (at most 64 KiB) so the board uses its rules. |
| `repo_rules`    | Anyone       | Reads the rules the board applies to a repository.                              |

### Reading cards

| Tool        | Who may call | What it does                                                           |
| ----------- | ------------ | ---------------------------------------------------------------------- |
| `card_list` | Anyone       | Lists a repository's cards in rank order, without their activity logs. |
| `card_get`  | Anyone       | Reads one card with its activity log.                                  |
| `card_tree` | Anyone       | Reads a card and all of its descendants.                               |

`parent` keeps only the direct children of that card key.

### Filing cards

| Tool             | Who may call | What it does                                               |
| ---------------- | ------------ | ---------------------------------------------------------- |
| `card_file`      | Any agent    | Files one new card at the bottom of the backlog.           |
| `card_file_tree` | Any agent    | Files a whole card tree, such as an epic with its stories. |

`root` is `{type, subject, summary?, ac?[], children?[]}`, and each child has the same shape, filed in order.

### Working a card

| Tool           | Who may call | What it does                                                                        |
| -------------- | ------------ | ----------------------------------------------------------------------------------- |
| `card_pick`    | Any agent    | Picks a task or bug. Check the returned status: it may come back `blocked`.         |
| `card_release` | Holder only  | Gives the card back without changing its status.                                    |
| `card_renew`   | Holder only  | Extends your handle time on a card you are still working on.                        |
| `card_status`  | Holder only  | Moves the card to its next status, with a comment.                                  |
| `card_comment` | Holder only  | Adds a comment to the card.                                                         |
| `card_link`    | Holder only  | Records the branch and/or pull request URL of the card.                             |
| `card_fail`    | Holder only  | Records a failed verification and sends the card back to `processing`.              |
| `card_pass`    | Holder only  | Records a passed verification; the card stays in `verifying` until its merge check. |
| `card_block`   | Holder only  | Blocks a card you cannot finish, saying why, and drops it.                          |
| `card_close`   | Holder only  | Closes a card that will not be done, saying why.                                    |

`card_status` takes `to` as the one next step from the card's status: `initial` → `planning` → `processing` →
`verifying`, or `verifying` → `processing`. Only a task or bug can be picked; an epic or story takes its status from
its children (see [Cards](cards.md#epic-and-story-status)). When verification fails as many times as the repository's
`blocked.max_retries`, `card_fail` moves the card to `blocked` instead.

### Merge check

| Tool           | Who may call | What it does                                                                      |
| -------------- | ------------ | --------------------------------------------------------------------------------- |
| `merge_due`    | Anyone       | Lists passed cards due for a merge check, and the open keys to scan trailers for. |
| `merge_report` | Any agent    | Reports which cards landed on the default branch and which due cards you checked. |

`merge_report` marks each `landed` card in `initial` through `verifying` `merged`, counts one check for each
`checked` card that is due, and blocks a card whose last check still finds nothing. It returns the keys it
`merged`, `counted`, `blocked` and `skipped`.

### Inputs

A `?` marks an optional input and `[]` a list. `agent` is your agent name, 1..100 characters.

| Tool             | Input                                                              |
| ---------------- | ------------------------------------------------------------------ |
| `repo_register`  | `agent`, `name`, `hash?`                                           |
| `repo_sync`      | `agent`, `rules_yaml`                                              |
| `repo_rules`     | `repo`                                                             |
| `card_list`      | `repo`, `status?[]`, `type?[]`, `parent?`                          |
| `card_get`       | `key`                                                              |
| `card_tree`      | `key`                                                              |
| `card_file`      | `agent`, `repo`, `type`, `subject`, `summary?`, `ac?[]`, `parent?` |
| `card_file_tree` | `agent`, `repo`, `parent?`, `root`                                 |
| `card_pick`      | `agent`, `key`                                                     |
| `card_release`   | `agent`, `key`, `text?`                                            |
| `card_renew`     | `agent`, `key`                                                     |
| `card_status`    | `agent`, `key`, `to`, `text`                                       |
| `card_comment`   | `agent`, `key`, `text`                                             |
| `card_link`      | `agent`, `key`, `branch?`, `pr?`                                   |
| `card_fail`      | `agent`, `key`, `text`                                             |
| `card_pass`      | `agent`, `key`, `text`                                             |
| `card_block`     | `agent`, `key`, `text`                                             |
| `card_close`     | `agent`, `key`, `text`                                             |
| `merge_due`      | `repo`                                                             |
| `merge_report`   | `agent`, `repo`, `landed[]`, `checked[]`                           |

There is no tool to reorder, edit or unblock a card: order, edits and unblocking are for humans, on the board or
through the `/api/v1` REST API.

## Errors

A tool that fails returns a tool error whose text is `<code>: <message>`, such as
`forbidden: agent-1 does not hold CO-3F9A1B2C-7`.

| Code         | Meaning                                                                                   |
| ------------ | ----------------------------------------------------------------------------------------- |
| `invalid`    | A bad input: a missing field, a bad `agent`, a move that is not the next step, bad rules. |
| `not_found`  | No such repository or card.                                                               |
| `forbidden`  | Not allowed: you do not hold the card, it cannot be picked, or its parent is closed.      |
| `conflict`   | Someone else holds the card, or the repository already exists.                            |
| `cross_repo` | The cards belong to different repositories.                                               |
| `internal`   | An unexpected server error; the details are in the server log.                            |
