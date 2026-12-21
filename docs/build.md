# Build from source

English | [繁體中文](build.zh-TW.md)

The `cardout` CLI is early: today it prints its version, serves a card API backed by SQLite or PostgreSQL, serves the
agent tools over MCP with the skill to install, serves the web board on the same cards, exports and imports the
board, and rolls the database back for an older release. To run it in a container instead, see
[Docker](modes.md#docker).

## Build and run

```sh
make build              # builds bin/cardout
bin/cardout --version   # cardout <version> (<commit>); version from git describe, 0.1.0 on tag v0.1.0
bin/cardout -v serve    # -v / --verbose enables debug logging
CARDOUT_LOG_FORMAT=json bin/cardout serve   # one JSON object per log line; see Logs in modes.md
bin/cardout serve       # serves http://127.0.0.1:8080 (loopback only), cards in ./cardout.db
bin/cardout serve --demo   # seeds demo repositories and cards when the database is empty
bin/cardout serve --listen 127.0.0.1:9000   # any loopback address; others need --public-url
bin/cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com   # public mode, see below
bin/cardout serve --mode service --public-url https://cards.example.com   # service mode, needs sign-in or CARDOUT_TOKEN
bin/cardout serve --data-dir /var/lib/cardout   # git caches for non-GitHub repositories (default ./cardout-data)
bin/cardout serve --standby-listen 127.0.0.1:8081   # answers /healthz while it waits for the leader lock
bin/cardout export --file board.json   # one JSON file; no tokens or secrets; --file - writes stdout
bin/cardout import --file board.json   # refuses when a repository hash or URL is already there
bin/cardout import --file board.json --on-conflict=replace   # replace those repositories; their tokens are dropped
bin/cardout migrate down-to 6   # roll the tables back to version 6 for an older release; stop serve first
bin/cardout migrate version     # print the schema version the database is at, without migrating it
```

Open `http://127.0.0.1:8080` to use the [web board](board.md). Cards live in `./cardout.db` unless you choose
other [storage](modes.md#storage), which also covers `migrate down-to`.

`GET /api/version` returns the build as JSON, e.g. `{"commit":"<commit>","name":"cardout","version":"0.1.0"}`.
`/healthz` and `/readyz` answer a load balancer or orchestrator; see [Probes](modes.md#probes).

## Make targets

The root `Makefile` runs `all`, `clean`, `test` and `cover` in every layer of `SUBDIR`, each with a `Makefile` of
its own, and passes the other targets to the layer that owns them:

| Layer      | Holds                                  | Its own targets                                       |
| ---------- | -------------------------------------- | ----------------------------------------------------- |
| `cmd`      | The `cardout` binary                   | `build`, `run`                                        |
| `internal` | The server's Go packages               |                                                       |
| `web`      | The board and its JavaScript tests     |                                                       |
| `skill`    | The agent skill                        |                                                       |
| `tests`    | The e2e and load tests, the Go tooling | `test-pg`, `e2e`, `stress`                            |
| `deploy`   | Docker, compose and the service files  | `up`, `down`, `export`, `import`, `backup`, `restore` |

`make run` runs `cardout serve` without building, `make test` runs pre-commit, then in each layer `gofmt`, `go vet`
and `make cover` (the Go tests and the web UI tests, Node 22.8 or later), and in `deploy` the tests of
`deploy/compose.sh`, `deploy/backup.sh` and `deploy/upgrade.sh`; `make -C web test` runs one layer alone.
`make test-pg` runs the Go tests against the PostgreSQL database in `CARDOUT_TEST_PG_DSN` as well, and `make clean`
removes `bin/` and each layer's `coverage.out`.
`make stress` builds `cardout` into a temporary directory, starts it on SQLite and load-tests it from outside with
`tests/stress`, writing `bin/stress/report.json` and `bin/stress/summary.md`; it exits non-zero when a scenario
misses its threshold. Its scenarios are `card_wait` (the waiter cap), `sse_fanout` (the repo and member event-stream
caps, and how fast and completely card changes reach the streams), `concurrent_writes` (agents racing over MCP for
the same cards, which must each end in one consistent state), `webhook` (signed `push` and `pull_request`
deliveries, redeliveries and bad signatures, through a GitHub App on a fake GitHub that `cardout-stress` serves and
links an installation for in the database), `card_wait_caps` (the per-token and per-workspace waiter caps, on a
second `cardout` in service mode whose GitHub sign-in goes to the same fake GitHub through `CARDOUT_GITHUB_URL`, so
agent tokens are minted the way a person mints them) and `sse_caps` (the per-workspace and server-wide event-stream
caps, on the same service-mode `cardout` with several signed-in members); `STRESS_ARGS=--scenario=webhook` runs only
one.
`make stress DB=postgres` uses a fresh database, dropped afterwards, on the server in `CARDOUT_STRESS_PG_DSN` (or
`CARDOUT_TEST_PG_DSN`), and `STRESS_ARGS=--set=card_wait.latency_p95_ms=8000` overrides a threshold. `make test` does
not run it; see [Stress test](#stress-test).
`make e2e` runs the end-to-end tests in `tests/e2e/` (build tag `e2e`) against a real `cardout serve` and a headless
Chrome or Chromium (`CARDOUT_E2E_CHROME` names its executable when it is not in a usual place): once on SQLite and,
when `CARDOUT_TEST_PG_DSN` is set, once more on a fresh PostgreSQL database; without it the PostgreSQL run is skipped
with a note. `E2E_ARGS='-run Board -v'` is passed to `go test`. A failure prints the path of the `cardout serve` log.
The agent-flow test also runs a fake GitHub: it walks a task over `/mcp` from its pick to `card_pass`, pushes a
commit with its trailer, sends the push webhook and waits for the card to be `merged`. `make test` does not run it.
`E2E_DB=sqlite` or `E2E_DB=postgres` runs only that database. A browser test that fails saves a screenshot of each
of its tabs next to the log. `ci.yml` runs it on every push and pull request as job `e2e`, once per database, on the
runner's Chrome and, for PostgreSQL, the same pinned image as `test-pg`; a failed run uploads the `cardout serve`
logs and screenshots as the artifact `e2e-<db>`.
A plain `make` installs the pre-commit hook and sets the git commit template, `make upgrade` runs
`pre-commit autoupdate`, and `make help` lists the targets.
A plain `go build` skips the version injection and reports `dev (unknown)`.

`make up` builds and starts CardOut in Docker, or switches to that new build when one is already running, and
prints the board URL once `/readyz` passes. `make down` stops and removes the containers and keeps the data
volumes. `make rollback` goes back to the version before the last `make up`, and `make backup` and `make restore` copy
the whole database. `make export FILE=board.json` and `make import FILE=board.json` copy the board.
`ON_CONFLICT=replace` replaces a repository that is already on the server. See [Docker](modes.md#docker).
With `CARDOUT_COMPOSE_FILE` set, CardOut runs inside another compose project, and `make up RELEASE=X.Y.Z` pulls
that release instead of building the checkout; see [A shared compose project](modes.md#a-shared-compose-project).

`cardout serve` takes a leader lock before it opens the database, so two processes never write one file. SQLite
locks `<dsn>.leader.lock` with `flock`. PostgreSQL holds `pg_advisory_lock` on its own connection. The main
`--listen` port stays closed until the lock is held. `--standby-listen` answers `/healthz` while the process
waits. If the PostgreSQL lock connection is lost, `serve` logs `leader lock lost: stopping without a drain` and exits
non-zero at once, so its supervisor restarts it to wait for the lock again. `cardout import` and
`cardout migrate down-to` refuse when the server holds the lock. `cardout export` does not take it, so it can run
while the server is up.

Until it notices, an old PostgreSQL leader whose lock session has ended could still write while a new process holds
the lock. Writes are fenced against that: `serve` and `import` take a new leader epoch in the one-row
`leader_fence` table when they open the database, and every write reads that row under a share lock before it
changes anything. A write that finds a newer epoch is rolled back and answers `503` (`busy`) with
`this process is no longer the leader`, so no write of the old process commits after the new one took over. The new
leader's epoch bump waits for the old leader's writes already in flight, which commit before it. SQLite keeps the
table but never reads it: its file lock cannot be lost.

`cardout export` never migrates the database. It refuses a schema older or newer than the binary's, naming both
versions, a database with no CardOut schema, and a SQLite file that does not exist, and leaves each as it was. Export
with the binary that matches the schema, or start this binary's server once to migrate first. `cardout import` and
`cardout serve` still migrate.

## Stress test

`make stress` (above) runs six scenarios, five rounds each. A scenario passes when every metric stays at or under its
maximum; each maximum is about three times what a laptop measures, and `--set` overrides one. The SQLite baseline is
one local run (Apple Silicon laptop, 24.5 s in all; 38.5 s once `card_wait_caps` was added and 39.4 s once
`sse_caps` was, whose baselines come from those runs). The PostgreSQL baseline is one `stress.yml` run with `db`
`postgres` on GitHub Actions (`ubuntu-latest`, the `postgres:19.0-alpine3.24` service container on the same runner;
78.8 s in all, including the build; `sse_caps`'s comes from a later run, 92.5 s, including the build);
`bin/stress/summary.md` shows the numbers of each run.

Both databases share the same maximums. PostgreSQL is slower where a write goes over the network and takes the
advisory lock (`sse_fanout` about 12 times, `concurrent_writes` about 5 times, `webhook` about 7 times the SQLite
latency), but its highest metric, `sse_fanout` `latency_p95_ms`, still uses under 30% of its maximum, so no separate
threshold is needed. Part of the gap is the machine: the two baselines come from different hosts.

| Scenario            | Metric                        |  Max | SQLite | PostgreSQL |
| ------------------- | ----------------------------- | ---: | -----: | ---------: |
| `card_wait`         | `latency_p95_ms`              | 1500 |  478.4 |          - |
| `card_wait`         | `latency_p99_ms`              | 1500 |  479.3 |          - |
| `card_wait`         | `busy_p95_ms`                 |  500 |    1.9 |       15.1 |
| `card_wait`         | `overflow_accepted`           |    0 |      0 |          0 |
| `card_wait`         | `error_rate`                  |    0 |      0 |          0 |
| `sse_fanout`        | `latency_p95_ms`              | 1000 |   23.4 |      276.9 |
| `sse_fanout`        | `latency_p99_ms`              | 2000 |   34.1 |      337.1 |
| `sse_fanout`        | `refused_p95_ms`              |  500 |    1.1 |        2.8 |
| `sse_fanout`        | `missed_events`               |    0 |      0 |          0 |
| `sse_fanout`        | `leaked_events`               |    0 |      0 |          0 |
| `sse_fanout`        | `over_cap_accepted`           |    0 |      0 |          0 |
| `sse_fanout`        | `error_rate`                  |    0 |      0 |          0 |
| `concurrent_writes` | `latency_p95_ms`              | 2000 |   19.7 |      106.2 |
| `concurrent_writes` | `latency_p99_ms`              | 5000 |   40.4 |      168.3 |
| `concurrent_writes` | `inconsistent_cards`          |    0 |      0 |          0 |
| `concurrent_writes` | `error_rate`                  |    0 |      0 |          0 |
| `webhook`           | `latency_p95_ms`              | 1000 |    5.0 |       34.4 |
| `webhook`           | `latency_p99_ms`              | 2000 |    5.8 |       43.0 |
| `webhook`           | `github_calls_per_delivery`   |    4 |    1.5 |        1.5 |
| `webhook`           | `duplicates_processed`        |    0 |      0 |          0 |
| `webhook`           | `bad_signature_accepted`      |    0 |      0 |          0 |
| `webhook`           | `error_rate`                  |    0 |      0 |          0 |
| `card_wait_caps`    | `latency_p95_ms`              | 1500 |  476.3 |          - |
| `card_wait_caps`    | `latency_p99_ms`              | 1500 |  477.5 |          - |
| `card_wait_caps`    | `token_busy_p95_ms`           |  500 |    1.9 |        1.9 |
| `card_wait_caps`    | `token_overflow_accepted`     |    0 |      0 |          0 |
| `card_wait_caps`    | `workspace_busy_p95_ms`       |  500 |    1.4 |        1.9 |
| `card_wait_caps`    | `workspace_overflow_accepted` |    0 |      0 |          0 |
| `card_wait_caps`    | `other_token_refused`         |    0 |      0 |          0 |
| `card_wait_caps`    | `other_workspace_refused`     |    0 |      0 |          0 |
| `card_wait_caps`    | `error_rate`                  |    0 |      0 |          0 |
| `sse_caps`          | `latency_p95_ms`              | 1000 |    5.9 |       34.8 |
| `sse_caps`          | `latency_p99_ms`              | 2000 |    6.6 |       39.1 |
| `sse_caps`          | `workspace_refused_p95_ms`    |  500 |    0.8 |        8.2 |
| `sse_caps`          | `workspace_overflow_accepted` |    0 |      0 |          0 |
| `sse_caps`          | `other_workspace_refused`     |    0 |      - |          0 |
| `sse_caps`          | `server_refused_p95_ms`       |  500 |      - |        4.1 |
| `sse_caps`          | `server_overflow_accepted`    |    0 |      - |          0 |
| `sse_caps`          | `reopen_refused`              |    0 |      - |          0 |
| `sse_caps`          | `error_rate`                  |    0 |      0 |          0 |

A card change wakes `card_wait`, which reads the store at most once per 500 ms. The scenario queues each card right
after filing it, so the read waits for that interval to end and the latency sits near 500 ms by design; with no
change a waiter reads again every 10 s. The `card_wait` latencies were not measured again on PostgreSQL after this
change (`-`).

`card_wait_caps` signs in through the fake GitHub and creates three agent tokens in the default workspace on the
board's own API. Each round token A holds its 4 slots and its fifth call must be refused busy (`token_*`); token B
then holds the workspace's other 4 and must not be refused (`other_token_refused`); token C's call, the workspace's
ninth, must be refused busy (`workspace_*`). SQLite holds one workspace, so only on PostgreSQL does a second member
create another workspace whose token must still get a slot (`other_workspace_refused`, 0 measured there too); the
report's `otherWorkspace` parameter says whether that check ran. Its cardout logs to `bin/stress/cardout-service.log`.

`sse_caps` runs on that service-mode `cardout` too. An event stream counts against the member who opens it, through
their session, their agent token or the static bearer alike, so it signs three logins in through the fake GitHub and
adds two of them to the default workspace on the board's API. Each round the owner and an admin hold 32 streams each
on two repositories apiece, the cap of 64; a stream of the third member, whose own count and repository are still
empty, must be refused with 503 (`workspace_*`). SQLite holds one workspace, so the rest runs on PostgreSQL only
(`-` above): a fourth login creates 31 workspaces (`serviceSetup` raises `CARDOUT_WORKSPACES_PER_USER` to 64), the
first of whose streams must open while the default workspace is full (`other_workspace_refused`). Thirty of them then
hold 32 streams each, a repository and `/events`, so the server holds 1024; a stream in the last, empty workspace
must be refused (`server_*`) and, once any stream ends, accepted (`reopen_refused`). The report's `serverCap`
parameter says whether that part ran; a PostgreSQL round opens 1026 streams.

Run it locally:

```sh
make stress                                    # SQLite
CARDOUT_STRESS_PG_DSN=postgres://postgres@localhost:5432/postgres?sslmode=disable make stress DB=postgres
make stress STRESS_ARGS='--scenario=webhook --set=webhook.latency_p95_ms=2000'
```

On GitHub, `.github/workflows/stress.yml` runs `make stress`. It never runs on a push, a pull request or a schedule,
and `ci.yml` does not run it. Start it from the Actions tab (**stress** → **Run workflow**, `db` `sqlite` or
`postgres`) or with the GitHub CLI:

```sh
gh workflow run stress.yml -f db=sqlite        # or -f db=postgres, which starts a PostgreSQL service
gh run watch                                   # follow the run
```

Pass or fail, the run's summary shows `bin/stress/summary.md`; a failed run also uploads `report.json`,
`cardout.log` and `cardout-service.log` as the artifact `stress-report-<db>`. A release tag runs it twice next to
`ci.yml`, as job `stress` on SQLite and job `stress-postgres` on PostgreSQL, and `goreleaser` publishes only when all
three pass.

`make test` and `make test-pg` (and so `ci.yml` on every push) run no scenario against a real `cardout` and judge
no threshold: in `tests/stress` they run only its unit tests, which drive the scenarios against a fake board
in the test binary to check that each one runs, reports and fails when it should. `TestRunRealCardout`, which builds
`cardout` and runs `sse_fanout`, `concurrent_writes` and `webhook` against it with their real thresholds (also on
PostgreSQL with `CARDOUT_TEST_PG_DSN`), is skipped unless `CARDOUT_STRESS_REAL=1`; the binary it builds into
`$TMPDIR/cardout-stress-test-*` is removed once the package's tests end:

```sh
CARDOUT_STRESS_REAL=1 go test -run TestRunRealCardout -v ./tests/stress/
```

## Coverage

`make cover` runs the coverage gate of every layer. A layer with Go code runs `tests/cover.sh` on its own packages,
and `web` also runs the JavaScript tests; the gate fails when any of these is below 85%:

- each Go package that has tests, as `go test -race -cover ./...` prints it in that layer;
- the layer's Go total, from `go tool cover -func=coverage.out`;
- the web UI line coverage of `web/static/js`, from `node --test --experimental-test-coverage
--test-coverage-lines=85 --test-coverage-include='static/js/**' tests/` run in `web/`.

The script prints every package that falls short, then exits non-zero. The tests run with the race detector, so a
data race in any package fails the gate too, and the Go tests take longer. `make test` runs it, so CI checks it on
every push. A release tag publishes only after the whole CI run passes. `COVER_MIN=90 make cover` tries another
threshold; change the default only together with the tests that reach it.
`COVER_PROFILE` names the Go profile, `coverage.out` in the layer's directory by default.

To see what a package misses, open the Go profile the gate leaves behind:

```bash
make -C internal cover
cd internal
go tool cover -func=coverage.out | sort -k3 -n | head   # least covered functions
go tool cover -html=coverage.out                        # line by line, in a browser
```

The JS report lists each file's uncovered lines at the end of the `node --test` output.

## Secrets and sign-in

The server reads repositories itself. GitHub repositories need nothing more; any other host needs the `git` binary
on the server's machine, and only its public repositories can be read. To store GitHub access tokens for private
repositories, set `CARDOUT_SECRET`, at least 32 bytes, in the environment or in `.env` (see `.env.example`):

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

Without it the server runs, but no token can be stored. See [Credentials](modes.md#credentials).

To sign in to the board with GitHub, register a GitHub OAuth App whose callback URL is
`http://127.0.0.1:8080/auth/github/callback` (your `--listen` port), and add its client ID and secret next to
`CARDOUT_SECRET`, which sign-in needs:

```sh
CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
# CARDOUT_GITHUB_CALLBACK_URL=http://localhost:8080/auth/github/callback   # optional, http:// on a loopback host
```

Outside service mode, sign-in is identity, not access control: reads, scripts that send no `Origin` header and the
agent tools stay open to the local machine, and a `--listen` that is not loopback skips sign-in with a warning. In
service mode it lets in only the GitHub account with the email `CARDOUT_OWNER` verified, and the callback is on the
public URL. Sign-in asks for the `repo`, `read:user` and `user:email` scopes (`CARDOUT_GITHUB_SCOPE=public_repo`
narrows the first). See
[GitHub sign-in](modes.md#github-sign-in) for the app, the `repo` scope and how to forget or revoke the token.

## Beyond loopback

`--public-url` turns on public mode: the server may listen on any address, but other machines reach only
`/healthz`, `/readyz`, `/robots.txt`, `/sitemap.xml`, `/sitemap.txt` and `/w/<slug>/r/<HASH>`, the entry pages
of repositories whose `.cardout.yaml` sets `seo.visibility: public` (the old `/r/<HASH>` redirects there). There
is no TLS built in; a proxy in front must set `Host` to the public host and add a forwarding header such as
`X-Forwarded-For`. With a public URL that is not loopback, this machine is limited to those paths too, unless
`CARDOUT_LOCAL_OWNER=1`. See [Public mode](modes.md#public-mode) before you use it.

[Service mode](modes.md#service-mode) puts CardOut on a server for its one owner. The board, the API and the agent
tools answer any machine that sends the bearer token `CARDOUT_TOKEN` or holds a GitHub sign-in of the account that
has the owner's email, `CARDOUT_OWNER`, verified; the probes, the search-engine pages and sign-in stay open, and
everything else answers `401` or `404`, loopback included:

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env
echo "CARDOUT_REPO_REVIEW=0" >> .env   # or CARDOUT_ADMINS=<login> with GitHub sign-in
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32   # behind a TLS proxy on the same host
```

To keep it running, [`deploy/`](../deploy/README.md) has systemd and launchd examples, service mode included. On the
first stop signal the server drains for 5 seconds (`/readyz` answers `503 draining`; a second signal skips it) before
it shuts down, and `/metrics` serves Prometheus metrics to loopback clients, or to the bearer token in service mode.
See [Stopping](modes.md#stopping) and [Metrics](modes.md#metrics).
