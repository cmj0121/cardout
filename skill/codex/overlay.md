# CardOut

These are CardOut's instructions for the Codex CLI (`codex`). They are the agent-neutral `AGENTS.md` template with
only what Codex does differently under [Platform notes](#platform-notes).

## Platform notes

The Codex CLI ([`openai/codex`](https://github.com/openai/codex)) differs from the steps above only here:

- **Files.** This file, `references/protocol.md` and `VERSION` live in `~/.codex/cardout/` (`$CODEX_HOME/cardout/`
  when `CODEX_HOME` is set). That is this file's directory for the version step.
- **CardOut block.** Codex reads its global instructions from `~/.codex/AGENTS.md` and a project's from the
  `AGENTS.md` at its root, each hidden by an `AGENTS.override.md` beside it
  ([AGENTS.md](https://learn.chatgpt.com/docs/agent-configuration/agents-md)). The install
  command writes these three files, then keeps one CardOut block, between the lines `<!-- BEGIN CARDOUT -->` and
  `<!-- END CARDOUT -->`, in `../AGENTS.md` (the global one), or in the file `CARDOUT_AGENTS_MD` names, such as a
  repository's `AGENTS.md`. The block only points here. Run again, it replaces that block in place and changes
  nothing else in the file; markers that do not pair stop it before it writes. To update a project install, run
  the command with the same `CARDOUT_AGENTS_MD`: `cd <dir> && export CARDOUT_AGENTS_MD=<repo>/AGENTS.md && <command>`.
- **MCP server.** Add the server to `~/.codex/config.toml`; leave `bearer_token_env_var` out when the server needs
  no token:

  ```toml
  [mcp_servers.cardout]
  url = "<origin>/mcp"
  bearer_token_env_var = "CARDOUT_TOKEN"
  ```

  Codex reads the token from `CARDOUT_TOKEN` when it connects, so the token never lands in the file
  ([MCP](https://learn.chatgpt.com/docs/extend/mcp?surface=cli)).

- **Single-agent mode.** Codex always works cards in the protocol's
  [Single-agent mode](references/protocol.md#single-agent-mode): one card at a time, in one session, as the
  coordinator and then the worker. It starts no helper agents.
- **Names.** The run name is `codex-<id>` and its workers `codex-<id>-<n>`. A card meant only for Codex has
  `for_agent` `codex`.
- **Model.** `card_pick`'s `model` is the full model ID Codex runs on: the one it was started with
  (`codex -m <model>`), else `model` in the profile in use or in `~/.codex/config.toml`
  ([config](https://learn.chatgpt.com/docs/config-file/config-reference)). When none of these says, ask the user;
  never guess one.
- **Steps.** Codex cannot start a worker on another model, nor change its own during a run: it works only the steps
  for `codex` agents, or any agent, on the model it runs on. Any other step waits. Tell the user which model it waits
  for; a new session started with `codex -m <model>` takes it.
- **Skills.** A skill of a card's `step` counts as installed only when Codex lists it in this session. Any other
  cannot be found, even when another agent on this machine has it; what follows is the protocol's
  [Working a card](references/protocol.md#working-a-card), Skills.
- **Shell.** Codex runs `git`, `gh` and the rules' `verify` commands through its shell tool. Its default
  `workspace-write` sandbox has no network, so `git push` and `gh` need the user's approval, or
  `network_access = true` under `[sandbox_workspace_write]` only when the user chose it. Headless runs use
  `codex exec`.
- **Asking the user.** Ask in the reply. A headless `codex exec` run has no one to ask: block the card with `cause`
  `question` instead of waiting.
