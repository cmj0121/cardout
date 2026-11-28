<!-- markdownlint-disable-next-line MD033 MD041 -->
<p align="center"><img src="web/static/logo.svg" alt="CardOut logo" width="96" /></p>

# CardOut

English | [繁體中文](README.zh-TW.md)

> Humans deal the cards. Agents pick them out.

## What is CardOut

CardOut is a self-hosted task tracker built for humans and AI coding agents working side by side.
Humans plan and prioritize work on a live web board. Agents pick up that work, carry it through
planning, implementation and verification, and land it in git.

Every piece of work in CardOut is a **card**: one tracked item (an issue), identified by a key such as
`CO-3F9A1B2C-42` (`CO-<REPO-HASH>-<ID>`), so one server can track cards across many repositories. Humans file and
order cards, on the board or by asking an agent; an agent picks a card to work on it.

## Core concepts

### Cards and types

Each card has one of four types, forming a simple hierarchy:

| Type      | Meaning                                   |
| --------- | ----------------------------------------- |
| **Epic**  | A large goal that groups related stories. |
| **Story** | A user-facing slice of an epic.           |
| **Task**  | A concrete piece of work.                 |
| **Bug**   | Something to fix.                         |

Cards nest under a parent card, so an epic breaks down into stories, and stories into tasks and bugs.
The board filters cards by type.

### Card fields

| Field                   | Meaning                              |
| ----------------------- | ------------------------------------ |
| **Subject**             | A one-line title.                    |
| **Type**                | Epic, story, task or bug.            |
| **Summary**             | What the work is and why it matters. |
| **Acceptance criteria** | How everyone knows the card is done. |

Each card also keeps its branch or pull request link and an activity log of everything that happened to it.

### Priority by ordering

There are no priority labels. A card's position in the list is its priority: drag a card up and it gets
worked sooner. Humans set the order; agents follow it.

### Lifecycle

A card moves through a clear set of statuses:

```text
initial → planning → processing → verifying → merged
```

| Status       | Meaning                                                                           |
| ------------ | --------------------------------------------------------------------------------- |
| `initial`    | Filed and waiting.                                                                |
| `planning`   | The holder is shaping the approach.                                               |
| `processing` | The work is being built.                                                          |
| `verifying`  | The result is being checked against the acceptance criteria and repository rules. |
| `merged`     | The work is on the default branch.                                                |
| `closed`     | The card is finished without being merged (dropped or no longer needed).          |
| `blocked`    | The card needs a human.                                                           |

Two statuses sit outside the main flow: `closed` and `blocked`. `blocked` is the only status that needs a human.
Everything else an agent can do: plan, build, verify and close. A human can close a card at any time, even while
an agent holds it, when it is no longer needed; the agent holding a card can close it too. Either way, a comment
says why. Only a human can clear `blocked`, so an agent never talks its way
past a problem it cannot solve.

### Picking a card

An agent **picks** a card to hold it. Picking does not change the card's status: the card stays where it is and
shows a label, "picked at `<time>` by `<agent>`". The agent named on the label is the card's **holder**.

| Status                                           | Pick                                              |
| ------------------------------------------------ | ------------------------------------------------- |
| `initial`, `planning`, `processing`, `verifying` | Any agent can pick the card when nobody holds it. |
| `blocked`, `merged`, `closed`                    | The card carries no pick.                         |

One card has one holder. Only the holder moves the card to another status and leaves work comments on it. The
exceptions are a human closing a card or moving it out of `blocked`, and the merge check moving it to `merged`, or
to `blocked` when a passed card never lands. For now one agent works at a time; picking lets a later session take
over a card that an agent left behind.

## How it works

- **Humans file cards on the web board.** They write the subject, summary and acceptance criteria, order the
  backlog, and watch cards move in real time.
- **Agents file and work cards through the CardOut skill and MCP.** The skill gives an agent such as Claude Code
  the workflow; MCP gives it direct access to the cards.
- **Ideas become cards in the prompt.** Discuss an idea with the agent and it files the card for you, or a whole
  tree of nested cards: an epic with its stories and tasks, each with a summary and acceptance criteria.
- **Focus on one card, and its nested cards follow.** Point the agent at an epic or story and it works through
  every card beneath it, in priority order.
- **Each card runs in its own sub-agent.** The skill hands every card to a fresh sub-agent with a clean context,
  so one card's work never bleeds into the next.
- **Git is the single source of truth for `merged`.** When a commit carrying the card's key as a commit trailer
  reaches the default branch, the card is merged. Two statuses are the exception: a `closed` card is never handled
  again, and a `blocked` card waits for a human. The skill checks this in your local repository; the server never
  touches your code.
- **`.cardout.yaml` holds the per-repo rules.** It lives in the repository, and the rules in force are the ones
  on the latest default branch. A rule changed in the web UI stays pending: the skill writes and commits it, and
  the board shows it as applied once that commit is on the default branch.
