---
name: cardout
description: >-
  Work with a CardOut board through the cardout MCP server. Use when the user wants to turn a discussion into
  cards (one card or an epic/story/task tree with acceptance criteria), work the CardOut backlog or a focused
  card, story or epic, set a repository up for CardOut, or see where cards stand.
---

# CardOut

These are CardOut's instructions for Grok Build (`grok`), installed as its `cardout` skill. They are the
agent-neutral `AGENTS.md` template with only what Grok does differently under [Platform notes](#platform-notes).

## Platform notes

Grok Build ([`xai-org/grok-build`](https://github.com/xai-org/grok-build)) differs from the steps above only here:

- **Files.** `SKILL.md`, `references/protocol.md` and `VERSION` live in `~/.grok/skills/cardout/`, Grok's global
  skills directory ([skills](https://docs.grok.com/build/features/skills-plugins-marketplaces)), or in
  `.grok/skills/cardout/` for one project. That is this file's directory for the version step. An install or update
  writes only these three files: never the user's `AGENTS.md`, another instructions file or another skill.
- **MCP server.** Add the server to `~/.grok/config.toml`; leave `headers` out when the server needs no token:

  ```toml
  [mcp_servers.cardout]
  url = "<origin>/mcp"
  headers = { "Authorization" = "Bearer ${CARDOUT_TOKEN}" }
  ```

  Grok expands `${CARDOUT_TOKEN}` from the environment when it loads the file, so the token never lands in it
  ([MCP servers](https://docs.grok.com/build/features/mcp-servers)). Grok shows each tool as `cardout__<tool>`,
  such as `cardout__card_pick`.

- **Single-agent mode.** Grok always works cards in the protocol's
  [Single-agent mode](references/protocol.md#single-agent-mode): one card at a time, in one session, as the
  coordinator and then the worker. It starts no helper agents.
- **Names.** The run name is `grok-<id>` and its workers `grok-<id>-<n>`. A card meant only for Grok has `for_agent`
  `grok`.
- **Model.** `card_pick`'s `model` is the full model ID Grok runs on: the one it was started with
  (`grok -m <model>`), else `GROK_DEFAULT_MODEL`, else `[models] default` in `~/.grok/config.toml`
  ([settings](https://docs.grok.com/build/settings/reference)). Grok does not tell a running agent its model, so when
  none of these says, ask the user; never guess one.
- **Steps.** Grok cannot start a worker on another model, nor change its own during a run: it works only the steps
  for `grok` agents, or any agent, on the model it runs on. Any other step waits. Tell the user which model it waits
  for; a new session started with `grok -m <model>` takes it.
- **Skills.** A skill of a card's `step` counts as installed only when Grok lists it in this session. Any other
  cannot be found, even when another agent on this machine has it; what follows is the protocol's
  [Working a card](references/protocol.md#working-a-card), Skills.
- **Shell.** Grok runs `git`, `gh` and the rules' `verify` commands through its shell tool. Headless runs use
  `grok -p`, with `--always-approve` only when the user chose it
  ([headless](https://docs.grok.com/build/cli/headless-scripting)).
- **Asking the user.** Ask in the reply. A headless `grok -p` run has no one to ask: block the card with `cause`
  `question` instead of waiting.
