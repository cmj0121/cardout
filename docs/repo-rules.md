# Repository rules

English | [繁體中文](repo-rules.zh-TW.md)

Every repository that works with CardOut has its own rules: how its cards are identified, how its work is
verified and when an agent must stop and hand a card to a human. These rules live in a file in the repository
itself, `.cardout.yaml`.

## Rules live with the code

`.cardout.yaml` is the authority for a repository's rules. Keeping it in the repository brings what the code
already has:

| Benefit       | What it means                                                                   |
| ------------- | ------------------------------------------------------------------------------- |
| **Versioned** | Every rule change is a commit, with its author and its reason.                  |
| **Reviewed**  | A rule change can go through the same review as any other change.               |
| **Shared**    | Everyone who clones the repository, human or agent, works under the same rules. |
| **Portable**  | Move the repository, and its rules and card identity move with it.              |

## Which rules are in force

The rules in force are the ones in `.cardout.yaml` on the latest default branch. Each time the CardOut skill runs,
it reads that file from the latest default branch, and the CardOut server refreshes its copy of the rules from what
the skill read.

| Part               | What it does                                                                    |
| ------------------ | ------------------------------------------------------------------------------- |
| **CardOut skill**  | Reads `.cardout.yaml` from the latest default branch. Only the skill reads git. |
| **CardOut server** | Keeps a copy of the rules and refreshes it from what the skill read.            |

The CardOut server never touches the repository. A rule on a branch that has not reached the default branch is not in
force yet.

## What the rules cover

| Rule                     | What it decides                                                                         |
| ------------------------ | --------------------------------------------------------------------------------------- |
| **Repository hash**      | The 8 hexadecimal characters in every card key, such as `3F9A1B2C` in `CO-3F9A1B2C-42`. |
| **Default branch**       | The branch where a card's commit must land for the card to be `merged`.                 |
| **Commit trailer**       | How a commit names the card it delivers.                                                |
| **Verification**         | The checks that must pass in `verifying`, on top of the card's acceptance criteria.     |
| **Retry limit**          | How many times verification may fail before the card is `blocked`.                      |
| **Missing criteria**     | Whether a card without acceptance criteria is `blocked` by the first agent to pick it.  |
| **Handle time**          | How long the holder may hold a card without acting on it before the pick is cleared.    |
| **Merge check interval** | The shortest time between merge checks for a card that passed, for example 15 minutes.  |
| **Merge check limit**    | How many merge checks a passed card gets before it is `blocked`, such as 5.             |

The repository hash is created once and never changed. A card that lacks required acceptance criteria is blocked
before any work starts. When the handle time runs out, the card keeps its status and any agent can pick it again.
When a human moves a card out of `blocked`, its merge check count starts again.

See [Cards](cards.md) for card keys and [Lifecycle](lifecycle.md) for how these rules shape a card's path.

## Setting up a repository

The first time a repository is set up for CardOut, the skill creates `.cardout.yaml` with a fresh repository hash
and sensible defaults, and commits it. The repository hash and the rules are in force once that setup commit is
on the default branch. From then on, every card for the repository carries that hash, in every clone and on every
machine.

A fork that wants its own cards gets a new repository hash, so its cards never collide with the original's.

## Changing rules from the board

Rules can also be changed from the web board. Because the file on the default branch is the authority, a change
made on the board does not take effect on its own. It goes through the repository first:

```text
┌───────────┐  edit  ┌──────────────┐  read by  ┌───────────────┐  commits  ┌───────────────┐  lands  ┌────────────────┐
│ Web board │ ─────> │ Pending rule │ ────────> │ CardOut skill │ ────────> │ .cardout.yaml │ ──────> │ Default branch │
└───────────┘        └──────────────┘           └───────────────┘           └───────────────┘         └────────────────┘
```

1. **Edit.** A human changes a rule on the board. The board shows it as pending.
2. **Commit.** The next time the skill runs in the repository, it writes the pending change into `.cardout.yaml`
   and commits it. The rule stays pending.
3. **Land.** The commit that carries the change reaches the default branch.
4. **Apply.** The next time the skill runs, it reads the file from the latest default branch, the CardOut server
   refreshes its copy of the rules, and the board shows the rule as applied.

The board and the repository can never disagree for long: the board proposes, the default branch decides.
