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
initial → queued → planning → processing → verifying → merged
```

| Status       | Meaning                                                                           |
| ------------ | --------------------------------------------------------------------------------- |
| `initial`    | Filed and waiting. No agent picks it.                                             |
| `queued`     | Approved for work: agents pick it in priority order.                              |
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

Queueing a card is the approval to work it. A human queues a card on the board, or asks an agent to; queueing an
epic or story queues every `initial` task and bug beneath it, and **Unqueue** takes unpicked cards back to `initial`.
See [Lifecycle](docs/lifecycle.md#queueing-a-card).

### Picking a card

An agent **picks** a card to hold it. Picking does not change the card's status: the card stays where it is and
shows a label, "picked at `<time>` by `<agent>`". The agent named on the label is the card's **holder**.

| Status                                          | Pick                                              |
| ----------------------------------------------- | ------------------------------------------------- |
| `queued`, `planning`, `processing`, `verifying` | Any agent can pick the card when nobody holds it. |
| `initial`                                       | No agent picks it: queue it first.                |
| `blocked`, `merged`, `closed`                   | The card carries no pick.                         |

One card has one holder. Only the holder moves the card to another status and leaves work comments on it. The
exceptions are a human closing a card or moving it out of `blocked`, and the merge check moving it to `merged`, or
to `blocked` when a passed card never lands. Several agents may work at once, each holding its own card; picking
also lets a later session take over a card that an agent left behind.

## How it works

- **Humans file cards on the web board.** They write the subject, summary and acceptance criteria, order the
  backlog, and watch cards move in real time.
- **Humans queue the cards agents may work.** A new card waits in `initial`; **Queue** on the board moves it, or
  every task and bug under an epic or story, to `queued`, and agents pick only from there on.
- **Agents file and work cards through the CardOut skill and MCP.** The skill gives an agent such as Claude Code
  the workflow; MCP gives it direct access to the cards.
- **Ideas become cards in the prompt.** Discuss an idea with the agent and it files the card for you, or a whole
  tree of nested cards: an epic with its stories and tasks, each with a summary and acceptance criteria.
- **Hand the agent a goal, and it works every matching card.** A card, a story or epic, a type such as "fix all
  bugs", or a topic: the agent lists the matching cards, asks you to confirm once, queues them, then runs each one
  to its end. `/cardout auto` skips the question and keeps working whatever a human queued, up to 20 cards, two
  failures in a row or 3 hours.
- **Agents can merge what passes.** Pull requests wait for your review by default; set `agents.auto_merge: true` in
  `.cardout.yaml` and an agent merges a card's pull request once it passes (see
  [Repository rules](docs/repo-rules.md#auto-merge)).
- **Each card runs in its own sub-agent.** The skill hands every card to a fresh sub-agent with a clean context,
  so one card's work never bleeds into the next. Up to `agents.parallel` sub-agents (3 by default) work at once,
  each in its own git worktree.
- **Repositories are registered by git URL.** Any host works; the server generates the repository hash that every
  card key carries. A private GitHub repository takes a GitHub access token, stored encrypted.
- **Git is the single source of truth for `merged`.** Once a card has passed verification, the server checks the
  default branch, and when a commit carrying the card's key as a commit trailer lands there after the card reached
  `verifying`, the card is merged. A `closed` card is never handled again, and a `blocked` card waits for a human.
- **`.cardout.yaml` holds the per-repo rules.** It lives in the repository, and the rules in force are the ones
  on the latest default branch. The server reads it itself, and the board shows the rules read-only.
- **Cards export to CSV** whenever you want them in a spreadsheet or another tool.

## Architecture overview

```text
┌─────────────┐  prompts ┌───────────────┐
│    Human    │ ───────> │     Agent     │
└──────┬──────┘          │ (Claude Code) │
       │                 └───────┬───────┘
       │ files cards             │ runs
       ▼                         ▼
┌─────────────┐          ┌───────────────┐  works & commits  ┌────────────┐
│  Web board  │          │ CardOut skill │ ────────────────> │  Git repo  │
└──────┬──────┘          └───────┬───────┘                   └─────┬──────┘
       │                         │ calls                           │
       │                         ▼                                 │ reads rules
       │                 ┌───────────────┐                         │ & commits
       │                 │      MCP      │                         │
       │                 └───────┬───────┘                         │
       │                         │                                 │
       ▼                         ▼                                 │
