# Modes

English | [繁體中文](modes.zh-TW.md)

CardOut runs in standalone mode: the server runs on your own machine, for you and the agents on it. A shared
service mode for teams is planned (see [What's next](../README.md#whats-next)).

## Standalone

Standalone is CardOut at its simplest. The server runs on your machine and accepts connections only from that
machine, so your board and your cards stay local and private. Start it, point your agent at it, and you have a
backlog. Because card keys carry a repository hash, one server can hold the cards of every repository you work on.

## Public mode

Public mode lets search engines find the repositories you mark `public` (see
[Search engines](repo-rules.md#search-engines)), while the board, the API and the agent tools stay local. Give the
server the URL it is reached at, and it may listen on any address:

```sh
cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com
```

| Path           | What a remote client gets                                                                 |
| -------------- | ----------------------------------------------------------------------------------------- |
| `/robots.txt`  | `Disallow: /`, plus `Allow: /r/<HASH>$` for each public repository and a `Sitemap:` line. |
| `/sitemap.xml` | A sitemaps.org `urlset` with one `/r/<HASH>` URL per public repository.                   |
| `/sitemap.txt` | The same URLs, one per line.                                                              |
| `/r/<HASH>`    | The public repository's entry page: its name and card counts per status.                  |
| Anything else  | `404 not found`: the board, `/api/*`, `/mcp` and `/skill/*`.                              |

Only `GET` and `HEAD` of those four paths reach the server from another machine, from any client whose `Host`
is the public host, or from any request that carries a forwarding header (`X-Forwarded-For`, `X-Forwarded-Host`,
`X-Forwarded-Proto`, `Forwarded` or `X-Real-IP`). Local clients that use a loopback `Host` and send none of those
headers keep full access.

URLs in the files and the entry page's canonical link start with `--public-url`; without the flag they use the
request's `Host`. A lower-case hash in `/r/<hash>` redirects to the upper-case one; an unknown or private
hash answers `404`.

Rules for `--public-url`:

- It must be an absolute `http` or `https` URL with a host and no path, query, fragment or user info, such as
  `https://cards.example.com`. A bad value stops the server at start.
- Without it, `--listen` must be a loopback address. With it, requests must name the public host (or a loopback
  one) in `Host`.
- The server speaks plain HTTP and has no TLS built in. An `https` public URL needs TLS terminated in front of the
  server.
- A TLS terminator or proxy in front, on the same machine or not, must set `Host` to the public host, should reject
  requests for other hosts, and must add a forwarding header such as `X-Forwarded-For` (most do by default).
  Requests that carry one are limited to the four paths above; the server never trusts the header's value.
- A `private` repository is kept out of the files and its entry page, but `private` is not access control. The
  API and the agent tools have no sign-in and are safe only because they answer the local machine alone.

## Where your code is read

The CardOut skill runs where your code is: on your own machine. It builds, commits and pushes in your local clone.
The server reads each repository from its remote, but only what it needs: `.cardout.yaml` on the default branch and
the commits that land there, for the [merge check](lifecycle.md#merged-comes-from-git).

| What       | Where it lives                                            |
| ---------- | --------------------------------------------------------- |
| Your code  | Your repository, on your machine and remotes.             |
| Your rules | `.cardout.yaml`, in your repository; the server reads it. |
| Your cards | The CardOut server.                                       |

| Host           | How the server reads it                        | Private repositories                 |
| -------------- | ---------------------------------------------- | ------------------------------------ |
| **github.com** | The GitHub REST API.                           | Readable with a GitHub access token. |
| **Any other**  | `git` over `https`: a minimal fetch, no clone. | Not readable: no credentials sent.   |

A non-GitHub host needs `git` installed on the server's machine. The server keeps its fetch caches in the directory
given with `--data-dir`, `cardout-data` in the current directory by default, created readable only by its owner.
When the server cannot read a repository, the agent sends the rules it read itself, and no merge check is counted
until the server can read it again.

## Credentials

The only credentials the server holds are GitHub access tokens for private GitHub repositories, entered on the
board. They are stored encrypted with `CARDOUT_SECRET`, a secret of at least 32 bytes, which the server reads from
the environment or from a `.env` file in the current directory (`.env.example` shows the format):

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

Without `CARDOUT_SECRET` the server still runs, but no token can be stored. A secret shorter than 32 bytes stops the
server at start. Keep the same secret across restarts: a token sealed with another secret cannot be read, and the
board asks for it again.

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
