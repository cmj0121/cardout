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
order cards, on the board or by asking an agent; an agent picks a card to work on it. Features are driven by what
the author dreams of and needs, nothing more: DDD, Dream-Driven Development.

## Highlights

- **Epics, stories, tasks and bugs**, nested, with acceptance criteria; the order of the list is the priority.
- **A live kanban board** that shows every card an agent files, picks or moves, without a reload.
- **Agents work through a skill and MCP**: Claude Code files cards from a prompt, then plans, builds, verifies and
  lands each one in its own sub-agent and git worktree.
- **Each step can have its own agent**: plan, process and verify can each name an agent, a model and the skills it must
  run, and the card is [handed from one agent to the next](docs/agents.md#a-card-worked-by-several-agents).
- **Humans stay in charge**: agents work only the cards a human queued, and a `blocked` card always waits for one.
- **Git decides `merged`**: a card is merged when a commit carrying its key lands on the default branch.
- **Rules live with the code** in `.cardout.yaml`, read from the default branch.
- **English and 繁體中文**: the board follows the browser's language, and a switch in the account menu or Repo
  setup changes it at once ([adding a language](docs/board.md#adding-a-language)).
- **Teams share one server**: [team service mode](docs/modes.md#team-service-mode) gives each team a workspace with
  members in roles, grants on single repositories, its own agent tokens and a plan; one agent run can work cards of
  several of its repositories.
- **A control panel for the server's admins**: the [CardOut admins](docs/modes.md#cardout-admins) see every user,
  repository and workspace on the board's [admin panel](docs/board.md#cardout-admin-panel), deactivate a user
  everywhere at once, and get [alerts](docs/modes.md#alerts) on Slack or Telegram.
- **One Go binary**, SQLite by default or PostgreSQL, local by default or [service mode](docs/modes.md#service-mode)
  for its owner, or for teams, from anywhere.

## Quick start

With Docker, `deploy/compose.yaml` runs CardOut behind a Caddy proxy on `http://localhost:8080`, with SQLite in a volume;
the `.env` below puts it in service mode.

1. Register a [GitHub OAuth App](https://github.com/settings/developers) with the **Homepage URL**
   `http://localhost:8080` and the **Authorization callback URL** `http://localhost:8080/auth/github/callback`, and
   create a client secret. The board signs in with it; a browser cannot send the token.
2. Clone the repository and write `.env` with your values:

   ```sh
   git clone https://github.com/cmj0121/cardout.git && cd cardout
   install -m 600 /dev/null .env
   cat > .env <<EOF
   CARDOUT_MODE=service
   CARDOUT_SECRET=$(openssl rand -hex 32)
   CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
   CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
   CARDOUT_OWNER=<your email, verified on GitHub>
   CARDOUT_ADMINS=<your GitHub login>
   EOF
   ```

3. Start it. `make up` builds the image, starts CardOut and waits until it is ready, then prints the board URL.
   The port is published on `127.0.0.1` only (`CARDOUT_HOST_BIND` changes that).
   Open that URL (`http://localhost:8080` unless `CARDOUT_PUBLIC_URL` is set) and **Sign in with GitHub**:

   ```sh
   make up
   ```

4. Install the skill from this checkout and connect Claude Code, then run `/mcp` in Claude Code, pick `cardout` and
   sign in: the browser opens, you sign in with GitHub when needed and **Allow** the access:

   ```sh
   cp -R skill/cardout ~/.claude/skills/
   claude mcp add --transport http cardout http://localhost:8080/mcp
   ```

   Clients that cannot sign in with OAuth, such as scripts, use an optional static token: add
   `CARDOUT_TOKEN=$(openssl rand -hex 32)` to `.env` and send `Authorization: Bearer $CARDOUT_TOKEN`
   (see [Service mode](docs/modes.md#clients-with-the-bearer-token)).

5. To share the board, add members to the `default` workspace in **Repo setup → Members** and grant them
   repositories in **Repo setup → Access**. Separate workspaces for several teams need PostgreSQL (the `pg` profile);
   see [Team service mode](docs/modes.md#team-service-mode), which also covers upgrading a single-owner server.

Host port 8080 must be free. `make down` stops and removes the containers and keeps the `cardout-data` volume, so a
later `make up` still has the cards. `make export FILE=board.json` writes the board to one JSON file, with no tokens
or secrets, and `make import FILE=board.json` loads that file. Import refuses when a repository is already there;
`make import FILE=board.json ON_CONFLICT=replace` replaces those repositories. To run the binary on your own machine
instead, with no sign-in or token, `make build && bin/cardout serve` serves the board on `http://127.0.0.1:8080`
(see [Build from source](docs/build.md)). [Docker](docs/modes.md#docker) covers `docker run`, PostgreSQL, a TLS proxy
and releases, and [a shared compose project](docs/modes.md#a-shared-compose-project) that installs new releases by
itself. Before you open a server to others, go through the
[Production checklist](docs/modes.md#production-checklist).

To run the end-to-end tests on your machine, install Chrome or Chromium (set `CARDOUT_E2E_CHROME` to its executable
when it is not in a usual place) and run `make e2e`: it builds `cardout`, starts a real `cardout serve` on SQLite and
drives the board in a headless browser and an agent over `/mcp`. With
`CARDOUT_TEST_PG_DSN=postgres://postgres@localhost:5432/postgres?sslmode=disable` set, it runs once more on a fresh
PostgreSQL database, which it drops afterwards. `ci.yml` runs both on every push and pull request; see
[Make targets](docs/build.md#make-targets).

## Documentation

| Document                               | What it covers                                                           |
| -------------------------------------- | ------------------------------------------------------------------------ |
| [Architecture](docs/architecture.md)   | How it works: the board, the agents, the server and git.                 |
| [Cards](docs/cards.md)                 | Card keys, types, fields and ordering.                                   |
| [Lifecycle](docs/lifecycle.md)         | Statuses, transitions, queueing, picking, handle time and merging.       |
| [Web board](docs/board.md)             | Working cards in the browser.                                            |
| [Agents](docs/agents.md)               | How an agent files, picks and works cards.                               |
| [Protocol](docs/protocol.md)           | The agent-neutral rules every agent follows on the board.                |
| [Repository rules](docs/repo-rules.md) | The per-repository rules and how they come into force.                   |
| [MCP](docs/mcp.md)                     | The `/mcp` endpoint, installing for agents, and every tool.              |
| [Card API](docs/api.md)                | The JSON API under `/api/v1` and its live events.                        |
| [Modes](docs/modes.md)                 | Standalone, public, service and team mode, credentials, storage, Docker. |
| [Build from source](docs/build.md)     | Building and running the binary, and the make targets.                   |

## License

MIT — see [LICENSE](LICENSE).