┌─────────────────────────────────────────┐                        │
│             CardOut server              │ <──────────────────────┘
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
The skill works in your local clone: it builds, commits and pushes there. The server reads only what it needs from
the repository's remote, `.cardout.yaml` and the commit trailers on the default branch: GitHub through its REST API,
any other host through the `git` binary over `https`, with a minimal fetch and no clone. See
[Modes](docs/modes.md#where-your-code-is-read).

## Modes

CardOut runs in standalone mode by default: on your own machine, local and private. It is the quickest way to give
your agents a backlog.

Service mode puts CardOut on a server for its one owner. The board, the API and the agent tools answer any machine
that sends the bearer token `CARDOUT_TOKEN` or holds a GitHub sign-in of the account that has the owner's email,
`CARDOUT_OWNER`, verified; the probes, the
search-engine pages and sign-in stay open, and everything else answers `401` or `404`, loopback included:

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32   # behind a TLS proxy on the same host
```

See [Service mode](docs/modes.md#service-mode) for the settings, the TLS proxy, sign-in and what stays unsupported.
A service mode shared by a team is next; see [What's next](#whats-next).

To keep it running, [`deploy/`](deploy/README.md) has systemd and launchd examples, service mode included. On the
first stop signal the server drains for 5 seconds (`/readyz` answers `503 draining`; a second signal skips it) before
it shuts down, and `/metrics` serves Prometheus metrics to loopback clients, or to the bearer token in service mode.
See [Stopping](docs/modes.md#stopping) and
[Metrics](docs/modes.md#metrics).

## What's next

| Capability            | Description                                                                               |
| --------------------- | ----------------------------------------------------------------------------------------- |
| **Team service mode** | Service mode for a whole team, not one owner, so the team and its agents share a board.   |
| **Access control**    | Teams sharing one server control who sees and changes what; today one owner holds it all. |

## Build from source

The `cardout` CLI is early: today it prints its version, serves a card API backed by SQLite or PostgreSQL, serves the agent
tools over MCP with the skill to install, and serves the web board on the same cards.

```sh
make build              # builds bin/cardout
bin/cardout --version   # cardout <version> (<commit>); version from git describe, 0.1.0 on tag v0.1.0
bin/cardout -v serve    # -v / --verbose enables debug logging
bin/cardout serve       # serves http://127.0.0.1:8080 (loopback only), cards in ./cardout.db
bin/cardout serve --demo   # seeds demo repositories and cards when the database is empty
bin/cardout serve --listen 127.0.0.1:9000   # any loopback address; others need --public-url
bin/cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com   # public mode, see below
bin/cardout serve --mode service --public-url https://cards.example.com   # service mode, needs CARDOUT_TOKEN
bin/cardout serve --data-dir /var/lib/cardout   # git caches for non-GitHub repositories (default ./cardout-data)
```

The server reads repositories itself. GitHub repositories need nothing more; any other host needs the `git` binary
on the server's machine, and only its public repositories can be read. To store GitHub access tokens for private
repositories, set `CARDOUT_SECRET`, at least 32 bytes, in the environment or in `.env` (see `.env.example`):

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

Without it the server runs, but no token can be stored. See [Modes](docs/modes.md#credentials).

To sign in to the board with GitHub, register a GitHub OAuth App whose callback URL is
`http://127.0.0.1:8080/auth/github/callback` (your `--listen` port), and add its client ID and secret next to
`CARDOUT_SECRET`, which sign-in needs:

```sh
CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
# CARDOUT_GITHUB_CALLBACK_URL=http://localhost:8080/auth/github/callback   # optional, http:// on a loopback host
```

Outside service mode, sign-in is identity, not access control: reads, scripts that send no `Origin` header and the
agent tools stay open to the local machine, and a `--listen` that is not loopback skips sign-in with a warning. In
service mode it lets in only the GitHub account with the email `CARDOUT_OWNER` verified, and the callback is on the
public URL. Sign-in asks for the `repo`, `read:user` and `user:email` scopes. See
[Modes](docs/modes.md#github-sign-in) for the app, the `repo` scope and how to forget or revoke the token.

`--public-url` turns on public mode: the server may listen on any address, but other machines reach only
`/healthz`, `/readyz`, `/robots.txt`, `/sitemap.xml`, `/sitemap.txt` and `/r/<HASH>`, the entry pages of
repositories whose `.cardout.yaml` sets `seo.visibility: public`. There is no TLS built in; a proxy in front must
set `Host` to the public host and add a forwarding header such as `X-Forwarded-For`. See
[Modes](docs/modes.md#public-mode) before you use it.

`GET /api/version` returns the build as JSON, e.g. `{"commit":"<commit>","name":"cardout","version":"0.1.0"}`.

Two probes answer `GET` and `HEAD` for a load balancer or orchestrator:

| Probe      | Answers                                                                                    |
| ---------- | ------------------------------------------------------------------------------------------ |
| `/healthz` | `200 {"status":"ok"}` while the process serves; it never touches the database.             |
| `/readyz`  | `200 {"status":"ready","checks":{"db":"ok"}}`, or `503` with `"db":"fail"` when it is not. |

`/readyz` gives the database 2 seconds; the reason it failed goes to the log, not the response. See
[Modes](docs/modes.md#probes).

`make run` runs `cardout serve` without building, `make test` runs pre-commit, `gofmt`, `go vet`, `go test`
and the web UI tests (`node --test`, Node 22.7 or later), `make test-pg` runs the Go tests against the
PostgreSQL database in `CARDOUT_TEST_PG_DSN` as well, and `make clean` removes `bin/`.
A plain `go build` skips the version injection and reports `dev (unknown)`.

### Docker and releases

```sh
docker compose up -d   # public mode on http://localhost:8080, SQLite in a volume
docker compose up -d   # service mode, with CARDOUT_MODE=service and CARDOUT_TOKEN in .env
```

The image runs public mode by default: the board, `/api` and `/mcp` stay loopback-only, so a container cannot add
repositories or cards and starts empty. `CARDOUT_MODE=service` opens them to the owner: the API and MCP need only
`CARDOUT_TOKEN`, the board needs GitHub sign-in too. Pushing a `v*` tag publishes
binaries for six platforms and the image `ghcr.io/cmj0121/cardout`. Stop a `docker run` container with
`docker stop -t 15` so the drain and shutdown finish. See [Modes](docs/modes.md#docker) for `docker run`, the port
rule, service mode in compose, the `pg` profile, `--demo`, CI and releases.

### Card API

`cardout serve` keeps repositories and cards in a SQLite file, `cardout.db` in the current directory by default,
created on first start. Two variables, read from the environment or `.env` (see `.env.example`), choose another:

| Variable            | Value                                                                                    |
| ------------------- | ---------------------------------------------------------------------------------------- |
| `CARDOUT_DB_DRIVER` | `sqlite` (the default) or `postgres`. Any other value stops the server at start.         |
| `CARDOUT_DB_DSN`    | For `sqlite`, the database file (default `cardout.db`); for `postgres`, required, a DSN. |

```sh
CARDOUT_DB_DSN=cards.db bin/cardout serve
CARDOUT_DB_DRIVER=postgres CARDOUT_DB_DSN='postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable' \
  bin/cardout serve
```

See [Modes](docs/modes.md#storage) for choosing PostgreSQL.

The `--db` flag is gone: `cardout serve --db cards.db` is now `CARDOUT_DB_DSN=cards.db cardout serve`, or
`CARDOUT_DB_DSN=cards.db` in `.env`. The default file, `cardout.db`, is unchanged.

The server answers JSON under `/api/v1`. Register a repository by its git URL, then file and work cards in it with
the hash the server generates:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
# {"hash":"772154CE","name":"me/demo","nextId":1,"url":"https://github.com/me/demo","readStatus":"ok",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/repos/772154CE/cards -d '{"type":"task","subject":"Write docs"}'
# {"key":"CO-772154CE-1","type":"task","status":"initial","subject":"Write docs",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/cards/CO-772154CE-1/close -d '{"text":"done"}'
```

| Endpoint                    | Does                                                                           |
| --------------------------- | ------------------------------------------------------------------------------ |
| `GET /repos`                | Lists repositories.                                                            |
| `POST /repos`               | Registers a repository by git URL: `url`, optional `name`, `token`.            |
| `PATCH /repos/:hash`        | Edits `name` or `token` (`null` removes it), or adds `url` to an old repo.     |
| `POST /repos/:hash/refresh` | Reads the repository again: its default branch, rules and merges.              |
| `GET /repos/:hash/cards`    | Lists the repo's cards in rank order; filter with `?status=`, `?type=`, `?q=`. |
| `GET /repos/:hash/counts`   | Counts the repo's cards per status.                                            |
| `GET /repos/:hash/rules`    | Returns the repo's rules in force (defaults if none read).                     |
| `GET /repos/:hash/events`   | Streams the repo's changes as server-sent events.                              |
| `POST /repos/:hash/cards`   | Files a card: `type`, `subject`, optional `summary`, `ac`, `parent`, `place`.  |
| `GET /cards/:key`           | Returns one card with its activity log.                                        |
| `PATCH /cards/:key`         | Edits any of `subject`, `summary`, `type`, `ac`, `parent`, `branch`, `pr`.     |
| `GET /cards/:key/ancestors` | Lists the card's parents up the tree.                                          |
| `GET /cards/:key/tree`      | Returns the card with its nested cards.                                        |
| `POST /cards/:key/move`     | Reorders the card next to another: one of `before` or `after`.                 |
| `POST /cards/:key/comments` | Adds a comment: `text`.                                                        |
| `POST /cards/:key/close`    | Closes the card: `text`, the reason.                                           |
| `POST /cards/:key/unblock`  | Moves a `blocked` card back: `to`, a status, and `text`.                       |
| `POST /cards/:key/queue`    | Queues the card, or every `initial` task and bug under it: optional `text`.    |
| `POST /cards/:key/unqueue`  | Takes the card, or every unpicked `queued` one under it, back to `initial`.    |
| `GET /session`              | Says whether GitHub sign-in is on and who is signed in.                        |
| `GET /github/repos`         | Lists the signed-in account's GitHub repositories, a page at a time: `?page=`. |
| `POST /github/import`       | Imports up to 50 of them, linked to the account: `repos`, `owner/name` each.   |

Paths are under `/api/v1`. `?status=` and `?type=` may repeat. `place` is `top` or `bottom` (the default).
`"parent": null` in a `PATCH` clears the parent, and `"branch": null` or `"pr": null` clears the branch or pull
request; `pr` must be an `http` or `https` URL. `move` takes a card key and returns the repo's cards in their new
order. `unblock` accepts any status except `merged` and `blocked`. `queue` and `unqueue` return the cards they moved,
and answer `forbidden` for a task or bug in another status or held by an agent, `invalid` for an epic or story with
nothing to move.

`url` is `https://`, `ssh://` or `git@host:owner/repo`; local paths and `file://` are refused, and the repository is
stored as `https://<host>/<path>`. The server generates the hash (sending `hash` is refused) and reads the repository
before it answers, so an unreadable repository is not registered. A URL already registered answers `conflict`,
naming its hash. `token` is a GitHub access token, accepted for `github.com` only and stored encrypted with
`CARDOUT_SECRET`; responses carry only `hasToken`. A repository's URL cannot be changed once set. Each repository
carries `url`, `hasToken`, `defaultBranch`, `readStatus` (`unknown`, `ok`, `unreadable` or `no_url`),
`lastReadError`, `lastReadAt` and `rulesHash` (the legacy `repo.hash` in its `.cardout.yaml`, ignored; the hash comes
from the git URL).

`events` is a `text/event-stream` that opens with `retry: 3000` and an `event: ready`, then sends an
`event: change` whenever the repo's cards or rules change, from the API or from agents over MCP, with data such as
`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"]}`. `kind` is `cards`, `rules`, `repos` (a repository
was registered or renamed; sent to every stream) or `resync` (the client fell behind and should refetch
everything). `keys` is informational; refetch what you show. An idle stream gets a `: ping` comment every 25
seconds. The server holds at most 64 streams, 16 per repo; past that it answers `503`.

With GitHub sign-in on, a write that carries an `Origin` header, as the board's do, needs a sign-in and is recorded
as the signed-in GitHub login. Every other request, such as `curl` without `Origin`, is recorded as the human
`local`. In service mode every request needs the bearer token or the owner's session, and every write is recorded
as the owner. `/github/*` needs a sign-in, and answers `not_found` while sign-in is off. Unknown body fields are
rejected. Errors come back as `{"error":{"code":"…","message":"…"}}` with `code` one of `invalid` or `cross_repo`
(400), `unauthorized` (401, sign in with GitHub, or send the bearer token in service mode), `not_found` (404),
`forbidden` or `conflict` (409), or `unavailable` (502) when the repository could not be reached for a reason that
may pass, such as a network failure, a rate limit or a timeout.

### Install for agents

Start the server, register its MCP endpoint with Claude Code, and tell the agent to install the skill:

```sh
bin/cardout serve
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

`<origin>/skill/` is an install index: the agent fetches the skill files from it into `~/.claude/skills/cardout/`
with one `curl` command, which you approve once, and after a restart of Claude Code it has the `cardout` skill and
the `mcp__cardout__*` tools. Replace `127.0.0.1:8080` with your `--listen` address. In service mode, use the public
URL and add `--header "Authorization: Bearer $CARDOUT_TOKEN"` to `claude mcp add`. See [MCP](docs/mcp.md) for the
endpoint and every tool.

### Web board

Open `http://127.0.0.1:8080` after `bin/cardout serve` (or `make run`) to work the server's cards in a browser.
Start with `--demo` to try it on sample repositories; on an empty server the board asks you to register a
repository first.

- With [GitHub sign-in](docs/modes.md#github-sign-in) on, the board asks you to **Sign in with GitHub** and records
  your changes as your GitHub login; the account menu shows your avatar, **Sign out**, and **Sign out and forget my
  GitHub token**. Without it there is no sign-in, and every change from the board is recorded as the human `local`.
- The repo switcher lists the server's repositories. The board shows the six statuses from `initial` to `merged`
  as kanban columns in one row; `merged` folds its cards by default (the header shows "N cards hidden", click to
  unfold). Filter by type, and drag a card to reorder it within its column.
- The board updates live: when an agent files, picks or moves a card over MCP, it shows up without a reload. The
  header's badge reads "Live" while the event stream is connected, "Reconnecting…" while it is not, and "Paused"
  while the tab is hidden. Each visible board tab keeps one live connection, and browsers allow about six HTTP/1.1
  connections per origin, so with many board windows open at once later requests wait; hidden tabs release theirs.
- A tile shows the card's type, key and subject, a pick mark (a card drawn from the deck) while an agent has
  picked it — hover for "picked at … by …" — and a `⋯` action menu.
- Opening a card shows its details, branch, pull request, activity and nested cards in a modal over the board.
  Create cards, edit a card's subject, summary, type, acceptance criteria, parent, branch and pull request,
  comment on it and close it. An epic's or story's status is marked as taken from its nested cards.
- **Queue** and **Unqueue**, in a tile's `⋯` menu and in the card detail, move a task or bug between `initial` and
  `queued`, or every such card under an epic or story; the detail says how many cards each would move.
- `blocked` and `closed` are separate views with counters. The blocked view is a work queue for humans: each card
  shows why it is blocked, with **Unblock…** to move it back.
- On a narrow screen the board shows one column at a time, with a status picker.
- **Repo setup** (the gear next to the repo switcher) shows the repo's card counts, its **Source** (URL, default
  branch, read status with the last error, and its access token, which you can add, replace or remove), its rules
  in force (read-only: change them in `.cardout.yaml` on the default branch) with **Refresh rules**, **Export
  CSV**, which downloads the repo's cards in board order, **Add repository**, a dialog with two tabs: **From
  GitHub** picks and imports repositories your account can reach (shown but disabled until GitHub sign-in is on),
  and **Manual** registers one by its git URL with an optional GitHub access token, **Install for agents**, with
  copy buttons for the install prompt and the `claude mcp add` line for the board's address, and **Search
  engines**, which shows the repo's `seo.visibility`, links to `robots.txt`, the sitemaps and, when public,
  `/r/<hash>`, and a copyable
  `seo:` snippet for `.cardout.yaml`. The version is in the account menu.

## Learn more

| Document                               | What it covers                                                              |
| -------------------------------------- | --------------------------------------------------------------------------- |
| [Cards](docs/cards.md)                 | Card keys, types, fields and ordering.                                      |
| [Lifecycle](docs/lifecycle.md)         | Statuses, transitions, queueing, picking, handle time and merging.          |
| [Agents](docs/agents.md)               | How an agent files, picks and works cards.                                  |
| [Repository rules](docs/repo-rules.md) | The per-repository rules and how they come into force.                      |
| [MCP](docs/mcp.md)                     | The `/mcp` endpoint, installing for agents, and every tool.                 |
| [Modes](docs/modes.md)                 | Standalone, public and service mode, credentials, sign-in, storage, Docker. |

## DDD (Dream-Driven Development)

Features are driven by what the author dreams of and needs — nothing more.

## License

MIT — see [LICENSE](LICENSE).