- **Cards export to CSV** whenever you want them in a spreadsheet or another tool.

## Architecture overview

```text
┌─────────────┐  prompts ┌───────────────┐
│    Human    │ ───────> │     Agent     │
└──────┬──────┘          │ (Claude Code) │
       │                 └───────┬───────┘
       │ files cards             │ runs
       ▼                         ▼
┌─────────────┐          ┌───────────────┐  reads & commits  ┌────────────┐
│  Web board  │          │ CardOut skill │ <───────────────> │  Git repo  │
└──────┬──────┘          └───────┬───────┘                   └────────────┘
       │                         │ calls
       │                         ▼
       │                 ┌───────────────┐
       │                 │      MCP      │
       │                 └───────┬───────┘
       │                         │
       ▼                         ▼
┌─────────────────────────────────────────┐
│             CardOut server              │
│           (single Go binary)            │
└────────────────────┬────────────────────┘
                     │ stores
                     ▼
┌─────────────────────────────────────────┐
│                Database                 │
│  (SQLite default, PostgreSQL optional)  │
└─────────────────────────────────────────┘
```

The CardOut server is a single Go binary that serves both the web board and the MCP endpoint.
It stores cards in SQLite by default, or in PostgreSQL when you prefer.
Humans reach the server through the web board; agents reach it through the skill and MCP.
The skill is the only part that talks to git: it reads `merged` from commit trailers and commits `.cardout.yaml`.
The server never needs access to your repository, so CardOut works with any git repo, public or private.

## Modes

