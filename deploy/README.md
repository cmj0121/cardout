# Running CardOut as a service

English | [繁體中文](README.zh-TW.md)

The Docker files in this directory are behind `make up` and the released image (see
[Docker](../docs/modes.md#docker)); the rest of this page is about the service files.

| File                                       | What it is                                                              |
| ------------------------------------------ | ----------------------------------------------------------------------- |
| [`compose.yaml`](compose.yaml)             | The stack `make up` starts: Caddy, CardOut and optional PostgreSQL.     |
| [`Dockerfile`](Dockerfile)                 | The image `make up` and CI build from source, from the repository root. |
| [`Dockerfile.release`](Dockerfile.release) | The released image: `goreleaser` puts its prebuilt binary in it.        |
| [`compose.sh`](compose.sh)                 | What `make up`, `down`, `rollback`, `export`, `import`, `backup` and    |
|                                            | `restore` run.                                                          |
| [`backup.sh`](backup.sh)                   | The [nightly backup](#nightly-backup-of-the-compose-deployment).        |
| [`lib.sh`](lib.sh)                         | What `compose.sh` and `backup.sh` share.                                |
| [`compose_test.sh`](compose_test.sh)       | Tests `compose.sh` against a stub `docker`; `make test` runs it.        |
| `caddy/`                                   | The configuration of the proxy in `compose.yaml`.                       |
| `postgres/`                                | Creates the role `cardout_app` on a new PostgreSQL volume.              |
| `systemd/`                                 | Linux units: the native service, and the nightly backup of the stack.   |
| `launchd/`                                 | A macOS LaunchAgent.                                                    |

`compose.yaml` runs with the repository root as its project directory, so start it with `make up`, not
`docker compose` in this directory; `deploy/compose.sh dc <args>` runs any other compose command on it.

Two examples run `cardout serve` in standalone mode (loopback only, `127.0.0.1:8080`) and restart it when it fails:

- [`systemd/cardout.service`](systemd/cardout.service) — a Linux system service under its own `cardout` user.
- [`launchd/com.cardout.server.plist`](launchd/com.cardout.server.plist) — a macOS LaunchAgent for your user.

[`caddy/Caddyfile`](caddy/Caddyfile) is not a service: it configures the Caddy proxy that `compose.yaml` runs in
front of CardOut (see [Compose](../docs/modes.md#compose)). Unset, it trusts no peer and sets `X-Forwarded-For` and
`X-Forwarded-Proto` itself; with `CARDOUT_PROXY_TRUSTED` (space-separated ranges) Caddy takes the client address and
scheme from the trusted proxy's headers. With a TLS terminator in front of Caddy, list it in `CARDOUT_PROXY_TRUSTED`:
unset, Caddy reports `X-Forwarded-Proto: http`, so CardOut sends no HSTS and sign-in does not start. CardOut keeps
its cookies `Secure` under an `https` public URL either way, and logs one warning naming `CARDOUT_PROXY_TRUSTED` on
the first request it sees as plain http.
It is published on `127.0.0.1` unless `CARDOUT_HOST_BIND` names another host address; an IPv6 literal such as `::1`
also works.

Both read settings from the environment, never flags, so the secret stays out of the process list:
`CARDOUT_SECRET` (at least 32 bytes, e.g. `openssl rand -hex 32`), `CARDOUT_DB_DRIVER` (`sqlite`, the default,
or `postgres`), `CARDOUT_DB_DSN` (default `cardout.db`), the optional `CARDOUT_GITHUB_*` sign-in settings and, in
[service mode](#service-mode), `CARDOUT_TOKEN`, `CARDOUT_OWNER` and the optional admin alerts,
`CARDOUT_ALERT_SLACK_WEBHOOK` and `CARDOUT_ALERT_TELEGRAM_TOKEN` with `CARDOUT_ALERT_TELEGRAM_CHAT`
([Alerts](../docs/modes.md#alerts)), which `compose.yaml` passes from `.env` too. A relative `CARDOUT_DB_DSN` and
`--data-dir` resolve against the service's working directory.

The same holds for the settings that have a default: `CARDOUT_WORKSPACES_PER_USER` and `CARDOUT_GIT_HOSTS`
([Workspaces](../docs/modes.md#workspaces)), `CARDOUT_ADMINS`, `CARDOUT_GRACE_DAYS` and the three
`CARDOUT_RATE_LIMIT_*` ([Plans and rate limits](../docs/modes.md#plans-and-rate-limits)), `CARDOUT_REPO_REVIEW`
([Reviewing new repositories](../docs/modes.md#reviewing-new-repositories)), `CARDOUT_GITHUB_URL` and
`CARDOUT_GITHUB_API_URL` for a GitHub Enterprise Server, `CARDOUT_GITHUB_SCOPE`
([GitHub sign-in](../docs/modes.md#github-sign-in)), `CARDOUT_GIT_PRIVATE`
([Where your code is read](../docs/modes.md#where-your-code-is-read)), `CARDOUT_LOCAL_OWNER`
([Public mode](../docs/modes.md#public-mode)), the PostgreSQL pool's `CARDOUT_DB_MAX_OPEN`, `CARDOUT_DB_MAX_IDLE` and
`CARDOUT_DB_CONN_LIFETIME` ([Storage](../docs/modes.md#storage)), and `CARDOUT_LOG_FORMAT`
([Logs](../docs/modes.md#logs)). `compose.yaml` passes each of them from `.env` to the container, and one left unset or
empty keeps its default; [`.env.example`](../.env.example) lists them all. The settings of the Compose deployment
itself, such as its limits and directories, are in [Host settings](../docs/modes.md#host-settings).

## Stopping takes up to 14 seconds

On SIGTERM cardout first drains for 5s (`/readyz` answers 503 `draining`, new event streams are refused,
other requests are still served), then shuts down gracefully for up to 5s, and with admin alerts set gives the
alerts still queued up to 4s more. A second signal skips the rest of the drain. Both examples allow 15s before a
hard kill (`TimeoutStopSec=15`, `ExitTimeOut 15`), and `compose.yaml` sets `stop_grace_period: 15s`. With plain
`docker run`, pass `--stop-timeout 15` (or `docker stop -t 15`): Docker's default 10s equals drain plus shutdown
and leaves no margin, nor time for the alerts. The drain only helps
behind a load balancer that polls `/readyz`.

## Backup and restore

This section is for the native service. For the Compose deployment, use `make backup` and `make restore` (see
[With Compose](../docs/modes.md#with-compose)) and the
[nightly backup](#nightly-backup-of-the-compose-deployment).

With SQLite, the `cardout` binary backs the database up and restores it; run it in the service's working directory,
as the service's user, with the same `CARDOUT_DB_DSN`. A backup holds every table, tokens, sessions and keys
included, so keep it private. Keep `CARDOUT_SECRET` too, off the host and apart from the backups. See
[Backup and restore](../docs/modes.md#backup-and-restore) for what each command checks.

- `cardout backup --file <path>` runs while the service is up; `--file -` writes to stdout.
- `cardout snapshot --keep 5` writes a timestamped copy to `snapshots/` and keeps the newest five. Take one before
  every upgrade: the service upgrades the tables when it starts and takes no backup itself.
- `cardout restore --file <path>` needs the service stopped; `--file -` reads stdin. The replaced database stays
  beside it as `cardout.db.pre-restore-<time>`.
- `cardout restore --file <path> --replace-damaged` is only for a damaged database that plain `restore` refuses to
  replace: it moves the old files unread to `cardout.db.pre-restore-<time>.damaged`. Restore a healthy one without it.
  If it is killed midway, the database may be missing or lack its `-wal`: run the same command again before you start
  the service, which would otherwise create an empty database or run on an incomplete one.

With PostgreSQL, use `pg_dump` while the service runs and `pg_restore` with it stopped:

```sh
(umask 077; pg_dump -Fc --enable-row-security -d "$CARDOUT_DB_DSN" -f cardout.dump)
pg_restore --clean --if-exists --no-owner -d "$CARDOUT_DB_DSN" cardout.dump   # service stopped
```

Each service section below shows the SQLite commands for its layout.

## Nightly backup of the Compose deployment

[`systemd/cardout-backup.timer`](systemd/cardout-backup.timer) runs `deploy/backup.sh` every night between 03:00 and
03:15, or at boot when the host was off then. It runs `make backup`'s script into `CARDOUT_BACKUP_DIR`, as
`cardout-<UTC time>.dump` (PostgreSQL) or `.db` (SQLite), and keeps the newest `CARDOUT_BACKUP_KEEP` (default 14). It
does not cover the native service, a PostgreSQL elsewhere, or macOS: there is no launchd twin. The files are neither
encrypted nor uploaded.

### Install (backup)

The units expect the checkout in `/opt/cardout`. For another path, change `WorkingDirectory` in both `.service` files.

1. Make the directory, on another disk or a share from another host, mounted. Create the empty file `.cardout-backup`
   in it once: the job refuses a directory without it, so a share that is not mounted is noticed instead of filled.

   ```sh
   sudo install -d -m 0700 /mnt/backup/cardout
   sudo touch /mnt/backup/cardout/.cardout-backup
   ```

   Only its owner may write to it. Use one directory per deployment, since the job removes the oldest files by their
   name, and none under `/tmp` or `/var/tmp`, which the unit sees as private empty ones.

2. Add the settings to `/opt/cardout/.env`. With `CARDOUT_ALERT_SLACK_WEBHOOK` set, a failure is posted there; without
   it, a failure shows only in the journal and in `systemctl --failed`.

   ```sh
   CARDOUT_BACKUP_DIR=/mnt/backup/cardout
   CARDOUT_ALERT_SLACK_WEBHOOK=<a Slack incoming webhook's URL>
   ```

3. The job runs the checkout's scripts as root, so whoever can write to the checkout is root. Give it, and every
   directory above it, to root alone, and run `make` with `sudo` from then on:

   ```sh
   sudo chown -R root:root /opt/cardout
   sudo chmod -R go-w /opt/cardout
   ```

   A GitHub App key in `secrets/` must belong to the container's user again afterwards:
   `sudo chown 10001 /opt/cardout/secrets/github-app.pem`. To run the job as another account, set `User=` in both
   `.service` files; it must be able to use Docker, read `.env` and write the backups.

4. Install the three units, enable the timer and take one backup now:

   ```sh
   cd /opt/cardout
   sudo install -m 0644 deploy/systemd/cardout-backup.service deploy/systemd/cardout-backup-alert.service \
     deploy/systemd/cardout-backup.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now cardout-backup.timer
   sudo systemctl start cardout-backup.service
   ```

`cardout-backup-alert.service` is not enabled: systemd starts it when the job was killed or could not report its own
failure. Before systemd 251 it cannot tell the two apart, and you get two alerts for one failure.

### Check (backup)

```sh
systemctl list-timers cardout-backup.timer             # must show a next run
journalctl -u cardout-backup.service -n 20             # "backed up ...", and any warning
sudo ls -l /mnt/backup/cardout
sudo systemctl start cardout-backup-alert.service      # posts a test alert; fails without a webhook
```

Nothing tells you about a timer that was never enabled, so look at `list-timers` after the install and after each move
to another host. The job warns when the directory is on the same filesystem as Docker's data. Try a restore now and
then, on another host: [With Compose](../docs/modes.md#with-compose) has the steps.

### After data loss

Stop the timer before you start CardOut again, or the backups of the new, nearly empty database push out the good ones:

```sh
sudo systemctl disable --now cardout-backup.timer
```

Restore (see [With Compose](../docs/modes.md#with-compose)), then enable it again.

## systemd (Linux)

### Install (systemd)

```sh
sudo install -m 0755 cardout /usr/local/bin/cardout
sudo useradd --system --home-dir /var/lib/cardout --no-create-home --shell /usr/sbin/nologin cardout
sudo install -d -m 0750 /etc/cardout
sudo install -m 0600 /dev/null /etc/cardout/cardout.env
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" | sudo tee /etc/cardout/cardout.env >/dev/null
sudo install -m 0644 deploy/systemd/cardout.service /etc/systemd/system/cardout.service
```

`/etc/cardout/cardout.env` is read by systemd as root before it drops to `cardout`, so it can stay `root:root`
mode 0600. Add `CARDOUT_DB_DRIVER=postgres` and `CARDOUT_DB_DSN=postgres://...` there for PostgreSQL.
`StateDirectory=cardout` creates `/var/lib/cardout` (owner `cardout`, mode 0700); it is the working directory
and the only writable path, holding `cardout.db` and `cardout-data/`.

### Enable (systemd)

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now cardout
systemctl status cardout
curl -s http://127.0.0.1:8080/readyz
```

### Logs (systemd)

```sh
journalctl -u cardout -f
```

### Upgrade (systemd)

```sh
sudo install -m 0755 cardout /usr/local/bin/cardout
sudo -u cardout sh -c 'cd /var/lib/cardout && /usr/local/bin/cardout snapshot --keep 5'
sudo systemctl restart cardout
```

Migrations run at start-up, so the snapshot in `/var/lib/cardout/snapshots/` is the copy from before them. The
snapshot does not migrate, so the new binary can take it while the old one still serves. After editing the unit,
run `sudo systemctl daemon-reload` before restarting.

### Backup and restore (systemd)

`sudo -u cardout` does not read `/etc/cardout/cardout.env`: when it sets `CARDOUT_DB_DSN`, pass the same value in
the `sh -c` line. Stdout and stdin keep the file out of the service's directory:

```sh
(umask 077; sudo -u cardout sh -c 'cd /var/lib/cardout && cardout backup --file -' > cardout-backup.db)
sudo systemctl stop cardout
sudo -u cardout sh -c 'cd /var/lib/cardout && cardout restore --file -' < cardout-backup.db
sudo systemctl start cardout
```

### Uninstall (systemd)

```sh
sudo systemctl disable --now cardout
sudo rm /etc/systemd/system/cardout.service /usr/local/bin/cardout
sudo systemctl daemon-reload
# Data and settings, only if you no longer need them:
sudo rm -r /var/lib/cardout /etc/cardout
sudo userdel cardout
```

### Hardening notes

The unit runs with no capabilities, a read-only file system outside `/var/lib/cardout`, private `/tmp` and
`/dev`, IPv4/IPv6/Unix sockets only and the `@system-service` system-call set without `@privileged`.
`ProtectHome=yes` hides `/home`, `/root` and `/run/user`; cardout fetches git repositories over https only and its
`HOME` is `/var/lib/cardout`, so it needs nothing there. Drop that line if your setup does (for example ssh git URLs
with keys under a user's `~/.ssh`). Check the result with `systemd-analyze security cardout`.

To serve in public mode instead, change `ExecStart` to `--listen 0.0.0.0:8080 --public-url https://...`
(see [public mode](../docs/modes.md#public-mode)). GitHub sign-in is local-only there, so with that `--listen` the
server skips it with a warning.

## Service mode

[Service mode](../docs/modes.md#service-mode) serves the board, the API and the agent tools to their one owner from
any machine. This setup runs the systemd unit in service mode on loopback, behind a TLS proxy on the same host such
as Caddy or nginx (see [Behind a TLS proxy](../docs/modes.md#behind-a-tls-proxy)). Install the unit as above, then
add the token, and for the board GitHub sign-in, to `/etc/cardout/cardout.env`:

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" | sudo tee -a /etc/cardout/cardout.env >/dev/null
sudo tee -a /etc/cardout/cardout.env >/dev/null <<'ENV'
CARDOUT_OWNER=<your email, verified on your GitHub account>
CARDOUT_ADMINS=<your GitHub login>
CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
ENV
```

Register the OAuth App with the callback `https://cards.example.com/auth/github/callback`, on your public URL.
`CARDOUT_OWNER` is an email, not a login: only the GitHub account that lists it as verified can sign in.
`CARDOUT_ADMINS` approves new repositories; the server refuses to start without it unless `CARDOUT_REPO_REVIEW=0`.
The token is optional with GitHub sign-in on: agents then sign in to `/mcp` with OAuth. Without the GitHub variables
the API and MCP work only with the token, the board cannot sign in, and nobody can approve a repository, so set
`CARDOUT_REPO_REVIEW=0`. On PostgreSQL, connect as
[a non-superuser role](../docs/modes.md#a-non-superuser-role).

Then override `ExecStart` with `sudo systemctl edit cardout`:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cardout serve --mode service --listen 127.0.0.1:8080 \
  --public-url https://cards.example.com --trusted-proxy 127.0.0.1/32 --data-dir cardout-data
```

The empty `ExecStart=` clears the unit's own. `--trusted-proxy 127.0.0.1/32` trusts the proxy's
`X-Forwarded-Proto: https`, so cookies are `Secure`, responses carry `Strict-Transport-Security` and sign-in runs on
the `https` origin; with sign-in on, an `https` public URL without it stops the server at start. Use the proxy's
address range instead when it runs on another machine, and a `--listen` address it can reach. An `http://` public
URL is refused unless its host is loopback. Restart and check it:

```sh
sudo systemctl restart cardout
journalctl -u cardout -n 20   # "service mode configured", with the public URL and the callback
curl -s http://127.0.0.1:8080/readyz
sudo sh -c '. /etc/cardout/cardout.env && printf "Authorization: Bearer %s\n" "$CARDOUT_TOKEN" |
  curl -s -H @- http://127.0.0.1:8080/api/v1/repos'
```

`curl -H @-` reads the header from stdin, so the token never shows in the process list.

`/readyz` needs no token, but the API does, from loopback too. To rotate the token, change `CARDOUT_TOKEN` in
`/etc/cardout/cardout.env` and restart the service, then update every client.

## launchd (macOS)

### Install (launchd)

launchd does not expand `~` or `$HOME`, so the plist uses placeholders. Replace `/Users/USERNAME` with your
home directory and `/opt/homebrew/bin/cardout` with the absolute path of your binary (`command -v cardout`):

```sh
mkdir -p ~/Library/LaunchAgents
install -d -m 0700 ~/Library/Logs/cardout
install -d -m 0700 ~/Library/Application\ Support/cardout
bin=$(command -v cardout) || echo "cardout is not on PATH; set bin=/absolute/path/to/cardout" >&2
sed -e "s|/Users/USERNAME|$HOME|g" -e "s|/opt/homebrew/bin/cardout|${bin:?}|" \
  deploy/launchd/com.cardout.server.plist > ~/Library/LaunchAgents/com.cardout.server.plist
plutil -lint ~/Library/LaunchAgents/com.cardout.server.plist
```

Put the secret in a `.env` in the working directory; cardout loads `.env` from its current directory at start-up
and never overrides a variable that is already set:

```sh
cd ~/Library/Application\ Support/cardout
install -m 0600 /dev/null .env
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

The plist sets `PATH` to `/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin` so cardout finds `git`; `/usr/bin/git`
is the Xcode shim and needs the Command Line Tools installed. `Umask` 63 (octal `077`) keeps the log and the
files cardout creates private to your user; the request log can contain repository hashes in paths.

### Enable (launchd)

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.cardout.server.plist
launchctl print gui/$(id -u)/com.cardout.server | head -20
curl -s http://127.0.0.1:8080/readyz
```

`RunAtLoad` starts it at login; `KeepAlive` with `SuccessfulExit` false restarts it only when it exits with an
error.

### Logs (launchd)

```sh
tail -f ~/Library/Logs/cardout/cardout.log
```

### Upgrade (launchd)

Replace the binary, take a snapshot, then restart the agent:

```sh
(cd ~/Library/Application\ Support/cardout && cardout snapshot --keep 5)
launchctl kickstart -k gui/$(id -u)/com.cardout.server
```

After editing the plist, `bootout` and `bootstrap` it again.

### Backup and restore (launchd)

cardout reads the `.env` of the working directory, so run it there:

```sh
cd ~/Library/Application\ Support/cardout
cardout backup --file ~/cardout-backup.db
launchctl bootout gui/$(id -u)/com.cardout.server
cardout restore --file ~/cardout-backup.db
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.cardout.server.plist
```

### Uninstall (launchd)

```sh
launchctl bootout gui/$(id -u)/com.cardout.server
rm ~/Library/LaunchAgents/com.cardout.server.plist
# Data, settings and logs, only if you no longer need them:
rm -r ~/Library/Application\ Support/cardout ~/Library/Logs/cardout
```
