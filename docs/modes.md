# Modes

English | [繁體中文](modes.zh-TW.md)

CardOut runs in standalone mode: the server runs on your own machine, for you and the agents on it. A shared
service mode for teams is planned (see [What's next](../README.md#whats-next)).

## Standalone

Standalone is CardOut at its simplest. The server runs on your machine and accepts connections only from that
machine, so your board and your cards stay local and private. Start it, point your agent at it, and you have a
backlog. Because card keys carry a repository hash, one server can hold the cards of every repository you work on.

## Git stays on your machine

The CardOut skill runs where your code is: on your own machine. The skill reads git and commits to it there, and
talks to the server only about cards.

| What       | Where it lives                                |
| ---------- | --------------------------------------------- |
| Your code  | Your repository, on your machine and remotes. |
| Your rules | `.cardout.yaml`, in your repository.          |
| Your cards | The CardOut server.                           |

The server never needs access to a repository, so CardOut works with public and private repositories alike, and
holds no credentials for any of them.

## Storage

The server keeps cards in a database, and you choose which one:

| Storage        | What it is                                     | Best for                                   |
| -------------- | ---------------------------------------------- | ------------------------------------------ |
| **SQLite**     | A single file next to the server. The default. | Most setups.                               |
| **PostgreSQL** | A database server you run or already have.     | Setups with their own backups and tooling. |

The choice of storage changes nothing about how CardOut behaves. Cards, statuses, order and activity logs are the
same in either one, and cards export to CSV from both. Storage is chosen when the server starts.

Today the server uses SQLite: `cardout serve` keeps cards in `cardout.db` in the current directory, or in the
file you give with `--db`, and creates the file on first start.
