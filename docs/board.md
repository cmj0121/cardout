# Web board

English | [繁體中文](board.zh-TW.md)

The web board is where humans file, order, queue and follow cards, live, next to the agents working them.

## Opening the board

Open `http://127.0.0.1:8080` after `bin/cardout serve` (or `make run`) to work the server's cards in a browser.
Start with `--demo` to try it on sample repositories; on an empty server the board asks you to register a
repository first.

## Working on the board

- With [GitHub sign-in](modes.md#github-sign-in) on, the board asks you to **Sign in with GitHub** and records
  your changes as your GitHub login; the account menu shows your avatar, **Sign out**, and **Sign out and forget my
  GitHub token**. Without it there is no sign-in, and every change from the board is recorded as the human `local`.
- The repo switcher lists the server's repositories. The board shows the six statuses from `initial` to `merged`
  as kanban columns in one row; `merged` folds its cards by default (the header shows "N cards hidden", click to
  unfold). On a laptop-wide screen the six columns share the width, so `merged` is in view; below that the board
  scrolls sideways. Filter by type: each type chip is its icon alone, named in a tip on hover, keyboard focus or a
  long press; a pressed chip is raised with its icon in colour, one let go of is a grey outline. Changing a filter
  updates the board in place, without a reload. Drag a card to reorder it within its column: a grip of dots at a
  movable tile's left edge, shown on hover and focus (faintly always on a touch screen), marks it as one to pick up,
  and its tooltip names the keys that move it too.
- Every status name explains itself on hover or keyboard focus: each column header, a card's status tag and the
  Blocked and Closed views' titles show what the status means, who moves the card on and what comes next, as
  described in [Lifecycle](lifecycle.md). A screen reader reads it as the name's description.
- The keyboard does the same: with focus on a card, `Alt+↑`/`Alt+↓` moves it within its column, and
  `Alt+←`/`Alt+→` moves it to the column beside it when a drop there is allowed (`initial` ⇄ `queued`, for an empty
  epic or story too); a refused move calls nothing and says why. Focus stays on the card, and a screen reader hears
  its new column and place.
  The tile's tip, open on hover or on focus of its subject, lists these keys.
- `j` and `k` move focus to the next and previous card, column by column and top to bottom, skipping cards a
  search hides; `Enter` opens the card whose tile holds focus (a focused link or button keeps its own `Enter`). In an
  open card, `c` opens the comment box. A live redraw keeps focus on the same card, and `?` lists every key.
- Every view works from the keyboard: Tab and Shift+Tab reach every control in reading order, and the focused one
  always shows an accent ring with at least 3:1 contrast on its background. A dialog keeps Tab inside it while open,
  and on close focus returns to the control that opened it. With reduced motion set in the system, nothing on the
  page animates or transitions.
- The board is icons first: a control, mark or short value names itself in one tooltip, the same everywhere, that
  opens at once on hover, on a control's keyboard focus and on a long press on a touch screen; the board sets no
  native browser `title`. The setup, admin and account pages follow it: a row's or a list's action (Retry, Load more,
  Edit, Cancel, Export, a user's Sign out or Deactivate, the latter in the alarm colour) is an icon too. Only a form's
  commit (Create, Invite, Save, Rename, Delete) and the one call to action of a notice or an empty place (Sign in,
  Add card, Clear filter) write their name out, and may say more in the same tooltip.
- Every `⋯` menu (a card's actions, More actions and the account menu) is one WAI-ARIA menu button: Enter, Space or
  `↓` opens it on its first item (`↑` on its last), the arrow keys, Home and End move between items, Escape or
  picking an item closes it with focus back on its button, and Tab out of it closes it. A live redraw of the
  board waits until an open card menu closes.
- The board updates live: when an agent files, picks or moves a card over MCP, it shows up without a reload. A
  change that names every card it touched makes the board read only those cards again, with the cards that follow
  from them; any other change, and each reconnect, reads the whole board. The
  navbar's badge reads "Live" while the event stream is connected, "Reconnecting…" while it is not, and "Paused"
  while the tab is hidden. Each visible board tab keeps one live connection, and browsers allow about six HTTP/1.1
  connections per origin, so with many board windows open at once later requests wait; hidden tabs release theirs.
- Coming back to a hidden tab shows a short notice of what changed meanwhile ("3 cards moved while you were
  away", with a dismiss button), and the moved cards glide from where you left them; with reduced motion they are
  outlined instead.
- One navbar stays put across the overview, the board, Repo setup and the Dependencies, Blocked and Closed views: the
  brand and repo switcher on the left; then the live badge, the merge checker, the bell, Overview (with two or more
  repositories), Board, [Dependencies](#dependencies-view), Blocked, Closed, Repo setup and New card; then the account
  menu (a person icon while sign-in is off). At every width the views and New card are icons, each named in its
  tip, so the row stays compact; New card is the accent stamp. Blocked counts the repo's blocked cards in a red badge,
  read again on every live change, so the work waiting on a human shows from every view. On the overview the repo
  picker reads **All repositories**; picking one opens its board.
  Switching views keeps it in place, so the bell and the merge checker's countdown carry on, and switching repos
  keeps the view you are on. The view on screen is underlined. With no repository yet, Dependencies, Blocked,
  Closed, Repo setup and New card are dimmed and do nothing, each tip saying to add a repository first; Board stays
  on, as the page that adds the first one, and all come back on once it is added.
  Each view's own controls sit below it: the board's type filter and Blocked and Closed counters (also drop
  targets), the Dependencies view's epic or story picker and finished toggle, and the Blocked view's drop rail.
  The row gives way in steps as the screen narrows. Up to 56rem wide (896px) the brand shows only its logo, the
  account menu drops the login name and the live badge shows "Live" as a dot alone, while "Reconnecting…" and "Paused"
  keep their word. Up to 45rem (720px) the earlier icons fold into More actions, keeping Repo setup (or the repository
  warning) and New card on the row. Up to 40rem (640px) every state of the live badge is a dot alone.
  The brand leads home: the overview while there are two or more repositories, else the current board.
- The overview (`#/overview`) has one row per repository: its name, linking to its board, and its tasks and bugs
  per status from `initial` (to triage) to `merged` (to close) plus `blocked`. Each count opens that column of the
  board, or the Blocked view; a toggle by the blocked count lists those cards with their block reasons. It updates live.
- The bell opts in to a browser notification while the tab is hidden: the browser asks for permission only when
  you click it, and an opted-in tab keeps its live connection while hidden. The bell is greyed out when the browser
  blocks notifications and absent when it has none.
- A tile shows the card's type, short key and subject, a pick mark (the agent's logo) while an agent has picked it —
  hover for "picked at … by …" — and a `⋯` action menu. A card for one agent or model shows the agent's logo, or a
  chip for a model alone, with both named in its tip. While nobody holds a card whose [step](repo-rules.md#steps) is
  for one, the same mark is the step's and its tip says who the card waits for; a card nested under another shows its
  parent's type icon, in the parent's colour, right after the key: its tip names the parent's type, key and subject,
  and a click opens it. A card that depends on another shows an hourglass (with the count when it waits on more than
  one) until that card passes or merges: its tip lists "Waiting on `CO-<ID>`" for each, and it turns red with "… was
  closed" once one was closed having neither passed nor merged, as the card will not be dispatched. An epic or story
  with blocked cards beneath it, at any depth, shows their count in red: its tip lists each one's key, cause and
  reason, as the Blocked link's does, and a click opens the Blocked view.
- The board, the card modal, its activity and its dialogs show a card by its short key `CO-<ID>` (`CO-86` for
  `CO-3F9A1B2C-86`); the full key stays in the URL, and the modal shows it beside a button that copies it.
  `#/card/CO-<ID>` opens the card in the repository of its `?repo=`, else of the board you came from, else the only
  repository with that ID, and moves to the full key's URL; full-key URLs work as before.
- The board's search is a magnifier: a click on it, Tab or `/` opens its box, which stays open while it holds a
  search and folds back to the icon when left empty. It finds a card by `CO-86`, `86`, `#86` or its full key, or by
  words of its subject, and hides the other tiles as you type; each column then counts the tiles it shows, and one
  whose every tile is hidden says no card matches. The search is kept in the URL as `q=` while you type (without a
  new history entry), so a reload or a shared link keeps it; `#/board?q=CO-86` opens the board with it filled in.
- Beside the type chips, a funnel opens the board's other filters: **Agent** keeps the cards assigned to or picked by
  one agent, **Pick** the cards an agent has picked or those it has not, and **Under** one epic or story with every card
  beneath it, at any depth. Each is kept in the URL (`agent=`, `picked=yes` or `no`, `parent=<key>`) and they combine
  with the types and the search. While any is on the funnel is solid with how many, and **Clear filters** in its
  popover, like **Clear filter** on a board they empty, takes them off.
- Opening a card shows it in a modal over the board, most important first: type, key and status, the subject, its
  parent, the card it is stacked on, its dependencies, holder, agent, model, branch, pull request and GitHub issue
  when set, the summary, then the acceptance criteria, nested cards and activity. An epic's or story's
  status is marked as taken from its nested cards; it shows `verifying` while its own goal waits to be verified,
  with its holder while an agent verifies it, and `blocked` when that check found gaps. An epic or story with no
  cards beneath it yet, an [empty goal](cards.md#planning-an-empty-goal), shows its own status instead, unmarked.
- A card with [steps](repo-rules.md#steps) of its own, or in a step its repository sets, also shows its **Current
  step**: who it is for, where that comes from (the card's setting for the step, the card's own agent and model, or the
  repository's rules) and the skills to run, marked when they must be reported before the card leaves the step. While
  nobody holds it, **Holder** says who it waits for, and **Steps set on this card** lists what the card itself sets. A
  card that has passed is in no step. A card with no steps of its own shows no **Current step** in a repository's step
  when no skills must be reported and either its own agent or model wins or the step names neither, such as one that
  sets only an empty skills list.
- **Agent, model and skills per step**, folded in the edit form and under **More options** of a new card, sets a card's
  own steps. Skills are separated by commas, in the order they run; **Run no skills in this step** sets an empty list,
  which an empty field does not. Emptying every field, with **Run no skills in this step** unticked in each step, clears
  the card's steps. Saving changes only the settings you edited, so another person's edit to the others meanwhile stays.
  A refused value is said beside its field and what you typed stays.
- The modal's foot holds **Comment** and one toolbar of icon buttons, each named in its tooltip, for the card's other
  actions that apply. Edit, queue or unqueue, file proposed cards, unblock and close sit side by side; the rarer ones,
  convert type, add a child card and move up or down, fold into one **More actions** `⋯` menu, where their names are
  written out. The card's next step, **File proposed cards**, else **Unblock**, else **Queue**, whichever applies
  first, stands last in the row as the one accent icon, its tooltip saying what it does. On a narrow screen the row
  wraps. **Move up** and **Move down** reorder the card in its board column, as the board's card menu does, and are off
  at either end; a blocked or closed card has none. Comment, Unblock and Close open a small dialog for the text: Escape
  or Cancel closes it without sending, and after sending, focus returns to the button that opened it (the `⋯` button
  for an action from its menu). A link with `?action=comment`, `close`, `unblock` or `convert` opens that dialog at
  once; any other action, such as `?action=queue`, focuses its button, or the `⋯` button for one in its menu.
- **Convert type** in the foot changes a card that is not `merged` or `closed` into another type, through
  [`POST /cards/:key/convert`](api.md#converting-a-cards-type). Pick the new type; a card with cards beneath it also
  picks a mode, and only the modes that change allows are listed. Each choice runs a dry run first and lists every
  card whose type, parent or status would change; **Convert** stays off until that preview succeeds. A refusal shows
  the server's reason with a link to each card it names.
- A card filed beneath a parent the [hierarchy](cards.md#types-and-hierarchy) does not allow is marked **Misplaced in
  the hierarchy** on its board tile, in its detail with the reason, and where it shows as a nested card.
- The activity shows an agent's [reply](mcp.md#replying) as "replied", apart from a comment, and an
  [edit the user confirmed](mcp.md#editing-cards) with the old text in a code block.
- Comments and the summary render as Markdown: headings, lists, task lists, emphasis, inline code, code blocks,
  quotes, links and tables. Raw HTML shows as plain text, links open in a new tab and only `http`, `https` and
  `mailto` links are clickable, and images show as links instead of loading. A full card key, or a short key
  `CO-<ID>` of the same repository, links to that card, except inside code and links. The parser is
  [marked](https://github.com/markedjs/marked) (MIT), vendored in `web/static/vendor/marked/`.
- **New card** in the navbar, or **Add card** at the foot of the `initial` column, opens a form for the repository,
  type, subject, summary, acceptance criteria (one per line), parent, agent, model and place in the list (top or
  bottom, bottom by default). Type, subject, summary and acceptance criteria show first; the repository, parent,
  agent, model, steps, routine and place wait behind **More options**, open from the start when a parent is preset and
  whenever an agent, a model or a step needs fixing. `Ctrl+Enter` (`⌘+Enter` on a Mac) files the card from any field.
  A new card starts in `initial`.
- **Queue** and **Unqueue**, in a tile's `⋯` menu and in the card detail, move a task, a bug or an empty epic or
  story between `initial` and `queued`, or every such card under an epic or story that has cards; the detail's tip
  says how many cards each would move. Dragging one of those cards between the two columns does the same. A queued
  empty goal waits for an agent to plan it into stories or tasks.
- On the board, a queue or unqueue (from the tile's menu, a drag or `Alt+←`/`→`) and a move within a column (a drag,
  `Alt+↑`/`↓` or the menu's Move up and Move down) toast what happened with an **Undo** icon. Undo takes the change
  back: the opposite queue call and, for a task, bug or empty goal, the move to where it was, before the card that was
  below it. The toast stays as long as a notice, and only the newest one offers Undo, so it always takes back the last
  change; a refused undo toasts why.
- The Merged column's header has an archive button, "Close all merged cards", while the column has a card. It asks
  first, saying how many cards it will close, then closes every merged card of the repository; their merge records
  stay in each card's activity log. A single merged card closes from its `⋯` menu like any other (see
  [Lifecycle](lifecycle.md#closing-merged-cards)).
- `blocked` and `closed` are separate views with counters. The blocked view is a work queue for humans: each card shows
  why it is blocked, with **Reply and unblock…** (a limit's **Retry or close…**) as its primary icon to move it back.
  Each group's batch bar offers only **Select all** until a card is picked; then it counts the picked cards and offers
  **Clear selection** and the batch actions. Every button here, in the reply and retry forms too, is an icon named in
  its tooltip. A blocked epic or story shows the gaps and the tasks its goal
  verification proposed; **Unblock…** sends it to `verifying` for another check or to `merged` to accept it. A blocked
  empty goal waits on the tasks its planning agent proposed; **Unblock…** sends it to `queued`, the go-ahead for the
  agent to file them, or to `initial` to queue it later.
- **File proposed cards**, on a blocked goal's row in the blocked view and in its card detail, lists the cards its
  latest block proposes, each with a checkbox and its subject, summary and acceptance criteria to edit, and below
  them, read only, the agent, model, `ref`, routine flag and `depends_on` the proposal sets on that card. Only what
  the dialog shows is sent: any other field in the proposal is dropped. It files the picked ones beneath it in one
  go through [`POST /cards/:key/tree`](api.md#filing-proposed-cards), queued after filing when you tick
  **Queue them after filing**. A card may wait only on a full card key or the `ref` of a card listed before it:
  when a `depends_on` entry is neither, the dialog lists each such card and what it waits on, and refuses to file.
  Unblock or queue the goal again so its agent writes a new proposal that names those cards by `ref`.
- The board fits the screen below the navbar: a column longer than the screen scrolls on its own, and the page,
  the navbar and the other columns stay put. Columns wider than the screen still scroll sideways.
- On a narrow screen the board shows one column at a time, picked from a row of the six columns, each its icon and
  card count and named in its tip, which fits a 360px screen. The counts follow a search, like the columns' own. The
  picked column is kept in the URL's `column=` (with no new history entry), so a reload or a shared link opens on it.
- A sample repository from `--demo` (its URL is on the reserved `.invalid` domain, which never resolves) is never
  read, so it raises no warning in the navbar and opens **Repo setup** on **General**; only it says that demo data
  comes from `cardout serve --demo`.
- When GitHub refuses a repo's token (`repository unreadable: auth`), the board and **Repo setup** say so under
  the navbar: a repo reading with a GitHub sign-in's token offers **Sign in to GitHub again**, which renews the
  token, returns to the page and has the server read the repo again at once; a repo with its own token links to
  **Repo setup** to replace it (see [Modes](modes.md#when-github-refuses-the-borrowed-token)).
- A repo a workspace import brought in while the workspace had no GitHub App installation needs re-linking: the
  export file carries no token. The repo picker marks it `(needs re-linking)`, the navbar shows a warning that opens
  **Repo setup**, and the board and **Connection** explain it; **Connection** offers **Add token** and, to the
  workspace's owners and admins, **Link the GitHub App**. All of it goes once the server reads the repo.
- **Repo setup** sorts its sections into tabs: **General** (name, key and card counts, the workspace's plan and usage,
  the workspace export for its owners and admins, and the UI language), **Rules**, **Agents** (install and register),
  **Tokens** (your own agent tokens, when signed in), **Members**, **Access** and **Audit log** (shown only to a
  signed-in owner or admin of the workspace), **Connection** (source and token), **Integrations** (GitHub issues, shown
  only when they can be imported), **Data** (export and search engines) and **Danger zone** (delete). Each tab opens
  with one line on what it is for and has at most one primary action; a row's removing action (remove a member, revoke
  an agent token, remove a repo's token) waits in that row's `⋯` menu, and deleting the repository only in **Danger
  zone**. The open tab is in the URL, `#/repo/settings/<tab>?repo=<hash>`, so a reload or a shared link opens it again;
  without one, a repo that is unreadable, has no URL or needs re-linking opens on **Connection**, marked with a dot,
  and any other repo on **General**. The tabs follow the WAI-ARIA tabs pattern: the arrow keys, Home and End move
  between them, and on a narrow screen the tab row scrolls on its own.
- **Members** lists the workspace's members with their roles: invite a GitHub login as owner, admin, member or
  viewer, change a role, or remove a member after confirming once. The only owner's role and Remove are disabled,
  with the reason beside them, as are an owner's for an admin, who cannot make owners either. **Access** gives each
  member and viewer **No access**, **Read** or **Read and write** per repository (a viewer only reads, so write is
  not offered); owners and admins reach every repository. Both apply at once (see [API](api.md#members)).
- **Audit log** lists who changed the workspace's members, roles, access, agent tokens, installation, plan, keys,
  rules and repositories, and when, newest first; **Load more** reads the next page (see [API](api.md#audit-log)).
- **Export workspace**, in **Repo setup**'s **General** tab after the plan and shown only to the workspace's owners
  and admins (and to everyone while sign-in is off), downloads the workspace's repositories, rules and cards as one
  `cardout-board` JSON file named `cardout-<slug>-<date>.json`, to import on another server; a refused or failed
  export says why (see [API](api.md#export)).
- **Import workspace**, after it and shown to the same people, takes a `cardout-board` file from another server. Picking
  the file previews it first, writing nothing: the repositories it adds and replaces with their card counts, the
  workspace's totals afterwards, or why it is refused (a hash another workspace holds, the plan's limits, a file over
  50 MiB), which leaves **Import** off. A repository already here is replaced only once **Replace the repositories
  that already exist** is ticked and the workspace's slug typed, as replacing deletes its cards and tokens. The result
  lists each imported repository that needs re-linking, each a link to its **Connection** tab (see
  [API](api.md#import)).
- **Repo setup** (the gear in the navbar) shows the repo's card counts, its **Source** (URL, default
  branch, read status with the last error, and its access token, which you can add, replace or remove), its rules
  in force (read-only: change them in `.cardout.yaml` on the default branch; each of its [steps](repo-rules.md#steps)
  has a row with its source once one is set) with **Refresh rules**, **Export
  CSV**, which downloads the repo's cards in board order, **Add repository**, a dialog with two tabs: **From
  GitHub** picks and imports repositories your account can reach (shown but disabled until GitHub sign-in is on),
  and **Manual** registers one by its git URL with an optional GitHub access token (on a server that reviews new
  repositories both tabs say first that it will wait, see [Waiting for approval](#waiting-for-approval)),
  **Install for agents**, with
  copy buttons for the install prompt and the `claude mcp add` line for the board's address, and **Search
  engines**, which shows the repo's `seo.visibility`, links to `robots.txt`, the sitemaps and, when public,
  `/w/<slug>/r/<hash>`, and a copyable
  `seo:` snippet for `.cardout.yaml`. The version is in the account menu.
- **Name**, in **Repo setup**'s **General** tab and shown whatever the repo's read status, renames the repo on the
  board; the hash and card keys stay. **Save name** with the field empty goes back to `owner/repo`; a name over 200 characters
  shows its error by the field and is not sent. The navbar's repo picker, the overview and every other open board
  show the new name at once. A `repo.name` in `.cardout.yaml` replaces it at the next read.
- **Delete repository**, in **Repo setup**'s **Danger zone** tab and shown whatever the repo's read status (an
  unreadable one included), removes the repo from CardOut for good: it lists what goes (its cards with their
  comments and history, their links and dependencies, its run reports, rules and stored token), points at **Export
  CSV** first, and enables **Delete repository** only once you type the repo's name exactly. The git repository
  is untouched. Then the page goes home, to the overview with many repos or the board, and every other open board
  drops the repo at once (see [Card API](api.md#repositories)).
- **Import GitHub issues**, in **Repo setup** of a `github.com` repository while GitHub sign-in is on, files the
  repo's open issues as `initial` cards, read with the repo's token, and says how many it imported and how many it
  skipped because a card already links to them; signed out, it offers **Sign in to import** instead. When the repo
  has no token or GitHub refuses, it says why and files nothing (see [Card API](api.md#github-issues)). A card
  linked to an issue shows **GitHub issue**, `#12` linking to it, in its detail; its comments, replies and end
  (`merged` or `closed`) are written back to the issue, and while that sync fails the field says why and when it
  tries again (see [Card API](api.md#issue-sync)). In a repo whose `github.issue_sync` is `all`, a new card's field
  says **Waiting to be created** until its issue exists, or why it is not created yet and when the next try is (see
  [Card API](api.md#creating-issues)). **Rules** shows the mode under **GitHub issue sync**.

## Dependencies view

The Dependencies view draws which card waits on which, for the tasks and bugs of one repository. Open it with
**Dependencies** in the navbar, with `g d`, or at `#/deps?repo=<hash>`; add `&parent=<key>` to look under one epic or
story.

Cards stand in columns from left to right: a card with no dependency on show is in the first, and any other is to the
right of every card it depends on. An arrow runs from each dependency to the card that waits on it. A card shows its
subject, type, short key and status, and `+N` when N cards linked to it are not shown. Its tip, on hover or keyboard
focus, adds the full key and a line for each dependency, one that cannot be found included.

The view is read-only: a card has no action menu and arrows cannot be edited. A click on a card opens it in the card
modal, where its dependencies can be changed; the modal's breadcrumb starts with **Dependencies** and leads back here.
The view updates live, keeping your scroll and focus, and `n` files a card from it as it does on the board, the Blocked
and Closed views and Repo setup.

The line tells what a dependency means to the card at the arrow's head (see
[Lifecycle](lifecycle.md#dependencies)):

| Line         | Meaning                                                                                           |
| ------------ | ------------------------------------------------------------------------------------------------- |
| Faint, solid | Done: the dependency passed or merged.                                                            |
| Dark, solid  | Waiting: the dependency is not done, and the card is `initial`, `queued` or `blocked`.            |
| Red, dashed  | Closed having neither passed nor merged: the `initial` or `queued` card will not be dispatched.   |
| Grey, dotted | Not holding the card back: it has started or ended, or it is `blocked` and the dependency closed. |

A card that has started is not held back by an unfinished dependency, so that line is dotted, not dark. For a card that
is started, blocked or finished, the view cannot tell whether a closed dependency passed or merged before it was
closed: the line is dotted either way, and the tip says only that it was closed.

- **Finished cards.** A `merged` or `closed` card is drawn only when an unfinished card depends directly on it, or it on
  one. **Show finished (N)** below the navbar draws the N left out too; a second click hides them again.
- **Cards with no dependencies.** Unfinished tasks and bugs that depend on nothing, and that nothing depends on, are
  folded under the map, with their count. Click the fold to open it.
- **One epic or story.** The picker below the navbar keeps the cards beneath one epic or story, at any depth, and
  sets `parent=` in the URL. A card elsewhere that is directly linked to one of them is still drawn, with a dashed
  border and marked **Outside**. The board's other filters do not apply here, but stay in the URL for the way back.
- **One chain.** Hover a card, or focus it from the keyboard, to highlight every card it waits on and every card that
  waits on it, directly or through others; the rest fades.

When there is nothing to draw, the view says whether no card depends on another or every dependency is finished, and
offers **Clear filter** or **Show finished (N)** where that helps.

## Waiting for approval

On a server that [reviews new repositories](modes.md#reviewing-new-repositories), a repository you add waits until a
CardOut admin approves it, unless you are one. The board says so before and after:

- **Before.** **Add repository**'s two tabs, and the form in **Repo setup** that gives an old repository its first
  URL, say that a CardOut admin approves each new repository and what is off until then.
- **After.** The toast says the repository waits. Its board, its cards and **Repo setup** show a notice: it waits
  for a CardOut admin's approval, or a CardOut admin rejected it, and in both cases the server does not read it and
  its cards cannot be added, queued or picked, while a card an agent already holds can still be finished. A rejected
  one adds that an admin can still approve it later.
- **Marks.** The navbar's repository picker names the state after the repository's name, the alert icon in the
  navbar links to **Repo setup**, and **Source** shows **Waiting for approval** or **Rejected** where the read status
  would be.
- **What is off.** **New card**, queueing, **Refresh rules** and the GitHub issue import are disabled, each saying
  that a CardOut admin has not approved this repository.
- **Import workspace.** The preview shows each repository's URL and says which will wait for a CardOut admin's
  approval and which stay rejected.

The page follows the decision live: once an admin approves the repository the notice goes, the controls come back
and the read status shows the server's first read.

## Look

The board follows the system's light or dark setting and is drawn in graphite: the board is a cool grey desk, the
columns are set a shade darker into it and every card is plain white, so the cards are the brightest thing on screen.
At night the desk goes near-black and each card is a lighter graphite sheet above it. Ink and the primary button are
near-black (light grey at night), with no brand hue; colour is kept for what a status means, so a blocked card is the
loudest thing in view.

Cards move with their shadow. Under the pointer a card rises off the desk and its shadow lengthens; picked up to
drag, it grows a little, turns slightly and casts the long shadow of a card held above the desk, leaving an empty
print where it was. A card that moves on a live change is carried to its new place, and a card set down presses
onto the desk before it rests. With reduced motion set in the system, none of it animates.

## CardOut admin panel

In [service mode](modes.md#cardout-admins), a CardOut admin's account menu has **CardOut admin**, which opens the
admin panel at `#/admin`. It belongs to the server, not to a workspace: no navbar repo or workspace applies, and
anyone else who opens the address goes to the board (the server refuses them too). Outside service mode the entry and
the panel are not there. The panel's sections are tabs, each opening with one line on what it is for, in the URL
(`#/admin/<users|repos|workspaces|audit|alerts>`; **Overview** is `#/admin` itself) and following the WAI-ARIA tabs
pattern as **Repo setup** does. Each tab reads the server the first time it opens; a failed read says why and offers
**Try again**.

- **Overview** counts the server's users (and how many are deactivated), workspaces (how many are over their plan in
  grace and how many are read only), repositories (how many are unreadable and how many wait for approval, each a
  link to them), cards, signed-in sessions and live agent tokens. A count that needs a look is edged in the warning
  or alarm tone.
- **Users** lists everyone who has signed in, a page at a time with **Load more**, searched by login or name and
  filtered by state. Each row shows the user's first and last sign-in, sessions and agent tokens, and whether they are
  deactivated, by whom and when; it opens to their workspaces and the repositories that read with their sign-in.
  **Sign out everywhere**, **Deactivate** and **Reactivate**, each named with the user's login, ask first; before
  deactivating, the question names the repositories that lose their token and the workspaces left without an active
  owner. A CardOut admin and the server's owner cannot be deactivated, which the row says.
- **Repositories** lists every workspace's repositories with their URL, workspace, read status (with the last error
  when unreadable), last read and what they read with, never their cards, tokens or rules; it is searched by name or
  URL and filtered by workspace, read status and approval, and the filters are in the URL. It is also where new
  repositories are [reviewed](modes.md#reviewing-new-repositories): while any waits, the tab opens on the waiting ones
  and says how many there are, and the alert's link (`#/admin/repos`) lands here. A waiting row shows the whole URL
  as plain text, who asked and when, with **Approve** and **Reject**; a rejected row keeps **Approve** and names who
  decided and when. Each asks first, showing the URL the decision is about, opens with the focus on **Cancel**, and
  its action turns on a moment later, so a double click decides nothing. The decision is sent for that URL: when the
  repository has another one by then, or is gone, nothing is decided, and the row is read again and says why. A
  waiting repository without a URL has no buttons and says it needs a URL first.
- **Workspaces** lists each workspace's plan, usage, state and owners; its plan select puts it on another plan at once.
  **Plans** below lists the plans with their limits and how many workspaces are on each: **New plan** defines one,
  and a custom plan's **Edit** opens a form filled from the list (the built-in ones cannot be changed).
- **Audit log** is the server-wide log, newest first: plans defined and assigned, workspaces deleted, users
  deactivated, reactivated or signed out, repositories approved or rejected, and test alerts sent (see [API](api.md#audit-log)).
- **Alerts** lists the [alert channels](modes.md#alerts), Slack and Telegram, each marked on or off with the
  environment settings that turn it on; their values never leave the server, so the tab shows none. With no channel
  on, it says so and what to set. **Send a test** sends one message, naming you, to each channel that is on; it is
  disabled while the test runs, then writes each channel's result into its row (delivered, or why not: refused, rate
  limited by the channel, no answer in time, or unreachable) and reads out how many delivered it. The server takes one
  test every 10 seconds, from any admin: a repeat sooner says how many seconds to wait.

## Run reports

A coordinator holds no card, so the report it writes when a run stops or ends goes to the board instead, through
the `run_report` MCP tool (see [MCP](mcp.md#run-reports)). Below the Blocked and Closed lists, **Recent runs** shows
the repo's ten newest reports, newest first: each with the run's name, when it was filed (the exact time on hover),
why it ended, its Markdown text, and every card it worked with its key (a link to the card), outcome and reason.
A new report appears without a reload.

## Language

The board speaks English and Traditional Chinese (`zh-TW`). Only the board's own words change: a card's subject,
summary, acceptance criteria and comments always show as they were written, and dates and times follow the
chosen language.

- **First visit:** the first `zh` or `en` language in the browser's list decides: `zh-*` (`zh-TW`, `zh-HK`,
  `zh-CN`, …) gets `zh-TW`, `en-*` English; a browser with neither gets English.
- **Switching:** pick a language under **Language** in the account menu (the avatar or `⋯` at the right of the
  navbar) or in **Repo setup**'s **General** tab. The board redraws in it at once, without a reload, and `<html lang>`
  follows.
- **Remembered:** the choice is kept in this browser (`localStorage` key `cardout.locale`) and wins over the
  browser's language on every later visit. Clearing site data goes back to the browser's language.

### Adding a language

The strings live in `web/static/js/locales/`, one ES module per language, each a flat object of dotted keys such
as `"board.add": "Add card"`. `{name}` marks a value filled in at run time, and a count's two forms end in `.one`
and `.other`, picked by the language's plural rules. To add one, say Japanese:

1. Copy `web/static/js/locales/en.js` to `web/static/js/locales/ja.js` and translate every value, keeping the keys
   and every `{name}` as they are.
2. Import it in `web/static/js/lib/i18n.js` and add it to `LOCALES` with its name in its own language:
   `ja: { name: "日本語", messages: ja }`.
3. Teach `detectLocale` in the same file which browser languages map to it (for Japanese, `ja` and `ja-*`).
4. Run `make test`: `web/tests/lib/i18n.test.js` checks every language in `LOCALES` against `en.js` and fails
   when a key or a `{name}` is missing on either side. The files are embedded into the binary with the rest of
   `web/static`, so there is no build step.