CardOut runs in standalone mode: on your own machine, local and private. It is the quickest way to give your agents
a backlog. A shared service mode is planned; see [What's next](#whats-next).

## What's next

| Capability          | Description                                                                                    |
| ------------------- | ---------------------------------------------------------------------------------------------- |
| **Service mode**    | CardOut runs as a shared server, so a whole team and its agents work from one board.           |
| **Access control**  | Teams sharing one CardOut server in service mode control who sees and changes what.            |
| **Auto-run**        | Hand the agent a whole goal, such as "fix all bugs", and it works through every matching card. |
| **Parallel agents** | Several agents work separate cards at the same time.                                           |
| **Live board**      | The web board shows the server's cards, including those agents file over MCP.                  |

## Build from source

The `cardout` CLI is early: today it prints its version, serves a card API backed by SQLite, serves the agent
tools over MCP with the skill to install, and serves a mock web board.

```sh
make build              # builds bin/cardout
bin/cardout --version   # cardout 0.1.0 (<commit>)
bin/cardout -v serve    # -v / --verbose enables debug logging
bin/cardout serve       # serves http://127.0.0.1:8080 (loopback only), cards in ./cardout.db
bin/cardout serve --listen 127.0.0.1:9000   # any loopback address; others need --public-url
bin/cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com   # public mode, see below
```

`--public-url` turns on public mode: the server may listen on any address, but other machines reach only
`/robots.txt`, `/sitemap.xml`, `/sitemap.txt` and `/r/<HASH>`, the entry pages of repositories whose
`.cardout.yaml` sets `seo.visibility: public`. There is no TLS built in; a proxy in front must set `Host` to the
public host and add a forwarding header such as `X-Forwarded-For`. See [Modes](docs/modes.md#public-mode)
before you use it.

`GET /api/version` returns the build as JSON, e.g. `{"commit":"<commit>","name":"cardout","version":"0.1.0"}`.

`make run` runs `cardout serve` without building, `make test` runs pre-commit, `gofmt`, `go vet`, `go test`
and the web UI tests (`node --test`, Node 22.7 or later), and `make clean` removes `bin/`.
A plain `go build` skips the version injection and reports `dev (unknown)`.

### Card API

`cardout serve` keeps repositories and cards in a SQLite file, `cardout.db` in the current directory by default.
The file is created on first start; pick another with `--db`:

```sh
bin/cardout serve --db cards.db
```

The server answers JSON under `/api/v1`. Register a repository, then file and work cards in it with the hash it
returns:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"name":"me/demo"}'
# {"hash":"772154CE","name":"me/demo","nextId":1}
curl -s -X POST http://127.0.0.1:8080/api/v1/repos/772154CE/cards -d '{"type":"task","subject":"Write docs"}'
# {"key":"CO-772154CE-1","type":"task","status":"initial","subject":"Write docs",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/cards/CO-772154CE-1/close -d '{"text":"done"}'
```

| Endpoint                    | Does                                                                          |
| --------------------------- | ----------------------------------------------------------------------------- |
| `GET /repos`                | Lists repositories.                                                           |
| `POST /repos`               | Registers a repository: `name`, optional `hash` (generated if omitted).       |
| `GET /repos/:hash/cards`    | Lists the repo's cards in rank order; filter with `?status=`, `?type=`.       |
| `GET /repos/:hash/counts`   | Counts the repo's cards per status.                                           |
| `GET /repos/:hash/rules`    | Returns the repo's synced rules (defaults if none synced).                    |
| `POST /repos/:hash/cards`   | Files a card: `type`, `subject`, optional `summary`, `ac`, `parent`, `place`. |
| `GET /cards/:key`           | Returns one card with its activity log.                                       |
| `PATCH /cards/:key`         | Edits any of `subject`, `summary`, `type`, `ac`, `parent`.                    |
| `GET /cards/:key/ancestors` | Lists the card's parents up the tree.                                         |
| `GET /cards/:key/tree`      | Returns the card with its nested cards.                                       |
| `POST /cards/:key/move`     | Reorders the card next to another: one of `before` or `after`.                |
| `POST /cards/:key/comments` | Adds a comment: `text`.                                                       |
| `POST /cards/:key/close`    | Closes the card: `text`, the reason.                                          |
| `POST /cards/:key/unblock`  | Moves a `blocked` card back: `to`, a status, and `text`.                      |

Paths are under `/api/v1`. `?status=` and `?type=` may repeat. `place` is `top` or `bottom` (the default).
`"parent": null` in a `PATCH` clears the parent. `move` takes a card key and returns the repo's cards in their new
order. `unblock` accepts any status except `merged` and `blocked`.

Requests from the API are recorded as the human `local`. Unknown body fields are rejected. Errors come back as
`{"error":{"code":"…","message":"…"}}` with `code` one of `invalid` or `cross_repo` (400), `not_found` (404),
`forbidden` or `conflict` (409).

### Install for agents

Start the server, register its MCP endpoint with Claude Code, and tell the agent to install the skill:

```sh
bin/cardout serve
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

`<origin>/skill/` is an install index: the agent fetches the skill files from it into `~/.claude/skills/cardout/`,
and after a restart of Claude Code it has the `cardout` skill and the `mcp__cardout__*` tools. Replace
`127.0.0.1:8080` with your `--listen` address. See [MCP](docs/mcp.md) for the endpoint and every tool.

The web board does not show these cards yet: it still runs on local demo data (see below). Until it switches to the
server's cards (see [What's next](#whats-next)), use the `/api/v1` REST API above to see, unblock or close the cards
agents file over MCP.

### Mock web board

Open `http://127.0.0.1:8080` after `bin/cardout serve` (or `make run`) to try the board. It is a frontend-only
preview: it does not use the card API yet, and every card is seed data kept in your browser's `localStorage`.

- **Sign in with GitHub** is a mock labelled "Service mode preview — mock sign-in"; no real account is used.
- The board shows the five statuses from `initial` to `merged` as kanban columns in one row; `merged` folds its
  cards by default (the header shows "N cards hidden", click to unfold). Filter by type, and drag a card to
  reorder it within its column.
- A tile shows the card's type, key and subject, a pick mark (a card drawn from the deck) while an agent has
  picked it — hover for "picked at … by …" — and a `⋯` action menu.
  Opening a card shows its details and nested cards in a modal over the board; create cards, comment and close them.
- `blocked` and `closed` are separate views with counters. The blocked view is a work queue for humans: each card
  shows why it is blocked, with **Unblock…** to move it back.
- On a narrow screen the board shows one column at a time, with a status picker.
- **Repo setup** (the gear next to the repo switcher) holds **Install for agents**, with copy buttons for the
  install prompt and the `claude mcp add` line for the board's address, **Search engines**, which shows the
  repo's `seo.visibility` as the server knows it ("Private (not registered on this server)" for a demo repo),
  links to `robots.txt`, the sitemaps and, when public, `/r/<hash>`, and a copyable `seo:` snippet for
  `.cardout.yaml`, **Export CSV**, which downloads the repo's cards in board order, and **Reset demo data**, which
  restores the seed data. The version is in the account menu.

## Learn more

| Document                               | What it covers                                                       |
| -------------------------------------- | -------------------------------------------------------------------- |
| [Cards](docs/cards.md)                 | Card keys, types, fields and ordering.                               |
| [Lifecycle](docs/lifecycle.md)         | Statuses, transitions, picking, handle time and merging.             |
| [Agents](docs/agents.md)               | How an agent files, picks and works cards.                           |
| [Repository rules](docs/repo-rules.md) | The per-repository rules and how they come into force.               |
| [MCP](docs/mcp.md)                     | The `/mcp` endpoint, installing for agents, and every tool.          |
| [Modes](docs/modes.md)                 | Standalone and public mode, where git stays, where cards are stored. |

## DDD (Dream-Driven Development)

Features are driven by what the author dreams of and needs — nothing more.
