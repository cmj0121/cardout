# Card API

English | [繁體中文](api.zh-TW.md)

The server answers JSON under `/api/v1`, on the same address as the board and [`/mcp`](mcp.md). The board uses it,
and so can any script. Where the server keeps repositories and cards is set by [Storage](modes.md#storage).

## A first session

Register a repository by its git URL, then file and work cards in it with the hash the server generates:

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
# {"hash":"772154CE","name":"me/demo","nextId":1,"url":"https://github.com/me/demo","readStatus":"ok",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/repos/772154CE/cards -d '{"type":"task","subject":"Write docs"}'
# {"key":"CO-772154CE-1","type":"task","status":"initial","subject":"Write docs",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/cards/CO-772154CE-1/close -d '{"text":"done"}'
```

## Endpoints

| Endpoint                          | Does                                                                           |
| --------------------------------- | ------------------------------------------------------------------------------ |
| `GET /overview`                   | Every repo's task and bug counts per status, and its blocked cards.            |
| `GET /repos`                      | Lists repositories.                                                            |
| `POST /repos`                     | Registers a repository by git URL: `url`, optional `name`, `token`.            |
| `PATCH /repos/:hash`              | Edits `name` or `token` (`null` removes it), or adds `url` to an old repo.     |
| `DELETE /repos/:hash`             | Deletes the repository and all its cards for good, from the board only.        |
| `POST /repos/:hash/refresh`       | Reads the repository again: its default branch, rules and merges.              |
| `GET /repos/:hash/cards`          | Lists a page of the repo's cards in rank order; filters and paging below.      |
| `GET /repos/:hash/counts`         | Counts the repo's cards per status.                                            |
| `GET /repos/:hash/rules`          | Returns the repo's rules in force (defaults if none read), with `sources`.     |
| `GET /repos/:hash/runs`           | Lists the repo's newest run reports first: `?limit=`, 1..100, default 10.      |
| `GET /repos/:hash/events`         | Streams the repo's changes as server-sent events.                              |
| `GET /events`                     | Streams every repo's changes as server-sent events, for the overview.          |
| `POST /repos/:hash/cards`         | Files a card: `type`, `subject`, optional `summary`, `ac`, `parent`, `place`.  |
| `POST /repos/:hash/merged/close`  | Closes every merged card of the repo, humans only: optional `text`.            |
| `POST /repos/:hash/issues/import` | Files the repo's open GitHub issues as cards, signed-in only (see below).      |
| `GET /cards/:key`                 | Returns one card with its activity log.                                        |
| `PATCH /cards/:key`               | Edits any of `subject`, `summary`, `type`, `ac`, `parent`, `branch`, `pr`.     |
| `GET /cards/:key/ancestors`       | Lists the card's parents up the tree, the root first.                          |
| `GET /cards/:key/tree`            | Returns the card with its nested cards: `{card, children}` at each level.      |
| `POST /cards/:key/tree`           | Files card trees beneath the card, all or none: `roots`, optional `queue`.     |
| `POST /cards/:key/move`           | Reorders the card next to another: one of `before` or `after`.                 |
| `POST /cards/:key/convert`        | Changes the card's type and reshapes its cards: `type`, `mode`, `dryRun`.      |
| `POST /cards/:key/comments`       | Adds a comment: `text`.                                                        |
| `POST /cards/:key/close`          | Closes the card: `text`, the reason.                                           |
| `POST /cards/:key/unblock`        | Moves a `blocked` card back: `to`, a status, and `text`.                       |
| `POST /cards/:key/queue`          | Queues the card, or every `initial` one under it: optional `text`.             |
| `POST /cards/:key/unqueue`        | Takes the card, or every unpicked `queued` one under it, back to `initial`.    |
| `GET /session`                    | Says whether GitHub sign-in is on and who is signed in.                        |
| `GET /github/repos`               | Lists the signed-in account's GitHub repositories, a page at a time: `?page=`. |
| `POST /github/import`             | Imports up to 50 of them, linked to the account: `repos`, `owner/name` each.   |
| `POST /repos/:hash/link-login`    | Links a repo with no token to the signed-in account, once its token reads it.  |
| `GET /workspaces`                 | Lists the caller's workspaces with the caller's role, the default one first.   |
| `POST /workspaces`                | Creates a workspace the signed-in caller owns: `slug`, optional `name`.        |
| `DELETE /w/:slug`                 | Deletes the workspace and everything in it, its owners only: `confirm`.        |
| `GET /grants`                     | Lists which members may read or write which repos; owners and admins only.     |
| `PUT /grants`                     | Gives a member `read` or `write` on a repo: `subject`, `repo`, `access`.       |
| `DELETE /grants`                  | Takes a member's grant of a repo back: `subject`, `repo`.                      |

Paths are under `/api/v1`. `GET /repos` lists the repositories by name. `?status=` and `?type=` may repeat; `?q=`
keeps the cards whose subject or summary holds its text, ignoring case. `?touched=` takes card keys and may repeat,
up to 100 of them (more is `invalid`): it keeps the cards they name and every card whose listed values follow from
one of them, which are its ancestors at every level, the cards beneath it, the cards that depend on it and the cards
stacked on it. A key that names no card of the repository is ignored, and a card must pass every filter given. It is
how a client reads again what a [change event](#live-events) names. `?parent=` takes a card key and keeps only the
cards directly beneath it.

`GET /repos/:hash/cards` answers a page of the list, a JSON array as ever. `?limit=` sets the cards a page holds, 1 to
1000 (anything else is `invalid`); without it a page holds 500. When more cards follow, the response carries the
header `X-Next-Cursor`, an opaque cursor, and a `Link` header with the next page's URL, every parameter of the request
kept and `cursor` set: `</api/v1/repos/772154CE/cards?cursor=AYCACAI&limit=2>; rel="next"`. Ask for the next page
with the same filters and `?cursor=` set to that value, and stop at the page without the header; the last page may be
empty. A cursor holds the rank of the last card returned, so a card moved or removed meanwhile does not skip or repeat
the others; a card moved from after the cursor to before it is not returned again. A cursor the server did not write
is `invalid`. The board follows every page and shows the whole list.

`place` is `top` or `bottom` (the default).
`"parent": null` in a `PATCH` clears the parent, and `"branch": null` or `"pr": null` clears the branch or pull
request; `pr` must be an `http` or `https` URL. Filing and `PATCH` also take `agent` and `model`, the card's
[agent and model](cards.md#agent-and-model); `null` or an empty string clears them.
Filing and `PATCH` also take `steps`, the card's own agent, model and skills per [step](repo-rules.md#steps), such as
`{"plan": {"model": "opus"}, "verify": {"agent": "codex", "skills": ["wisdom:review"]}}`. A `PATCH` replaces all of the
card's steps, so send the ones to keep too, and `null` clears them; each change is logged as an `edit` event. An
unknown key inside, or a bad value, is `invalid`.
They also take `dependsOn`, a
list of card keys the card [depends on](lifecycle.md#dependencies); `[]` clears it. `PATCH` takes `stackedOn`, the
card a task or bug is [stacked on](lifecycle.md#stacked-cards); `null` or an empty string clears it, each change
logged as a `link` event (`Stack cleared` or `Stacked on <key>`). Filing and `PATCH` also take `routine`, `true`
or `false`, which marks a task as a [routine task](lifecycle.md#routine-tasks) or unmarks it; `routine` on any other
type, a `PATCH` that turns a routine card into another type, and `"routine": null` answer `invalid`, as does
`dependsOn` naming a routine card or making routine a card another card depends on. `PATCH` asks nobody to
confirm, unlike MCP's [`card_edit`](mcp.md#editing-cards). It answers `forbidden` for a `merged` or `closed` card,
and `invalid` when it would turn a card with dependencies, or one another card depends on, into an epic or
story. Filing, and a `PATCH` that changes `parent` or `type`, answer `invalid`, with the reason,
when the card would break the [hierarchy](cards.md#types-and-hierarchy). `move` takes a card key and returns the
repo's cards in their new order. `close` refuses
a `closed` card, and a `merged` one unless a human closes it. It returns the closed card with one more field,
`stackedBlocked`: the keys, in rank order, of the open cards stacked on it that the close
[blocked](lifecycle.md#stacked-cards) as `base_closed`, and `[]` when none was, as always for a `merged` card or one
whose key the server finds on the default branch; and `stackedRestarted`: the passed cards stacked on such a landed
card whose merge checks start over, `[]` when none. `unblock` to `closed` checks a base for its landing the same way.
`merged/close` returns the cards it closed in rank
order (`[]` when none was merged); without `text` their close comment says they were closed with every merged card
from the board. `unblock` accepts any status except `merged` and `blocked`; an epic or story only `verifying` or
`merged`, and an [empty goal](cards.md#planning-an-empty-goal), one with no cards beneath it, only `queued` or
`initial`. `queue` and `unqueue` move a task, a bug or an empty goal itself, and for an epic or story with cards every
unpicked task, bug and empty goal beneath it. They return the cards they moved, and answer `forbidden` for a task,
bug or empty goal in another status or held by an agent, `invalid` for an epic or story with nothing to move.
`runs` returns `{runs}`, the reports agents filed with the `run_report` MCP tool (see
[MCP](mcp.md#run-reports)); the board keeps the newest 100 of each repo.
`:key` in a `/cards/:key` path may also be the short key `CO-<ID>`, resolved as the MCP tools do (see
[Short keys](mcp.md#short-keys)), with `?repo=` naming the repository; every card carries its `shortKey`.
`overview` returns `{repos}`, every repository in the `GET /repos` order, each with `hash`, `name`, `counts` and
`blocked`. `counts` holds the number of tasks and bugs in `initial`, `queued`, `planning`, `processing`,
`verifying`, `merged` and `blocked`, `0` when none; epics and stories are not counted. `blocked` lists the repo's
blocked tasks and bugs in rank order, each with `key`, `subject`, and the `reason` and `at` of its last move to
`blocked` (`""` and `null` when none is recorded); `[]` when none is blocked.
`session` returns `{"authEnabled": true, "user": {"login", "name", "avatarUrl", "admin"}}`, `user` being `null` when
nobody is signed in, and `admin` telling whether they are a [CardOut admin](#cardout-admins), always `false` outside
service mode. It adds `"repoReview": true` when a repository this person adds on the board, or gives its first URL,
will wait for a CardOut admin's approval, and leaves it out otherwise. `github/repos` returns `{repos, nextPage}`:
each repository's `fullName`, `url`, `private`, `description`,
`pushedAt` and `imported` (its hash when it is already on the board, else `null`), and `nextPage` `null` on the last
page. `github/import` takes 1 to 50 distinct names and returns `{results}`, one per name with `fullName`, `status`
(`created`, `linked`, `exists` or `error`), `repo` and `message` (why it failed, else `null`). Where new repositories
are [reviewed](#repositories), a `created` one comes back with `review` `pending` and is not read until its approval.

### Filing proposed cards

`POST /cards/:key/tree` files cards beneath a goal as the person who sends it, such as the cards a blocked goal
proposes. `roots` lists card trees, each with the fields of `card_file_tree`'s `root` (`type`, `subject`, `summary`,
`ac`, `ref`, `depends_on`, `for_agent`, `model`, `steps`, `routine`, `children`), so a proposal's JSON goes in as it is.
`depends_on` takes an existing card's key or the `ref` of a card listed earlier in the same request, in any root: the
cards are filed root by root, each card before its children, so list a card before any card that depends on it. A
`ref` of a later card, or an invented placeholder such as `<T1>`, files nothing. Every root is filed
beneath the card in one transaction: one card that breaks the [hierarchy](cards.md#types-and-hierarchy), a field's
limits or a dependency answers `invalid` and files none. The cards land `initial`; only `"queue": true` also queues
each filed task, bug and empty goal, with the person's `queue` event. Filing beneath a `blocked` goal opens it again.
It returns `{"roots": [...]}`, each `{card, children}`.

### Converting a card's type

`POST /cards/:key/convert` changes a card's `type` and, in the same transaction, the cards beneath it, so the result
keeps the [hierarchy](cards.md#types-and-hierarchy). `mode` says what happens to the cards beneath it:

| Change                   | `mode`    | The cards beneath it                                                   |
| ------------------------ | --------- | ---------------------------------------------------------------------- |
| Lower (epic to story)    | `demote`  | Each goes one level down; one at the bottom moves up beneath the card. |
| Lower or higher          | `detach`  | Keep their type and move to the card's parent, or the top level.       |
| Higher (story to epic)   | `wrap`    | Move into a new card of the next level, with the card's subject.       |
| Higher                   | `promote` | Each goes one level up.                                                |
| Task to bug, bug to task | none      | —                                                                      |

A card with nothing beneath it needs no `mode`. A card whose parent may not hold its new type moves up to the nearest
card above it that may, or to the top level. A card that changes between a task or bug and an epic or story starts
over from `initial`, unless it is `closed`; a goal left with nothing beneath it becomes an
[empty goal](cards.md#planning-an-empty-goal), and a card moved beneath a goal reopens it, as an edit does. Every card
that changes gets an activity event.

It answers `invalid` for a missing or unfitting `mode` or a result the hierarchy does not allow, `invalid` when a card
with dependencies, or one another card depends on, would become an epic or story, and `forbidden`, naming the cards,
when the card or any card beneath it is picked, `processing`, `verifying` or `merged`, or the card is `closed`.
It returns `{key, repo, type, mode, dryRun, changes}`: `changes` lists, in board order, each card whose type, parent or
status (as the board shows it) changes, with `key`, `subject`, `created`, `fromType`, `toType`, `fromParent`,
`toParent`, `fromStatus` and `toStatus`; a card that `wrap` creates has `created` `true` and empty `from` values.
With `"dryRun": true` it changes nothing and returns the same `changes` the conversion would make, the created card
carrying the key it would get.

## Cards

Every endpoint that returns a card returns the same fields:

| Field                                  | Holds                                                                       |
| -------------------------------------- | --------------------------------------------------------------------------- |
| `key`, `shortKey`, `repo`, `id`        | The full key, `CO-<ID>`, the repository hash and the card's number.         |
| `type`, `status`, `derived`            | `derived` is `true` when the status is worked out from the cards beneath.   |
| `subject`, `summary`, `ac`             | The card's text; `ac` is `[]` when it has no acceptance criteria.           |
| `parent`, `rank`                       | The parent's key or `null`, and the card's sort key in its repo (below).    |
| `hierarchyViolation`                   | Why it breaks the [hierarchy](cards.md#types-and-hierarchy), else `null`.   |
| `pick`                                 | `{at, agent, model, leaseUntil}` while an agent holds it, else `null`.      |
| `branch`, `pr`, `agent`, `model`       | Where the work lives and who works it; `null` when unset.                   |
| `steps`                                | Its own agent, model and skills per step; left out when it sets none.       |
| `step`                                 | The step it is in and who works it (below), or `null` when in none.         |
| `issue`                                | The linked GitHub issue, else `null` (see [GitHub issues](#github-issues)). |
| `issuePending`                         | Set while it waits for [its issue](#creating-issues), else left out.        |
| `dependsOn`, `waitingOn`, `closedDeps` | Its [dependencies](lifecycle.md#dependencies): all, waiting, closed undone. |
| `stackedOn`                            | The card its branch is [stacked on](lifecycle.md#stacked-cards), or `null`. |
| `routine`, `round`                     | A [routine task](lifecycle.md#routine-tasks), and the rounds it finished.   |
| `passedAt`, `verifyFailures`           | When it passed verification (`null` until then); its failed tries.          |
| `reviewRounds`                         | Times its pull request got "Request changes" since it last left `blocked`.  |
| `blockCause`                           | Why it is `blocked` (see below); `null` whenever it is not blocked.         |
| `mergeChecks`, `mergeDueAt`            | The merge checks made, and when the next one is due.                        |
| `verifyBase`                           | The default branch's head when the card first entered `verifying`.          |
| `createdAt`, `updatedAt`               | Timestamps.                                                                 |
| `lastQueue`                            | Its latest `queue` event, `{at, actor}`; left out when never queued.        |
| `lastBlock`                            | The event that blocked it, `{at, actor, text}`; left out unless `blocked`.  |
| `activity`                             | Every event, oldest first; only where one card is returned (see below).     |

`rank` is an opaque sort key: a repository's cards are in order when sorted by `rank`, lowest first. It is unique
within the repository, may be negative, and is not contiguous, so it is neither a position nor a count; only compare
two ranks of the same repository. A move changes the moved card's `rank` alone, except that now and then it gives
every card of the repository a new one.

`step` is `{name, agent, model, source, skills, enforced}`: `name` is `plan`, `process` or `verify`, `agent` and `model`
who may pick the card now (`null` for any), `source` where those two come from (`step`, `card`, `rules` or `""`),
`skills` what to run in the step and `enforced`, when `true`, that every one of `skills` must be reported before the card
can leave it. It is worked out on every read from the card and the rules in force, never stored (see [MCP](mcp.md#steps)).

`blockCause` names how the card entered `blocked`: `retry_limit` (verification failed `maxRetries` times),
`merge_limit` (not landed after `mergeLimit` merge checks), `review_limit` ("Request changes" `maxReviewRounds`
times), `missing_ac` (picked without acceptance criteria), `base_closed` (the card it is stacked on was closed
before the merge check saw it land), the `cause` an agent gave `card_block` (`question`, `proposal`, `gaps`,
`agent_failed` or `rules_change`) or `unknown` (any other way, such as `card_block` without a `cause`). It clears when
the card leaves `blocked`.

An endpoint that returns one card (`GET /cards/:key`, and filing, editing, commenting on, closing or unblocking a
card) returns its `activity`: each event's `at`, `actor` (`kind`, `name`), `kind` and `text`. An endpoint that returns
a list or a tree of cards (`GET /repos/:hash/cards`, `ancestors`, `tree`, `move`, `queue`, `unqueue`,
`merged/close`, `issues/import`) leaves `activity` out: there `lastQueue` and `lastBlock` say who queued a card and
why it is blocked, and `GET /cards/:key` returns the rest. `lastQueue` stays when the card is unqueued; `lastBlock`'s
`text` is the reason given as the card moved into `blocked`, and neither names more of its `actor` than `kind` and
`name`.

An event's `actor.kind` is `human`, `agent` or `system`, and its `kind` names what happened, such as `comment`,
`reply` (an agent that does not hold the card [answered on it](mcp.md#replying)), `edit`,
`status`, `pick`, `merge` or `reinit` (a routine task's round ended and it started over from `initial`); a status
move also carries `from` and `to`.

`model` is the model the card asks for, and `pick.model` the one its holder reported to MCP's `card_pick`, `null` when
it reported none; with one, the `pick` event's text reads `Picked (model <model>)`. The REST API has no pick or wait
route: it sets and clears a card's `model` and `steps` and shows `pick.model`, while the
[token match](mcp.md#inputs) that decides
which agent may pick the card is checked only by MCP's `card_pick` and `card_wait`. A reported model is what the agent
says about itself, not a security boundary.

## GitHub issues

`POST /repos/:hash/issues/import` files each open issue of a `github.com` repository as an `initial` card, appended
at the bottom, oldest issue first: the title is the subject, the body the summary (HTML comments, such as the
hidden notes of issue templates, are dropped) and a `bug` label makes it a `bug`, any other a `task`. Pull requests
are left out. It needs a signed-in browser session, so an agent or an MCP client cannot import: without GitHub
sign-in it answers `not_found`, without a session `unauthorized`, and for a repository not on `github.com`
`invalid`. It reads with the repository's token, its own or the one it borrows from a GitHub sign-in; with neither it
answers `conflict`, and when GitHub refuses or cannot be reached `unavailable` (502), each with a plain-language
`message` and no card filed. It returns
`{"imported": [cards], "skipped": n}`, where `skipped` counts the issues a card of the repository already links to,
so importing again files only the new ones. An issue CardOut [created for a card](#creating-issues) files no second card:
it counts as skipped, and is linked to its card if that still waits for it. A repository that is not
[approved](#repositories) answers `not_approved` before GitHub is asked.

Every card carries `issue`: `{"number": 12, "url": "https://github.com/owner/repo/issues/12"}` for a card linked to
an issue, imported from it or created for it, `null` otherwise. MCP's `card_get` and `card_wait` return the same field,
and an agent working the card references the issue from its commits and pull request (see
[repository rules](repo-rules.md#issue-references)).

### Issue sync

The server writes what happens on a linked card back to its issue, one way, in the background, unless the repository's
[`github.issue_sync`](repo-rules.md#github-issue-sync) is `off`:

| On the card                             | On the issue                                                 |
| --------------------------------------- | ------------------------------------------------------------ |
| A comment, by a person or agent         | A comment naming the card key and who wrote it.              |
| A [reply](mcp.md#replying), by an agent | The same, also on a `merged` card.                           |
| Moves to `merged`                       | Closed as completed.                                         |
| Moves to `closed`                       | A comment with the close reason, then closed as not planned. |
| Anything else, an edit included         | Nothing: the issue's title and body stay as they are.        |

An issue that is already closed is not closed again. Comments on the issue never reach the card. Only comments, replies
and moves after the card is linked (or after the server is upgraded) are written, each once: the card's activity log is
the queue, so a restart carries on where it stopped. For an issue [created for the card](#creating-issues), the comments
and the end from before it existed follow once it does. What happens while the mode is `off` is never sent, also not
later. A card with no linked issue, and not waiting for one, makes no GitHub request.

The sync writes with the repository's token, its own or the one it borrows from a GitHub sign-in, so that token needs
write access to issues. A failure (no token, refused, rate limit, GitHub down) never fails the card write: the sync
tries again after a minute, doubling the wait up to an hour, and the card's `issue` carries
`"sync": {"error": "…", "attempts": n, "nextAt": "…"}` until a try succeeds; `sync` is absent while it is healthy.
In a repository that is not [approved](#repositories) the sync waits instead: nothing is sent, no failure is recorded
and `sync` stays absent, and what waited goes out once a CardOut admin approves the repository.
The board shows it under **GitHub issue**. A crash between GitHub taking a write and the server recording it can
write that one event again. Before a comment or close reason goes out, a zero-width joiner goes after each `@`, `#`
and `GH-` that would mention someone or link an issue, and the writer's name is a code span no backtick in it can
close, so a card's text never notifies anyone under the repository's token or App.

### Creating issues

With `github.issue_sync: all`, each newly filed card gets a GitHub issue (see
[GitHub issue sync](repo-rules.md#github-issue-sync) for which cards, and who can turn it on). On a public repository
that publishes the card's subject, summary and acceptance criteria. The issue is created in the background, so filing
a card never waits for GitHub or fails with it. Until it exists, `issue` is `null` and the card carries
`issuePending`: `{}` at first, and after a failed attempt `{"sync": {"error": "…", "attempts": n, "nextAt": "…"}}`.
Once it exists, `issuePending` is gone, `issue` is set and the [issue sync](#issue-sync) takes over. A card that ends
while it waits still gets its issue, which is then closed.

The title is the card's subject. The body holds the card's key and type, its summary and its acceptance criteria, and
ends in a hidden mark, `<!-- cardout:<key>:<random> -->`. A body over 60,000 bytes is cut before the mark and says that
the full text is on the card. Mentions and issue references are broken as in a comment. A later edit of the card does
not change the issue.

- **Pacing.** A repository's issues are created one at a time, at least a second apart. All repositories that use the same
  token or GitHub App installation share a budget of 30 new issues a minute and 300 an hour, so the issues of a large
  batch appear over time, over hours for a very large one.
- **Rate limit.** When that budget is spent, or GitHub answers with its own rate limit, all waiting cards of the repository
  wait until it ends. That counts as no failed attempt, and `issuePending` does not show it.
- **Failures.** The server tries again after a minute, doubling the wait up to an hour. When GitHub finds no repository
  or its issues are turned off, the next try is an hour later; when it refuses the issue itself, a day later. A failure
  that concerns the whole repository, such as a refused token, also puts off its other waiting cards until the next
  try, at most an hour. The cards that were tried carry the reason in `sync`; the others only show as waiting.
- **Lost answers.** When GitHub may have created an issue but its answer never came, the server waits at least a
  minute, then looks for the mark among the issues opened since, and creates another only when it finds none. A small
  chance of a duplicate remains: GitHub's list may still lack the first issue by then. When about 600 issues and pull
  requests or more were opened since, the server cannot tell, creates none and says so in `sync`; importing the
  repository's issues links the issue if it is there and open. This, or a look that times out, puts off no other card.

The mark also tells the [import](#github-issues) which card an issue was created for. For a card still waiting, it
counts only on an issue opened after the server began to create the card's issue, give or take five minutes; on an
older one it is ignored, and the import files that issue as a card of its own. For a card that has its issue, the
import skips every other issue with the card's mark, such as one you opened by copying the body: remove that last line
to import it as a card.

## Repositories

`url` is `https://`, `ssh://` or `git@host:owner/repo`; local paths and `file://` are refused, and the repository is
stored as `https://<host>/<path>`. The server generates the hash (sending `hash` is refused) and reads the repository
before it answers, so an unreadable repository is not registered. A URL already registered answers `conflict`,
naming its hash. `token` is a GitHub access token, accepted for `github.com` only and stored encrypted with
`CARDOUT_SECRET`; responses carry only `hasToken`. A repository's URL cannot be changed once set. Each repository
carries `url`, `hasToken`, `tokenSource` (`none`, `repo` for its own token, or `login` for a token borrowed from a
GitHub sign-in; never the token or the login), `defaultBranch`, `readStatus` (`unknown`, `ok`, `unreadable` or `no_url`),
`lastReadError`, `lastReadAt` and `rulesHash` (the legacy `repo.hash` in its `.cardout.yaml`, ignored; the hash comes
from the git URL). `rulesFile` is `present` or `missing`, as the last read found `.cardout.yaml` on the default branch,
and `rulesSource` (`remote` or `agent`), `rulesSyncedBy` and `rulesSyncedAt` say where the rules in force came from
(see [Repository rules](repo-rules.md#which-rules-are-in-force)); each is null until known. `lastCheckAt` is the
merge checker's last read and `nextCheckAt` that time plus the rules' merge interval; both are null when the server
never checked the repository or cannot read it. `needsRelink` is true for a repository a
[workspace import](#import) brought in while the workspace had no GitHub App installation: the file carries
no token, so set one or link the App; the server's first successful read clears it. `linkDeactivated` is true while
the repository is linked to the GitHub sign-in of a [deactivated user](modes.md#deactivating-a-user): its
`tokenSource` is then `none` and it reads without a token, and the link may be replaced. `review` says whether a
CardOut admin has approved the repository: `pending`, `approved` or `rejected`. One that was never reviewed is
`approved`.

On a server that reviews new repositories (`CARDOUT_REPO_REVIEW=1`, the default in service mode, see
[Reviewing new repositories](modes.md#reviewing-new-repositories)), `POST /repos` answers `201` with `review`
`pending` and `readStatus` `unknown`: the repository is stored without being read, so a URL the server cannot read
shows only after the approval. A request with a CardOut admin's board session or the server's own bearer token skips
the review; one with an agent token never does. `PATCH /repos/:hash` that gives a repository its first `url` answers
it `pending` the same way. A `pending` or `rejected` repository is closed: every route that would read its remote or
add, queue or pick one of its cards answers `not_approved` (423), which is `POST /repos/:hash/refresh`, the issue
import, `POST /repos/:hash/cards`, `POST /cards/:key/tree`, a `convert` that creates a card (one that wraps the card
in a new one), `queue` and an `unblock` to `queued`. Reading it and its cards, comments, closing a card, a `convert`
that creates no card, `unqueue`, renaming and deleting still work. A CardOut admin opens it with
the [admin routes](#cardout-admins).

`link-login` needs a board session (`401` without one, `404` while GitHub sign-in is off) and links a
`github.com` repository that has no token to the signed-in account, as an import does. It first reads the
repository with the account's token: `invalid` when that token cannot read it, `conflict` when the repository has a
token of its own, which is never replaced, or is linked to another account that is not deactivated. It then reads
the repository again and returns it. It also answers `conflict`, as does a `PATCH /repos/:hash` that sets a `token`,
when the repository's URL changed while the credential was checked against it (a workspace import replaced the
repository meanwhile): nothing is stored, so try again. For a repository that is not approved these two
routes ask GitHub nothing: the server stores a `token` or the `link-login` link unchecked, so `link-login` then
answers no `invalid` for a sign-in that cannot read it. The first read after the approval tells: a credential GitHub refuses
leaves the repository `unreadable`, with the reason in `lastReadError`. `POST /github/import` of a repository already
on the
board links it when it has no token, with the status `linked`. It asks GitHub for every name it is given first, once,
with the member's own sign-in, so it still does for a URL that is on the board as a `pending` or `rejected`
repository, and then stores the link.

`PATCH /repos/:hash` with `name` renames the repository on the board only; its hash and card keys stay. The name is
trimmed and at most 200 characters; an empty one goes back to `owner/repo` from the URL (`invalid` for an old repo
without a URL). Only a person on the board may rename, as for `DELETE` below: the bearer token, an OAuth access token
or a client without an `Origin` answers `forbidden`. A `repo.name` in `.cardout.yaml` replaces the name at the next
read. A `repos` change goes to every event stream of the workspace that sees the repository.

`DELETE /repos/:hash` removes the repository for good, in one transaction, with its cards and their activity,
links and dependencies, its run reports, the rules read from it and its stored token; the git repository itself is
untouched. It answers `204` with no body, `not_found` when there is no such repository. Only a person on the board
may delete: in service mode the request needs the owner's session cookie, and the bearer token or an OAuth access
token answers `forbidden`; otherwise it needs a browser's `Origin` (and with GitHub sign-in on, a session), so
`curl` without `Origin` or an agent answers `forbidden` too. MCP has no tool for it. A `repos` change goes to every
event stream of the workspace that saw it, and the merge check never reads the repository again.

## Live events

`events` is a `text/event-stream` that opens with `retry: 3000` and an `event: ready`, then sends an
`event: change` whenever the repo's cards or rules change, from the API or from agents over MCP, with data such as
`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"]}`. `kind` is `cards`, `rules`, `runs` (a run report
was filed), `repos` (a repository was registered, edited, read or deleted, or approved or rejected by a CardOut
admin, or the caller's workspaces or grants changed; sent to every stream of its workspace that sees the repository,
with `repo` `""`) or `resync` (the client fell behind and should refetch everything). `keys` names the cards a
`cards` change touched. A change carries `"complete":true`, and the field only then, when those keys are every card
the write created or changed and it deleted, re-parented, re-typed or re-ranked no other card:
`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"],"complete":true}`. Then reading
`GET /repos/:hash/cards?touched=` with those keys is enough: put each card it returns in place of the one you hold,
drop a key you asked for that it did not return, and sort by `rank`, then `id`. On any other change, on `ready`
(sent again on each reconnect) and on `resync`, refetch what you show. A move that gives every card of the
repository a new `rank` is sent as a `resync`, and an approval sends one for its repository after the `repos` change.
An idle stream gets a `: ping` comment every 25 seconds. Streams are kept apart per workspace: a stream gets only its
own workspace's changes, and of them only those of repositories its caller sees (see [Grants](#grants)). Each
workspace holds at most 64 streams, each member 32 of them and each repo 16, below a server-wide 1024, so one
workspace at its cap leaves the others theirs; past a cap, or while the server shuts down, it answers `unavailable`
(503). `GET /events` is the same stream for every repo at once, as the board's overview follows it; its changes name
their repo, and it counts as one more repo (`""`) toward the per-repo cap. A stream ends once its caller is no
longer a member of the workspace, a stream opened with a session at the next ping after that session signs out, and a
repo's stream once its grant is taken back.

### Workspaces

How workspaces, members, grants, agent tokens and plans fit together is in
[Team service mode](modes.md#team-service-mode).

A workspace holds repositories; every server has the `default` one, which owns every repository registered
without one. `workspaces` returns `[{slug, name, role, createdAt}]`, `role` being `owner`, `admin`, `member` or
`viewer`; outside service mode everyone the server lets in owns `default`, and in service mode its members and the
owner see it (see [Members](#members)). A `slug` is 3 to 40 of `a-z`, `0-9` and `-`, starting with a
letter, unique on the server and never changed; `name` defaults to the slug. Creating one needs a GitHub sign-in
(`forbidden` without), and answers `invalid` for a bad slug, `conflict` for a slug in use, `quota_exceeded` (409)
once the caller owns `CARDOUT_WORKSPACES_PER_USER` workspaces or when that is `0`, the default in service mode (a
login listed in `CARDOUT_ADMINS` may create one at `0`), and `conflict` on SQLite: more
than one workspace needs PostgreSQL (see [Workspaces](modes.md#workspaces)). `DELETE /w/:slug` takes `confirm`,
equal to the slug, in the body (`{"confirm": "acme"}`) or the query (`?confirm=acme`); it removes the workspace's
repositories with their cards, activity, rules and run reports in one transaction, and leaves every other
workspace as it was. It answers `not_found` for a workspace the caller is not in, `forbidden` to anyone but its
owners and to anything but a person on the board, `invalid` when `confirm` differs, and `conflict` for `default`.
A repository outside `default` carries `workspace`, its slug; one in `default` has none.

Every repository, card, overview, event and GitHub picker route above is the `default` workspace's; the same route
under `/api/v1/w/:slug/...` (for example `GET /api/v1/w/acme/repos` or `GET /api/v1/w/acme/cards/:key`) is workspace
`:slug`'s, and `/api/v1/w/default/...` is `default`'s again. A request sees only its workspace: another workspace's
repository hash, card key, activity and events answer `not_found` (never `forbidden`), as does a workspace that does
not exist or that the caller is not in. A short key `CO-<ID>` resolves within the workspace, and `GET /events` sends
only its repositories' changes. MCP with `CARDOUT_TOKEN` works in `default`; an agent token works in its own
workspace (see [Agent tokens](#agent-tokens)), so on the API it uses the `/api/v1/w/:slug/...` routes of that
workspace, and the plain `/api/v1/...` ones only when that workspace is `default`. `POST /repos`
registers the repository in the route's workspace, or, on `/api/v1/repos` only, in `workspace`, a slug, kept from
before these routes; the caller must own or administer that workspace, and a `workspace` other than the route's
answers `invalid`. `POST /github/import` imports into the route's workspace on the same terms. On PostgreSQL,
row-level security keeps each request's queries inside its workspace as well (see
[Workspaces](modes.md#workspaces)).

### Members

`GET /members` lists the workspace's members as `[{userId, login, role}]`, owners first; `POST /members` adds
`{"login": "octocat", "role": "admin"}` (`role` defaults to `member`) and answers `201` with the member;
`PATCH /members/:id` sets `{"role": …}`; `DELETE /members/:id` removes one (`204`). `:id` is the member's GitHub
user id, which identifies them: a login is read from GitHub once, when added, and only shown after that, following
the member's sign-ins. Each route works under `/api/v1/w/:slug/...` for workspace `:slug`, or on `/api/v1/...` for
`default`, and only for its owners and admins: a `member` or `viewer` gets `forbidden`, anyone else `not_found`.
An admin cannot add, change or remove an owner (`forbidden`); demoting or removing the last owner answers
`conflict`, as does adding someone already a member. A login GitHub does not know answers `invalid`, and a GitHub
that could not be reached `unavailable`; with GitHub sign-in off, adding answers `invalid`. A member takes effect at
once, with no step to accept: an added login sees the workspace from its next sign-in, and a removed member's next
request answers `not_found`. Removing a member also takes back their grants.

### Grants

Owners and admins reach every repository of their workspace, and only they register, edit (`PATCH /repos/:hash`,
`link-login`) and delete one. A `member` or `viewer` reaches only the repositories granted to them: any other is
left out of `GET /repos`, the overview, a short key `CO-<ID>`, `?q=` searches and event streams, and its hash, cards
and events answer `not_found`, as for one that does not exist. A grant's `access` is `read` or `write`: `read` reads
the repository and its cards, and every write to them answers `forbidden`; `write` also files, edits, comments on,
queues, reorders, unblocks and closes its cards. A `viewer` only reads, even under a `write` grant.

`GET /grants` lists the workspace's grants as `[{subjectKind, subject, repo, access}]`; `PUT /grants` gives
`{"subject": "583231", "repo": "772154CE", "access": "read"}` and answers with the grant, replacing the subject's
earlier grant of that repository; `DELETE /grants` takes one back (`204`), named by `subject` and `repo` in the body
or the query (`?subject=583231&repo=772154CE`). `subject` is the member's GitHub user id, as a string, and
`subjectKind` is `member` (the default; an agent token's repositories are chosen when it is created, so `token`
answers `invalid` here).
Like the members routes, these work under `/api/v1/w/:slug/...` or on `/api/v1/...` for `default`, for owners and
admins only. A subject that is not a member of the workspace, or a repository outside it, answers `not_found`; a bad
`subjectKind`, `subject` or `access` answers `invalid`. A grant is read on every request, so one taken back is gone
from the caller's next request, and their open streams read what they see again at once.

### Agent tokens

Each member holds their own agent tokens: bearer credentials for MCP and the API in one workspace, for service mode.
`GET /tokens` lists the caller's own as `[{id, userId, login, name, access, allRepos, repos, createdAt, expiresAt,
lastUsedAt}]`, newest first, expired ones too; `POST /tokens` creates one from `{"name": "ci", "access": "write",
"allRepos": true}` or `{"name": "ci", "access": "read", "repos": ["772154CE"]}`, with `expiresInDays` (1..365,
default 90), and answers `201` with the token and its value in `token` (`cot_…`), shown this once: the server keeps
only its SHA-256. `DELETE /tokens/:id` revokes one at once (`204`); its next request answers `401`. Only a person on
the board manages their tokens, and only their own: the bearer token, an agent token or another member's id answers
`forbidden` or `not_found`. A repository the member cannot reach answers `not_found`; a member holds at most 50
tokens in a workspace (`quota_exceeded`).

A token reaches its own workspace alone (any other answers `not_found`) and, there, what both it and its member
reach right now: the repositories granted to the member when their role needs grants, and those named by the token
unless `allRepos`. It writes only when its `access` is `write`, the member is not a `viewer`, and every grant on the
way is `write`; else a write answers `forbidden`. Taking a grant back, demoting the member or removing them (which
revokes their tokens) applies from the token's next request. A token never manages members, grants, tokens or
workspaces, and only an owner's or admin's token for every repository registers one. On the API a token's writes
are recorded under its name on behalf of its member (`hubot / ci`); over MCP under the tool's `agent`, with the
member beside it (`hubot / claude-1`). A token acts as its member's script, never as the person: closing a merged
card, `POST /repos/:hash/merged/close` and filing a tree with `"queue": true` answer `forbidden`, and a card it
queues is recorded as queued by the agent named after the token, so `card_wait` with `queued_by` `human` leaves it
out. An agent token is no session cookie, and a session's value is no bearer
credential: either answers `401`. OAuth access tokens are agent tokens of the member who consented (see
[Clients that sign in with OAuth](modes.md#clients-that-sign-in-with-oauth)).

### Plans

Every workspace is on a plan, which bounds its repositories, members and cards (every type). A new workspace starts
on the built-in `free` plan (3 repositories, 1 member, 1,000 cards); `default` is on the built-in `unlimited` one,
so an upgraded server is never over a limit. Registering a repository (the board, the API, `repo_register` or the
GitHub picker), adding a member, or filing, importing or creating a tree of cards past the plan's limit answers
`quota_exceeded` (409); nothing of a tree past it is kept.

`GET /plan` (or `GET /w/:slug/plan`) answers any member of the workspace with `{workspace, plan: {name, maxRepos,
maxMembers, maxCards}, usage: {repos, members, cards}, state, graceUntil}`; a `null` limit is none.

Only a CardOut admin defines plans and puts a workspace on one: a GitHub login in `CARDOUT_ADMINS`, or, while that
is unset, the server's owner in service mode; in local mode, where every signed-in person counts as the owner, only
the logins in `CARDOUT_ADMINS` are admins (see [Plans and rate limits](modes.md#plans-and-rate-limits)). `PUT /admin/plans/:name`
defines plan `:name` (2 to 40 of `a-z`, `0-9` and `-`, starting with a letter) or changes it, from `{"maxRepos": 10,
"maxMembers": 5, "maxCards": 5000}`; a limit `null` or left out is none, and `maxMembers` is at least 1. The built-in
plans answer `conflict`. `PUT /admin/w/:slug/plan` puts workspace `:slug` on `{"plan": "pro"}` and answers with its
`GET /plan` body; an unknown plan or workspace answers `not_found`. The admin routes take only a person signed in on
the board (a session, sent with an `Origin` except on `GET` and `HEAD`): the bearer token, an agent token and anyone
who is not an admin, a workspace's owner included, answer `forbidden`. Each admin action is in the audit log (below).

### CardOut admins

In service mode the admin routes also read the whole server, deactivate its users and review its repositories (see
[CardOut admins](modes.md#cardout-admins)); outside it these routes answer `not_found`. They refuse whom the plan
routes refuse, and no answer holds a token, a card, an owner's email address or a repository's rules.

| Endpoint                           | Does                                                                          |
| ---------------------------------- | ----------------------------------------------------------------------------- |
| `GET /admin/overview`              | Counts users, workspaces, repositories, cards, sessions and agent tokens.     |
| `GET /admin/users`                 | Lists everyone who has signed in: `?state=active` or `deactivated`.           |
| `GET /admin/users/:id`             | One user, with their workspaces and the repositories borrowing their sign-in. |
| `POST /admin/users/:id/deactivate` | Deactivates the user.                                                         |
| `POST /admin/users/:id/reactivate` | Undoes that.                                                                  |
| `POST /admin/users/:id/signout`    | Ends every session of the user: `{"ended": n}`.                               |
| `GET /admin/repos`                 | Lists the repositories: `?workspace=<slug>`, `?status=`, `?review=`.          |
| `POST /admin/repos/:hash/approve`  | Approves the repository at `{"url": "<the URL shown>"}`.                      |
| `POST /admin/repos/:hash/reject`   | Rejects it, with the same body.                                               |
| `GET /admin/workspaces`            | Lists the workspaces with their plan, usage, state and owners.                |
| `GET /admin/plans`                 | Lists the plans with their limits and how many `workspaces` are on each.      |
| `GET /admin/alerts`                | Names the alert channels that are on: `{"channels": ["slack", "telegram"]}`.  |
| `POST /admin/alerts/test`          | Sends each channel a test message once and answers each one's result.         |

The three lists answer `{"<users|repos|workspaces>": [...], "total": n}`, `total` being how many rows the filters keep.
`?limit=` (1 to 200, default 50) and `?offset=` pick the page; `?q=`, at most 200 characters, keeps the rows holding its
text, ignoring case, in a user's login or name, a repository's name or URL, or a workspace's slug or name.

A user is `{userId, login, name, avatarUrl, firstSignInAt, lastSignInAt, deactivatedAt, deactivatedBy, sessions,
agentTokens}`, the last two counting the live ones; the list and the detail add `protected`, true for the CardOut
admins and the server's owner. `:id` is the GitHub user id. `userId` is `0` for an account from before version 18
that has not signed in since: no route but the list reaches it. The sign-in times are `null` until the first sign-in
after version 40. The detail adds `workspaces`, `[{slug, name, role, soleOwner}]`, `soleOwner` being true when no
other owner of it is active, and `borrowing`, `[{hash, name, workspace}]`, the repositories that read with the user's
sign-in, or would again once they are reactivated.

`deactivate` and `reactivate` answer the user, and change nothing when they already are; `deactivate` answers `conflict`
for a protected user, the caller included, and for anyone while the server's owner has never signed in. A user
nobody knows answers `not_found`.

A repository is `{hash, name, url, workspace, readStatus, lastReadError, lastCheckAt, tokenSource, linkDeactivated,
review, reviewRequestedBy, reviewRequestedAt, reviewedBy, reviewedAt}`, as in [Repositories](#repositories), with
`workspace` `default` for that one; the last four name who asked for the review and who decided it, and when, and are
null when that never happened. `?repo=<hash>` keeps that one alone, `?review=` the `pending`, `approved` or `rejected`
ones, and `GET /admin/overview` counts the pending ones as `pendingRepos`. A workspace is its `GET /plan` body with
`name`, `createdAt` and `owners`, their logins. A plan is `{name, maxRepos, maxMembers, maxCards, builtin, workspaces}`;
a `PUT` of a plan that leaves a limit out removes it, so send back the ones listed.

`approve` and `reject` answer the repository. The decision is about the URL the admin was shown, and an approval
covers that URL alone: without a `url` it answers `invalid`, and `conflict` when the repository now has another one
or none, as after a workspace import that replaced it; an unknown repository answers `not_found`. After a `conflict`,
read the repository again with `GET /admin/repos?repo=<hash>` and decide on what it is now. A rejected repository can
be approved later, but rejecting an approved one answers `conflict`. Deciding
what is already decided changes nothing and is not logged again. Approving starts the repository's first read in the
background. Both work in a read-only workspace.

`GET /admin/alerts` names the [alert channels](modes.md#alerts) that are on, `[]` when none is, and never their
settings. `POST /admin/alerts/test` sends each of them, at once and once, a message saying it is a test and which admin
asked for it, waiting at most 5 seconds for each, and answers `{"results": [{"channel", "ok", "reason"}]}`; `reason` is
`""` when the message went through, else `refused` (the channel turned it down: a wrong webhook, token or chat),
`rate_limited` (the channel answered `429`), `timeout` or `unreachable` (no answer, or a server error). With no channel
on it answers `conflict`, naming the settings. The server takes one test every 10 seconds, whichever admin asks: a
repeat within them answers `429 rate_limited` with `Retry-After` in seconds. Each test writes an `alerts.test` row to
the server-wide audit log.

### Audit log

Every change to a workspace's members and roles, repository grants, agent tokens (never their values), GitHub App
installation, plan and plan state, data key, rules and repositories is written to the audit log in the change's own
transaction: who (`actor`: `{kind, name, member?}`, an agent token's name with its member), what (`action`, with a
`detail` object) and when (`at`). Rows have no limit and never change; the database refuses to update them, and only
deleting the workspace removes its rows.

`GET /audit` (or `GET /w/:slug/audit`) answers the workspace's owners and admins with `{entries: [{seq, at, actor,
action, detail}], next}`, newest first, at most `?limit=` rows (1 to 200, default 50); `?before=<next>` reads the next
page, and `next` is `null` on the last. A member, a viewer and an agent token answer `forbidden`. The actions are
`workspace.create`, `workspace.state`, `member.add`, `member.role`, `member.remove`, `grant.set`, `grant.remove`,
`token.create` (`via: "oauth"` for an OAuth consent), `token.revoke`, `installation.link` (with the installation it
`replaced`), `plan.assign`, `datakey.create`, `datakey.rewrap`, `datakey.replace`, `datakey.reseal`, `rules.change`
(the keys `changed`, their `source` and the agent and member that sent them; the texts stay in the rules log),
`repo.visibility`, `repo.create`, `repo.update` (the names of the settings it `changed` — `url`, `name`, `token`,
`tokenLogin` — never their values), `repo.delete`, `repo.approve` and `repo.reject` (a CardOut admin's decision on the
`repo` and its `url`), `workspace.export` (the `repos` and `cards` the file held) and
`workspace.import` (its `outcome`, `imported` or `refused` with the `reason`, its `onConflict`, the `repos` and
`cards` the file held, and how many it `added` and `replaced`).
The server's own changes, at start or on schedule, have the actor `{kind: "system", name: "cardout"}`.

`GET /admin/audit` answers a CardOut admin, as the other admin routes, with the server-wide rows in the same shape:
`plan.set`, `plan.assign`, `repo.approve` and `repo.reject` (these three in the workspace's own log too) and
`workspace.delete`, which outlive the workspace they name, `user.deactivate`, `user.reactivate` and `user.signout`
(with how many `sessions` it ended), and `alerts.test` (the `results` of the test, without a channel's settings).

### Export

`GET /export` (or `GET /w/:slug/export`) answers the workspace's owners and admins with its board as a download
(`Content-Disposition: attachment; filename="cardout-<slug>-<date>.json"`): the `cardout-board` version 4 file that
`cardout export` writes, holding only this workspace's repositories, with their `workspace` slug (none for the default
workspace), rules and cards with their activity. Like the CLI's file, it has no token, session, secret, member, grant
or installation. A member, a viewer and an agent token answer `forbidden`; someone who is not in the workspace
answers `not_found`. A read-only workspace is still exported. Each export writes a `workspace.export` row to the
workspace's audit log, with who, when and how many repositories and cards it held. A repository that is `pending` or
`rejected` carries that as its `review`; an approved one has no such field.

### Import

`POST /import` (or `POST /w/:slug/import`) lets the workspace's owners and admins import a `cardout-board` file, such
as an export from another server, into this workspace; the body is the file itself, at most 50 MiB. Every repository
goes to this workspace, whatever `workspace` the file names, and keeps its hash and cards. The file has no token, so
while the workspace has no GitHub App installation each repository it adds or replaces carries `needsRelink` until
the server first reads it. A `review` in the file is ignored: the server sets each repository's state itself (see
[Reviewing new repositories](modes.md#reviewing-new-repositories)), and the answer below names it. The query takes:

- `dry_run=true`: answer the preview below and write nothing.
- `on_conflict=refuse` (the default) or `replace`: `replace` deletes each repository already in this workspace with a
  hash in the file, and its cards, before it imports the file's. It needs `confirm=<slug>`, this workspace's slug
  (`default` for the default workspace).

The import is refused whole, and writes nothing, when the file is not a valid `cardout-board` file (`invalid`), when
a repository is already here and is not replaced with the right `confirm`, or one of its URLs is another
repository's here (`conflict`), when another workspace on this server holds one of its hashes, replace or not
(`conflict`, `repository <hash> cannot be imported here`: a workspace is not copied within one server, and the message
does not say that another workspace holds the hash, let alone which), when a repository URL names a host that is not
one of [`CARDOUT_GIT_HOSTS`](modes.md#workspaces) on a server with more than one workspace (`conflict`, as creating
the repository would be refused), when the workspace would then hold more repositories or cards than its plan's
`maxRepos` or `maxCards` (`quota`, or `conflict` when another reason refuses it too), or when the workspace is read
only (`read_only`). A body over 50 MiB answers `413 too_large`: import a larger file on the server with
`cardout import`. A member, a viewer and an agent token answer `forbidden`; someone who is not in the workspace
answers `not_found`.

The answer, the preview of a dry run and the result of an import, is
`{dryRun, added, replaced, refused, repos, cards}`: `added` and `replaced` list
`{hash, name, url, cards, currentCards, review}` (the file's cards, and those a replaced repository holds now; `url` is
the file's, `null` without one, and `review` the state the repository has once imported: `pending`, `approved` or
`rejected`, whatever `review` the file carries), `refused` the reasons a dry run would be refused (empty
once imported), and `repos` and `cards` what the workspace holds after the import. Each import but a dry run, refused
or not, writes a `workspace.import` row to the workspace's audit log.

### Over a plan: grace and read only

A workspace that holds more than its plan allows, put on a smaller plan say, has a `state`: `ok` within its plan,
`grace` while over it for `CARDOUT_GRACE_DAYS` (default 14; see [Plans and rate limits](modes.md#plans-and-rate-limits)),
with `graceUntil` its end, and `read_only` once it ends with the workspace still over. In `grace` everything works
and the board shows the days left. In `read_only` every write scoped to the workspace answers `read_only` (423),
from the board, the API, MCP (`card_pick` included) and OAuth's token grant alike, while reads and exports go on. These
still go through:

- the merge check, which still marks cards `merged`, whatever starts it (its schedule, a webhook or a refresh), and
  the issue sync that mirrors it and creates the issues cards still wait for;
- an owner or admin removing a repository (`DELETE /repos/:hash`) or a member (`DELETE /members/:id`), and revoking an
  agent token (`DELETE /tokens/:id`); deleting the workspace;
- a CardOut admin changing a plan (`PUT /admin/plans/:name`, `PUT /admin/w/:slug/plan`).

Back within its plan, by any of these, a workspace is `ok` at once; the server also settles every workspace each
minute.

### Rate limits

Each credential (an agent token, the bearer token or a session's account), each workspace (in service mode) and each
address of a request without a credential, or with a refused one in service mode, has a budget of requests per minute (see
[Plans and rate limits](modes.md#plans-and-rate-limits)). Past it a request answers `rate_limited` (429) with
`Retry-After`, in seconds. An IPv6 address shares its budget with its `/64`. Outside service mode a local client (see
[Plans and rate limits](modes.md#plans-and-rate-limits)) is never limited, and the probes and the board's own files
never are.

### GitHub App

`GET /installation` answers `{"configured": bool, "installation": {installationId, account, createdAt} | null}` for the
workspace, to its owners and admins; once configured it adds `clientId`, whether GitHub sign-in uses the App's own
client ID (`match`, `mismatch`, or `unknown` while GitHub could not be asked, which asks again at most once a minute),
and on a `mismatch` `appClientId` and `signInClientId`, the two IDs' prefixes (see
[modes](modes.md#sign-in-with-the-apps-client-id)). `POST /installation/start` answers `{"url"}`, the App's install page
with a one-time `state` bound to the caller's session and the workspace (ten minutes); GitHub then sends the browser to
`GET /github/app/setup`, which hands `installation_id` and `state` to the board. `POST /installation` with
`{"installationId", "state"}` links it, from a board session only: a state that is not the caller's live one for this
workspace, an installation `GET /user/installations` does not list for the caller's own sign-in, or one on an account
the caller does not administer (not an active admin of its organization, nor the user it is on; see
[modes](modes.md#a-github-app-instead-of-personal-tokens)), answers `forbidden` and writes nothing; one linked to
another workspace answers `conflict`. All three answer `not_found` while the server has no GitHub App or no GitHub
sign-in. No token is ever returned.

`POST /webhooks/github`, outside `/api/v1`, takes the App's webhooks: `401` without a valid `X-Hub-Signature-256`, `413`
over 1 MiB, `429` past the limit of bad signatures (600 a minute per address, 3000 from all), `400` without
`X-GitHub-Delivery`, `200` `{"status": "duplicate"}` for a delivery id or a body already taken in 24 hours, `200`
`{"status": "pong"}` for `ping`, `202` `{"status": "accepted", "checks": n}` for `push`, `202` `{"status": "accepted",
"guards": n}` for `pull_request` `opened`, `synchronize`, `reopened` or `edited` with `changes.base` (it sets the
`cardout/guard` commit status; see [Rules file guard](modes.md#rules-file-guard)), `400` for a payload that is not JSON
or not shaped as the event it claims, `500` when a GitHub call fails (the delivery stays unrecorded) and `202`
`{"status": "ignored"}` for any other event or action. It is served only while the GitHub App is set; see
[Webhooks](modes.md#webhooks).

## Identity and errors

With GitHub sign-in on, a write that carries an `Origin` header, as the board's do, needs a sign-in and is recorded as
the signed-in GitHub login. Every other request, such as `curl` without `Origin`, is recorded as the human `local`. In
service mode every request but `GET /session` needs the bearer token, an agent token (OAuth access tokens are
agent tokens), the owner's session or a member's, and every write is recorded as the signed-in login (the owner's
for the bearer token; see [Agent tokens](#agent-tokens) for theirs). `/github/*` needs a sign-in,
and answers `not_found` while sign-in is off. Unknown body fields are rejected. Errors come back as
`{"error":{"code":"…","message":"…"}}` with `code` one of `invalid` or
`cross_repo` (400), `unauthorized` (401, sign in with GitHub, or send the bearer token in service mode), `not_found`
(404), `forbidden`, `conflict` or `quota_exceeded` (409), `read_only` (423, see
[Over a plan](#over-a-plan-grace-and-read-only)), `not_approved` (423) when the repository waits for a CardOut
admin's approval or was rejected by one, `rate_limited` (429, see [Rate limits](#rate-limits)),
`unavailable` (502) when the repository could not be reached for a reason that may pass, such as a network failure,
a rate limit or a timeout, `busy` (503) when the database stayed locked too long to write (try again), or `internal`
(500).
