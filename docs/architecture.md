# Architecture

English | [繁體中文](architecture.zh-TW.md)

How CardOut fits together: who does what, and where the server, the agents, the board and your repositories meet.

## How it works

- **Humans file cards on the web board.** They write the subject, summary and acceptance criteria, order the
  backlog, and watch cards move in real time.
- **Humans queue the cards agents may work.** A new card waits in `initial`; **Queue** on the board moves it, or
  every task and bug under an epic or story, to `queued`, and agents pick only from there on. A queued epic or story
  with no cards yet is planned: an agent proposes its tasks and files them once a human queues it again.
- **Agents file and work cards through the CardOut skill and MCP.** The skill gives an agent such as Claude Code
  the workflow; MCP gives it direct access to the cards.
- **Ideas become cards in the prompt.** Discuss an idea with the agent and it files the card for you, or a whole
  tree of nested cards: an epic with its stories and tasks, each with a summary and acceptance criteria.
- **Hand the agent a goal, and it works every matching card.** A card, a story or epic, a type such as "fix all
  bugs", or a topic: the agent lists the matching cards, asks you to confirm once, queues them, then runs each one
  to its end. `/cardout auto` skips the question and keeps working whatever a human queued, up to 20 started cards,
  two failures in a row or 3 hours.
- **Agents can merge what passes.** Pull requests wait for your review by default; set `agents.auto_merge: true` in
  `.cardout.yaml` and an agent merges a card's pull request once it passes (see
  [Repository rules](repo-rules.md#auto-merge)).
- **Each card runs in its own sub-agent.** The skill hands every card to a fresh sub-agent with a clean context,
  so one card's work never bleeds into the next. Up to `agents.parallel` sub-agents (3 by default) work at once,
  each in its own git worktree.
- **Teams share one server in workspaces.** In [service mode](modes.md#team-service-mode) each team works in a
  workspace of its own, with members in roles, grants on single repositories, and agent tokens each member creates;
  a workspace sees only its own repositories and cards (see [Workspaces](#workspaces)).
- **Repositories are registered by git URL.** Any host works; the server generates the repository hash that every
  card key carries. A private GitHub repository reads with a GitHub access token, stored encrypted, or with the
  token of your GitHub sign-in.
- **Git is the single source of truth for `merged`.** Once a card has passed verification, the server checks the
  default branch, and when a commit carrying the card's key as a commit trailer lands there after the card reached
  `verifying`, the card is merged. A `closed` card is never handled again, and a `blocked` card waits for a human.
- **`.cardout.yaml` holds the per-repo rules.** It lives in the repository, and the rules in force are the ones
  on the latest default branch. The server reads it itself, and the board shows the rules read-only.
- **One process serves at a time.** A second `cardout serve` on the same database waits as a standby for the leader
  lock, and some state lives only in the serving process's memory (see
  [One active process](modes.md#one-active-process)).
- **Cards export to CSV** whenever you want them in a spreadsheet or another tool.

## Overview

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
[Modes](modes.md#where-your-code-is-read).

## Workspaces

A workspace holds repositories and their cards. Every server has `default`, which holds everything on a server
that never made another, so a single-owner server works as it always did. In
[team service mode](modes.md#team-service-mode) more workspaces, on PostgreSQL, let teams share the server:

```text
 Browser (board session)              Agent (agent token, OAuth)
            │                                     │
            │ one workspace                       │ token's workspace
            ▼                                     ▼
┌───────────────────────────────────────────────────────────────────┐
│                          CardOut server                           │
│        row-level security keeps each request in its workspace     │
└─────────────────┬─────────────────────────────────┬───────────────┘
                  ▼                                 ▼
┌───────────────────────────────────┐   ┌───────────────────────────┐
│ workspace "default", plan         │   │ workspace "acme", plan    │
└─────────────────┬─────────────────┘   └───────────────────────────┘
                  │                       (same shape as "default")
                  ├── Members: owner, admin, member, viewer
                  │     ├── Grants ──read or write──> Repositories
                  │     └── Agent tokens ──reach──> Repositories
                  ├── Repositories ──hold──> Cards
                  └── GitHub App installation ──reads──> Repositories
```

- **Members** belong to a workspace as `owner`, `admin`, `member` or `viewer`. Owners and admins reach every
  repository; members and viewers reach those granted to them, `read` or `write` (see [Members](modes.md#members)
  and [Grants](modes.md#grants)).
- **Agent tokens** belong to a member and to one workspace, and reach at most what that member reaches, at each
  request. An agent that signs in with OAuth gets one, for the workspace, repositories and access chosen on the
  consent page (see [Agent tokens](modes.md#agent-tokens)).
- **Each request works in one workspace**: the board's from its URL, an agent token's in its own, the bearer
  token's in `default`. On PostgreSQL, row-level security hides every other workspace's rows as well.
- **A GitHub App** installation linked to a workspace reads its repositories with short-lived installation tokens,
  so no member's personal token is needed (see
  [A GitHub App instead of personal tokens](modes.md#a-github-app-instead-of-personal-tokens)).
- **Plans** bound each workspace's repositories, members and cards, and rate limits bound requests (see
  [Plans and rate limits](modes.md#plans-and-rate-limits)).
- **One agent run can work several repositories** of its token's workspace, each in its own local clone that
  `cardout clone` records (see [Several repositories](agents.md#several-repositories)).

## Code layout

| Path                        | What it holds                                                                        |
| --------------------------- | ------------------------------------------------------------------------------------ |
| `cmd/cardout`               | The binary: `serve`, `export`, `import`, `migrate` and `clone`.                      |
| `internal/server`           | The HTTP server: the board's JSON API, MCP, sign-in, the merge check and metrics.    |
| `internal/store`            | Workspaces, members, tokens, cards, repositories and rules, on SQLite or PostgreSQL. |
| `internal/store/migrations` | The schema migrations, one folder per database; `serve` runs them on start.          |
| `internal/gitsrc`           | Reads a repository's remote: the GitHub REST API, else the `git` binary.             |
| `internal/secret`           | Encrypts stored tokens with per-workspace data keys that `CARDOUT_SECRET` wraps.     |
| `internal/version`          | The build version, set at link time.                                                 |
| `internal/e2ekit`           | Test harness: runs a real `serve`, and a fake GitHub on a local bare repo.           |
| `e2e`                       | End-to-end tests (build tag `e2e`): a real `serve` in headless Chrome and over MCP.  |
| `web`                       | The board: plain JavaScript and CSS in `web/static`, embedded in the binary.         |
| `skill`                     | The CardOut skill for agents, embedded and served under `/skill/`.                   |
| `scripts`, `deploy`         | The `make up` and coverage scripts; Caddy, systemd and launchd files.                |
