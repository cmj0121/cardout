# Architecture

English | [繁體中文](architecture.zh-TW.md)

How CardOut fits together: who does what, and where the server, the agents, the board and your repositories meet.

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
  to its end. `/cardout auto` skips the question and keeps working whatever a human queued, up to 20 started cards,
  two failures in a row or 3 hours.
- **Agents can merge what passes.** Pull requests wait for your review by default; set `agents.auto_merge: true` in
  `.cardout.yaml` and an agent merges a card's pull request once it passes (see
  [Repository rules](repo-rules.md#auto-merge)).
- **Each card runs in its own sub-agent.** The skill hands every card to a fresh sub-agent with a clean context,
  so one card's work never bleeds into the next. Up to `agents.parallel` sub-agents (3 by default) work at once,
  each in its own git worktree.
- **Repositories are registered by git URL.** Any host works; the server generates the repository hash that every
  card key carries. A private GitHub repository reads with a GitHub access token, stored encrypted, or with the
  token of your GitHub sign-in.
- **Git is the single source of truth for `merged`.** Once a card has passed verification, the server checks the
  default branch, and when a commit carrying the card's key as a commit trailer lands there after the card reached
  `verifying`, the card is merged. A `closed` card is never handled again, and a `blocked` card waits for a human.
- **`.cardout.yaml` holds the per-repo rules.** It lives in the repository, and the rules in force are the ones
  on the latest default branch. The server reads it itself, and the board shows the rules read-only.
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

## Code layout

| Path                        | What it holds                                                                     |
| --------------------------- | --------------------------------------------------------------------------------- |
| `cmd/cardout`               | The binary: `serve`, `export`, `import` and `migrate`.                            |
| `internal/server`           | The HTTP server: the board's JSON API, MCP, sign-in, the merge check and metrics. |
| `internal/store`            | Cards, repositories and rules, on SQLite or PostgreSQL.                           |
| `internal/store/migrations` | The schema migrations, one folder per database; `serve` runs them on start.       |
| `internal/gitsrc`           | Reads a repository's remote: the GitHub REST API, else the `git` binary.          |
| `internal/secret`           | Encrypts stored access tokens with `CARDOUT_SECRET`.                              |
| `internal/version`          | The build version, set at link time.                                              |
| `web`                       | The board: plain JavaScript and CSS in `web/static`, embedded in the binary.      |
| `skill`                     | The CardOut skill for agents, embedded and served under `/skill/`.                |
| `scripts`, `deploy`         | The `make up` and coverage scripts; Caddy, systemd and launchd files.             |
