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
| `/healthz`     | The liveness probe (see [Probes](#probes)).                                               |
| `/readyz`      | The readiness probe (see [Probes](#probes)).                                              |
| Anything else  | `404 not found`: the board, `/api/*`, `/mcp` and `/skill/*`.                              |

Only `GET` and `HEAD` of those paths reach the server from another machine, from any client whose `Host`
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
  Requests that carry one are limited to the paths above; the server never trusts the header's value.
- A `private` repository is kept out of the files and its entry page, but `private` is not access control. The
  API and the agent tools are safe only because they answer the local machine alone; the board's
  [GitHub sign-in](#github-sign-in) is local-only too, and it does not change that.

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

The server holds GitHub access tokens: the ones entered on the board for private GitHub repositories and, with
[GitHub sign-in](#github-sign-in) on, the token of each account that signed in. They are stored encrypted with
`CARDOUT_SECRET`, a secret of at least 32 bytes, which the server reads from the environment or from a `.env` file
in the current directory (`.env.example` shows the format):

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

Without `CARDOUT_SECRET` the server still runs, but no token can be stored and GitHub sign-in cannot be turned on.
A secret shorter than 32 bytes stops the server at start. Keep the same secret across restarts: a token sealed with
another secret cannot be read, and the board asks for it again.

## GitHub sign-in

GitHub sign-in gives the board a real identity: you sign in with your GitHub account, the board shows your avatar
and login in the account menu, changes you make on the board are recorded as your GitHub login instead of `local`,
and **From GitHub** imports repositories your account can reach. Without it the board works as before, with no
sign-in, and records every change as the human `local`.

To turn it on, register a GitHub OAuth App once. In GitHub, open **Settings → Developer settings → OAuth Apps →
New OAuth App** ([github.com/settings/developers](https://github.com/settings/developers)) and fill in:

| Field                          | Value                                                                    |
| ------------------------------ | ------------------------------------------------------------------------ |
| **Homepage URL**               | The board's address, such as `http://127.0.0.1:8080`.                    |
| **Authorization callback URL** | `http://127.0.0.1:8080/auth/github/callback`, with your `--listen` port. |

Create a client secret on the app's page, then put both values in `.env` next to `CARDOUT_SECRET`:

```sh
CARDOUT_SECRET=<64 hex characters>
CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
```

| Variable                       | Value                                                                       |
| ------------------------------ | --------------------------------------------------------------------------- |
| `CARDOUT_GITHUB_CLIENT_ID`     | The app's client ID. Set with the secret; one alone stops the server.       |
| `CARDOUT_GITHUB_CLIENT_SECRET` | The app's client secret, removed from the server's environment once read.   |
| `CARDOUT_GITHUB_CALLBACK_URL`  | Optional: the callback URL registered on the app. The default is below.     |
| `CARDOUT_SECRET`               | Required: it seals the account tokens. Sign-in without it stops the server. |

The callback URL must match the one registered on the OAuth App exactly. Its default is
`http://127.0.0.1:<port>/auth/github/callback`, with the port of `--listen` (`http://[::1]:<port>/…` when the
server listens on `[::1]`). The server logs the URL it uses at start. Set `CARDOUT_GITHUB_CALLBACK_URL` only to
register another loopback name, such as `http://localhost:8080/auth/github/callback`. Either way the URL must:

- be `http://`: the server serves no TLS, so an `https` callback stops it at start;
- name a loopback host (`127.0.0.1`, `localhost` or `[::1]`) and the `--listen` port, because sign-in is
  local-only, even in [public mode](#public-mode);
- have the path `/auth/github/callback`, with no query or fragment.

`--listen` needs a fixed port with sign-in on: port `0` stops the server at start. Sign-in always finishes on the
callback's host, so a board opened at `http://localhost:8080` is sent to the sign-in page of
`http://127.0.0.1:8080` when you sign in; click **Sign in with GitHub** again there, and the board stays on that
host.

When you click **Sign in with GitHub**, GitHub asks you to authorize the app for the `repo` and `read:user`
scopes. `read:user` gives the board your login, name and avatar; `repo` lets the server read the private
repositories you import. A sign-in lasts 7 days, and survives a restart of the server. A sign-in still in progress
does not: the server keeps it in memory for 10 minutes, so after a restart, or after 10 minutes, the board says the
sign-in link expired; start it again.

With sign-in on, the board loads your avatar from `https://avatars.githubusercontent.com`, the one outside address
its content policy allows.

### Sign-in is identity, not access control

Sign-in names who works on the board. It does not decide who may:

- Reads stay open. Every `GET` under `/api/v1`, including the event stream, answers without a sign-in; only the
  repository list of **From GitHub** needs one.
- A write needs a sign-in only when it carries an `Origin` header, as every browser request does. A script or
  `curl` that sends no `Origin` writes without one, as the human `local`, whatever cookie it sends; that is the
  scripting path.
- The agent tools over `/mcp` and the skill install under `/skill/` have no sign-in.
- The session cookie, `cardout_session`, is sent to every server on the same host: browsers do not keep cookies
  apart by port, so another local server on `127.0.0.1` sees it. A page served from another port can also set one,
  signing your browser in to the board as an account of its choosing.

What keeps the board private is still that it answers only the local machine. Access control for a shared server
is planned with service mode (see [What's next](../README.md#whats-next)).

### Repositories from GitHub

**From GitHub**, on the form that registers a repository (in **Repo setup**, and on an empty board), lists the
repositories your account can reach, most recently pushed first, and imports the ones you select. An imported
repository reads GitHub with the signed-in account's token, public and private alike, so its reads count against
your rate limit. It links the account rather than copying the token: when you sign in again and GitHub issues a new
token, the repository uses it.

If GitHub is rate-limited or down, the picker says so and you can try again; one repository that fails to import
does not stop the others.

### Forgetting and revoking the token

The account menu has two ways out:

- **Sign out** ends the board's session. The server keeps your token, so imported repositories keep reading.
- **Sign out and forget my GitHub token** also deletes the token from the server and unlinks it from every
  repository imported from GitHub. Private ones stop reading until you add a token to them in **Repo setup**;
  importing them again finds them already on the board and does not link them.

Forgetting the token on the server does not revoke it at GitHub. To revoke it, open **Settings → Applications →
Authorized OAuth Apps** ([github.com/settings/applications](https://github.com/settings/applications)) and revoke
the app. Repositories linked to the account then stop reading, public and private alike, until you sign in again,
and the repository list of **From GitHub** sends you back to sign-in; signing in again authorizes the app afresh and
the linked repositories pick up the new token.

## Storage

The server keeps cards in a database, and you choose which one:

| Storage        | What it is                                     | Best for                                   |
| -------------- | ---------------------------------------------- | ------------------------------------------ |
| **SQLite**     | A single file next to the server. The default. | Most setups.                               |
| **PostgreSQL** | A database server you run or already have.     | Setups with their own backups and tooling. |

The choice of storage changes nothing about how CardOut behaves. Cards, statuses, order and activity logs are the
same in either one, and cards export to CSV from both. Storage is chosen when the server starts.

Two variables choose it, read from the environment or from `.env` (`.env.example` shows the format):

| Variable            | Value                                                                                        |
| ------------------- | -------------------------------------------------------------------------------------------- |
| `CARDOUT_DB_DRIVER` | `sqlite`, the default, or `postgres`. Any other value stops the server at start.             |
| `CARDOUT_DB_DSN`    | For `sqlite`, the database file, `cardout.db` by default. For `postgres`, required: its DSN. |

With SQLite, `cardout serve` keeps cards in `cardout.db` in the current directory, or in the file
`CARDOUT_DB_DSN` names, and creates the file on first start.

To use PostgreSQL, create an empty database and a user that may create tables in it, then point the server at it:

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable
```

- The server creates and upgrades its tables at start. On PostgreSQL the upgrade holds a lock, so servers started
  together against one database do not race.
- Like `CARDOUT_SECRET`, the DSN is removed from the server's environment once read, and the log shows it with the
  password masked. Removing it does not hide a password you exported in the shell that started the server: the
  operating system still shows the process's starting environment (on Linux, `/proc/<pid>/environ`) to the same
  user and to root. Put the password in `.env`, or leave it out of the DSN and keep it in a
  [`PGPASSFILE`](https://www.postgresql.org/docs/current/libpq-pgpass.html), rather than in the shell environment.
- Connecting gives up after 10 seconds, so an unreachable database stops the server at start instead of hanging.
  A nonzero `connect_timeout` in the DSN, in seconds, overrides it; `connect_timeout=0` is treated as unset.
- The server keeps up to 10 connections open, 5 of them idle, and closes one idle for 5 minutes.
- Writes to one repository take a lock on it, so they happen one at a time, as they do in the SQLite file. Writes to
  different repositories run in parallel. A write that waits more than 30 seconds for a lock gives up and answers
  `503` with the error code `busy`; retry it.

Switching storage starts from an empty database: CardOut does not copy cards from SQLite to PostgreSQL, and it does
not back the database up before it upgrades the tables. Back up with your database's own tools.

Run one version of CardOut per database. A server whose built-in table version differs from the database's
reports not ready (see [Probes](#probes)), so a rolling upgrade across table versions is not supported: stop the
old servers, then start the new ones.

To roll back to a release from before [GitHub sign-in](#github-sign-in), whose table version is 3, move the database
back first, because the older binary reports not ready on version 4. Stop the server, run the
[goose](https://github.com/pressly/goose) CLI against the migrations of your storage, then start the old binary:

```sh
goose -dir internal/store/migrations/sqlite sqlite3 cardout.db down-to 3
goose -dir internal/store/migrations/postgres postgres "$CARDOUT_DB_DSN" down-to 3
```

Going down drops the GitHub accounts, the sessions and the link from imported repositories to the account, so
repositories imported from GitHub lose their token. Add a token again in **Repo setup** for each private one.

## Probes

Two endpoints tell a load balancer or orchestrator how the server is. Both answer `GET` and `HEAD`, and both are
reachable from other machines in [public mode](#public-mode).

| Probe      | Answers                                                                                       |
| ---------- | --------------------------------------------------------------------------------------------- |
| `/healthz` | `200 {"status":"ok"}` while the process serves. It never touches the database.                |
| `/readyz`  | `200 {"status":"ready","checks":{"db":"ok"}}` when the database answers within 2 seconds.     |
|            | `503 {"status":"not_ready","checks":{"db":"fail"}}` when it does not, or its version differs. |
|            | `503 {"status":"draining"}` once the server has begun [stopping](#stopping).                  |

Why `/readyz` failed is logged as a warning on the server and never sent in the response. The server checks the
database at most about once a second: probes arriving together share one check, and a result, ready or not, is
reused for about a second, so a flood of probes cannot exhaust its database connections.

## Stopping

The first `SIGINT` or `SIGTERM` starts a 5-second drain, so a load balancer polling `/readyz` can take the server
out of rotation before it goes away:

- `/readyz` answers `503 {"status":"draining"}` at once; `/healthz` stays `200`.
- Other requests are still served, but new event streams and `GET /mcp` streams are refused with `503`.
- The merge check stops. A repository imported during the drain misses its first background read.

After 5 seconds, or at once on a second signal, open event and `GET /mcp` streams are cancelled, running requests,
MCP tool calls included, get up to 5 seconds to finish while the HTTP server shuts down, and the database closes.
Allow 15 seconds before a hard kill:
`compose.yaml` sets `stop_grace_period: 15s`, and with plain `docker run` pass `--stop-timeout 15` or use
`docker stop -t 15`, since Docker's default 10 seconds equals drain plus shutdown. The drain helps only behind a
load balancer that polls `/readyz`; the image's 30-second `HEALTHCHECK` will not notice it. In a terminal, Ctrl-C
waits out the drain; press it twice to skip it.

## Metrics

`/metrics` serves [Prometheus](https://prometheus.io) metrics in the text format to `GET` and `HEAD`. It is always
on and answers loopback clients only; other machines get `404`, in public mode too. A scraper on the same machine
must send a `Host` of `127.0.0.1`, `localhost` or `[::1]` at the server's port, as a `127.0.0.1:8080` target does.

| Metric                                  | What it measures                                                        |
| --------------------------------------- | ----------------------------------------------------------------------- |
| `go_*`, `process_*`                     | The Go runtime and the process.                                         |
| `cardout_build_info`                    | Always `1`; labels `version` and `commit` name the build.               |
| `cardout_http_requests_total`           | Requests served, by `method`, `route` (route template) and `code`.      |
| `cardout_http_request_duration_seconds` | Latency by `method` and `route`; excludes event streams and `GET /mcp`. |
| `cardout_sse_streams`                   | Open event streams.                                                     |
| `cardout_merge_checks_total`            | Repo reads and merge checks by `result`: `ok`, `unreadable`, `error`.   |
| `cardout_draining`                      | `1` once the server has begun [stopping](#stopping), else `0`.          |

Requests refused by the loopback or `Host` checks are not counted, and neither is `/metrics` itself.

## Running as a service

[`deploy/`](../deploy/README.md) has a systemd unit for Linux and a launchd LaunchAgent for macOS that run
`cardout serve` on `127.0.0.1:8080`, restart it when it fails and allow the 15-second stop. Its README has the
install, upgrade and uninstall steps.

## Docker

The image runs CardOut in [public mode](#public-mode) only. The board, `/api` and `/mcp` answer loopback clients
alone, and requests from outside the container never arrive on loopback, so the container cannot register
repositories or add cards: it starts empty and stays that way. Real use waits for service mode (see
[What's next](../README.md#whats-next)). To use the board on your own machine, run the binary on `127.0.0.1`.

Build and run it:

```sh
docker build -t cardout:dev .
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data cardout:dev \
  serve --listen 0.0.0.0:8080 --public-url http://localhost:8080
```

The image's default command is `serve --listen 0.0.0.0:8080`, which needs `--public-url` to start. The image keeps
SQLite in `/data/cardout.db` (`/data` is a volume), runs as the user `cardout` (uid 10001) and ships `git` for
non-GitHub hosts. A bind mount in place of the volume must be writable by that user: run
`chown 10001:10001 <dir>` on the host first, or start the container with `--user` set to the directory's owner.

- **Port and `Host`.** The server accepts a `Host` of `127.0.0.1`, `localhost` or `[::1]` at the container's port,
  or the host of `--public-url`. Map host port 8080 to container port 8080, or set `--public-url` to the external
  origin requests arrive on; any other `Host` is refused. The image's `HEALTHCHECK` probes
  `http://127.0.0.1:8080/readyz`, so it assumes the server listens on 8080, and a container is healthy only while
  its database answers.
- **`--demo` is a smoke test only.** It seeds demo repositories and cards into an empty database, but none of them
  is public, so the sitemaps are empty and every `/r/<hash>` answers `404`. Their remotes are on `example.invalid`,
  so the merge loop logs a fetch error for each of them; that is expected.
- **`/metrics` stays inside.** Requests from the host reach the container through Docker's NAT, not loopback, so
  they get `404`. Read the metrics from inside the container with `docker exec`, for example
  `docker compose exec cardout wget -qO- http://127.0.0.1:8080/metrics`.
- **No GitHub sign-in, no secret needed.** [Sign-in](#github-sign-in) is loopback-only and cannot be reached from
  outside the container, so compose does not pass the `CARDOUT_GITHUB_*` variables. Public mode stores no token,
  so `CARDOUT_SECRET` is optional.

### Compose

`compose.yaml` runs the same image with SQLite in the `cardout-data` volume by default:

```sh
docker compose up -d
```

It passes `--public-url ${CARDOUT_PUBLIC_URL:-http://localhost:8080}` and `--demo=${CARDOUT_DEMO:-false}`, read from
the environment or from `.env` (`.env.example` lists them). Set `CARDOUT_DEMO=true` for the smoke test above.
The container gets only `CARDOUT_SECRET`, `CARDOUT_DB_DRIVER` and `CARDOUT_DB_DSN` from that environment, not the
whole `.env`. It runs with a read-only root filesystem (`/tmp` is a tmpfs, `/data` the volume), every Linux
capability dropped and `no-new-privileges`.

To use PostgreSQL, the `pg` profile adds a `postgres:17.12-alpine3.24` service. Set these in `.env`, then start it:

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout:<password>@postgres:5432/cardout?sslmode=disable
POSTGRES_PASSWORD=<password>
```

```sh
docker compose --profile pg up -d
```

`POSTGRES_PASSWORD` defaults to the placeholder `change-me`; set your own before you use the profile, and use the
same one in the DSN.

## CI and releases

`.github/workflows/ci.yml` runs on every push to `main` and on every pull request:

| Job           | What it checks                                                                         |
| ------------- | -------------------------------------------------------------------------------------- |
| `test`        | `make test`: pre-commit, `gofmt`, `go vet`, `go test` and the web UI tests.            |
| `test-pg`     | `make test-pg` against a `postgres:17.12-alpine3.24` service.                          |
| `docker`      | `docker build` of the `Dockerfile`, then a run that must answer `/robots.txt`.         |
| `govulncheck` | [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck), a pinned version. |

Pushing a tag that starts with `v` runs `.github/workflows/release.yml`, which runs
[GoReleaser](https://goreleaser.com) with `.goreleaser.yaml` once the `test` job (`make test`) passes. It publishes a
GitHub release with:

- six binaries, for Linux, macOS and Windows on `amd64` and `arm64`, in `tar.gz` archives (`zip` on Windows)
  that include the READMEs;
- `checksums.txt` and a changelog from the git history;
- a multi-arch image (`linux/amd64`, `linux/arm64`), `ghcr.io/cmj0121/cardout:<version>`, also tagged `latest`
  unless the tag is a prerelease.

Base images are pinned by tag and digest, and actions by commit SHA; Dependabot (`.github/dependabot.yml`) opens a
weekly pull request to bump them and the Go modules. It does not bump the `postgres` service image in
`ci.yml`; keep that one in sync with `compose.yaml` by hand.

A new GHCR package starts private. After the first release, make it public once under the package's settings on
GitHub. To check the release locally without publishing, run:

```sh
goreleaser release --snapshot --clean
```
