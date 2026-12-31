# Modes

English | [繁體中文](modes.zh-TW.md)

CardOut runs in standalone mode by default: the server runs on your own machine, for you and the agents on it.
[Service mode](#service-mode) puts it on a server reachable from anywhere with a token or a GitHub sign-in, for its
owner alone or, in [team service mode](#team-service-mode), for teams that each work in a workspace of their own, with
members, roles, repository grants and agent tokens.

## Standalone

Standalone is CardOut at its simplest. The server runs on your machine and accepts connections only from that
machine, so your board and your cards stay local and private. Start it, point your agent at it, and you have a
backlog. Because card keys carry a repository hash, one server can hold the cards of every repository you work on.

## Public mode

Public mode lets search engines find the repositories you mark `public` (see
[Search engines](repo-rules.md#search-engines)), while the board, the API and the agent tools stay closed to other machines.
Give the server the URL it is reached at, and it may listen on any address:

```sh
cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com
```

| Path                 | What a remote client gets                                                                    |
| -------------------- | -------------------------------------------------------------------------------------------- |
| `/robots.txt`        | `Disallow: /`, an `Allow: /w/<slug>/r/<HASH>$` per public repository, and a `Sitemap:` line. |
| `/sitemap.xml`       | A sitemaps.org `urlset` with one `/w/<slug>/r/<HASH>` URL per public repository.             |
| `/sitemap.txt`       | The same URLs, one per line.                                                                 |
| `/w/<slug>/r/<HASH>` | The public repository's entry page: its name and card counts per status.                     |
| `/r/<HASH>`          | `301` to the public repository's `/w/<slug>/r/<HASH>`.                                       |
| `/healthz`           | The liveness probe (see [Probes](#probes)).                                                  |
| `/readyz`            | The readiness probe (see [Probes](#probes)).                                                 |
| Anything else        | `404 not found`: the board, `/api/*`, `/mcp`, `/skill/*` and `/metrics`.                     |

Only `GET` and `HEAD` of those paths reach the server from another machine, from any client whose `Host`
is the public host, or from any request that carries a forwarding header (`X-Forwarded-For`, `X-Forwarded-Host`,
`X-Forwarded-Proto`, `Forwarded` or `X-Real-IP`).

Whether this host's own loopback keeps full access depends on the public URL, because a proxy on the same host that
sends a loopback `Host` and no forwarding header makes every visitor look local. `CARDOUT_LOCAL_OWNER` decides it,
outside service mode (which ignores it with a warning):

| `CARDOUT_LOCAL_OWNER` | A loopback client with a loopback `Host` and no forwarding header                          |
| --------------------- | ------------------------------------------------------------------------------------------ |
| unset                 | Full access without a public URL or with a loopback one (`localhost`, `*.localhost`,       |
|                       | `127.0.0.0/8`, `[::1]`). With any other public URL, the paths above only.                  |
| `1`                   | Full access, whatever the public URL. Only where no proxy on this host hides its visitors. |
| `0`                   | The paths above only.                                                                      |

Any other value stops the server at start. When loopback is not the owner, nobody reaches the board, the API, `/mcp`
or `/metrics`, and the server logs a warning that says so at start: for a board behind a public URL, use
[service mode](#service-mode).

URLs in the files and the entry page's canonical link start with `--public-url`; without the flag they use the
request's `Host`. `<slug>` is the slug of the workspace that owns the repository, `default` for the default
workspace. A lower-case hash redirects to the upper-case `/w/<slug>/r/<HASH>`; an unknown or private hash, or a
`<slug>` other than the repository's workspace, answers `404`.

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
  API and the agent tools are safe only because they answer the local machine at most; the board's
  [GitHub sign-in](#github-sign-in) is local-only too, and it does not change that. To reach them from other
  machines, use [service mode](#service-mode).

## Service mode

Service mode puts CardOut on a server for its owner and, in [team service mode](#team-service-mode), the members of
its workspaces: you reach the board, the API and the agent tools from any machine, and every request but the probes,
the search-engine pages and sign-in must prove who it is. Give the server
its public URL and [GitHub sign-in](#sign-in-in-service-mode), a static token, or both, and it may listen on any
address. With GitHub sign-in on, agents such as Claude Code sign in with OAuth (see
[Clients that sign in with OAuth](#clients-that-sign-in-with-oauth)); the token is only for clients that cannot:

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env   # optional with GitHub sign-in on
echo "CARDOUT_ADMINS=<your GitHub login>" >> .env       # or CARDOUT_REPO_REVIEW=0, without sign-in
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32
```

The server still has no TLS built in: put a TLS proxy in front (see [Behind a TLS proxy](#behind-a-tls-proxy)).
To share the server with teams, see [Team service mode](#team-service-mode). Before anyone else uses it, go through
the [Production checklist](#production-checklist).

| Setting                 | Value                                                                                     |
| ----------------------- | ----------------------------------------------------------------------------------------- |
| `--mode`                | `standalone`, the default, or `service`. Any other value stops the server at start.       |
| `--public-url`          | Required with `--mode service`: the origin clients reach, under the public-mode rules.    |
|                         | It must be `https://`; `http://` only on `localhost`, `127.0.0.1` or `[::1]`.             |
| `--trusted-proxy`       | A peer range, such as `10.0.0.0/8` or `127.0.0.1/32`, whose `X-Forwarded-Proto` counts.   |
|                         | Repeatable. Service mode only: in standalone or public mode the flag stops the server.    |
| `CARDOUT_TOKEN`         | Optional static bearer token, at least 32 bytes; required when GitHub sign-in is off.     |
|                         | Removed from the environment once read.                                                   |
| `CARDOUT_OWNER`         | The owner's email address, verified on their GitHub account, compared case-insensitively. |
|                         | Required with GitHub sign-in on, unused without it.                                       |
| `CARDOUT_TRUSTED_PROXY` | Comma-separated ranges, read in place of `--trusted-proxy` when no flag is given. Read    |
|                         | only with `--mode service`, ignored otherwise.                                            |

Like `CARDOUT_SECRET`, the variables are read from the environment or from `.env`, never from flags, so the token
stays out of the process list. A bad setting stops the server at start with one of these errors:

- `--mode service needs --public-url`
- `--mode service needs an https:// --public-url (http:// only on a loopback host such as localhost), got <url>`
- `--trusted-proxy needs --mode service`
- `--trusted-proxy "<value>" is not a CIDR (e.g. 10.0.0.0/8)`, for the flag and the variable alike
- `--mode service needs GitHub sign-in (clients then sign in with OAuth) or CARDOUT_TOKEN (e.g. openssl rand -hex 32)`
- `CARDOUT_TOKEN must be at least 32 bytes (e.g. openssl rand -hex 32)`
- `GitHub sign-in in service mode needs CARDOUT_OWNER (the owner's email, verified on their GitHub account)`
- `CARDOUT_OWNER must be the owner's email address (verified on their GitHub account), not a GitHub login`
- `CARDOUT_GITHUB_CALLBACK_URL must be an http(s):// URL with path /auth/github/callback`
- `CARDOUT_GITHUB_CALLBACK_URL must be on the public host <host>`
- `CARDOUT_GITHUB_CALLBACK_URL must be https:// (http:// only on a loopback host such as localhost)`
- `GitHub sign-in on an https:// --public-url needs --trusted-proxy (or CARDOUT_TRUSTED_PROXY): …`: the server
  serves no TLS, so an `https` origin always means a proxy in front, and that proxy must be trusted

A server that starts logs `service mode configured` with its mode, public URL, callback, owner and trusted proxies,
never the token.

### Who gets in

A request is authenticated when it carries one of these credentials:

- `Authorization: Bearer <agent token>`, a member's own agent token (see [API](api.md#agent-tokens)) or an OAuth
  access token a member granted, which is one too (see
  [Clients that sign in with OAuth](#clients-that-sign-in-with-oauth)). The API, `/mcp` and `/skill/` take it,
  within the token's workspace, repositories and access; `/metrics` answers `forbidden`.
- `Authorization: Bearer <token>`, equal to `CARDOUT_TOKEN` when it is set. The API, `/mcp`, `/skill/` and
  `/metrics` take it, from scripts, agents and scrapers.
- The board's session cookie, `__Host-cardout_session` over https (`cardout_session` over plain http), of a
  sign-in that service mode admitted under the owner's email. The `__Host-` prefix makes the browser keep it Secure,
  for path `/` and without a domain, so no other host or plain-http page can set it; the sign-in's state cookie is
  `__Host-cardout_oauth_state` likewise. A cookie under the plain name is not read over https, so a browser signed in
  before the prefix (or before the server moved to https) signs in once more.
  The board needs [GitHub sign-in](#github-sign-in), because a browser cannot send the bearer token. The owner is
  checked on every request, not only at sign-in, so any other session, such as one left from use in standalone mode
  or from before the upgrade that brought owner emails, counts as signed out until the owner signs in again.

An `Authorization` header that is neither the token nor a live agent token answers `401` on every path but the
open pages outside `/api`, which pass before any credential is looked at. A cookie
works with or without `Origin`; an `Origin`, when present, must be the public origin or a loopback one at the
server's port, as must `Host`, or the request is refused with `403 forbidden`.

Without a credential, a request reaches only the open surface:

| Path                                                        | What is open                                         |
| ----------------------------------------------------------- | ---------------------------------------------------- |
| `/healthz`, `/readyz`                                       | `GET`, `HEAD`: the [probes](#probes).                |
| `/robots.txt`, `/sitemap.xml`, `/sitemap.txt`               | `GET`, `HEAD`, as in [public mode](#public-mode).    |
| `/w/<slug>/r/<HASH>`, `/r/<HASH>`                           | `GET`, `HEAD`, as in [public mode](#public-mode).    |
| `/auth/github/login`, `/auth/github/callback`               | Sign-in; the callback lets in the owner and members. |
| `/auth/logout`                                              | `POST`, which follows its `Origin` rule.             |
| `/.well-known/oauth-*`, `/oauth/*`                          | OAuth for agents, with sign-in on.                   |
| `/api/v1/session`                                           | `GET`, `HEAD`, which answer signed-out.              |
| `/` and the board's files, such as `/index.html`, `/app.js` | `GET`, `HEAD`: the board, so it can sign in.         |

Everything else needs a credential:

| Path                                     | Without a credential                                           |
| ---------------------------------------- | -------------------------------------------------------------- |
| `/api/*`                                 | `401` JSON, `{"error":{"code":"unauthorized","message":"…"}}`. |
| `/mcp`, `/skill`, `/skill/*`, `/metrics` | `401 unauthorized`.                                            |
| Anything else                            | `404 not found`.                                               |

`/api/version` is under `/api` too. The board's files are the ones built into the binary; any other path is not
open. Each `401` carries `WWW-Authenticate: Bearer`, with GitHub sign-in on also
`resource_metadata="<origin>/.well-known/oauth-protected-resource"` (and `error="invalid_token"` for a wrong bearer),
so an OAuth client finds where to sign in; and the server logs it at warn as
`unauthenticated request refused`, with `reason` `missing` (no credential) or `bad_bearer` (a wrong token), the
method, the path and, from a trusted proxy, `forwarded_for`; never the token it was sent. The board answers a `401` by
showing only its sign-in screen; with GitHub sign-in off, that screen says the board is private and has no sign-in
link.

**Loopback needs a credential too.** In service mode no request skips authentication for coming from the same
machine, whatever its peer, `Host` or headers. A proxy on the same host that forwards with a plain `proxy_pass`
sends a loopback `Host` and no forwarding header, so its requests look exactly like a local client's: trusting
loopback would open the board to anyone who reaches the proxy. On the host, send the bearer too:

```sh
curl -H "Authorization: Bearer $CARDOUT_TOKEN" http://127.0.0.1:8080/api/v1/repos
```

The image's `HEALTHCHECK` probes `/readyz`, which stays open.

**Writes name a person.** Every authenticated write is recorded as a human, by GitHub login: a session writes as
its own login, the owner's or a member's; the bearer as the login of the owner's newest sign-in, or `owner` before
any sign-in or with sign-in off; an agent token on the API under its own name on behalf of its member (see
[API](api.md#agent-tokens)). Nothing is recorded as `local` in service mode. MCP write tools still record the
`agent` they are given, with an agent token's member beside it. The server logs each authenticated request other
than `GET`, `HEAD` and `OPTIONS` as `authenticated request`, with `cred` (`bearer`, `agent` for an agent token or an
OAuth access token, or `session`), the actor, the method, the path, the status and, from a trusted proxy,
`forwarded_for`.

### Clients that sign in with OAuth

With GitHub sign-in on, CardOut is also an OAuth authorization server for its own `/mcp`, after the MCP authorization
spec, so an agent connects with no header and signs in from the browser:

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp
```

Then run `/mcp` in Claude Code and pick `cardout` to authenticate. The client reads the `401`'s `resource_metadata`,
the server's metadata at `/.well-known/oauth-authorization-server`, registers itself at `/oauth/register` and opens
`/oauth/authorize` in the browser. There a member signs in with GitHub when the browser has no session, and a
consent page asks to **Allow** or **Deny**, after choosing one of the member's workspaces (**Switch** shows another),
every repository they reach there or only some of them, and read or write access (a viewer gives read only). Allow
sends a one-time code back to the client, which trades it at `/oauth/token` with its PKCE verifier for an access
token.

- Only public clients with `http` loopback redirects (`localhost`, `127.0.0.1` or `[::1]`, any port) register, so a
  code can reach only a program on the member's machine; PKCE `S256` is required. Codes last 5 minutes and work once.
- The access token is an agent token of the member who consented, never a session: it reaches the workspace,
  repositories and access chosen, within what the member may do there, lasts 30 days, the database keeps only its
  SHA-256, and it lists among the member's tokens on the board, where it is revoked. Any member of a workspace may
  consent; the server checks again, when the code is traded, that they still are and still reach the repositories
  chosen. There are no refresh tokens: when it expires the client asks to sign in again. Access tokens issued
  before version 20 were sessions; they end with the upgrade.
- The browser part runs on the public origin, where the session cookie lives; the protected-resource metadata
  names the `/mcp` of the host the client used.

The access token does not install the skill: an agent's web fetch cannot sign in. Without `CARDOUT_TOKEN`, install it
from a checkout of this repository (`cp -R skill/cardout ~/.claude/skills/`), or fetch `/skill/` with the token.

### Clients with the bearer token

Scripts, agents and scrapers send the token in the `Authorization` header. Keep it in `CARDOUT_TOKEN` on the client
too, rather than in a command:

```sh
curl -H "Authorization: Bearer $CARDOUT_TOKEN" https://cards.example.com/api/v1/repos
claude mcp add --transport http cardout https://cards.example.com/mcp \
  --header "Authorization: Bearer $CARDOUT_TOKEN"
curl -H "Authorization: Bearer $CARDOUT_TOKEN" https://cards.example.com/metrics
```

`/skill/` in service mode names the public URL as its origin, and with `CARDOUT_TOKEN` set its `curl` and
`claude mcp add` commands send `Authorization: Bearer $CARDOUT_TOKEN`. It never contains the token: it asks for
`CARDOUT_TOKEN` to be set in the agent's environment first. The agent needs the token to read `/skill/` itself,
too (see [MCP](mcp.md#install)).

To rotate the token, change `CARDOUT_TOKEN` and restart the server; every client then needs the new one. There is
one token at a time. Board sign-ins survive the restart.

### Sign-in in service mode

[GitHub sign-in](#github-sign-in) in service mode runs on the public origin and lets in the owner and the members of
its [workspaces](#workspaces):

- The callback defaults to `<--public-url>/auth/github/callback`, such as
  `https://cards.example.com/auth/github/callback`; register that one on the OAuth App, with the public URL as its
  **Homepage URL**. `CARDOUT_GITHUB_CALLBACK_URL` may override it, but only on the public host and port, over
  `https://` (`http://` only on a loopback host), with the path `/auth/github/callback` and no query, fragment or
  user info.
- `CARDOUT_OWNER` is required, and is the owner's email address, not a GitHub login: a login can be renamed and
  then claimed by someone else, a verified email cannot. The callback reads the account's emails from GitHub and
  admits it as the owner when one of them equals `CARDOUT_OWNER`, compared case-insensitively, and is verified. The
  owner always owns the `default` workspace, and their sign-in lists them among its members.
- Any other account signs in when it is a member of at least one workspace, when it may create one (PostgreSQL,
  and `CARDOUT_WORKSPACES_PER_USER` above its service-mode default of `0`), or when it is listed in `CARDOUT_ADMINS` (see
  [CardOut admins](#cardout-admins)); else it gets
  `403 forbidden: this account is not a member of any workspace on this server`, before any token or session is
  stored. This is checked again on every request, so removing a member from their last workspace signs them out.
  By default, a server whose owner added no members signs in only its owner and the listed admins.
- Signing in starts only on the callback's origin. Behind a TLS proxy the server sees plain HTTP, so it believes
  the origin is `https` only when a [trusted proxy](#behind-a-tls-proxy) sends `X-Forwarded-Proto: https`. An
  `https` public URL with sign-in on and no `--trusted-proxy` therefore stops the server at start; for a proxy on
  the same host, pass `--trusted-proxy 127.0.0.1/32`.
- With an `https` public URL the state, session and logout cookies are always `Secure` (and `__Host-` prefixed),
  whatever scheme a request seems to arrive on: the browser is on the public URL. Requests that came over TLS, which
  the server does not serve, or whose trusted proxy sends `X-Forwarded-Proto: https`, also get
  `Strict-Transport-Security: max-age=31536000`. The first request that seems plain `http` logs a warning naming
  `--trusted-proxy` (`CARDOUT_TRUSTED_PROXY`) and, under Compose, `CARDOUT_PROXY_TRUSTED`: such a request gets no
  HSTS, and sign-in on it does not start, as its origin is not the callback's.
- Sessions from before the upgrade to owner emails are refused in service mode; the owner signs in once again.

In service mode sign-in is access control: the board, its reads and its writes need the owner's session or a
member's, each workspace answers only its members, and the rules of
[Sign-in is identity, not access control](#sign-in-is-identity-not-access-control) do not apply. MCP and the skill
take the owner's credentials and members' agent tokens; the metrics stay the owner's: a member's session gets
`forbidden` there.

### Behind a TLS proxy

Run the server on loopback and let a TLS proxy on the same host reach it. The proxy must pass the public `Host`,
should reject requests for other hosts and should set `X-Forwarded-Proto` and `X-Forwarded-For`; give its address to
`--trusted-proxy`. Only when the TCP peer is in a trusted range is `X-Forwarded-Proto: https` believed: it makes
the sign-in origin `https` and adds `Strict-Transport-Security` (cookies are `Secure` under an `https` public URL
either way). With GitHub sign-in on, an
`https` public URL without a trusted proxy stops the server at start. `X-Forwarded-For` goes only into the log.
From any other peer both headers are ignored, and `Forwarded` and the PROXY protocol are not read.

```sh
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32
```

[Caddy](https://caddyserver.com) gets a certificate, keeps the `Host` and sets both headers by default:

```text
cards.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

With nginx, set the headers yourself, and turn off buffering so the board's event stream and `GET /mcp` flow:

```nginx
server {
    listen 443 ssl;
    server_name cards.example.com;
    ssl_certificate     /etc/ssl/cards.example.com.pem;
    ssl_certificate_key /etc/ssl/cards.example.com.key;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

A proxy on another machine works the same way: list its address range with `--trusted-proxy`, and let the server
listen on an address it can reach. [`deploy/`](../deploy/README.md#service-mode) has a systemd setup.

### A tunnel instead

Service mode keeps the owner, the token and the sign-in inside CardOut. If you already use a tunnel or an access
proxy, such as Tailscale or Cloudflare Access, you can instead keep CardOut in standalone mode and put the tunnel
in front, forwarding to the loopback address with a loopback `Host`, such as `127.0.0.1:8080`. CardOut needs no
token or owner for that, but who gets in is then up to that provider.

## Production checklist

Before a service-mode server takes anyone but you, check these. Each is a short summary; the section it links
to has the details. [A fresh install with Compose](#a-fresh-install-with-compose) does them in order.

1. **A TLS proxy in front.** The server serves no TLS, so put Caddy, nginx or another TLS proxy in front of it and
   give `--public-url` an `https://` origin. Under Compose, the bundled Caddy serves plain HTTP on port 8080: put
   the TLS proxy in front of it and list that proxy's ranges in `CARDOUT_PROXY_TRUSTED`. See
   [Behind a TLS proxy](#behind-a-tls-proxy) and [Compose](#compose).
2. **`CARDOUT_TRUSTED_PROXY` names the proxy.** `X-Forwarded-Proto: https` counts only from a peer in this range
   (or `--trusted-proxy`). It makes the sign-in origin `https` and adds `Strict-Transport-Security`, and with GitHub sign-in
   on an `https://` public URL the server refuses to start without it. List only the addresses the proxy connects
   from: `127.0.0.1/32` for a proxy on the same host, the Docker network's range under Compose. See
   [Service mode](#service-mode) and [Compose](#compose).
3. **PostgreSQL connects as a non-superuser role.** PostgreSQL never applies the row-level security between
   workspaces to a superuser or a role with `BYPASSRLS`, and service mode refuses to start as one. Under Compose,
   connect as `cardout_app`, not as `cardout`. See [A non-superuser role](#a-non-superuser-role). SQLite has no
   row-level security and only `default`, so this check does not apply to it.
4. **Both PostgreSQL passwords are your own.** Under Compose, `make up` refuses to start while `POSTGRES_PASSWORD`
   (the administrator `cardout`) or `CARDOUT_APP_DB_PASSWORD` (`cardout_app`) is unset or `change-me`. With a
   PostgreSQL elsewhere it needs only the first, for the bundled service, which starts too. The image reads them only
   when it creates the `pg-data-19` volume; to change one later, also run `ALTER ROLE <role> PASSWORD '<password>'` in
   `psql`. See [Compose](#compose).
5. **`CARDOUT_ADMINS` names the admins.** In service mode nobody but them may create a workspace, and each new
   repository waits for one of them, unless you set `CARDOUT_WORKSPACES_PER_USER` or `CARDOUT_REPO_REVIEW`. The
   server refuses to start with the review on and no admin listed. Check the `admin pinned` line of each login. See
   [CardOut admins](#cardout-admins) and [Reviewing new repositories](#reviewing-new-repositories).
6. **The secrets are private, and `CARDOUT_SECRET` is also kept elsewhere.** `.env` and the files in `secrets/` are
   readable by their owner alone (`make up` warns about each one that is not). Keep a copy of `CARDOUT_SECRET` off
   the host and apart from the backups: without it the tokens in a backup cannot be opened.
7. **The nightly backup runs, and goes to another disk or host.** Nothing tells you about a timer that was never
   enabled: check it with `systemctl list-timers`. See
   [Nightly backup](../deploy/README.md#nightly-backup-of-the-compose-deployment).

### A fresh install with Compose

Service mode on the bundled PostgreSQL, behind a TLS proxy on the same host. Docker, `git`, `make`, `curl` and
`openssl` must be there.

1. Register a [GitHub OAuth App](#sign-in-in-service-mode) with the callback
   `https://cards.example.com/auth/github/callback` and create a client secret.
2. Clone the repository and write `.env`, readable by you alone:

   ```sh
   git clone https://github.com/cmj0121/cardout.git && cd cardout
   install -m 600 /dev/null .env
   app=$(openssl rand -hex 24)
   cat > .env <<EOF
   CARDOUT_MODE=service
   CARDOUT_PUBLIC_URL=https://cards.example.com
   CARDOUT_HOST_BIND=127.0.0.1
   CARDOUT_PROXY_TRUSTED=172.16.0.0/12
   CARDOUT_TRUSTED_PROXY=172.16.0.0/12
   CARDOUT_SECRET=$(openssl rand -hex 32)
   CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
   CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
   CARDOUT_OWNER=<your email, verified on GitHub>
   CARDOUT_ADMINS=<your GitHub login>
   CARDOUT_DB_DRIVER=postgres
   CARDOUT_DB_DSN=postgres://cardout_app:$app@postgres:5432/cardout?sslmode=disable
   CARDOUT_APP_DB_PASSWORD=$app
   POSTGRES_PASSWORD=$(openssl rand -hex 24)
   EOF
   ```

   `CARDOUT_PROXY_TRUSTED` and `CARDOUT_TRUSTED_PROXY` take the Docker network's range: the host's proxy reaches the
   bundled Caddy from that network's gateway, and Caddy reaches CardOut from inside it. After the first start,
   `docker network inspect <project>_default` shows the range in use; set that one when it is not in `172.16.0.0/12`.
   For a proxy on another machine, set `CARDOUT_HOST_BIND` to the address it reaches, let a firewall admit only the
   proxy, and add the proxy's address to `CARDOUT_PROXY_TRUSTED`.

3. On a host with one CPU, also set `CARDOUT_CPUS` and `CARDOUT_PG_CPUS` to `1` or less. See
   [Host settings](#host-settings) for the memory limits.
4. Run `make up`, and point the TLS proxy at `127.0.0.1:8080` (see [Behind a TLS proxy](#behind-a-tls-proxy)).
5. Check what the server says about who may register what, and which GitHub user each admin is:

   ```sh
   deploy/compose.sh dc logs cardout-blue | grep -E 'registration:|admin pinned'
   ```

6. Sign in on the public URL as the owner, copy `CARDOUT_SECRET` to a place off the host, and set up the
   [nightly backup](../deploy/README.md#nightly-backup-of-the-compose-deployment).

### Known limits

- **`cardout_app` owns the tables.** Row-level security and the append-only audit log guard against mistakes in
  CardOut, not against someone who holds the database password: the owner of a table can switch both off.
- **`audit_log` and `activity` only grow.** CardOut never deletes from them. Watch `cardout_table_rows` (see
  [Metrics](#metrics)).
- **Sign-in asks for GitHub's `repo` scope by default**, which can also write. `CARDOUT_GITHUB_SCOPE=public_repo`
  or a GitHub App narrows it (see [GitHub sign-in](#github-sign-in)).
- **Dumps and backups are not encrypted** and not uploaded anywhere; the scheduled job is for systemd only, with no
  launchd twin.
- **Nothing checks for free disk space** before a dump, a backup or a restore.
- **The container limits are starting values**, not measured under load.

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

A non-GitHub host needs `git` installed on the server's machine, and must be on the public internet. In every mode the
server refuses a host that resolves to a private or reserved address, as `unsupported`, and logs
`git host refused: private address; set CARDOUT_GIT_PRIVATE=1 to read repositories on a private network`. Refused are:

- `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7` and `fec0::/10`;
- the reserved `192.0.0.0/24`, `192.0.2.0/24`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24`, `240.0.0.0/4`,
  `2001::/32` and `2001:db8::/32`;
- an IPv6 address that carries one of these IPv4 addresses (NAT64, 6to4, ISATAP).

`CARDOUT_GIT_PRIVATE=1` allows them, for a git server on your own network; `0` or unset refuses them, and any other
value stops the server at start. Loopback, link-local and cloud metadata addresses stay refused either way. With it
on, anyone who may add a repository can make the server connect to that network, so keep `CARDOUT_GIT_HOSTS` narrow.

The server keeps its fetch caches in the directory
given with `--data-dir`, `cardout-data` in the current directory by default, created readable only by its owner.
When the server cannot read a repository, the agent sends the rules it read itself, and no merge check is counted
until the server can read it again.

Every GitHub REST API call, from reading a repository to the GitHub App's installation tokens, pull requests and
commit statuses, goes to `https://api.github.com`. `CARDOUT_GITHUB_API_URL` points them elsewhere, mainly at a fake
GitHub in tests or at a GitHub Enterprise Server (`https://<host>/api/v3`):

| Variable                 | Value                                                    |
| ------------------------ | -------------------------------------------------------- |
| `CARDOUT_GITHUB_API_URL` | The REST API base; default `https://api.github.com`.     |
| `CARDOUT_GITHUB_URL`     | The web base sign-in uses; default `https://github.com`. |

Each must be an `http://` or `https://` URL with a host and no credentials, query or fragment, and a trailing `/` is
dropped; anything else stops the server at start and says why. `CARDOUT_GITHUB_API_URL` changes only the API;
[GitHub sign-in](#github-sign-in) sends people to `<CARDOUT_GITHUB_URL>/login/oauth/authorize` and exchanges their
code at `<CARDOUT_GITHUB_URL>/login/oauth/access_token`, so a GitHub Enterprise Server sets both.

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

### Data keys

Each workspace has a data key of its own, made when the workspace is created and stored wrapped with
`CARDOUT_SECRET` (prefixed with its format version, `v1:`). A repository's token is sealed with its workspace's data
key and bound to the workspace and the repository, so a token copied to another repository or workspace does not
open. Account tokens belong to people, not workspaces, and stay sealed with `CARDOUT_SECRET`. The GitHub App
installation linked to a workspace stores no secret. Deleting a workspace deletes its data key and its
repositories' tokens with it.

At each start, before it serves, the server brings the stored keys up to date and logs how many it changed, never
a key or a token: a workspace without a data key gets one, and a token stored by a version before data keys is
sealed again with its workspace's data key (the `default` workspace's after an upgrade). Without `CARDOUT_SECRET`
this waits for a start with it; a token the secret cannot open stays as it is, logged as unreadable.

To rotate `CARDOUT_SECRET`, start the server once with the new secret in `CARDOUT_SECRET` and the old one in
`CARDOUT_SECRET_PREVIOUS`. It opens the data keys and account tokens with whichever secret sealed them and seals
them again with the new one; repository tokens stay as they are, since only their data keys change. Then remove
`CARDOUT_SECRET_PREVIOUS`, read and removed from the environment like `CARDOUT_SECRET`.

```sh
CARDOUT_SECRET=<new secret>
CARDOUT_SECRET_PREVIOUS=<old secret>
```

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
| `CARDOUT_GITHUB_SCOPE`         | Optional: `repo`, the default, or `public_repo`. See below.                 |
| `CARDOUT_SECRET`               | Required: it seals the account tokens. Sign-in without it stops the server. |

The callback URL must match the one registered on the OAuth App exactly. Its default is
`http://127.0.0.1:<port>/auth/github/callback`, with the port of `--listen` (`http://[::1]:<port>/…` when the
server listens on `[::1]`). The server logs the URL it uses at start. Set `CARDOUT_GITHUB_CALLBACK_URL` only to
register another loopback name, such as `http://localhost:8080/auth/github/callback`. Outside service mode, either
way the URL must:

- be `http://`: the server serves no TLS, so an `https` callback stops it at start;
- name a loopback host (`127.0.0.1`, `localhost` or `[::1]`) and the `--listen` port, because sign-in is
  local-only, even in [public mode](#public-mode);
- have the path `/auth/github/callback`, with no query or fragment.

With a `--listen` that is not loopback, such as the compose container's `0.0.0.0:8080` in public mode, the server
skips sign-in with a warning and runs without it. In service mode the callback is on the public URL instead; see
[Sign-in in service mode](#sign-in-in-service-mode).

Outside service mode, `--listen` needs a fixed port with sign-in on: port `0` stops the server at start. Sign-in
always finishes on the callback's host, so a board opened at `http://localhost:8080` is sent to the sign-in page of
`http://127.0.0.1:8080` when you sign in; click **Sign in with GitHub** again there, and the board stays on that
host.

When you click **Sign in with GitHub**, GitHub asks you to authorize the app for the `repo`, `read:user` and
`user:email` scopes. `read:user` gives the board your login, name and avatar; `repo` lets the server read the
private repositories you import; `user:email` lets [service mode](#sign-in-in-service-mode) check the owner's
email. A sign-in lasts 7 days, and survives a restart of the server. A sign-in still in progress
does not: the server keeps it in memory for 10 minutes, so after a restart, or after 10 minutes, the board says the
sign-in link expired; start it again.

`repo` is broader than reading, but on an OAuth App nothing narrower reads a private repository: GitHub has no
read-only scope for them, and `public_repo` covers public repositories only (with write access too). The server
needs it to read the contents, branches and commits of the private repositories you import, and **From GitHub**
needs it to list them; its only writes with it are those of the [issue sync](api.md#issue-sync): comments, closes and,
where a repository sets [`github.issue_sync: all`](repo-rules.md#github-issue-sync), new issues.

`CARDOUT_GITHUB_SCOPE=public_repo` asks for `public_repo` instead of `repo`. A sign-in then reads no private
repository, so give each private one a token of its own or a GitHub App installation. It changes new sign-ins only: a
token stored before keeps `repo` until its user signs in again. Any value but `repo` and `public_repo` stops the server
at start.

To give the board less and still read private repositories, sign in through a GitHub App instead (see
[Sign-in with the App's client ID](#sign-in-with-the-apps-client-id)): GitHub ignores the scopes an App asks for, and
its user token reaches only what the App's permissions (read access to contents and metadata) and its installations
allow.

With sign-in on, the board loads your avatar from `https://avatars.githubusercontent.com`, the one outside address
its content policy allows. The policy also lets forms submit only to the server itself (`form-action 'self'`; the
OAuth consent page adds its client's loopback callback) and requires Trusted Types, so the board writes no markup or
script through a DOM sink such as `innerHTML`.

### Sign-in is identity, not access control

In standalone and public mode, sign-in names who works on the board. It does not decide who may:

- Reads stay open. Every `GET` under `/api/v1`, including the event stream, answers without a sign-in; only the
  repository list of **From GitHub** needs one.
- A write needs a sign-in only when it carries an `Origin` header, as every browser request does. A script or
  `curl` that sends no `Origin` writes without one, as the human `local`, whatever cookie it sends; that is the
  scripting path.
- The agent tools over `/mcp` and the skill install under `/skill/` have no sign-in.
- The session cookie, `cardout_session`, is sent to every server on the same host: browsers do not keep cookies
  apart by port, so another local server on `127.0.0.1` sees it. A page served from another port can also set one,
  signing your browser in to the board as an account of its choosing.

What keeps the board private is still that it answers only the local machine: standalone mode trusts every process
and every user account on it. Any local program can read the whole board and write as `local` over the API without a
session, even with sign-in configured. On a machine you share with other users, or where you run untrusted local
software, set `CARDOUT_REQUIRE_SESSION=1` (it needs GitHub sign-in; `0`, the default, keeps the rules above). Every
`/api/v1` request then needs the board's session, reads and writes alike, with or without `Origin`, and answers `401`
otherwise; `GET /api/v1/session` and the sign-in routes stay open. Scripts must then send a session cookie, and
`/mcp` and `/skill/` stay open to local agents, so the setting narrows the API, not the whole server. In
[service mode](#service-mode) every request needs a credential instead, and each workspace answers only its members
(see [Team service mode](#team-service-mode)); the setting has no effect there.

### Repositories from GitHub

**From GitHub**, a tab of the **Add repository** dialog (in **Repo setup**, and on an empty board), lists the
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
  repository imported from GitHub. Private ones stop reading until you link them again (see
  [A repository with no token](#a-repository-with-no-token)) or add a token to them in **Repo setup**.

Forgetting the token on the server does not revoke it at GitHub. To revoke it, open **Settings → Applications →
Authorized OAuth Apps** ([github.com/settings/applications](https://github.com/settings/applications)) and revoke
the app. Repositories linked to the account then stop reading, public and private alike, until you sign in again,
and the repository list of **From GitHub** sends you back to sign-in; signing in again authorizes the app afresh and
the linked repositories pick up the new token.

### When GitHub refuses the borrowed token

GitHub can revoke the token without telling the board: when the app is revoked as above, or when the same OAuth app
has issued too many tokens to your account (GitHub keeps about ten and drops the oldest). A repository linked to the
account then reads as unreadable with `repository unreadable: auth`, and its rules and merge checks wait, so passed
cards stay in `verifying`.

The board and **Repo setup** then explain this and show **Sign in to GitHub again**. It runs the usual GitHub
sign-in without signing out first, stores the account's new token and brings you back to the page you were on. The
server reads every repository linked to that account again right away: each one readable is `ok` again with its next
merge check scheduled, and one still unreadable shows its new error. Other reasons (`not_found`, `network`,
`rate_limited` and so on) do not offer a sign-in, since a new token would not help.

A repository with a token of its own that GitHub refuses points to **Repo setup** instead, to replace that token.
For a private repository the board must keep reading whoever signs in, give it a token of its own (a fine-grained
token with read access to its contents is enough): it does not depend on your sign-in.

### When the sign-in token expires

A sign-in through a GitHub App (see [Sign-in with the App's client ID](#sign-in-with-the-apps-client-id)) gets a
user token that GitHub expires after 8 hours, with a refresh token that lasts 6 months. The server stores both, and
when each expires, sealed with `CARDOUT_SECRET` like the token itself; neither ever appears in a response or the log.

- **Before it expires:** a repository that borrows the sign-in renews its token, at most 5 minutes before the end,
  with `POST /login/oauth/access_token` and `grant_type=refresh_token`, and keeps reading; nobody signs in again.
  GitHub voids a refresh token once used, so one account renews once at a time: requests that need it meanwhile
  wait and use the token that renewal stored.
- **When GitHub answers `401` anyway** (the token was revoked early), the repository's read renews it once and tries
  again.
- **When the refresh token is refused or has expired** (the App's authorization was revoked, or 6 months without
  use): the server drops it and logs `github refused the refresh token: sign in again`, and the repository reads as
  unreadable with `repository unreadable: auth`, as in
  [When GitHub refuses the borrowed token](#when-github-refuses-the-borrowed-token); signing in again stores a new pair.
- **When GitHub cannot be reached** for the renewal, a token not yet expired keeps working; an expired one reads as
  `repository unreadable: network` until the next check renews it.

A token that does not expire (sign-in on an OAuth App, or an App with **Expire user authorization tokens** turned
off) comes without a refresh token and is used as before. Repository reads, issue imports and issue sync renew the
token; the **From GitHub** picker and the App linking pages use the session's token as it is, and after it expires
they ask you to sign in again.

### A repository with no token

A repository with neither a token of its own nor a linked account reads GitHub without a token. For a private one
GitHub answers as if it did not exist, so it reads as unreadable with `repository unreadable: not_found`, its rules
and merge checks wait, and passed cards stay in `verifying`. A board brought over with `make import` is the usual
case: [the export file](#compose) has no tokens, so its private repositories arrive with none.

The board and **Repo setup** then explain that a private repository needs a token and show **Use my GitHub
sign-in**. The server first reads the repository with your sign-in's token; when that token cannot read it either,
nothing is linked and the board says why. Otherwise the repository is linked to your account, as if imported from
GitHub, and read again right away: readable, it is `ok` again with its next merge check scheduled, and a passed
card whose trailer has landed is marked `merged`. Importing it again with `POST /api/v1/github/import` links it
the same way. A repository with a token of its own is never linked; a
token that stopped working is replaced in **Repo setup** instead. Only a board session links a repository: agents
over `/mcp` have no tool for it, and the token is never shown, logged or returned.

Without GitHub sign-in the notice asks for an access token in **Repo setup** instead.

### A GitHub App instead of personal tokens

A workspace can read its repositories through a GitHub App installed on its account or organization, instead of a
token of its own or a member's sign-in. Register a GitHub App with read access to contents and metadata, and to
organization members when an organization installs it (and write access to issues for the
[issue sync](api.md#issue-sync), and read access to pull requests and write access to commit statuses for the
[rules file guard](#rules-file-guard)), set its **Setup URL** to
`<board origin>/github/app/setup` and its **Callback URL** to the sign-in callback above, and generate a private key.
Then set all three variables together; some without the others stop the server and name the missing ones:

| Variable                        | Value                                                                       |
| ------------------------------- | --------------------------------------------------------------------------- |
| `CARDOUT_GITHUB_APP_ID`         | The App's numeric id.                                                       |
| `CARDOUT_GITHUB_APP_KEY`        | The App's PEM private key; `\n` stands for a line break. Removed once read. |
| `CARDOUT_GITHUB_APP_KEY_FILE`   | Instead of the key: the path of its `.pem` file. Not with the key itself.   |
| `CARDOUT_GITHUB_WEBHOOK_SECRET` | The App's webhook secret. Removed once read.                                |

The key file is read once at start, like the key. With docker compose, mount it in a `compose.override.yaml` in the
repository root (git ignores it, and `make up` picks it up) and point the variable at the path inside the container:

```yaml
services:
  cardout-blue: &app-key
    volumes:
      - ./secrets/github-app.pem:/run/secrets/github-app.pem:ro
  cardout-green: *app-key
```

```sh
CARDOUT_GITHUB_APP_KEY_FILE=/run/secrets/github-app.pem
```

The container runs as uid 10001, so give the file to that user and no one else:
`sudo chown 10001 secrets/github-app.pem && sudo chmod 0400 secrets/github-app.pem`. An unreadable file stops the
server and names the variable, and one its group or others may read starts it with a warning to `chmod 600` it.
`.dockerignore` keeps `secrets/` and `compose.override.yaml` out of the image build.

Linking checks the installations of the person who links it, so GitHub sign-in must use the App's own client ID and
secret (`CARDOUT_GITHUB_CLIENT_ID`, `CARDOUT_GITHUB_CLIENT_SECRET`). An owner or admin opens **Repo setup → Members →
GitHub App** and chooses **Install or link the GitHub App**: GitHub installs it, sends the browser back to the board
with a one-time state bound to that session and workspace, and the board links it once that person's own sign-in
reaches the installation and they administer the account it is on. A state that expired, was used, or belongs to
another session or workspace, and an installation the person cannot reach, link nothing (`forbidden`). One
installation serves one workspace: linking it to a second answers `conflict`.

A linked installation reads every repository it covers, while GitHub lists an installation to anyone who reaches
just one of them, so reaching it is not enough. Linking needs:

- **An organization's installation:** an active admin of that organization
  (`GET /user/memberships/orgs/{org}` answers `state` `active` and `role` `admin`). A member, a billing manager, a
  pending invitation or an outside collaborator links nothing (`forbidden`), even with access to some of its
  repositories. When GitHub refuses to show the membership, the App likely lacks read access to organization
  members, and the link is `forbidden` too.
- **A user's installation:** that user, signed in.
- **Any other account,** such as an enterprise: nobody; link its organizations' installations instead.

A repository the installation covers then reads its rules, commits and issues with a short-lived installation token,
kept in memory only and never stored, logged or returned. One it does not cover falls back to its own token, then to
a sign-in it borrows; a sign-in is only borrowed while its account is a member of the repository's workspace (or of
a default workspace that has no members), and on a server with several workspaces a workspace that linked an
installation borrows none.

#### Sign-in with the App's client ID

With both the App and GitHub sign-in set, the server asks GitHub for the App (`GET /app`, with the App's JWT) at
start and compares its `client_id` with `CARDOUT_GITHUB_CLIENT_ID`. Sign-in on a separate OAuth App (an `Ov23…` client
ID) signs people in, but its token reaches none of the App's installations, so no workspace could ever link one and
repositories would keep falling back to borrowed sign-ins.

- **Another client ID:** the server does not start. The error names both client IDs by their prefixes and this
  section; set `CARDOUT_GITHUB_CLIENT_ID` to the App's **Client ID** and `CARDOUT_GITHUB_CLIENT_SECRET` to a client
  secret generated on the App's settings page, add the sign-in callback to the App's **Callback URL**, and restart.
- **The App's own:** the server starts and logs `GitHub sign-in uses the GitHub App's client ID`.
- **GitHub not reachable** (a network error, a 5xx, or a refused JWT): the server starts with one `WRN`, and checks
  again, at most once a minute, when an owner or admin opens **Repo setup → Members → GitHub App**. A mismatch found
  then is logged as an error.

That section shows the result: on another client ID, the steps above and no install button; on a workspace with no
installation linked yet, the steps to install and link it.

#### Webhooks

Set the App's **Webhook URL** to `<board origin>/webhooks/github`, its secret to `CARDOUT_GITHUB_WEBHOOK_SECRET`, and
subscribe it to **Push** and **Pull request** events. A push to a repository's default branch (or its
`git.default_branch`) then starts that repository's merge check at once, so a card whose trailer landed turns
`merged` within a minute instead of at the next polling check. The polling check stays as the fallback, every
`merge.interval_minutes`. A pull request opened, synchronized, reopened or retargeted to another base branch gets its
`cardout/guard` status (see [Rules file guard](#rules-file-guard)).

- The server takes a webhook only when `X-Hub-Signature-256` is the HMAC-SHA256 of the raw body under the secret,
  compared in constant time; a missing or wrong signature, or only the SHA-1 `X-Hub-Signature`, answers `401` and
  starts nothing. A body over 1 MiB answers `413`. A signed delivery is never rate limited; past 600 webhooks a
  minute with a bad signature from one address (read through the trusted proxies in service mode), that address gets
  `429` with `Retry-After` instead of `401`, and past 3000 a minute from all addresses together, every address does.
- Each `X-GitHub-Delivery` id is taken once in 24 hours: a replay answers `200` `duplicate` and starts nothing. The
  delivery id is not covered by the signature, so the SHA-256 of the signed body is recorded with it: the same body
  under a fresh delivery id is a replay too. Both are recorded only once the event was handled, so a delivery that
  failed with `500` is handled again when GitHub redelivers it.
- `X-GitHub-Event` is not signed either, so a payload must have the shape of the event it claims: a `push` needs
  `ref` and `after`, a `pull_request` needs `action` and a `pull_request` object. Any other answers `400` and starts
  nothing.
- A webhook is only a signal. It starts checks only for the repositories of the workspace its `installation.id` is
  linked to whose URL names the pushed repository; a copy of that URL in another workspace waits for its own
  installation's webhook or for polling. The check reads the commits from GitHub itself with the installation token
  and counts only trailers that carry its own repository's hash, so nothing in the payload is trusted.
- `push` answers `202` `{"status": "accepted", "checks": n}`. `pull_request` with action `opened`, `synchronize` or
  `reopened`, or `edited` with `changes.base` (its base branch changed), answers `202`
  `{"status": "accepted", "guards": n}`, `n` being `1` when it set a status and `0` when the repository is not linked
  or the installation does not cover it; any other action answers `202` `{"status": "ignored"}`. A payload that is
  not JSON answers `400`. A GitHub call that fails answers `500` and leaves the delivery unrecorded, so GitHub's
  redelivery tries again; a rate limit also pauses the installation (see [Fair background work](#fair-background-work)).
- `ping` answers `200`; other events answer `202` and do nothing.

In service mode the path is open without the bearer token; in public mode it is open to remote peers while the App
is set. Locally, forward webhooks to the loopback listener with a tunnel.

#### Rules file guard

A pull request that changes `.cardout.yaml` or `.cardout.yml` changes the rules every agent follows, so it waits for
a human's review, whatever `agents.auto_merge` says. Two layers keep an agent from landing one:

| Layer  | Runs                                    | Does                                                      |
| ------ | --------------------------------------- | --------------------------------------------------------- |
| Skill  | In the agent, before it merges or lands | Reads the file list; never merges, blocks `rules_change`  |
| Server | On the App's `pull_request` webhook     | Sets the `cardout/guard` commit status on the head commit |

The skill layer always runs. The server layer runs only with a GitHub App and its webhook set: without them, the
skill's check is the only guard, and nothing on GitHub stops a merge.

Both layers judge the same way. A file the pull request changes, renames or renames away whose name, in any
directory and any case, is `.cardout.yaml` or `.cardout.yml` (`config/.CardOut.YML` counts) fails the guard. So does
a pull request with more than 3000 changed files, the most GitHub lists, since a rules file cannot be ruled out.
The server reads the head and the files from GitHub with the installation token, never from the payload, and sets
`cardout/guard` to:

- `failure`, naming the first rules file (with `+N` for more) and asking for a human review, or saying over 3000
  files changed;
- `success`, `No .cardout.yaml changed`, otherwise.

Each new push to the pull request sets the status again on the new head, and changing its base branch sets it again
on the same head, judged on the files it changes against the new base.

To make GitHub enforce it, add a branch protection rule (or a ruleset) for the default branch, turn on **Require
status checks to pass before merging** and add `cardout/guard` as a required check. It appears in the list once the
App has set it on one pull request. A pull request with a failing `cardout/guard` then cannot merge without a
bypass, through the button or the API.

The check applies to every pull request, including the ones a person opens to change the rules on purpose. Merge
those with a bypass: a repository admin merges with **Merge without waiting for requirements to be met** (leave
**Do not allow bypassing the above settings** off), or a ruleset names the people or teams allowed to bypass it.
Give the bypass only to people, never to the App or to the accounts agents use.

A card whose pull request the skill guard stops is blocked with cause `rules_change`, and shows on the Blocked page
under **Needs a decision**. Review the pull request, merge it on GitHub (with the bypass), and the merge check marks
the card `merged` on its own (see [A rules change waits for a human](lifecycle.md#a-rules-change-waits-for-a-human)).

#### Fair background work

The merge check and the issue sync run each workspace's repositories side by side, at most
`CARDOUT_WORKER_SHARE` (default `2`, at least `1`) merge checks, as many issue syncs and as many
[issue creations](api.md#creating-issues) per workspace at a time, so
a workspace with many or slow repositories holds only its own share and another's checks still run on time. A
check already running is not started twice; a webhook for it runs it once more afterwards. When GitHub answers an
installation token with its rate limit, that installation's repositories pause until the limit's
`Retry-After` or `X-RateLimit-Reset` passes, without calling GitHub, while every other installation and token goes
on.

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

```sh
CARDOUT_DB_DSN=cards.db bin/cardout serve
CARDOUT_DB_DRIVER=postgres CARDOUT_DB_DSN='postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable' \
  bin/cardout serve
```

The `--db` flag is gone: `cardout serve --db cards.db` is now `CARDOUT_DB_DSN=cards.db cardout serve`, or
`CARDOUT_DB_DSN=cards.db` in `.env`. The default file, `cardout.db`, is unchanged.

To use PostgreSQL, create an empty database and a user that may create tables in it, then point the server at it.
For service mode, make that user a role that is no superuser (see [A non-superuser role](#a-non-superuser-role)):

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
- The server keeps up to 10 connections open, 5 of them idle, closes one idle for 5 minutes and replaces one 30
  minutes old. The settings below change that; the leader lock holds one connection more.
- Writes to one repository take a lock on it, so they happen one at a time, as they do in the SQLite file. Writes to
  different repositories run in parallel. A write that waits more than 30 seconds for a lock gives up and answers
  `503` with the error code `busy`; retry it.

| Variable                   | Value                                                                            |
| -------------------------- | -------------------------------------------------------------------------------- |
| `CARDOUT_DB_MAX_OPEN`      | Most connections open; a whole number of 1 or more, default `10`.                |
| `CARDOUT_DB_MAX_IDLE`      | How many stay idle; from 0 to `CARDOUT_DB_MAX_OPEN`, default `5` or that number. |
| `CARDOUT_DB_CONN_LIFETIME` | The age at which one is replaced, such as `30m`, the default; `0` for no limit.  |

`serve`, `export` and `import` read them. A bad value stops the command; on SQLite a good one is ignored with a
warning.

Switching storage starts from an empty database: CardOut does not copy cards from SQLite to PostgreSQL. The server
does not back the database up before it upgrades the tables: take a backup first (see
[Backup and restore](#backup-and-restore)). `make up` does it for you, for the SQLite volume and the bundled
PostgreSQL.

To keep a board file as well, run `cardout export` with the old binary before you install the new one. Outside
Compose, the new binary's `cardout export` refuses the older schema until its `cardout serve` has migrated it (see
[Build from source](build.md)). `make export` runs inside the color that is serving, so it is unaffected.

Run one version of CardOut per database. A server whose built-in table version differs from the database's
reports not ready (see [Probes](#probes)), so a rolling upgrade across table versions is not supported: stop the
old servers, then start the new ones.

To upgrade to table version 6, stop the old server first. The new server upgrades the tables when it starts: on
SQLite it rebuilds the cards table while it holds the write lock, and on PostgreSQL it swaps the status constraint,
which locks the `cards` table briefly. Version 6 adds the `queued` status and moves every card an agent held while
`initial` to `queued`.

To roll back to an older release, move the database back to its table version first, because the older binary
reports not ready on a newer one. Stop the server, run `cardout migrate down-to <version>` with the same
`CARDOUT_DB_DRIVER` and `CARDOUT_DB_DSN` the server uses, then start the old binary. `cardout serve` still upgrades
the tables on start, so starting the newer binary again moves them back up. A release from before the `queued`
status has table version 5; going down to it moves every `queued` card back to `initial`. Version 7 adds the
cards' [agent and model](cards.md#agent-and-model) columns, which `down-to 6` drops along with their values:

```sh
bin/cardout migrate down-to 6
```

Version 15 adds workspaces: every repository moves into the `default` workspace, and a repository URL is unique
within its workspace. Nothing else changes: card keys and repository hashes stay as they were. `down-to 14` drops
the workspaces:

```sh
bin/cardout migrate down-to 14
```

Going down to 5 for a release from before the `queued` status:

```sh
bin/cardout migrate down-to 5
```

Version 5 adds the owner email of service-mode sessions; to roll back to a release from before it, go down to 4,
which drops only that column:

```sh
bin/cardout migrate down-to 4
```

A release from before [GitHub sign-in](#github-sign-in) has table version 3:

```sh
bin/cardout migrate down-to 3
```

Going down to 3 drops the GitHub accounts, the sessions and the link from imported repositories to the account, so
repositories imported from GitHub lose their token. Add a token again in **Repo setup** for each private one.

The current table version is 44. Versions from 8 on each add columns, a table or a policy, or rewrite stored values;
going down past one drops what it added, with its values. For a release from before version N, go down to N − 1. The
table names the versions up to 25 (see also [Workspaces](#workspaces)), 40, which takes the deactivations with it: a
deactivated user may sign in again after `down-to 39`, 41: `down-to 40` drops every repository's review, so follow
the order in [Reviewing new repositories](#reviewing-new-repositories) first, and 42 to 44, whose orders are below. On
a PostgreSQL that is not the bundled one, back the database up (`pg_dump`, see
[Backup and restore](#backup-and-restore)) before every upgrade, since `make up` does not dump it.

| Version | Adds                                                                               |
| ------- | ---------------------------------------------------------------------------------- |
| 8       | The GitHub issue a card was imported from.                                         |
| 9       | The sync of a card to its GitHub issue.                                            |
| 10      | The hash of the pick token handed to a card's holder.                              |
| 11      | The card a card's branch is stacked on.                                            |
| 12      | The cards a card depends on.                                                       |
| 13      | The coordinators' run reports.                                                     |
| 14      | Where a repository's rules came from, and whether `.cardout.yaml` was found on it. |
| 15      | Workspaces; every repository moves into `default`.                                 |
| 16      | The workspaces' members.                                                           |
| 17      | Row-level security on PostgreSQL (nothing on SQLite).                              |
| 18      | The GitHub user id of every account and member.                                    |
| 19      | Repository grants.                                                                 |
| 20      | Agent tokens.                                                                      |
| 21      | Home default rules sent with `repo_sync`.                                          |
| 22      | The goal verification of epics and stories.                                        |
| 23      | The member beside an agent in the rules log.                                       |
| 24      | Plans.                                                                             |
| 25      | The GitHub App installation linked to each workspace.                              |
| 40      | Everyone who signed in, whether they are deactivated, and the admins' user ids.    |
| 41      | Whether a CardOut admin approved each repository; every existing one is approved.  |
| 42      | A card's own agent, model and skills per step.                                     |
| 43      | Each repository's GitHub issue sync mode; every existing one is `linked`.          |
| 44      | Which cards wait for a GitHub issue to be created.                                 |

```sh
bin/cardout migrate down-to 7
```

**Upgrading to version 42, and going back.** Version 42 comes with [steps](repo-rules.md#steps). An older release does
not know `agents.steps` and refuses a file that has it, so upgrade every server that reads the file first, and only then
set steps in a repository's `.cardout.yaml` or in a home file. To go back to a release before version 42, follow the
order for version 43 below too:

1. While this release still runs, take `agents.steps` out of every repository's `.cardout.yaml` and every home file.
   Left in either, it fails every `repo_sync` on the older release.
2. Run `repo_sync` for each repository, so the server stores the rules and the home defaults without it.
3. Stop the server and run `cardout migrate down-to 41` with this release's binary. It drops the steps set on the cards
   themselves.
4. Start the older release. It refuses a board file exported by this one in which a card has steps or a repository has
   rules; export again with the older release instead.

**Upgrading to version 43 or 44, and going back.** These versions come with the
[GitHub issue sync modes](repo-rules.md#github-issue-sync). An older release does not know `github.issue_sync` and refuses
a file that has it, so upgrade every server that reads the file first, and only then set the key. To go back to a release
before version 43:

1. While this release still runs, take `github` out of every repository's `.cardout.yaml` and every home file. Left in
   either, it fails every `repo_sync` on the older release.
2. Run `repo_sync` for each repository, so the server stores the rules and the home defaults without it. That puts each
   repository back on `linked`, the only mode the older release has: cards waiting for an issue get none, and what
   happened while a repository was `off` is not sent.
3. Stop the server and run `cardout migrate down-to 42` with this release's binary, or lower for an older release, once
   you have followed its order too. For a repository step 2 did not reach it does the same: waiting cards get no issue,
   and what happened while it was `off` is passed over. Issues already created stay linked to their cards.
4. Start the older release. It refuses a board file exported by this one in which a repository has rules; export again
   with the older release instead.

### A non-superuser role

On PostgreSQL, CardOut keeps workspaces apart with row-level security (see [Workspaces](#workspaces)). Its
migrations turn the policies on with `FORCE ROW LEVEL SECURITY`, so they also bind the role that owns the tables,
which is the role CardOut connects as. PostgreSQL never applies them to a superuser or to a role with `BYPASSRLS`,
though. So CardOut needs a role that:

- logs in, and is neither `SUPERUSER` nor `BYPASSRLS`;
- owns the database, so it may create tables in its `public` schema: the server creates and upgrades its tables at
  start as the role in `CARDOUT_DB_DSN`, and so owns them.

In service mode the server checks the role before it migrates anything, and refuses to start when the policies do not
bind it, or when it cannot tell. `CARDOUT_ALLOW_RLS_BYPASS=1` starts anyway with a warning; `0` or unset refuses, and
any other value stops the server in every mode. The other modes only log the warning.

**With Compose** the role is made for you. When the `postgres` service sets up a new `pg-data-19` volume, it creates
`cardout_app` with the password in `CARDOUT_APP_DB_PASSWORD` and gives it the database `cardout`. Connect as it:

```sh
CARDOUT_APP_DB_PASSWORD=<app password>
CARDOUT_DB_DSN=postgres://cardout_app:<app password>@postgres:5432/cardout?sslmode=disable
```

Pick a password with nothing to escape in a URL, such as one from `openssl rand -hex 24`. It has no default, and
`make up` refuses to start while it is unset or `change-me`, also when the volume exists already. Only the `postgres`
container gets the variable; CardOut has the password from the DSN. The administrator `cardout` (`POSTGRES_PASSWORD`)
is a superuser: keep it for `psql` and backups. `make up` refuses service mode on it too, unless
`CARDOUT_ALLOW_RLS_BYPASS=1`.

The volume is set up once, so a password changed in `.env` later must be changed in the database as well:

```sh
deploy/compose.sh dc --profile pg exec postgres psql -U cardout -d postgres -c '\password cardout_app'
```

**On a PostgreSQL of your own**, create the role and an empty database for it as a superuser, and name both in
`CARDOUT_DB_DSN`:

```sql
CREATE ROLE cardout_app LOGIN PASSWORD '<app password>' NOSUPERUSER NOBYPASSRLS;
CREATE DATABASE cardout OWNER cardout_app;
```

To check a role, `SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'cardout_app'` shows `f` for both.

### Backup and restore

A backup is the whole database: cards, activity, rules, members and grants, and also the agent tokens, sign-in
sessions, sealed repository tokens and workspace keys that [`cardout export`](#compose) leaves out. Keep it as private
as `CARDOUT_SECRET`, and keep that secret too: the sealed tokens in a backup open only with the secret, or the
previous one in `CARDOUT_SECRET_PREVIOUS`, of the server that wrote them. Keep the secret off the host and apart from
the backups: who has both has the tokens, and a lost host takes a secret kept only there with it.

With Compose, use `make backup` and `make restore`, on SQLite and on the bundled PostgreSQL alike (see
[With Compose](#with-compose)), and schedule them (see
[Nightly backup](../deploy/README.md#nightly-backup-of-the-compose-deployment)).

**SQLite.** The image has no `sqlite3`, so the `cardout` binary does it, with the same `CARDOUT_DB_DRIVER` and
`CARDOUT_DB_DSN` as the server:

```sh
cardout backup --file cardout-backup.db      # safe while serve runs
cardout restore --file cardout-backup.db     # stop serve first
cardout snapshot --dir snapshots --keep 5    # timestamped backup, the newest 5 kept
```

- `cardout backup --file <path>` copies the database with `VACUUM INTO`, one read transaction, so it runs while the
  server writes and does not take the leader lock. It writes a temporary file beside `<path>`, checks it with
  `PRAGMA integrity_check`, and only then puts it at `<path>`, mode `0600`. It refuses a `<path>` that already
  exists. `--file -` writes the backup to stdout, staged beside the database first.
- `cardout restore --file <path>` takes the leader lock without waiting, so it refuses while a server runs:
  `the server holds the database lock; stop it before restore`. It reads the backup once, into a temporary file
  beside the database, and checks that copy, the one it puts in place (`PRAGMA integrity_check`, a CardOut schema, a
  table version no newer than the binary's), backs the database it replaces up to
  `<db>.pre-restore-<time>`, removes that database's `-wal` and `-shm` files, and moves the backup into place.
  `--file -` reads the backup from stdin. A backup at an older table version is upgraded by the next
  `cardout serve`. To undo a restore, restore the `.pre-restore-` file the same way.
- `cardout restore --file <path> --replace-damaged` is for a damaged SQLite database, which plain `restore` cannot back
  up and so refuses to replace. Restore a healthy database without it, which keeps a checked backup. The flag checks the
  backup and takes the leader lock in the same way, but never opens the old database: it moves its files to
  `<db>.pre-restore-<time>.damaged`, with any `-wal`, `-shm` and `-journal` under the same name, and logs the paths.
  Keep them together; `sqlite3`'s `.recover` may still read rows from them. A step that fails is undone. If the command
  is killed midway, the database may be missing, or in place without its `-wal`: run the same command again before you
  start the server, as `cardout serve` would create an empty database or run on an incomplete one. The old files can then
  have two different `.damaged` times. SQLite ignores a `-wal` whose name does not match, without an error, so before you
  open the old database or run `.recover`, rename its `-wal`, `-shm` and `-journal` to the main file's name plus the
  suffix. If `<db>` is a symlink, the link is moved and the files it points to stay where they are. PostgreSQL refuses
  the flag as it refuses `restore`.
- `cardout snapshot` writes `cardout-<UTC time>.db` into `--dir` (default `snapshots`, beside the database; created
  `0700`) and removes all but the newest `--keep` (default 5) there. Without a database yet it does nothing.

**PostgreSQL of your own.** Use PostgreSQL's own tools; `cardout backup`, `restore` and `snapshot` refuse a
`postgres` driver, and `make backup` and `make restore` refuse a database on another host. `pg_dump` takes a
consistent copy while the server runs:

```sh
(umask 077; pg_dump -Fc --enable-row-security -d "$CARDOUT_DB_DSN" -f cardout.dump)
```

`--enable-row-security` lets `pg_dump` run as a role that the policies bind (see
[A non-superuser role](#a-non-superuser-role)). Without it, `pg_dump` stops with
`query would be affected by row-level security policy`. `pg_dump` sets no workspace, so the dump still holds every
workspace's rows.

To restore, stop every CardOut server, then restore into the database as the user the server connects with, so the
tables keep their owner and the row-level security between workspaces stays in force:

```sh
pg_restore --clean --if-exists --no-owner -d "$CARDOUT_DB_DSN" cardout.dump
```

#### With Compose

```sh
make backup FILE="$HOME/cardout-backup.dump"     # while CardOut runs; .db by convention on SQLite
make restore FILE="$HOME/cardout-backup.dump"
```

`make backup` writes `FILE` mode `0600`, and only once it is complete. On PostgreSQL it is a `pg_dump -Fc` archive,
read back to the end before it counts; the `postgres` service must be running, and an empty database gives no backup.
Keep backups outside the repository. `.dockerignore` keeps `cardout-data/`, every `*.dump` and a `*.db` in the root out
of the image build, but a backup under another name, or a `.db` in another directory, goes to Docker with the build
context at the next `make up`.

It refuses:

- a `FILE` that already exists;
- a directory its group or others may write to, or that belongs to another user. A checkout made with umask `002` is
  one: run `chmod go-w .`, or name a `FILE` in another directory;
- a `CARDOUT_DB_DSN` on another host or, in the bundled PostgreSQL, with another database name than `cardout`.

`make backup`, `make up`, `make rollback`, `make restore` and `put-back` (below) exclude each other. A backup waits up
to 15 minutes for its turn; the others stop at once with `nothing was changed`.

**Restoring SQLite.** `make restore` stops the colors, restores and starts the color that was serving. It leaves the
replaced database in the volume as `cardout.db.pre-restore-<time>`. On a new host, run `make up` once first: the restore
runs in the image it builds.

When the database in the volume is damaged, `make restore FILE=cardout-backup.db REPLACE_DAMAGED=1` passes
`--replace-damaged`, and the old files stay in the volume as `cardout.db.pre-restore-<time>.damaged`. If it fails or is
interrupted, the colors stay stopped: run it again before `make up`. When no color was running, as when it kept
restarting on the damaged database, none is started afterwards; the output says so, and `make up` starts it.

**Restoring PostgreSQL.** `make restore` fills an empty database `cardout` and nothing else. It never drops or
overwrites one: when the database holds anything, it changes nothing and prints the commands that set it aside under
another name. It starts `postgres` when it is not running, checks the whole dump first, and restores it in one
transaction, as the role in `CARDOUT_DB_DSN`, which then owns all of it.

On a new host, with a new volume, the database is empty already. Check out the version that wrote the dump or a newer
one, put back `.env` with the same `CARDOUT_SECRET`, then:

```sh
make restore FILE="$HOME/cardout-backup.dump"
make up
```

Over a database in use, run `make restore` once, then the commands it prints. They look like this:

```sh
deploy/compose.sh dc --profile green stop cardout-blue cardout-green
deploy/compose.sh dc --profile pg exec -T postgres psql -U cardout -d postgres \
  -v ON_ERROR_STOP=1 -c 'ALTER DATABASE cardout RENAME TO cardout_aside_<date>_<time>' </dev/null
deploy/compose.sh dc --profile pg exec -T postgres createdb -U cardout -O cardout_app cardout </dev/null
make restore FILE="$HOME/cardout-backup.dump"
make up
```

When one of them fails, `put-back` gives the old database its name again:

```sh
deploy/compose.sh put-back cardout_aside_<date>_<time>
```

`put-back` drops only an empty `cardout` and refuses a restored one. To go back after a restore that worked, set the
restored database aside under a new name with the same `stop` and `ALTER DATABASE` commands, then run `put-back`.

A database set aside stays until you drop it, and takes as much disk as the one in use; nothing checks that there is
room for both. List them, and drop one you no longer need:

```sh
deploy/compose.sh dc --profile pg exec -T postgres psql -U cardout -d postgres -l </dev/null
deploy/compose.sh dc --profile pg exec -T postgres dropdb -U cardout cardout_aside_<date>_<time> </dev/null
```

**After data loss, stop the nightly backup first**, with `sudo systemctl disable --now cardout-backup.timer`. Once
CardOut runs on a new, nearly empty database, each night's backup is valid and pushes out an older one, until no good
one is left. Enable it again after the restore.

**Before an upgrade.** `make up` saves the database after the build and before the new version migrates it, and stops
with the running version left in place when it cannot:

| Database               | The copy                                                                                |
| ---------------------- | --------------------------------------------------------------------------------------- |
| SQLite                 | `/data/snapshots/cardout-<UTC time>.db` in the `cardout-data` volume.                   |
| The bundled PostgreSQL | `cardout-<UTC time>-schema<N>.dump` in `CARDOUT_SNAPSHOT_DIR` on the host, mode `0600`. |
| A PostgreSQL elsewhere | None. Run `pg_dump` yourself before every upgrade.                                      |

The newest `CARDOUT_SNAPSHOT_KEEP` (default 5) are kept. On PostgreSQL the copy is also taken when CardOut is
stopped; only a database without tables yet has none. These copies are on the same host as the data, so they do not
replace a backup. For a PostgreSQL elsewhere `make up` warns that it takes no copy only while a color is running; with
CardOut stopped it migrates the database without a word.

`CARDOUT_SNAPSHOT_DIR` defaults to `./cardout-data/snapshots`, which `make up` creates for you alone. One of your own
must belong to you and not be writable by its group or others (`chmod 700`). Its dumps stay out of the image build by
their name, wherever it is.

A PostgreSQL dump restores with `make restore FILE=<dump>` as above. A SQLite snapshot is copied out of the volume
first:

```sh
(umask 077; deploy/compose.sh dc run --rm --no-deps -T --entrypoint cat cardout-blue \
  /data/snapshots/<name>.db > snapshot.db)
make restore FILE=snapshot.db
```

## Team service mode

One server in [service mode](#service-mode) can hold several teams. Each team works in a workspace: its own
repositories and cards, its own members and their agent tokens, kept apart from every other workspace's. A server
that never creates a second workspace keeps working as it did for its one owner (see
[Upgrading from a single-owner server](#upgrading-from-a-single-owner-server)).
[Architecture](architecture.md#workspaces) shows how the pieces fit together.

| Piece                                     | What it is                                                             |
| ----------------------------------------- | ---------------------------------------------------------------------- |
| [Workspace](#workspaces)                  | Repositories and cards; `default` always exists, more need PostgreSQL. |
| [Roles](#members)                         | `owner`, `admin`, `member` or `viewer`, per workspace.                 |
| [Grants](#grants)                         | `read` or `write` on single repositories, for members and viewers.     |
| [Agent tokens](#agent-tokens)             | A member's own bearer tokens for MCP and the API, in one workspace.    |
| [OAuth](#clients-that-sign-in-with-oauth) | Claude Code signs in, picking workspace, repositories and access.      |
| [Plans, limits](#plans-and-rate-limits)   | Bounds on repositories, members and cards; requests per minute.        |
| [Runs](agents.md#several-repositories)    | One run works several repositories of the token's workspace.           |
| [GitHub App][app]                         | A workspace reads its repositories with its own App installation.      |
| [Public pages](#public-mode)              | A public repository's page lives at `/w/<slug>/r/<HASH>`.              |

[app]: #a-github-app-instead-of-personal-tokens

### Setting up a team

1. Run service mode with [GitHub sign-in](#sign-in-in-service-mode) on PostgreSQL (see [Storage](#storage)), under a
   role that owns its tables and is no superuser, so row-level security applies (see
   [A non-superuser role](#a-non-superuser-role) and the [Production checklist](#production-checklist)).
2. Name the CardOut admins in `CARDOUT_ADMINS`, and decide who may create workspaces with
   `CARDOUT_WORKSPACES_PER_USER`. At `0`, the default in service mode, only the listed admins may, and only the owner,
   the admins and the members you add may sign in. Above `0`, any GitHub account may sign in to create one, on the
   `free` plan. Add a self-hosted git host to `CARDOUT_GIT_HOSTS` first (see [Workspaces](#workspaces) and
   [Plans and rate limits](#plans-and-rate-limits)).
3. A signed-in account creates a workspace with `POST /api/v1/workspaces` (see [API](api.md#workspaces)), and owns it;
   the board has no control for it. A CardOut admin moves it to a larger plan when it needs one. Its new repositories
   wait for a CardOut admin unless `CARDOUT_REPO_REVIEW=0` (see
   [Reviewing new repositories](#reviewing-new-repositories)).
4. Its owners and admins register repositories, add members by GitHub login in **Repo setup → Members**, and give
   members and viewers repositories in **Repo setup → Access** (see [Web board](board.md)). With a GitHub App
   configured, they link its installation in **Repo setup → Members → GitHub App**, so the workspace reads its
   repositories without anyone's personal token (see
   [A GitHub App instead of personal tokens](#a-github-app-instead-of-personal-tokens)).
5. Each member connects their agent: `claude mcp add --transport http cardout <public URL>/mcp`, then `/mcp` in
   Claude Code to sign in and choose the workspace, repositories and access (see
   [Clients that sign in with OAuth](#clients-that-sign-in-with-oauth)); or an agent token from the board's
   **Tokens** tab, sent as `Authorization: Bearer`.
6. An agent then works the workspace's cards, of one repository or several in one run, each in its own local clone
   recorded in `~/.config/cardout/repos.yaml` (see [Agents](agents.md#several-repositories) and
   [Local clones](agents.md#local-clones)).

### Upgrading from a single-owner server

Upgrade as for any release (see [Storage](#storage)): back up the database, stop the old server, start the new
binary or image; `cardout serve` runs the migrations up to the current table version on start. The board works as before
while `default` is the only workspace:

- Every repository and card moves into the `default` workspace. Card keys, repository hashes, branches, commit
  trailers and pull requests stay as they were, and so does the merge check.
- `default` goes on the `unlimited` plan, so an upgraded server is never over a limit.
- The owner (`CARDOUT_OWNER`) owns `default` and signs in as before; `CARDOUT_TOKEN` still reaches everything, works
  in `default`, and writes as the owner. The board shows no workspace switcher and keeps its URLs while `default` is
  the only workspace.
- Agents keep working: a skill that names a single `repo` works as before, and so do the `/api/v1/...` routes, which
  are `default`'s. Re-install the skill to get runs over several repositories (see [MCP](mcp.md#skill-version)).
- OAuth access tokens issued before version 20 were sessions; they end with the upgrade, and the agent signs in
  again with `/mcp`. Sessions from before owner emails (version 5) end too.
- Rate limits are on by default (600 requests per minute per credential); raise `CARDOUT_RATE_LIMIT_TOKEN` for a
  heavy script, or set it to `0`. Outside service mode, clients trusted as local are never limited.
- Repositories keep reading with their own token or a linked sign-in, and no GitHub App is needed. A sign-in is
  borrowed only while its account is a member of the repository's workspace, or `default` has no members; once you
  add members to `default`, give a private repository linked to a non-member's sign-in a token of its own, or link a
  GitHub App installation.
- Standalone and public mode are unchanged: everyone the server lets in owns `default`.

Before you create a second workspace or add a member, check the list in
[Setting up a team](#setting-up-a-team): PostgreSQL with a non-superuser role, `CARDOUT_GIT_HOSTS` for any host
other than `github.com`, and `CARDOUT_WORKSPACES_PER_USER` for who may sign in. On SQLite the server stays
single-workspace, but its owner may still add members to `default` and grant them repositories.

To roll back, stop the server and run `cardout migrate down-to <version>` for the older release (see the table in
[Storage](#storage)); `down-to 14` removes workspaces altogether. Going down drops what each version added, so do it
before the workspace has members, grants or agent tokens you want to keep.

## Workspaces

A workspace holds repositories, for a team or an organization. Every server has the `default` workspace, which
owns every repository from before workspaces and every one registered without naming another. A signed-in GitHub
account creates more with `POST /api/v1/workspaces` (see [API](api.md#workspaces)) and becomes their owner; the
board then shows a workspace switcher, and its URLs name the workspace shown (`#/w/<slug>/board`). A server with
only `default` shows no switcher and keeps its URLs.

More than one workspace needs PostgreSQL: on SQLite, creating one answers `conflict`. Two settings, read from the
environment or `.env` like the others:

| Setting                       | Value                                                                               |
| ----------------------------- | ----------------------------------------------------------------------------------- |
| `CARDOUT_WORKSPACES_PER_USER` | How many workspaces one account may own; default `0` in service mode, `3`           |
|                               | elsewhere. `0` leaves creating them to the logins listed in `CARDOUT_ADMINS`.       |
| `CARDOUT_GIT_HOSTS`           | Comma-separated hosts a repository URL may name once workspaces are shared; default |
|                               | `github.com`.                                                                       |

While the server has more than one workspace, and for any repository registered outside `default`, a repository
URL (from the board, the API or `repo_register`) must name one of `CARDOUT_GIT_HOSTS`; another host answers
`invalid`, naming the hosts allowed, before the server reads anything from it. A workspace import is held to the
same hosts, and a repository outside `default` whose host is not allowed, such as one imported before the import
checked it, is marked unreadable with that reason instead of read. That keeps one workspace's members from pointing
the server at a host of their choice; one on a private network is refused besides (see
[Where your code is read](#where-your-code-is-read)). A server with only `default` keeps the usual URL rules, so a
self-hosted git server still works there; add its host to `CARDOUT_GIT_HOSTS` before creating a second workspace.
Paging through the GitHub API follows only links on the API's own host.

Each request works in one workspace: the board's from its URL (`/api/v1/w/<slug>/...`), an agent token's (an
OAuth access token too) in the token's own, and the bearer token's, and every agent's outside service mode, in
`default`. On PostgreSQL, version 17 adds row-level security to the repositories, cards, activity, rules, rules log
and run reports: each request's transaction sets `app.workspace_id`, and PostgreSQL then hides every other
workspace's rows even from a query that forgets to filter them. The merge check and the issue sync list every
workspace's repositories and then work on each within its own. A superuser, or a role with `BYPASSRLS`, skips the
policies, so service mode refuses to start on one: give CardOut a role of its own that owns its tables, as
[A non-superuser role](#a-non-superuser-role) shows. SQLite has no row-level security and only `default`.

Version 16 adds the workspaces' members; `down-to 15` drops them, so do it only before creating a workspace.
`down-to 16` drops the row-level security.

### Members

Each workspace has members, each an `owner`, `admin`, `member` or `viewer`. Its owners and admins add a member by
GitHub login (see [API](api.md#members)): the server asks GitHub for the account's numeric user id and keeps that,
and the member sees the workspace from their next sign-in, with no step to accept. Members are known by that id, not
their login: a renamed account stays the same member, and whoever registers a login someone gave up does not
become a member. The login shown follows each sign-in. A workspace always keeps one owner, and admins manage
everyone but owners. A removed member's next request to the workspace answers `not_found`, and their open event
streams of it end.

Outside service mode everyone the server lets in owns `default`, as before; in service mode `default` has members
like any other workspace, with the owner (`CARDOUT_OWNER`) always among its owners.

Version 18 keeps the GitHub user id of every account and member. A member added before it gets their id when their
login next signs in, unless that login has meanwhile signed in as another account. `down-to 17` drops the ids; it
fails when a workspace holds two members of the same login (one renamed, one new).

### Grants

Owners and admins reach every repository of their workspace. A `member` or `viewer` reaches only the repositories
an owner or admin granted them, each `read` or `write` (see [API](api.md#grants)); a viewer only reads. Every other
repository is left out of what they list, search, count, export and stream, and answers `not_found`. A grant is read
on every request, so one taken back is gone from the next. Event streams are kept apart per workspace and capped
per workspace and member, so one workspace's streams neither reach nor crowd out another's.

Version 19 adds the grants; `down-to 18` drops them.

### Agent tokens

Each member creates their own agent tokens on the board's **Tokens** tab (see [API](api.md#agent-tokens)): a name,
read or write, every repository they reach or some of them, and a lifetime of 1 to 365 days (90 by default). The
token shows once; the server keeps only its SHA-256, compares it in constant time, and records when it was last used.
It reaches at most what its member reaches at each request, so a grant taken back, a demotion or a removal (which
revokes the member's tokens) applies at once, and its writes name the member beside the agent. An agent token is a
kind of its own: it is no board session, nor is a session's value a bearer credential.

Version 20 adds the agent tokens; `down-to 19` drops them, and ends the OAuth access tokens issued since.

### Goal verification

Version 22 adds the [goal verification](cards.md#goal-verification) of epics and stories. An epic or story whose
cards had all ended with one merged read `merged` before; the upgrade stores it as `merged`, so it stays merged and
is not verified again. `down-to 21` drops every stored verification outcome: each epic and story is derived from its
cards again, as before.

### Plans and rate limits

Every workspace is on a plan bounding its repositories, members and cards (see [API](api.md#plans)): a new one on
`free` (3 repositories, 1 member, 1,000 cards), `default` on `unlimited`. Version 24 adds the plans; `down-to 23`
drops them. CardOut admins define more plans and move workspaces between them; requests are limited per minute.
Each setting is read from the environment or `.env`:

| Setting                        | Value                                                                          |
| ------------------------------ | ------------------------------------------------------------------------------ |
| `CARDOUT_ADMINS`               | Comma-separated GitHub logins of the [CardOut admins](#cardout-admins); unset, |
|                                | the server's owner in service mode and nobody in local mode. Service mode      |
|                                | needs it while new repositories are reviewed, the default there.               |
| `CARDOUT_GRACE_DAYS`           | Days a workspace over its plan stays writable before it turns read only;       |
|                                | default `14`, `0` for none.                                                    |
| `CARDOUT_RATE_LIMIT_TOKEN`     | Requests per minute of one credential (agent token, bearer token or session's  |
|                                | account); default `600`.                                                       |
| `CARDOUT_RATE_LIMIT_WORKSPACE` | Requests per minute to one workspace, in service mode; default `3000`.         |
| `CARDOUT_RATE_LIMIT_IP`        | Requests per minute from one address without a credential; default `120`.      |

`0` turns a rate limit off. Each limit is a bucket that refills evenly over the minute, kept in the server's memory;
past it a request answers `429` with `Retry-After`. In service mode a request refused with `401` for a missing or
bad credential counts against its address too, so guessing tokens answers `429` once the address runs out. An IPv6
address shares one budget with the rest of its `/64`. Starting a GitHub sign-in (`/auth/github/login`) is held
tighter, to 20 a minute per address within that budget, and an address keeps at most 4 sign-ins in flight (its
oldest goes first), so one client starting sign-ins over and over never drops another's. The probes and the board's
own files are never limited, nor, outside service mode, is a local client: a loopback peer that does not ask for the
public URL's host and sends no forwarding header, while loopback is the owner (see [Public mode](#public-mode)). Behind
a trusted proxy (`--trusted-proxy`) an address is the last one the proxy adds to `X-Forwarded-For`. The admin routes
take only an admin signed in on the board, never the bearer or an agent token, and each admin action is written to
the audit log (see [Audit log](api.md#audit-log)).

### CardOut admins

A CardOut admin looks after the whole server: its [plans](#plans-and-rate-limits) and, in service mode, its users,
repositories and workspaces, which they read, whose users they deactivate and whose new repositories they
[review](#reviewing-new-repositories) through the admin API (see [API](api.md#cardout-admins)). The admins are the
GitHub logins in `CARDOUT_ADMINS`, or the server's owner while that
is unset; with it set, the owner is an admin only when listed.

In service mode a listed admin may always sign in, as a member of no workspace too, and may create workspaces while
`CARDOUT_WORKSPACES_PER_USER` is `0`; the owner may then only when listed. Being an admin gives no access to
a workspace: its repositories and cards stay its members'.

A login can be renamed and then taken by someone else, so each listed login is pinned to one GitHub user id, kept in
the database, and only that user is the admin, whatever they are called later. The server asks GitHub for the id at
the first start that lists the login, and logs `admin pinned to a GitHub user id` with the `login`, the `user` id and
its `source`:

- **GitHub has no such account:** nobody is admin by that login, the server logs a warning, and a later start asks again.
- **GitHub does not answer within 5 seconds, or refuses (a rate limit):** nobody is admin by that login, nor becomes one
  by signing in with it, the server logs an error naming the login, and a later start asks again. The account stored
  here under the login does not stand in: it may have been renamed since and its login taken by someone else.
- **An enterprise's managed user** (`name_shortcode`): GitHub may hide the account, so the server cannot tell a hidden
  login from a mistyped one. When GitHub shows no such account or does not answer, the account stored here under the
  login is pinned, or else the first one to sign in with it. Check the shortcode, which only your enterprise may hold,
  and compare the `user` id of that log line with the person's: a mistyped login is pinned to whoever first signs in
  with it.

Taking a login off the list drops its pin at the next start, and so ends their being an admin.

#### Deactivating a user

Deactivating a user shuts them out of the whole server at once, in every workspace:

- Their sessions end, and signing in again goes back to the sign-in page, which says the account is deactivated.
- Their agent tokens, OAuth access tokens included, answer `401`, and their open event streams and `card_wait` calls end.
- Repositories that borrow their GitHub sign-in read without a token. A public one goes on, and a private one turns
  unreadable, until its workspace gives it a token of its own, links its GitHub App installation, or links another
  member's sign-in in place of theirs. Reads without a token share one GitHub rate limit for the whole server (60
  requests an hour per address), so prefer a GitHub App or a repository's own token over leaving several without one.

Nothing is deleted: reactivating them brings back the tokens and the borrowed sign-in, and they sign in again for a new
session. Forgetting the GitHub token, or a new login on GitHub, does not get around it, as the user is kept by their
GitHub user id. They stay a member of their workspaces, also of one only they own, which is then without an active
owner; the user's detail names those and the borrowing repositories beforehand. The server's own bearer token
(`CARDOUT_TOKEN`) is not a user's and keeps working.

An admin and the server's owner cannot be deactivated: take an admin off `CARDOUT_ADMINS` first. Until the owner has
signed in once nobody can be, as the server does not know yet who the owner is. Signing a user out everywhere ends
their sessions alone.

Version 40 adds the users and the pinned ids, and lists everyone with an account or an agent token from before it;
`down-to 39` drops them, and with them every deactivation.

#### Reviewing new repositories

In service mode each new repository waits for a CardOut admin's approval before the server works with it.
`CARDOUT_REPO_REVIEW`, read from the environment or `.env`, is `1` there unless you set it to `0`; any other value stops
the server at start. Outside service mode the review is off, and a `1` logs a warning, as there is no admin panel to
approve from.

Someone must be able to approve, so with the review on and `CARDOUT_ADMINS` empty the server does not start, and
`make up` stops before it builds:

```text
repository review is on but CARDOUT_ADMINS is empty: no one could approve a repository; set CARDOUT_ADMINS=<login> or CARDOUT_REPO_REVIEW=0
```

An admin approves after signing in with GitHub. A server with only `CARDOUT_TOKEN` and no GitHub sign-in starts with a
warning, but nobody can approve there: set `CARDOUT_REPO_REVIEW=0`.

At start the server logs both settings as `registration: …`, with `workspaces_per_user`, `repo_review` and `admins`.

Every repository has one of three states, its `review`:

| State      | Meaning                                                                                          |
| ---------- | ------------------------------------------------------------------------------------------------ |
| `pending`  | It waits for an admin.                                                                           |
| `approved` | The server works with it. One from before version 41, or added while the review is off, is this. |
| `rejected` | An admin refused it. An admin can still approve it later; an approved one cannot be rejected.    |

A pending or a rejected repository is closed:

- **Nothing is read from its remote.** It is added without the read that otherwise comes first, so a mistyped URL or
  one the server cannot read shows only after the approval. The merge check and the webhooks leave it alone, **Refresh
  rules**, the issue import and `repo_sync` answer `not_approved`, and its read status stays `unknown`. Its cards'
  [issue syncs](api.md#issue-sync) wait, with no failed attempt, and go out once it is approved. Linking a
  member's GitHub sign-in to it stores the link without asking GitHub; the first read after the approval shows
  whether that sign-in reaches the repository. Only the **From GitHub** import (`POST /github/import`)
  still asks GitHub about it: once for every name it is given, with the member's own sign-in, also when that URL is
  already on the board as a pending or rejected repository, and it then stores the link. That tells the member the
  repository exists, and the server takes nothing from it.
- **It takes no new, queued or picked card.** Creating a card (a tree, an issue import and a conversion that wraps
  the card in a new one too), queueing one, unblocking one to `queued` and picking one answer `not_approved` (HTTP
  `423`), and `card_wait` leaves its cards out. A conversion that creates no card still works.
- **It is on no public page**, whatever visibility its rules give it.

The rest works: the board shows the repository and says why it is closed, its cards can be read, commented on and
closed, a card an agent already holds can still be finished, and it can be renamed or deleted. It counts towards its
workspace's plan.

**Who skips the review.** A repository a CardOut admin adds from the board, signed in, and one added with the
server's own bearer token (`CARDOUT_TOKEN`) are approved at once. Everyone else's waits, and so does one added with
an agent token or an OAuth access token, an admin's own included, as an agent acts without its person looking on.
Adding a repository still takes an owner or admin of the workspace.

**The ways in.** Each of these leaves the repository `pending` when it is reviewed:

| Way in                             | What it answers                                                              |
| ---------------------------------- | ---------------------------------------------------------------------------- |
| **Add repository** on the board    | Both tabs say beforehand that it will wait; the board then shows it waiting. |
| `POST /repos`                      | The repository with `review` `pending`, unread.                              |
| `POST /github/import`              | Each `created` repository with `review` `pending`.                           |
| `repo_register` (MCP)              | The repository with `review` `pending`, unread.                              |
| A first URL (`PATCH /repos/:hash`) | A repository without a URL has nothing to judge and is approved; it turns    |
|                                    | pending when it gets one.                                                    |
| Workspace import                   | See below; the file's own `review` is ignored.                               |
| `cardout import`                   | The file's `review` is kept: the operator's import asks nobody.              |

A [workspace import](#export-and-import-a-workspace) ignores any `review` in the file, so a file cannot carry an
approval in. A repository it adds with a URL waits, as one added by hand would. One it replaces keeps its state only
with the URL it had; with another URL it turns pending when the importer's repositories are reviewed, and also when
the replaced one was not approved. Its cards come in with it and stay closed with it. The preview names each state
before anything is written.

`cardout export` writes each repository's `review` into the `cardout-board` version 4 file (left out when approved),
and `cardout import` keeps it, so moving a server keeps every decision. A file of version 1 to 3 has none and comes in
approved.

**Approving.** An admin approves or rejects in the admin panel's **Repositories** tab (see
[Web board](board.md#cardout-admin-panel)) or with the admin API (see [API](api.md#cardout-admins)). Each decision is
a `repo.approve` or `repo.reject` row in the workspace's audit log and the server-wide one. Approving starts the
repository's first read in the background.

**What an approval covers.** One URL, the one the admin was shown: a decision sent for a repository that has another
URL by then answers `conflict` and changes nothing. A repository's URL cannot be changed once set, and the one way it
gets another is a workspace import that replaces it. That makes it wait again when the importer's repositories are
reviewed, or when it was not approved; an approved one replaced by a CardOut admin's own import, or by any import
while the setting is off, stays approved under the new URL. An approval says nothing of what is behind
the URL: the repository's content, its `.cardout.yaml` included, can change afterwards, so the
[limits on a rules file](repo-rules.md#the-file-format) still apply to an approved repository.

**With the setting off** a new repository is approved, but a stored state still applies: a repository that waits or
was rejected stays closed until an admin decides. Two changes still make a repository wait: one that is not approved
and has no URL gets its first URL, and a workspace import replaces one that is not approved with another URL. The
server remembers no rejected URL: once a rejected repository is deleted, its URL can be added anew, approved while the
setting is off and as a new request while it is on.

**Alerts.** Each change to `pending` sends the admins one [alert](#alerts) with the repository's URL and a link to the
admin panel. With no alert channel set, only the admin panel shows what waits.

**Before moving a server.** `cardout import` starts each card's issue sync after its last event, so comments and
closes that still wait for an approval never reach GitHub from the new server. Approve those repositories, or finish
their cards, before the export. The file does not say which cards wait for a GitHub issue
([`github.issue_sync: all`](repo-rules.md#github-issue-sync)) either, so let those be created first: on the new server
they get none.

**Going back to a release before version 41.** `down-to 40` drops every state, and `migrate down-to` does not warn
of it. The older release then treats a repository that waited or was rejected like any other: it reads it, queues
and picks its cards, sends the issue syncs that were held, and serves its public page when its rules say
`visibility: public`. Keep this order:

1. While this release still runs, list the waiting and the rejected repositories: the **Repositories** tab's
   filter, or `GET /admin/repos?review=pending` and `GET /admin/repos?review=rejected` (an empty `review=` lists every
   repository). The list is paged, 50 rows by default and 200 at most, so read on with `offset` up to `total`.
   Approve the ones that may be read, and have their workspaces delete the others.
2. Right before the stop, check again that nothing waits and nothing is rejected: `GET /admin/overview` answers
   `pendingRepos` `0` and `GET /admin/repos?review=rejected` answers `total` `0`. Members can add repositories between
   the listing and the stop.
3. Stop the server.
4. Run `cardout migrate down-to 40` with this release's binary.
5. Start the older release. It refuses a version 4 board file, so an export taken on this release does not import
   there.

Upgrading again marks every repository approved.

#### Alerts

In service mode the server can tell the admins, over Slack, Telegram or both, what they would otherwise have to look
up in the panel. Each event is one message to every channel set:

- an admin signs in (with no `CARDOUT_ADMINS`, the owner);
- a new user signs in for the first time (not someone with an account from before version 40);
- new repositories: one added on the board or the API, registered with the MCP tool `repo_register`, or created by a
  GitHub import or a workspace import, one message per import however many it brings;
- repositories that wait for [review](#reviewing-new-repositories), in place of the message above: each time one turns
  pending, also by getting its first URL or by an import that replaces it;
- a user is deactivated or reactivated, with the admin who did it;
- a workspace turns read only, over its plan past its grace period.

New users, new repositories, those that wait for review and workspaces turning read only wait 5 seconds for more of
their kind, which then go out
in the same message, so a burst of them neither floods the channel nor pushes the other events out of the queue. Each
message begins with the server's `--public-url`, to tell several servers apart. Logins, workspace slugs and repository
and agent names come from users, so each is in double quotes with no link, mention or bot command in it: an `http:` or
`https:` scheme reads `hxxp`, `://` reads `[:]//`, each dot or dot lookalike (such as `。`) `[.]`, `@` reads `[@]` and a
`/` that starts a word `[/]`. A review message reads
`N repositories wait for review in workspace "<slug>" by "<login>": <URLs>`, the URLs made inert the same way since the
name is the member's choice and can mislead, and names the member, never an agent's own name. Its second line,
`Review: <public URL>/#/admin/repos`, is the server's own and the one working link in it. A URL over 150 characters
is cut in the message, followed by `(cut from N characters)`; the admin panel shows the whole URL.

| Setting                        | Meaning                                                                      |
| ------------------------------ | ---------------------------------------------------------------------------- |
| `CARDOUT_ALERT_SLACK_WEBHOOK`  | The `https://` URL of a Slack incoming webhook                               |
| `CARDOUT_ALERT_TELEGRAM_TOKEN` | A Telegram bot's token, from @BotFather; needs `CARDOUT_ALERT_TELEGRAM_CHAT` |
| `CARDOUT_ALERT_TELEGRAM_CHAT`  | The chat id (such as `-1001234567890`) or `@channel` the bot posts to        |

They are read from the environment or `.env` only. The webhook URL and the bot token are secrets: the server removes
them from its environment at start, and they appear in no log line, error or API answer; a failed send is logged with
its channel and a reason (`refused`, `rate_limited`, `timeout` or `unreachable`) alone. A Telegram token without its
chat, or a chat without its token, a token not in @BotFather's `<bot id>:<secret>` form, or a webhook that is not
`https://`, stops the server at start. Outside service
mode they are off, with a warning. The admin panel's **Alerts** tab shows which channels are on and sends each a test
message with **Send a test** (see [Web board](board.md#cardout-admin-panel)).

The messages carry logins, workspace slugs and repository names and URLs, private repositories' too, so they leave the server
for Slack's or Telegram's: set a channel only where those may go.

Sending never holds a request up: messages wait in a bounded queue for one background sender, which gives each request
10 seconds, retries a failure twice, waits out a `429`'s `Retry-After` of up to 30 seconds, and drops a message it
cannot send, logged. A full queue drops the new event, logged with the count dropped at most once a minute. At stop
the sender gets up to 4 seconds, after the HTTP server and once the database is closed and the leader lock released,
to send what is left.

### Export and import a workspace

A workspace's owners and admins move it between servers themselves, from a hosted service to a self-hosted one or
back, without the server's operator: they export it on one server and import the file into a workspace on the other.
An export imported back into the workspace it came from, with replace (below), restores it. Copying a workspace
within one server is not supported: a repository hash belongs to one workspace, so a file whose hashes another
workspace on the same server holds is refused (`repository <hash> cannot be imported here`), with or without
replace, and the message does not say that another workspace holds it, let alone which.

- **Who.** The workspace's owners and admins, or everyone while sign-in is off, as everyone then owns the workspace.
  A member, a viewer and an agent token (an OAuth access token too) answer `forbidden`.
- **Where.** **Repo setup**'s **General** tab, after the plan: **Export workspace** downloads
  `cardout-<slug>-<date>.json`, and **Import workspace** takes such a file (see [Board](board.md)). Repo setup opens
  on a repository, so in a workspace with no repositories it goes back to the board: import into an empty workspace
  with the API, or on the server with `cardout import`.
- **API.** `GET /api/v1/export` and `POST /api/v1/import`, or `/api/v1/w/<slug>/export` and
  `/api/v1/w/<slug>/import` for a workspace other than `default` (see [Export](api.md#export) and
  [Import](api.md#import)).
- **The file.** The `cardout-board` version 4 file that `cardout export` writes, holding only this workspace's
  repositories, their rules and their cards with their activity. It has no tokens, sessions or other secrets, and no
  members, grants or installations. A read-only workspace is still exported, so it can move.
- **Dropped.** An import does not carry a card's pick, as the file has no pick token to release it with, nor its
  GitHub issue link, so the [issue sync](api.md#issue-sync) never comments on or closes an issue a file names: the
  cards keep their status, unheld and unlinked, and get no new issue. Rules that ask for an issue for each new card
  (`github.issue_sync: all`) come in as `linked` until the server reads the repository's `.cardout.yaml` on its default
  branch. Rules that make a repository public come in public, with a
  `repo.visibility` row (`source` `import`) naming the importer in the audit log.
- **Preview.** Picking a file runs a dry run (`dry_run=true`) that writes nothing: the repositories it adds and
  replaces with their card counts, the workspace's totals afterwards, or every reason it is refused. **Import** stays
  off while anything refuses it.
- **Replace.** A repository already in this workspace is refused unless replaced (`on_conflict=replace`), which
  deletes it here, its cards, activity and token included, and imports the file's. Replace needs the workspace's
  slug typed (`confirm=<slug>`, `default` for the default workspace); the board asks for it once **Replace the
  repositories that already exist** is ticked.
- **Review.** A `review` in the file is ignored. Where new repositories are
  [reviewed](#reviewing-new-repositories), one the import adds with a URL waits for a CardOut admin, and one it
  replaces keeps its state only with the URL it had; the preview shows each state.
- **Limits.** The import is refused whole, and writes nothing, when the workspace would then hold more repositories
  or cards than its plan allows (`quota`, see [Plans and rate limits](#plans-and-rate-limits)), when the workspace is
  read only, or when the file is over 50 MiB (`413 too_large`): import a larger file on the server with
  `cardout import`. Every repository goes to the workspace it is sent to, whatever `workspace` the file names.
- **Audit.** Each export, and each import but a dry run, refused or not, is a row in the workspace's
  [audit log](api.md#audit-log).

The file carries no token, so after the import each repository needs a way to read GitHub again. While the workspace
has no [GitHub App](#a-github-app-instead-of-personal-tokens) installation, every repository the import adds or
replaces carries `needsRelink`: the import's result lists them, each a link to its **Connection** tab, and the board
and the repository picker mark them. Set a token there, use **Use my GitHub sign-in** (see
[A repository with no token](#a-repository-with-no-token)), or link the GitHub App to the workspace; the server's
first successful read of the repository clears the mark. Until then a private repository reads as unreadable and its
merge checks wait.

The operator's [`cardout export` and `cardout import`](#compose), which `make export` and `make import` run,
differ as below. Both refuse a repository hash that another workspace holds.

|                | Workspace export and import                | `cardout export` and `cardout import`       |
| -------------- | ------------------------------------------ | ------------------------------------------- |
| Who            | The workspace's owners and admins          | The server's operator, on its host          |
| Run from       | The board or the API, with the server up   | The shell; import needs `serve` stopped     |
| Export holds   | One workspace                              | Every workspace on the server               |
| Import goes to | The workspace it is sent to                | Each repository's `workspace`, or `default` |
| Replace        | `on_conflict=replace` and `confirm=<slug>` | `--on-conflict=replace`                     |
| Preview        | A dry run first                            | None                                        |
| Plan limits    | Checked                                    | Not checked                                 |
| File size      | At most 50 MiB                             | No limit                                    |
| Re-linking     | `needsRelink` without a GitHub App         | Not marked                                  |
| `review`       | Ignored; set by this server                | Kept from the file                          |
| Audit log      | A row per export and import                | None                                        |

## Probes

Two endpoints tell a load balancer or orchestrator how the server is. Both answer `GET` and `HEAD`, and both are
reachable from other machines, with no credential, in [public mode](#public-mode) and [service mode](#service-mode).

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
MCP tool calls included, get up to 5 seconds to finish while the HTTP server shuts down, and the database closes,
releasing the leader lock. [Admin alerts](#alerts) still queued then get up to 4 seconds. Allow 15 seconds before a
hard kill: `deploy/compose.yaml` sets `stop_grace_period: 15s`, and with plain `docker run` pass `--stop-timeout 15` or
use `docker stop -t 15`, since Docker's default 10 seconds equals drain plus shutdown. The drain helps only behind a
load balancer that polls `/readyz`; the image's 30-second `HEALTHCHECK` will not notice it. In a terminal, Ctrl-C
waits out the drain; press it twice to skip it.

## One active process

One `cardout serve` process serves a database at a time. Each process takes the leader lock before it opens the
database and before it listens on `--listen`: `flock` on `<dsn>.leader.lock` for SQLite on Linux and macOS,
`pg_advisory_lock` on a dedicated connection for PostgreSQL. A second process started on the same database is a
standby: it waits for the lock with its `--listen` port closed, and with `--standby-listen` it answers `/healthz`
with `200` and `/readyz` with `503 {"status":"standby"}` on that address while it waits. When the active process
exits, or stops because its PostgreSQL lock connection was lost, a standby takes the lock, opens the database and
starts serving.

On Windows, SQLite takes no lock: nothing makes a second process wait, so it opens the same database file and is
not a standby. Never start a second `cardout serve` on the same SQLite file there.

Running two serving processes on one database is not supported. On PostgreSQL a short overlap is possible: the
lock is released when its connection ends, and the old process notices only at its next ping of that connection,
sent every 5 seconds with a 5-second timeout, so for some seconds it can still answer while a standby already
serves. In that time every write of the old process is refused with `503` (`busy`,
`this process is no longer the leader`); then it stops without a drain. Cards, sessions and tokens are in the
database, but the state below lives only in the memory of the serving process: it is not shared with a standby and
not handed over. A restart and a failover lose the same things, and none needs restoring by hand.

| In memory                 | After a restart or failover                                                              |
| ------------------------- | ---------------------------------------------------------------------------------------- |
| Live event streams        | The board's streams and `GET /mcp` streams close. The board reconnects by itself and     |
|                           | loads its data again; no change is replayed to a stream.                                 |
| MCP sessions              | Kept while used, and for 30 idle minutes. A request with an old `Mcp-Session-Id`         |
|                           | answers `404`; the client must initialize again. Agent tokens are stored and still work. |
| Pending GitHub sign-ins   | Kept for 10 minutes. The board says the sign-in link expired; start again. Finished      |
|                           | sign-ins are stored and survive.                                                         |
| OAuth authorization codes | Kept for 5 minutes. A code not yet traded answers `invalid_grant`; the client must       |
|                           | authorize again. Tokens already issued are stored and survive.                           |
| Pending App installs      | Kept for 10 minutes. Linking is refused; start the install again on the board. Linked    |
|                           | installations are stored and survive.                                                    |
| Installation tokens       | The next read through each installation asks GitHub for a new token and the              |
|                           | repositories it covers.                                                                  |
| GitHub cache and pauses   | The first read of each resource is a full request, not a conditional one, and a token    |
|                           | or installation paused by GitHub's rate limit asks GitHub again at once.                 |
| Issue create budget       | The count of [new issues](api.md#creating-issues) per token or installation starts at    |
|                           | zero. Cards already put off keep waiting until their time.                               |
| Rate-limit buckets        | Every bucket starts full.                                                                |
| `card_wait` slots         | Waiting calls end and the counts start at zero; the agent calls again.                   |
| `card_edit` questions     | Open questions end with nothing written, and the counts start at zero.                   |
| Background work           | Queued and running jobs are dropped. The merge check and the issue sync start again at   |
|                           | their next tick.                                                                         |
| Metrics counters          | The `cardout_*` counters start from zero.                                                |

## Metrics

`/metrics` serves [Prometheus](https://prometheus.io) metrics in the text format to `GET` and `HEAD`. It is always
on and answers loopback clients only, while loopback is the owner (see [Public mode](#public-mode)); others get `404`.
A scraper on the same machine
must send a `Host` of `127.0.0.1`, `localhost` or `[::1]` at the server's port, as a `127.0.0.1:8080` target does.
In [service mode](#service-mode) it answers any client that sends the bearer token, loopback ones included, and
`401` to the rest; in Prometheus, set the scrape job's `authorization` to the token with `credentials_file`.

| Metric                                   | What it measures                                                        |
| ---------------------------------------- | ----------------------------------------------------------------------- |
| `go_*`, `process_*`                      | The Go runtime and the process.                                         |
| `cardout_build_info`                     | Always `1`; labels `version` and `commit` name the build.               |
| `cardout_http_requests_total`            | Requests served, by `method`, `route` (route template) and `code`.      |
| `cardout_http_request_duration_seconds`  | Latency by `method` and `route`; excludes event streams and `GET /mcp`. |
| `cardout_sse_streams`                    | Open event streams.                                                     |
| `cardout_mcp_waiters`                    | MCP `card_wait` calls in progress.                                      |
| `cardout_merge_checks_total`             | Repo reads and merge checks by `result`: `ok`, `unreadable`, `error`.   |
| `cardout_draining`                       | `1` once the server has begun [stopping](#stopping), else `0`.          |
| `cardout_db_connections`                 | Connections of the database pool by `state`: `in_use`, `idle`.          |
| `cardout_db_max_open_connections`        | The most the pool opens (`CARDOUT_DB_MAX_OPEN`; 1 on SQLite).           |
| `cardout_db_wait_count_total`            | Times a query waited for a connection.                                  |
| `cardout_db_wait_duration_seconds_total` | Seconds queries waited for one. Rising: raise `CARDOUT_DB_MAX_OPEN`.    |
| `cardout_table_rows`                     | Rows of the tables that only grow, by `table`: `audit_log`, `activity`. |
|                                          | Read at most every 10 minutes; an estimate on PostgreSQL.               |
| `cardout_github_api_errors_total`        | Failed GitHub API requests by `class`: `rate_limited`, `unauthorized`,  |
|                                          | `not_found`, `server`, `network`, `other`.                              |
| `cardout_github_rate_limit_pauses_total` | Pauses begun on a GitHub rate limit.                                    |
| `cardout_admin_alert_failures_total`     | [Alerts](#alerts) given up, by `channel`: `slack`, `telegram`.          |
| `cardout_issue_creates_total`            | [Issue creates](api.md#creating-issues) by `result`: `created`, `found` |
|                                          | (an earlier try had worked), `failed` (one per card that records a      |
|                                          | failure), `held` (one each time a rate limit or the spent create        |
|                                          | budget puts a repository off).                                          |
| `cardout_issues_waiting`                 | Cards waiting for their issue where `github.issue_sync` is `all`; read  |
|                                          | at least once a minute.                                                 |

Requests refused by the loopback or `Host` checks are not counted, and neither is `/metrics` itself.

## Logs

The server logs to standard error, one line per event, in the format `CARDOUT_LOG_FORMAT` names (environment or
`.env`):

| `CARDOUT_LOG_FORMAT` | Output                                                                                  |
| -------------------- | --------------------------------------------------------------------------------------- |
| unset or `console`   | Human-readable lines, coloured on a terminal. The default.                              |
| `json`               | One JSON object per line (`level`, `time`, `message`, each field), for a log collector. |

Any other value stops `cardout` at start. `-v` adds debug lines in either format.

Every response carries an `X-Request-ID` header, and every line logged while serving that request (the `request`
line, a recovered panic, a refusal and each handler's own lines) carries the same value as `request_id`, so one
request's lines can be found together. In service mode the ID a peer in `--trusted-proxy` (or
`CARDOUT_TRUSTED_PROXY`) sends in `X-Request-ID` is kept, when it is 1 to 128 of `A-Z a-z 0-9 . _ : -`, so the
proxy's own logs line up with CardOut's; any other request, and every request outside service mode, gets a new
random ID. Background work (merge checks, the issue sync) serves no request and logs without one.

A panic in background work (a merge check, the first read of an imported repository, the issue sync, the workspace
settle loop, the signal and leader watches) does not end the process: it is logged as one `error` line,
`recovered a panic in a background goroutine`, with the fields `goroutine` (which work), `panic` and `stack`, and
the loop carries on at its next tick. A panic in the PostgreSQL leader lock's ping is the one exception: the lock
can no longer be confirmed, so it counts as a lost lock: the server logs the panic the same way, then stops without
a drain and exits non-zero, as when the lock's connection drops, so its supervisor starts it again.

## Running as a service

[`deploy/`](../deploy/README.md) has a systemd unit for Linux and a launchd LaunchAgent for macOS that run
`cardout serve` on `127.0.0.1:8080`, restart it when it fails and allow the 15-second stop. Its README has the
install, upgrade and uninstall steps, and a [service-mode](../deploy/README.md#service-mode) setup behind a TLS
proxy.

## Docker

The image runs CardOut in [public mode](#public-mode) by default. The board, `/api` and `/mcp` answer loopback
clients alone there, and requests from outside the container never arrive on loopback, so a container in public mode
cannot register repositories or add cards: it starts empty and stays that way. To use the board, the API and the
agent tools through a container, run it in [service mode](#service-mode).

Build and run it:

```sh
docker build -f deploy/Dockerfile -t cardout:dev .
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data cardout:dev \
  serve --listen 0.0.0.0:8080 --public-url http://localhost:8080
```

In service mode, pass the token from the host's environment. Without GitHub sign-in no admin can approve a
repository, so turn the [review](#reviewing-new-repositories) off:

```sh
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data -e CARDOUT_TOKEN -e CARDOUT_REPO_REVIEW=0 \
  cardout:dev \
  serve --mode service --listen 0.0.0.0:8080 --public-url http://localhost:8080
curl -H "Authorization: Bearer $CARDOUT_TOKEN" http://localhost:8080/api/v1/repos
```

The image's default command is `serve --listen 0.0.0.0:8080`, which needs `--public-url` to start. The image keeps
SQLite in `/data/cardout.db` (`/data` is a volume), runs as the user `cardout` (uid 10001) and ships `git` for
non-GitHub hosts. A bind mount in place of the volume must be writable by that user: run
`chown 10001:10001 <dir>` on the host first, or start the container with `--user` set to the directory's owner.

- **Port and `Host`.** The server accepts a `Host` of `127.0.0.1`, `localhost` or `[::1]` at the container's port,
  or the host of `--public-url`. Map host port 8080 to container port 8080, or set `--public-url` to the external
  origin requests arrive on; any other `Host` is refused. The image's `HEALTHCHECK` probes
  `http://127.0.0.1:8080/readyz`, so it assumes the server listens on 8080, and a container is healthy only while
  its database answers. `/readyz` stays open in service mode, so the check needs no token.
- **`--demo` is a smoke test only.** It seeds demo repositories and cards into an empty database, but none of them
  is public, so the sitemaps are empty and every `/w/<slug>/r/<hash>` and `/r/<hash>` answers `404`. Their remotes
  are on `example.invalid`, so the merge loop logs a fetch error for each of them; that is expected.
- **`/metrics`.** In public mode, requests from the host reach the container through Docker's NAT, not loopback, so
  they get `404`; read the metrics from inside the container, for example
  `deploy/compose.sh dc --profile green exec cardout-blue wget -qO- http://127.0.0.1:8080/metrics` (or `cardout-green`
  when that color is the one serving). In service mode, scrape it from the host
  with the bearer token.
- **GitHub sign-in only in service mode.** In public mode [sign-in](#github-sign-in) is loopback-only, so with the
  container's non-loopback `--listen` the server skips it with a warning; public mode stores no token, so
  `CARDOUT_SECRET` is optional. In service mode the board needs sign-in, with its callback at
  `<--public-url>/auth/github/callback`; the API and the agent tools take the token or an OAuth access token.

### Compose

The stack is `deploy/compose.yaml`, run with the repository root as its project directory, so `.env`,
`compose.override.yaml` and the volumes are the root's. For a compose command no make target covers, use
`deploy/compose.sh dc <args>` from the root: it is `docker compose` on that file with the root's override added.

`make up` is the way to start this stack. It builds `cardout:local`, starts Caddy on host port `CARDOUT_HOST_PORT`
(default 8080) and one CardOut
color, and waits until `http://127.0.0.1:<host port>/readyz` returns 200 before it prints the board URL
(`CARDOUT_PUBLIC_URL`, or `http://localhost:<host port>`). `make down` stops and removes the containers. It does not
pass `-v`, so the `cardout-data` and `pg-data-19` volumes stay, and the next `make up` still has the board. Both
remove orphan containers, such as the single `cardout` service of an older `compose.yaml`, which would otherwise keep
host port 8080. The proxy carries the `Caddyfile` checksum as a label, so `make up` recreates it after the `Caddyfile`
changes and leaves it running otherwise.

```sh
make up
make down
```

Caddy listens on port 8080, so it needs no extra capabilities. The image binary still has
`cap_net_bind_service`, and `cap_drop: ALL` refuses to exec that file. The proxy copies it onto a tmpfs and runs the
copy, which has no file capabilities, and keeps `read_only`, `cap_drop: ALL` and `no-new-privileges`. Caddy proxies
`cardout-blue` and `cardout-green`. `cardout-green` is the `green` profile, so a plain
`docker compose up` does not start both writers. Each process takes a leader lock before it opens the database and
before it listens on 8080: `flock` on `<dsn>.leader.lock` for SQLite, and `pg_advisory_lock` on a dedicated
connection for PostgreSQL. Until it holds the lock it listens only on 8081, where `/healthz` is 200 and `/readyz`
is 503. Caddy retries a closed 8080 for 40 seconds (`lb_try_duration`) and checks `/readyz` with `Host:
127.0.0.1:8080`, so a switch does not hand the client a 503 from the process that is not the writer. A request held
longer, as during a long migration, gets a `502`; `CARDOUT_READY_WAIT` does not change that. Caddy probes every
500 ms and drops a color after three failed probes in a row, so one slow answer does not take the only color away. It
forwards
the request `Host` with its port. The guard allows the listen port inside the container (`127.0.0.1:8080` or
`localhost:8080`), so `make up` probes with that `Host` even when `CARDOUT_HOST_PORT` is not 8080. A browser on
another published port needs `CARDOUT_PUBLIC_URL` set to that origin.

By default the port is published on `127.0.0.1`, so only the machine itself reaches it: a TLS proxy on the same host
does, other hosts do not. To let them in, set `CARDOUT_HOST_BIND` to the host address they reach, or to `0.0.0.0` for
every IPv4 address; an IPv6 literal such as `::1` works too. `make up` checks readiness on that address, and warns when
it is unset while `CARDOUT_PUBLIC_URL` is not loopback; behind a proxy on the same host, set it to `127.0.0.1` to say
that this is meant. `CARDOUT_HOST_PORT` stays the port number. Every service keeps its log in
Docker's `json-file` driver, rotated at 10 MB with three files kept.

Caddy trusts no peer by default: it sets `X-Forwarded-For` to the connecting address and `X-Forwarded-Proto` to the
scheme it received (`http`), and drops what the client sent. When another proxy terminates TLS in front of it, set
`CARDOUT_PROXY_TRUSTED` to that proxy's ranges, separated by spaces (for example `CARDOUT_PROXY_TRUSTED=10.0.0.0/8`).
Caddy then sets `X-Forwarded-For` to the client address alone: the rightmost entry that is not a trusted proxy (strict
mode), or the peer itself when it is not trusted. It passes a trusted peer's `X-Forwarded-Proto` through, so its
`X-Forwarded-Proto: https` reaches CardOut. CardOut believes it only from a peer in `CARDOUT_TRUSTED_PROXY` (the
Caddy container's network range), as before.

When a color is already running, `make up` builds again and starts the idle color with its restart policy set to
`no`. It waits for that color's `8081/healthz`. If that check fails, it removes the new color and leaves the
running one in place, and prints `make up: new version failed its healthcheck; the running version was left in
place`. If the check passes, it stops the old color. The old process drains, closes the database and releases the
lock. The new process then opens 8080. If that `/readyz` does not pass, `make up` prints `make up: new version did
not become ready; rolling back to the previous version` and rolls back on its own (see [Rollback](#rollback)): it
removes the new color, migrates the schema back to the version the previous color runs on, and starts that color
again. After a successful switch the new color's restart policy is `unless-stopped`. Before it starts the new color,
`make up` saves the database (see [Backup and restore](#backup-and-restore)). To go back after a switch that worked,
see [Rollback](#rollback).

Before it builds, `make up` stops, with nothing started or changed, when:

- `CARDOUT_DB_DRIVER` is `postgres` and `POSTGRES_PASSWORD` is unset or `change-me`, even when the DSN names a
  PostgreSQL elsewhere, since the bundled `postgres` service starts with it too;
- on the bundled PostgreSQL, `CARDOUT_APP_DB_PASSWORD` is unset or `change-me`, the DSN names another database than
  `cardout`, or service mode would connect as the superuser `cardout` (see
  [A non-superuser role](#a-non-superuser-role));
- in service mode, new repositories are reviewed and `CARDOUT_ADMINS` is empty (see
  [Reviewing new repositories](#reviewing-new-repositories));
- `CARDOUT_READY_WAIT` is not a whole number of 1 or more, or a CPU limit is more than the host has;
- a backup, or another `make up`, `make rollback` or `make restore`, is running.

It warns, and goes on, for each of `.env` and the files in `secrets/` that the group or others may read:
`make up: warning: .env is readable by other users; chmod 600 .env`.

If `make up`, `make import` or `make export` fails or is interrupted (Ctrl-C or `SIGTERM`), it puts things back
before it exits: it removes the new color, starts the color that was serving, and deletes the export's temporary
file. A second Ctrl-C does not cut that short. When the old color cannot be started again, it prints
`make: could not start the previous version again; run docker start <id>` and exits non-zero.

The colors run `serve --mode ${CARDOUT_MODE:-standalone} --listen 0.0.0.0:8080 --standby-listen 0.0.0.0:8081
--public-url ${CARDOUT_PUBLIC_URL:-http://localhost:8080} --demo=${CARDOUT_DEMO:-false}`, read from the environment
or from `.env` (`.env.example` lists them), so `make up` stays in public mode unless `CARDOUT_MODE` is set. Set
`CARDOUT_DEMO=true` for the smoke test above.

`make export FILE=board.json` writes one `cardout-board` version 4 JSON file from the running color. The file has
repositories, cards (activity, rank and stored status) and rules. Each repository outside the default workspace has a
`workspace` field with its workspace's slug; one in the default workspace has none. It has no tokens, sessions or
other secrets, and no members, grants or installations, and it is created mode `0600`. `make import FILE=board.json`
stops the colors, runs `cardout import` once, and starts the color that was serving. Each repository goes back to the
workspace its `workspace` names, or to the default one. Import never creates a workspace: a file naming one the
database does not have is refused with `unknown workspace <slug>; create it first`, and nothing is written. A version
2 file, from before workspaces, still imports into the default workspace, and so does a version 1 file, from before
goal verification: an epic or story whose cards had all ended with one merged comes in `merged`. Neither may carry
`workspace`. A version 3 file, from before each repository's `review` state, still imports with its repositories
approved; only version 4 may carry `review`, which `cardout import` keeps for each repository (`pending`, `approved`
or `rejected`; none means approved, and any other value refuses the file). A release from before agents could
[reply](mcp.md#replying) refuses a file in which a card's activity holds a `reply` event, with
`card <key> has activity kind reply`, version 4 or not. The numeric rules in the file must keep
the ranges `.cardout.yaml`
allows (for example `handleTimeMinutes` from 5 to 1440), `defaultBranch` must be `[A-Za-z0-9._/-]`, a card's `branch`
must be `[A-Za-z0-9._/-]` without a leading `-` or `..`, its `pr` an http(s) URL, and its `rank` within ±2^52. These are
looser than today's branch check, so a default branch such as `x..y` or a card branch such as `feature.lock` stored
by an earlier release still imports. Import refuses when a repository hash is already there, or a URL is owned by a
different hash in the same workspace, and names the conflict. `make import FILE=board.json ON_CONFLICT=replace`
deletes each repository whose hash is already present and imports it; a URL owned by a hash that is not being
replaced is still refused. A hash that already belongs to a different workspace is refused in both modes
(`repository <hash> belongs to workspace <a>, file says <b>`): replace never moves a repository between workspaces.
Replace drops stored tokens for those repositories, because the file has none. The same CLI on a host is
`cardout export --file` and `cardout import --file` (`--file -` is stdout or stdin). See [Build from source](build.md).
A workspace's owners and admins move their own workspace from the board instead (see
[Export and import a workspace](#export-and-import-a-workspace)).

To run [service mode](#service-mode), set `CARDOUT_MODE=service` and GitHub sign-in, the token, or both, in `.env`;
with neither the container refuses to start. With GitHub sign-in on, agents sign in with OAuth and the token is
optional; host-side `curl` and other clients that cannot sign in need the token. The board needs GitHub sign-in,
because a browser cannot send the bearer token: register an OAuth App whose callback is
`<CARDOUT_PUBLIC_URL>/auth/github/callback`, such as `http://localhost:8080/auth/github/callback` for use on the
host alone, and set its client ID and secret, `CARDOUT_SECRET` and `CARDOUT_OWNER`, your email verified on GitHub.
Any other `http://` public URL is refused, and an `https://` one with sign-in needs `CARDOUT_TRUSTED_PROXY`:

```sh
CARDOUT_MODE=service
CARDOUT_TOKEN=<64 hex characters, optional>
CARDOUT_PUBLIC_URL=https://cards.example.com
CARDOUT_TRUSTED_PROXY=172.16.0.0/12
CARDOUT_SECRET=<64 hex characters>
CARDOUT_GITHUB_CLIENT_ID=<the app's client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<the app's client secret>
CARDOUT_OWNER=<your email, verified on GitHub>
CARDOUT_ADMINS=<your GitHub login>
```

`CARDOUT_ADMINS`, or `CARDOUT_REPO_REVIEW=0`, is required (see
[Reviewing new repositories](#reviewing-new-repositories)).

Behind a TLS proxy, `CARDOUT_TRUSTED_PROXY` takes the comma-separated ranges the proxy connects from, such as the
Docker network's; compose cannot add `--trusted-proxy` only when it is set, so the server reads the variable in
service mode, and ignores it in public mode.

The container gets only the variables that `x-cardout.environment` in `deploy/compose.yaml` lists, which are all the
server reads, and not the whole `.env`: the passwords of PostgreSQL stay out of it, but for the one in the DSN. The GitHub
sign-in variables reach it in both modes. In public mode the container listens on `0.0.0.0`, so the server skips
sign-in with a warning; the client ID and secret must still be set together, and need `CARDOUT_SECRET`. It runs
with a read-only root filesystem (`/tmp` is a tmpfs, `/data` the volume), every Linux capability dropped and
`no-new-privileges`.

#### Host settings

`make`, the backup job and Compose itself read these from the environment or `.env`; the server never sees them.
Write them in `.env` as plain `KEY=value` lines, since the scripts read no `export`, `${VAR}`, escapes or values over
several lines.

| Setting                          | Default                    | What it is                                          |
| -------------------------------- | -------------------------- | --------------------------------------------------- |
| `CARDOUT_HOST_BIND`              | `127.0.0.1`                | The host address the port is published on.          |
| `CARDOUT_HOST_PORT`              | `8080`                     | The published port.                                 |
| `CARDOUT_PROXY_TRUSTED`          | none; shared: the gateway  | Space-separated ranges of a proxy before Caddy.     |
| `CARDOUT_MEM_LIMIT`              | `1g`                       | Memory of one color.                                |
| `CARDOUT_CPUS`                   | `2`                        | CPUs of one color.                                  |
| `CARDOUT_PIDS_LIMIT`             | `512`                      | Processes of one color, its `git` ones included.    |
| `CARDOUT_PG_MEM_LIMIT`           | `1g`                       | Memory of `postgres`.                               |
| `CARDOUT_PG_CPUS`                | `2`                        | CPUs of `postgres`.                                 |
| `CARDOUT_READY_WAIT`             | `60`                       | Seconds to wait for a new version's `/readyz`.      |
| `CARDOUT_SNAPSHOT_DIR`           | `./cardout-data/snapshots` | Where `make up` dumps PostgreSQL before an upgrade. |
| `CARDOUT_SNAPSHOT_KEEP`          | `5`                        | How many of those copies stay, on SQLite too.       |
| `CARDOUT_STATE_DIR`              | `./cardout-data/deploy`    | Where the record for `make rollback` is.            |
| `CARDOUT_COMPOSE_FILE`           | none                       | The parent file of a [shared project][shared].      |
| `CARDOUT_SUBNET`                 | `172.31.250.0/28`          | The subnet of CardOut's network there.              |
| `CARDOUT_GATEWAY`                | `172.31.250.1`             | That network's gateway.                             |
| `CARDOUT_PROXY_ADDRESS`          | `172.31.250.2`             | The fixed address of `proxy` in that network.       |
| `CARDOUT_IP_RANGE`               | `172.31.250.8/29`          | Where that network's other addresses come from.     |
| `CARDOUT_BACKUP_DIR`             | none, required by the job  | Where the [nightly backup][nightly] writes.         |
| `CARDOUT_BACKUP_KEEP`            | `14`                       | How many nightly backups stay.                      |
| `POSTGRES_PASSWORD`              | none                       | The password of the administrator `cardout`.        |
| `CARDOUT_APP_DB_PASSWORD`        | none                       | The password of `cardout_app`.                      |
| `CARDOUT_ALLOW_WEAK_PG_PASSWORD` | off                        | `1` lets `POSTGRES_PASSWORD` be `change-me`.        |

[nightly]: ../deploy/README.md#nightly-backup-of-the-compose-deployment
[shared]: #a-shared-compose-project

Both colors run while `make up` switches, so the host needs twice the limits of one. The proxy and the number of
processes of `postgres` have fixed limits. The defaults are starting values: watch `docker stats` under your own load.
Raise `CARDOUT_READY_WAIT` when a migration takes longer than a minute, since `make up` otherwise takes the new version
for failed; it also lengthens the waits for `/healthz`, for `postgres` and for the previous version after a failure.

`make up` also reads `CARDOUT_MODE`, `CARDOUT_PUBLIC_URL`, `CARDOUT_ADMINS`, `CARDOUT_REPO_REVIEW`,
`CARDOUT_ALLOW_RLS_BYPASS` and the two `CARDOUT_DB_*` that choose the database, for the checks above.

#### PostgreSQL in Compose

To use PostgreSQL, the `pg` profile adds a `postgres:19.0-alpine3.24` service. Set these in `.env`, then run `make up`:

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout_app:<app password>@postgres:5432/cardout?sslmode=disable
CARDOUT_APP_DB_PASSWORD=<app password>
POSTGRES_PASSWORD=<another password>
```

`make up` adds the `pg` profile only when `CARDOUT_DB_DRIVER` is `postgres` (the shell value wins over `.env`).
`make down` always includes that profile and the `green` profile, and still keeps the volumes.

Neither password has a default. `CARDOUT_APP_DB_PASSWORD` is the one in the DSN: it belongs to `cardout_app`, the role
CardOut connects as (see [A non-superuser role](#a-non-superuser-role)). `POSTGRES_PASSWORD` belongs to the
administrator `cardout`, a superuser. While either is unset or `change-me`, `make up` stops before it builds or starts
anything, exits non-zero and says what to set. The database must be named `cardout`, the one `make up`, `make backup`
and `make restore` dump and restore.

With a DSN on a PostgreSQL elsewhere, the `postgres` service starts all the same and `POSTGRES_PASSWORD` is still
needed; `CARDOUT_APP_DB_PASSWORD` and the database name are not checked.

For a throwaway local development database only, `CARDOUT_ALLOW_WEAK_PG_PASSWORD=1` (in the shell or `.env`) lets
`make up` start with `POSTGRES_PASSWORD` at `change-me` anyway, with a warning. It does not start postgres with no
password at all, and does not cover `CARDOUT_APP_DB_PASSWORD`. Any other
value, or none, keeps the refusal. Never set it on a server that
others use.

The profile keeps its data in the `pg-data-19` volume. PostgreSQL 18 and later keep data under
`/var/lib/postgresql/<major>/docker`, so the volume is mounted at `/var/lib/postgresql`.

### Rollback

There are two: `make up` undoes a switch that failed on its own, and `make rollback` goes back after one that worked.

#### When `make up` fails

The new color upgrades the tables as soon as it holds the leader lock, and the previous binary reports not ready on
a newer schema. So before a switch `make up` reads the schema version with the new image (`cardout migrate version`,
which neither migrates nor takes the lock), and when the new color does not become ready, or `make up` is
interrupted after the old color stopped, it undoes the switch and prints each step:

```text
make up: new version did not become ready; rolling back to the previous version
make up: rollback: removing the new version (cardout-green)
make up: rollback: migrating the schema down from version 34 to 33
make up: rollback: the schema is back at version 33
make up: rollback: starting the previous version (cardout-blue)
make up: rollback: the previous version (cardout-blue) is ready again
```

1. It stops and removes the new color, which releases the leader lock.
2. When the schema moved past the version read before the switch, it runs `cardout migrate down-to <version>` once,
   with the new image, since only the new binary holds the down migrations of the versions it added. Going down keeps
   every row written before the switch and drops only what the newer versions added. When the new color did not
   migrate, it prints `the schema is still at version <n>; nothing to migrate back` and skips this step.
3. It starts the previous container and waits up to a minute, or `CARDOUT_READY_WAIT` when that is longer, for its
   `/readyz`.

`make up` still exits non-zero, since the new version did not go live; the previous version serves. This works on
SQLite and PostgreSQL alike. When the schema version cannot be read before the switch, `make up` stops with `make
up: could not read the schema version; the running version was left in place` and does not start the new color.

**When the rollback fails.** If the schema cannot be read or migrated back, `make up` leaves the previous color
stopped, since it would only report not ready, and prints the steps to finish by hand:

```text
make up: rollback failed; the previous version is stopped and nothing serves. To finish by hand:
  1. deploy/compose.sh dc run --rm --no-deps -T cardout-blue migrate down-to 33 </dev/null
     (on SQLite, if that fails: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/<newest>.db)
  2. docker start <id>
See Rollback in docs/modes.md.
```

1. Read the error above the message, then run `migrate down-to` with the version it names. `cardout-blue` runs the
   newly built image, which holds the down migrations.
2. On SQLite, when the down migration fails, restore the snapshot `make up` took before the switch instead. List
   them with `deploy/compose.sh dc run --rm --no-deps --entrypoint ls cardout-blue /data/snapshots` and pick the newest.
   Rows written between that snapshot and the switch are lost, and the replaced database is kept as
   `cardout.db.pre-restore-<time>`. On the bundled PostgreSQL, restore the newest dump in `CARDOUT_SNAPSHOT_DIR`,
   which `make up` took before the switch, with `make restore FILE=<dump>` (see [With Compose](#with-compose)); on
   one of your own, your latest `pg_dump`.
3. Start the previous container with `docker start <id>` and check that
   `curl -H 'Host: 127.0.0.1:8080' http://127.0.0.1:8080/readyz` returns `{"status":"ready"}`. When the previous
   color does not become ready after the start, `make up` prints
   `the previous version (<color>) did not become ready; see Rollback in docs/modes.md`; check `docker logs <id>`
   for the schema version it expects.

#### Going back with `make rollback`

After each successful switch `make up` notes, in `rollback` in `CARDOUT_STATE_DIR`, the image and table version now
serving and the ones before them. It tags every build `cardout:<commit>` (`-dirty` with uncommitted changes) beside
`cardout:local`, and keeps the current and the previous tag. `make rollback` goes back to the previous one. Alone, it
changes nothing: it prints the plan and how to confirm it, and exits non-zero:

```sh
make rollback
make rollback CONFIRM=cardout:<commit>
```

With the previous image as `CONFIRM`:

1. It stops both colors. CardOut is down from here until step 3 is done.
2. When the previous version has an older table version, it runs `cardout migrate down-to <version>` with the current
   image. Rows written since the switch stay; what the newer versions added goes, with its values.
3. It tags the previous image `cardout:local`, starts it and waits up to `CARDOUT_READY_WAIT` seconds for `/readyz`.

It goes back one version only: afterwards there is no previous one until the next `make up`. The checkout stays as it
is, so check out the older commit as well, or the next `make up` builds and installs the newer version again.

It refuses, with nothing changed, when there is no record or no previous version in it, when the image is gone (such as
after `docker image prune -a`), and when others may write to the state directory or it belongs to another user
(`chown` it to yourself and `chmod 700` it, then check the record). `make up` writes no record into such a directory,
and says so in a warning.

**When the down migration fails**, CardOut stays stopped. The output names the newest copy `make up` took before an
upgrade and the commands that restore it: on SQLite a `cardout restore` of the snapshot in the volume; on the bundled
PostgreSQL the commands that set the database aside, then `make restore FILE=<dump>` (see
[With Compose](#with-compose)). For a PostgreSQL elsewhere there is no such copy: restore your own backup with
`pg_restore`. Rows written after that copy are lost. Then run the same `make rollback CONFIRM=…` again, which finds
the older table version and starts the previous image. An interrupted run is finished the same way.

### A shared compose project

On a host where one compose project already runs other services, CardOut can join that project instead of being one
of its own: the parent compose file includes `deploy/compose.yaml` with
[`deploy/compose.shared.yaml`](../deploy/compose.shared.yaml) over it, and `CARDOUT_COMPOSE_FILE` in CardOut's `.env`
names the parent file. In this shared mode `make up` runs the released images `ghcr.io/cmj0121/cardout:<version>` and
never builds the checkout, and the host can install a new release by itself when WUD sees one (see
[Automatic upgrades](../deploy/README.md#automatic-upgrades-of-a-shared-compose-project)). With
`CARDOUT_COMPOSE_FILE` unset or empty, nothing changes: CardOut is a project of its own, as above.

The examples use the checkout `/opt/cardout`, the parent file `/srv/docker-compose/all-in-one.yml` and the public
URL `https://cards.example.com`; put your own in their place.

#### Including CardOut

1. Give the checkout to root, as the [upgrade units](../deploy/README.md#automatic-upgrades-of-a-shared-compose-project)
   run its scripts as root, and let the group `docker` read `.env`, so that its members can still run
   `docker compose` on the parent file:

   ```sh
   sudo chown -R root:root /opt/cardout
   sudo chmod -R go-w /opt/cardout
   sudo chown root:docker /opt/cardout/.env
   sudo chmod 640 /opt/cardout/.env
   ```

   In shared mode `make up` expects the group to read `.env`, and warns only when others may
   (`chmod 640 .env`).

2. Add the shared-mode settings to `/opt/cardout/.env`, beside those of [service mode](#compose) and
   the alert channels, `CARDOUT_ALERT_SLACK_WEBHOOK` or `CARDOUT_ALERT_TELEGRAM_TOKEN` with
   `CARDOUT_ALERT_TELEGRAM_CHAT`:

   ```sh
   CARDOUT_COMPOSE_FILE=/srv/docker-compose/all-in-one.yml
   CARDOUT_MODE=service
   CARDOUT_DB_DRIVER=sqlite
   CARDOUT_PUBLIC_URL=https://cards.example.com
   CARDOUT_HOST_BIND=127.0.0.1
   CARDOUT_HOST_PORT=8090
   CARDOUT_SUBNET=172.31.250.0/28
   CARDOUT_GATEWAY=172.31.250.1
   ```

   Pick a `CARDOUT_HOST_PORT` no other service of the host takes, and a subnet no route of the host covers
   (`ip route`); see [The network](#the-network).

3. Create an empty `.env.image` once, only when there is none. The include reads it, and while it is missing every
   command on the parent file fails. `make up` writes it from then on; do not edit it.

   ```sh
   cd /opt/cardout
   [ -e .env.image ] || sudo install -m 0644 /dev/null .env.image
   ```

4. Add CardOut to the parent file. The later env file wins, so `.env.image` comes after `.env`:

   ```yaml
   include:
     - path:
         - /opt/cardout/deploy/compose.yaml
         - /opt/cardout/deploy/compose.shared.yaml
       project_directory: /opt/cardout
       env_file:
         - /opt/cardout/.env
         - /opt/cardout/.env.image
   ```

5. Install a release, and check what runs:

   ```sh
   cd /opt/cardout
   sudo make up RELEASE=0.1.0
   sudo deploy/compose.sh dc ps
   ```

   A first install that fails leaves nothing to undo: run it again once the cause is fixed.

What shared mode asks of the parent project:

- **An absolute path.** `CARDOUT_COMPOSE_FILE` must be the absolute path of an existing file, in another directory
  than the checkout. Otherwise every command refuses, with nothing changed.
- **No `CARDOUT_*` beside the parent.** Compose puts the `.env` next to the parent file over the env files of the
  include, while `compose.sh` reads only `/opt/cardout/.env`. Every command refuses while that `.env` sets a
  `CARDOUT_*` key, and names the key: move it to `/opt/cardout/.env`.
- **SQLite only.** `CARDOUT_DB_DRIVER` must be `sqlite` or unset; PostgreSQL is not supported in shared mode.
- **Reserved names.** The services `proxy`, `postgres`, `cardout-blue` and `cardout-green`, and the network
  `cardout`, become the parent project's, so the parent file and its other includes must not define them.
- **The profile `cardout`.** `proxy` and both colors are in it, so a plain `docker compose up -d` on the parent file
  neither starts a second writer nor recreates the proxy without its `Caddyfile` checksum. Run CardOut with `make` and
  `deploy/compose.sh dc <args>`, which is `docker compose -f <parent> --profile cardout <args>` from the parent's
  directory, in the same project as a command typed there by hand.
- **Other services stay.** Shared mode never removes orphans. `make down` stops and removes `proxy`,
  `cardout-blue` and `cardout-green` alone; the volumes, the network and every other service stay.
- **No override.** The checkout's `compose.override.yaml` is not included, so it cannot mount a GitHub App key.

#### Releases instead of builds

| Command                           | What it does in shared mode                                                    |
| --------------------------------- | ------------------------------------------------------------------------------ |
| `make up RELEASE=X.Y.Z`           | Pulls `ghcr.io/cmj0121/cardout:X.Y.Z` and switches to it.                      |
| `make up`                         | Applies the saved image again, as after an `.env` edit; pulls only if missing. |
| `make rollback CONFIRM=<image>`   | Goes back to the previous release, and holds the one it left.                  |
| `deploy/compose.sh upgrade X.Y.Z` | The switch of the upgrade job, within the limits below.                        |
| `deploy/compose.sh recover`       | Finishes or undoes a switch that was cut short (see below).                    |

`make up RELEASE=X.Y.Z` pulls before it touches anything running, so a failed pull changes nothing, and before it
takes the lock, so a slow registry holds up no backup; then it switches
colors as `make up` does above, and rolls back on its own when the new version does not become ready. Once the new
color serves, it saves the image in `.env.image` (`CARDOUT_IMAGE`, and `CARDOUT_WUD_TAGS`, the tags WUD is to look
for), so a later plain compose command and a reboot keep that version. Do not set either of them in `.env`:
`compose.sh` sets both itself. `make up` without `RELEASE` refuses while no version is installed yet and names
`RELEASE=`; a `RELEASE` older than the installed version is refused too, with a pointer to `make rollback`. Outside
shared mode `make up` builds the checkout and refuses a `RELEASE`.

The host keeps the current and the previous release image and removes older ones. `make rollback` works as
[above](#going-back-with-make-rollback), with `CONFIRM=ghcr.io/cmj0121/cardout:<previous version>`, and it runs that
image itself, without retagging it as `cardout:local`.

`deploy/compose.sh upgrade X.Y.Z` is `make up RELEASE=X.Y.Z` for the job: under the lock it first exits 3, with
nothing changed, when the version is not newer than the installed one, not within the range below, or held. It never
starts CardOut from nothing: with no color running it exits 1. The range it may go to by itself:

- while the major version is 0, patches of the running minor (`0.1.0` to `0.1.4`, not to `0.2.0`);
- from 1.0, patches and minors of the running major (`1.2.0` to `1.3.1`, not to `2.0.0`).

Anything else is for an operator, with `make up RELEASE=X.Y.Z`. `CARDOUT_WUD_TAGS` follows the installed version
(`^0\.1\.\d+$` on 0.1, `^1\.\d+\.\d+$` from 1.0), so after a manual upgrade to a new minor WUD offers that minor's
patches.

A **held** version, listed in the file `held` of `CARDOUT_STATE_DIR`, is one `upgrade` leaves out: a release that
did not become ready, and the version `make rollback` left. `make up RELEASE=` of it tries it again and, when it
succeeds, takes it off the list.

In shared mode `make up`, `upgrade`, `recover` and `make rollback` exit with:

| Status | Meaning                                                                                   |
| ------ | ----------------------------------------------------------------------------------------- |
| 0      | CardOut serves the wanted version.                                                        |
| 3      | `upgrade` only: nothing to do (not newer, out of range, or held).                         |
| 5      | The new version did not become ready; the previous one serves again; the new one is held. |
| 6      | Rolling back failed and nothing serves; the journal stays (see below).                    |
| 75     | Another command holds the lock; nothing changed.                                          |
| other  | Not upgraded; the running version was not touched, or serves again (a pull, the disk, a   |
|        | snapshot, the schema, a setting, a signal, or a proxy that does not answer).              |

Every command that takes the lock exits 75 in shared mode when another one holds it, `make backup` included.

#### The network

CardOut gets a network of its own, `<project>_cardout`, with the subnet `CARDOUT_SUBNET` (default
`172.31.250.0/28`) and the gateway `CARDOUT_GATEWAY` (default `172.31.250.1`). A proxy on the host reaches Caddy from
that gateway, so in shared mode `CARDOUT_PROXY_TRUSTED` defaults to the gateway alone (`/32`). Caddy itself has the
fixed address `CARDOUT_PROXY_ADDRESS` (default `172.31.250.2`), and `CARDOUT_TRUSTED_PROXY` defaults to that address
alone (`/32`): a process on the host reaches a color from the gateway, and CardOut does not believe its headers. Set
them only to override that. Docker does not reserve a fixed address, so the colors and every other container get
theirs from `CARDOUT_IP_RANGE` (default `172.31.250.8/29`) alone, and none can take the proxy's, in whatever order
they start. `CARDOUT_PROXY_ADDRESS` must be an address of the subnet other than its first, its last and the gateway;
`CARDOUT_IP_RANGE` a range of the subnet that holds neither the gateway nor the proxy's address. With another subnet,
set both too. The project is named after the parent file's
directory unless that file sets `name:`: for `/srv/docker-compose` the network is `docker-compose_cardout`, and
`deploy/compose.sh dc config` prints the name.

Compose would replace a network whose subnet, gateway or range no longer matches, and cut the serving color off. So
while the settings and the network differ, `make up`, `make rollback`, `make import`, `make restore`, a backup with
no color running, `deploy/compose.sh recover` and `deploy/compose.sh dc run|up|create` refuse, with nothing changed;
they also refuse settings that do not fit together. A network made by an older CardOut has no range, so it is
refused until it is made again. To apply a new subnet, gateway, range or proxy address, or to give an older network
its range, take CardOut down for a moment:

```sh
cd /opt/cardout
sudo make down
docker network rm docker-compose_cardout   # <project>_cardout
sudo make up
```

#### Behind nginx

When nginx on the host already terminates TLS for other sites, let it proxy to Caddy on `127.0.0.1:8090`
(`CARDOUT_HOST_BIND` and `CARDOUT_HOST_PORT` above). It must pass the `Host`, send `X-Forwarded-Proto: https`, use
HTTP/1.1 and keep the event streams flowing:

```nginx
server {
    listen 443 ssl;
    server_name cards.example.com;
    ssl_certificate     /etc/letsencrypt/live/cards.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cards.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

Redirect port 80 to it, if no other server does yet. Leave out rules that refuse requests without a `User-Agent`:
API and webhook clients may send none. nginx arrives from the network's gateway, which Caddy trusts by default, so
Caddy passes `X-Forwarded-Proto: https` and the client address on, and CardOut, which trusts Caddy's address,
believes them. Caddy cannot tell nginx from any other process on the host, which all arrive from the same gateway
`/32`: any local process can send `X-Forwarded-For` and `X-Forwarded-Proto` through the published port, and set the
client address that rate limits and the audit log record. Keep the port on `127.0.0.1` and run nothing untrusted on
the host. Check that the address in CardOut's log is the real client's (`sudo deploy/compose.sh dc logs cardout-blue`,
or `cardout-green`), and that `curl -sI https://cards.example.com/` shows `Strict-Transport-Security`.

#### An interrupted switch

In shared mode a switch keeps a journal, the file `switch` in `CARDOUT_STATE_DIR`, from before the new color is
created, or before `make rollback` stops anything, until the switch is finished or undone. A kill, a reboot or a power
cut can leave it behind with no version serving, since Docker starts neither color again. Then:

```sh
cd /opt/cardout
sudo deploy/compose.sh recover
```

It finishes the switch when the new color becomes ready; otherwise it keeps the previous color when that is ready, or
removes the new one, migrates the schema back with the new image and starts the previous version. Without a journal it
does nothing. `make up`, `make rollback` and `upgrade` recover first by themselves, `make import`, `make restore` and
`make backup` refuse while there is a journal, and `cardout-recover.service` runs it at boot. `make down` keeps a
journal, and warns that the next recover, also the one at boot, starts CardOut again.

When undoing fails, the command exits 6, marks the journal `stuck=1` and prints what to do: read the error, fix the
cause (a pull, the disk, Docker) and run `sudo deploy/compose.sh recover` again. The upgrade job leaves a stuck
journal to you, and alerts. When the previous version can never become ready again, as when its image is gone from
the host and the registry, recover cannot finish. Only then, and once CardOut serves the version you want or you
install one with a schema that fits the database, remove the journal by hand:

```sh
sudo cat /opt/cardout/cardout-data/deploy/switch      # what the switch replaced
sudo rm /opt/cardout/cardout-data/deploy/switch
sudo make up RELEASE=X.Y.Z
```

Without the journal nothing undoes that switch any more, and its schema migration stays. On SQLite, a snapshot from
before the switch brings the older schema back (see [When `make up` fails](#when-make-up-fails)).

#### Commands that skip the guards

`make` and `deploy/compose.sh` take the lock, keep the journal and check the network before they change anything.
These do none of that:

- **`docker compose -f <parent> --profile cardout run` or `up`**, typed by hand: with a changed subnet it replaces the
  network and cuts the serving color off, and `up` may start both colors, or recreate the proxy without its
  `Caddyfile` checksum. Use `make up` or `deploy/compose.sh dc run|up`.
- **`deploy/compose.sh dc down`, `stop` or `rm`** without service names: `dc` passes them on to compose for the whole
  parent project, so `down` removes every service of it and its networks, and `stop` and `rm` reach every service
  too. Use `make down`, or name `proxy`, `cardout-blue` and `cardout-green`.

## CI and releases

`.github/workflows/ci.yml` runs on every push to `main` and on every pull request:

| Job           | What it checks                                                                         |
| ------------- | -------------------------------------------------------------------------------------- |
| `test`        | `make test`: pre-commit, `gofmt`, `go vet`, the tests and the 85% coverage gate.       |
| `test-pg`     | `make test-pg` against a `postgres:19.0-alpine3.24` service.                           |
| `e2e`         | `make e2e` in Chrome, once on SQLite and once on the same PostgreSQL image; a failure  |
|               | uploads the `cardout serve` logs and screenshots as the artifact `e2e-<db>`.           |
| `docker`      | `docker build`, a run that must answer `/robots.txt`, and a service-mode run whose     |
|               | `/api/v1/repos` must answer `401` without the bearer token and `200` with it.          |
| `govulncheck` | [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck), a pinned version. |

Pushing a tag that starts with `v` runs `.github/workflows/release.yml`, which runs
[GoReleaser](https://goreleaser.com) with `.goreleaser.yaml` once the CI jobs above and the
[stress test](build.md#stress-test) on both SQLite and PostgreSQL pass. It publishes a GitHub release with:

- six binaries, for Linux, macOS and Windows on `amd64` and `arm64`, in `tar.gz` archives (`zip` on Windows)
  that include the READMEs and the license;
- `checksums.txt` and a changelog from the git history;
- a multi-arch image (`linux/amd64`, `linux/arm64`), `ghcr.io/cmj0121/cardout:<version>`, also tagged `latest`
  unless the tag is a prerelease.

Base images are pinned by tag and digest, and actions by commit SHA; Dependabot (`.github/dependabot.yml`) opens a
weekly pull request to bump them and the Go modules. It does not bump the `postgres` service image in
`ci.yml`; keep that one in sync with `deploy/compose.yaml` by hand.

A new GHCR package starts private. After the first release, make it public once under the package's settings on
GitHub. To check the release locally without publishing, run:

```sh
goreleaser release --snapshot --clean
```

## What's next

| Capability       | Description                                                                                   |
| ---------------- | --------------------------------------------------------------------------------------------- |
| **Webhooks**     | The linked GitHub App's webhooks reach the server, so it reacts to pushes and issues at once. |
| **Grace period** | A workspace over its plan's limits gets a grace period, then turns read-only.                 |
| **Audit log**    | Owners and admins read who changed members, grants, tokens and settings in a workspace.       |
