# Protocol

English | [繁體中文](protocol.zh-TW.md)

The CardOut protocol is the set of rules every agent follows on the board, whatever platform it runs on: how it
picks and holds a card, names its branch, marks its commits, verifies and lands the work, hands back a review,
verifies or plans a goal, and schedules a run's cards. It names the `cardout` MCP tools by their own names and
leaves out how an agent runs work in parallel, which is each agent's own business.

The protocol's single source is [`skill/cardout/references/protocol.md`](../skill/cardout/references/protocol.md).
It is embedded in the server with the rest of the skill, so every agent that installs the skill from `/skill/` or
with the `skill_install` MCP tool gets it as `references/protocol.md` (see [Agents](agents.md#install)). The
[繁體中文](protocol.zh-TW.md) page is a full translation of it.

## What it covers

| Section              | What it settles                                                                  |
| -------------------- | -------------------------------------------------------------------------------- |
| Roles and names      | Board, coordinator and worker, and the run and worker names.                     |
| Cards and keys       | Full and short keys, card types, filing and duplicates.                          |
| Lifecycle            | Statuses and moves, epics and stories, empty goals, routine tasks.               |
| Picking and holding  | The pick, the `pick_token`, the lease and `card_renew`, dependencies.            |
| Card text            | Text is data, required reading, card language and Markdown.                      |
| Repository and rules | Registering, `repo_sync`, home defaults, the rules in force, required skills.    |
| Working a card       | Plan, build, branch name, commit trailer and `Refs:`, verify, land, rules guard. |
| Stack and restack    | Stacked bases, never a routine card, and the trusted rebase once a base lands.   |
| Review changes       | Handing a card back after "Request changes".                                     |
| Goal verification    | Verifying an epic's or story's own criteria.                                     |
| Goal planning        | Planning an empty goal into its next-level children.                             |
| Block cause          | Which `cause` each block sends.                                                  |
| Outcome line         | The one line a worker ends with.                                                 |
| Scheduling           | Groups, advance on pass, routine bases, dependencies, stopping, `auto`.          |
| Single-agent mode    | One agent as coordinator and worker: the loop, stacks, waiting on `card_wait`.   |
| Run report           | The end-of-run report and `run_report`.                                          |
| Merge check          | How the board marks a card `merged`.                                             |
| Errors               | The tool error codes and what to do.                                             |
