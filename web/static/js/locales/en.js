// English UI strings. Keys are dotted by area; {name} marks a value filled
// in by t(). A plural pair ends in .one and .other, with {n} the count.
// zh-TW.js holds the same keys (i18n.test.js checks they match).
export default {
  // Shared words
  "common.cancel": "Cancel",
  "common.close": "Close",
  "common.retry": "Try again",
  "list.sep": ", ",
  "list.last": "{head} and {last}",
  "toast.dismiss": "Dismiss",
  "markdown.done": "done",
  "markdown.todo": "not done",
  "api.network": "cannot reach the CardOut server",
  "api.http": "request failed with HTTP {status}",

  // Language
  "lang.label": "Language",
  "lang.title": "Language",
  "lang.text":
    "The board's language in this browser. Card text stays as it was written.",

  // Plan
  "plan.title": "Plan",
  "plan.text":
    "What this workspace may hold. A CardOut admin puts it on another plan.",
  "plan.name": "Plan",
  "plan.repos": "Repositories",
  "plan.members": "Members",
  "plan.cards": "Cards",
  "plan.of": "{used} of {max}",
  "plan.unlimitedOf": "{used} (no limit)",
  "plan.state": "State",
  "plan.state.ok": "Active",
  "plan.state.grace": "Over its plan: in a grace period",
  "plan.state.graceUntil": "Over its plan: in a grace period until {at}",
  "plan.state.read_only": "Read only: over its plan",
  "plan.banner.grace": "This workspace is over its plan.",
  "plan.banner.graceText":
    "Everything still works during a grace period; remove repositories or members, or ask a CardOut admin for a larger plan, before it turns read only.",
  "plan.banner.graceDay":
    "Everything still works for 1 more day; remove repositories or members, or ask a CardOut admin for a larger plan, before it turns read only.",
  "plan.banner.graceDays":
    "Everything still works for {days} more days; remove repositories or members, or ask a CardOut admin for a larger plan, before it turns read only.",
  "plan.banner.readOnly": "This workspace is read only.",
  "plan.banner.readOnlyText":
    "It stayed over its plan past the grace period: cards and repositories can be read and exported, and the merge check goes on, but nothing can be changed. An owner or admin may remove repositories or members, or a CardOut admin may change its plan; back within the plan it is writable at once.",

  // Loading
  "load.app": "Loading CardOut…",
  "load.loading": "Loading…",
  "load.error": "Cannot load this page",

  // Statuses and types
  "label.initial": "Initial",
  "label.queued": "Queued",
  "label.planning": "Planning",
  "label.processing": "Processing",
  "label.verifying": "Verifying",
  "label.merged": "Merged",
  "label.closed": "Closed",
  "label.blocked": "Blocked",
  "label.epic": "Epic",
  "label.story": "Story",
  "label.task": "Task",
  "label.bug": "Bug",

  // What each status means, who moves a card on and what comes next
  "stage.initial":
    "Filed and waiting in the backlog; no agent picks it. A human or an agent queues it to approve the work.",
  "stage.queued":
    "Approved for work and waiting in priority order for an agent to pick it. While nobody holds it, a human or an agent can unqueue it back to Initial.",
  "stage.planning":
    "The agent holding it is shaping the approach. It moves the card to Processing once the approach is set.",
  "stage.processing":
    "The agent holding it is building the work on the card's branch. It moves the card to Verifying once the work is built.",
  "stage.verifying":
    "The agent holding it checks the work against the acceptance criteria and the repository rules; a fail sends it back to Processing. Once passed, the merge check marks it Merged when its commit lands.",
  "stage.merged":
    "Its commit, carrying the card's key, has landed on the default branch. Final for agents; only a human can close it to clear the board.",
  "stage.blocked":
    "Cannot move forward without a human. The agent holding it or the merge check sets it; only a human moves it out, to any status but Merged.",
  "stage.closed":
    "Ended: no longer needed, or cleared off the board. A human, or the agent holding it, closes it with a reason; it is final.",

  // Card fields
  "field.repo": "Repository",
  "field.type": "Type",
  "field.subject": "Subject",
  "field.summary": "Summary",
  "field.ac": "Acceptance criteria",
  "field.parent": "Parent",
  "field.stackedOn": "Stacked on",
  "field.dependsOn": "Depends on",
  "field.holder": "Holder",
  "field.agent": "Agent",
  "field.model": "Model",
  "field.branch": "Branch",
  "field.pr": "Pull request",
  "field.issue": "GitHub issue",

  // Form checks
  "form.required": "{what} is required",
  "form.subjectRequired": "Subject is required",
  "form.tooLong": "{what} is {n} characters, the limit is {max}",
  "form.tooManyAc": "There are {n} criteria, the limit is {max}",
  "form.criterion": "Criterion {n}",
  "form.badBranch":
    "Branch takes letters, digits and . _ / - only, not a leading - or ..",
  "form.badPr": "Pull request must be an http or https URL",
  "form.badAgent":
    "Agent must start with a letter and hold only letters, digits and -",
  "form.badModel":
    "Model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -",

  // Time
  "time.justNow": "just now",
  "time.minAgo": "{n} min ago",
  "time.hAgo": "{n} h ago",
  "time.dAgo": "{n} d ago",
  "time.dayTime": "{day}, {time}",
  "time.minutes.one": "{n} minute",
  "time.minutes.other": "{n} minutes",
  "time.hours.one": "{n} hour",
  "time.hours.other": "{n} hours",
  "time.hoursMinutes": "{hours} {minutes}",

  // Keyboard shortcuts
  "keys.title": "Keyboard shortcuts",
  "keys.help": "Show keyboard shortcuts",
  "keys.search": "Search cards",
  "keys.create": "New card",
  "keys.goBoard": "Go to the board",
  "keys.goOverview": "Go to the overview",
  "keys.goSettings": "Go to repo setup",
  "keys.goBlocked": "Go to blocked cards",
  "keys.goClosed": "Go to closed cards",
  "keys.next": "Focus the next card",
  "keys.prev": "Focus the previous card",
  "keys.open": "Open the focused card",
  "keys.comment": "Comment on this card",

  // Navbar and account menu
  "nav.overview": "Overview",
  "workspace.label": "Workspace",
  "nav.board": "Board",
  "nav.settings": "Repo setup",
  "nav.actions": "Actions",
  "menu.account": "Account menu for {login}",
  "menu.menu": "Menu",
  "menu.signedInAs": "Signed in as {login}",
  "menu.signOut": "Sign out",
  "menu.forget": "Sign out and forget my GitHub token",
  "menu.forgetHint":
    "Also unlinks it from repositories imported from GitHub; private ones stop reading until they get a token again.",
  "menu.signedOut": "Signed out",
  "menu.forgotten": "Signed out and forgot your GitHub token",
  "menu.versionLoading": "cardout version loading…",
  "menu.versionUnavailable": "cardout version unavailable",

  // Card menu on a tile
  "menu.open": "Open",
  "menu.comment": "Comment",
  "menu.queue": "Queue",
  "menu.unqueue": "Unqueue",
  "menu.close": "Close",
  "menu.unblock": "Unblock…",
  "menu.up": "Move up",
  "menu.down": "Move down",

  // Live badge
  "live.connecting": "Connecting…",
  "live.live": "Live",
  "live.reconnecting": "Reconnecting…",
  "live.paused": "Paused",

  // While away
  "away.moved.one": "{n} card moved",
  "away.moved.other": "{n} cards moved",
  "away.added.one": "{n} new card",
  "away.added.other": "{n} new cards",
  "away.removed.one": "{n} card left the board",
  "away.removed.other": "{n} cards left the board",
  "away.text": "{list} while you were away",
  "away.notification": "The board changed while this tab was hidden",

  // Board
  "board.loading": "Loading the board…",
  "board.empty.board": "No cards yet: start with a new one",
  "board.empty.filtered": "No cards match this filter",
  "board.empty.initial": "Queue a card to hand it to agents",
  "board.empty.queued": "Agents take the top card",
  "board.empty.planning": "Nothing being planned",
  "board.empty.processing": "No work in progress",
  "board.empty.verifying": "Nothing waiting for checks",
  "board.empty.merged": "Landed work shows here",
  "board.menu.label": "Card actions for {key}",
  "board.menu.tip": "Card actions",
  "board.menu.list": "Actions for {key}",
  "board.fold.none": "No cards",
  "board.fold.hidden.one": "{n} card hidden",
  "board.fold.hidden.other": "{n} cards hidden",
  "board.pick.day": "{day}, ",
  "board.pick.at": "picked at {day}{time} by {agent}",
  "board.pickedBy": "Picked by {agent}",
  "board.queued.one": "Card queued",
  "board.queued.other": "{n} cards queued",
  "board.unqueued.one": "Card unqueued",
  "board.unqueued.other": "{n} cards unqueued",
  "board.notPlaced": "{done}, but not placed there. {reason}",
  "board.assign.agent": "For {agent} agents",
  "board.assign.model": "model {model}",
  "board.waitingOn": "Waiting on {key}",
  "board.depClosed": "{key} was closed",
  "board.side": "Cards off the board",
  "board.more": "More actions",
  "board.unreadable": "Repository unreadable",
  "board.unreadable.detail": "Repository unreadable. {detail}",
  "board.noUrl": "Repository has no URL",
  "board.types": "Types",
  "board.search": "Search cards",
  "board.search.placeholder": "CO-86, 86 or words",
  "board.search.hits.one": "{n} card matches",
  "board.search.hits.other": "{n} cards match",
  "board.clearFilter": "Clear filter",
  "board.filter.hits": "{shown} of {total} cards match",
  "board.closeMerged.label": "Close all merged cards",
  "board.closeMerged.title.one": "Close the merged card?",
  "board.closeMerged.title.other": "Close all {n} merged cards?",
  "board.closeMerged.text.one":
    "This closes the merged card in this repository. Each keeps its merge record in its activity log.",
  "board.closeMerged.text.other":
    "This closes the {n} merged cards in this repository. Each keeps its merge record in its activity log.",
  "board.closeMerged.confirm.one": "Close {n} card",
  "board.closeMerged.confirm.other": "Close {n} cards",
  "board.closeMerged.done.one": "Card closed",
  "board.closeMerged.done.other": "{n} cards closed",
  "board.keys":
    "Alt+↑/↓ moves the card within its column; Alt+←/→ moves it to the column beside it",
  "board.place": "{column}, card {n} of {count}",
  "board.cross.refused": "This card can't move to {column}",
  "board.cross.edge": "No column on that side",
  "board.column": "Column",
  "board.notify.off": "Notify me of changes while this tab is hidden",
  "board.notify.on": "Stop notifying me of changes while this tab is hidden",
  "board.notify.denied":
    "Notifications are blocked for this site in the browser",

  // No repositories yet
  "repos.empty.title": "No repositories yet",
  "repos.empty.github":
    "Pick yours from GitHub, or register a repository by its git URL, to open its board. Agents file cards into it over MCP.",
  "repos.empty.local":
    "Register a repository by its git URL to open its board. Agents file cards into it over MCP.",
  "repos.empty.demo.before": "For sample repositories, start the server with ",
  "repos.empty.demo.after": ".",

  // Card detail
  "card.loading": "Loading the card…",
  "card.loadError": "Cannot load this card",
  "card.notFound": "Card not found",
  "card.notFound.text": "There is no card {key} on this server.",
  "card.backToBoard": "Back to the board",
  "card.closeView": "Close view",
  "card.crumbs": "Parent cards",
  "card.derived": "derived from children",
  "card.stackPaused": "merge check paused until {key} merges",
  "card.depWaiting": "not dispatched until it passes or merges",
  "card.depClosed":
    "closed: this card is not dispatched until its dependencies change",
  "card.derivedTip":
    "Epics and stories take their status from their nested cards, then verify their own criteria",
  "card.nobody": "Nobody",
  "card.noAc": "No acceptance criteria yet",
  "card.nested": "Nested cards",
  "card.noNested": "No nested cards yet",
  "card.activity": "Activity",
  "card.sync.attempts.one": "{n} attempt",
  "card.sync.attempts.other": "{n} attempts",
  "card.sync.failing": "Sync failing ({tries}): {error}",
  "card.sync.next": " · next try ",
  "card.edit": "Edit card",
  "card.addChild": "Add child card",
  "card.unblock": "Unblock card",
  "card.close": "Close card",
  "card.queueLabel": "Queue card",
  "card.unqueueLabel": "Unqueue card",
  "card.queueLabel.n.one": "Queue {n} card",
  "card.queueLabel.n.other": "Queue {n} cards",
  "card.unqueueLabel.n.one": "Unqueue {n} card",
  "card.unqueueLabel.n.other": "Unqueue {n} cards",
  "card.queueNote.single": "Agents can pick it once it is queued.",
  "card.queueNote.nested.one": "Queues the one initial card under it.",
  "card.queueNote.nested.other": "Queues the {n} initial cards under it.",
  "card.unqueueNote.single":
    "Takes it back to initial, where agents cannot pick it.",
  "card.unqueueNote.nested.one":
    "Takes the one queued card under it back to initial.",
  "card.unqueueNote.nested.other":
    "Takes the {n} queued cards under it back to initial.",
  "card.queueTip": "{label}. {note}",
  "card.moveTo": "Move to {status}",
  "card.moveToField": "Move to",
  "card.moved": "Card moved to {status}",
  "card.comment": "Comment",
  "card.commentTitle": "Comment on {key}",
  "card.addComment": "Add comment",
  "card.commentAdded": "Comment added",
  "card.reason": "Reason",
  "card.closeTitle": "Close {key}",
  "card.closed": "Card closed",
  "card.unblockTitle": "Unblock {key}",
  "card.editing": "Editing",
  "card.editTitle": "Edit {key}",
  "card.copyKey": "Copy the full key {key}",
  "card.copyKeyTip": "Copy full key",
  "card.keyCopied": "Copied {key}",
  "card.save": "Save changes",
  "card.noChanges": "No changes to save",
  "card.saved": "Changes saved",
  "card.branchPlaceholder": "feat/short-name",
  "card.dependsPlaceholder": "CO-1A2B3C4D-12, CO-1A2B3C4D-13",

  // Activity log
  "activity.moved": "{who} moved it from {from} to {to}",
  "activity.created": "{who} created the card",
  "activity.comment": "{who} commented",
  "activity.pick": "{who} picked the card",
  "activity.reorder": "{who} reordered the card",
  "activity.close": "{who} closed the card",
  "activity.edit": "{who} edited the card",
  "activity.link": "{who} linked the card",
  "activity.merge": "{who} ran the merge check",
  "activity.block": "{who} blocked the card",
  "activity.queue": "{who} queued the card",
  "activity.unqueue": "{who} unqueued the card",
  "activity.changed": "{who} changed the card",

  // New card
  "create.title": "New card",
  "create.submit": "Create card",
  "create.created": "Card created",
  "create.noParent": "No parent",
  "create.noRepos": "No repositories to add a card to",
  "create.acHint": "One per line",
  "create.agentHint": "Agent name prefix, e.g. claude or codex; empty for any",
  "create.modelHint":
    "e.g. opus, sonnet or a full model ID; empty for the default",
  "create.place": "Place in the list",
  "create.place.top": "Top",
  "create.place.bottom": "Bottom",

  // Status pages
  "status.loading": "Loading cards…",
  "overview.title": "Overview",
  "overview.loading": "Loading repositories…",
  "overview.repo": "Repository",
  "overview.open": "Open the {repo} board",
  "overview.count": "{repo}, {status}: {n}",
  "overview.show": "Show blocked cards in {repo}",
  "overview.hide": "Hide blocked cards in {repo}",
  "overview.list": "Blocked cards in {repo}",
  "status.empty.blocked": "Nothing needs a human right now.",
  "status.empty.closed": "No closed cards yet.",
  "status.noReason": "No block reason recorded",
  "status.blockedAt": "Blocked {when}",

  // Run reports
  "runs.title": "Recent runs",
  "runs.empty": "No run reports yet.",
  "runs.reason": "Ended: {reason}",

  // Merge checker
  "check.label": "Merge checker",
  "check.unreadable":
    "The server cannot read this repository, so merge checks wait",
  "check.noUrl": "No merge checks: the repository has no URL",
  "check.never": "The server has not checked this repository yet",
  "check.last": "Last scan {at} ({ago})",
  "check.due": "The next check is due now",
  "check.next": "Next check in {left}",

  // Sign-in
  "signin.tagline": "Humans deal the cards. Agents pick them out.",
  "signin.github": "Sign in with GitHub",
  "signin.retry": "Try signing in again",
  "signin.note":
    "GitHub asks you to authorize CardOut, then brings you back to the board.",
  "signin.locked":
    "This board is private, and its server has GitHub sign-in turned off. Agents and scripts reach it with the server's token.",
  "signin.error.denied":
    "GitHub sign-in was cancelled. Sign in again and choose Authorize to use the board.",
  "signin.error.state":
    "That sign-in link expired or was already used. Start the sign-in again.",
  "signin.error.exchange":
    "GitHub did not accept the sign-in. Try again; if it keeps failing, check the server's GitHub OAuth app settings.",
  "signin.error.profile":
    "Signed in, but GitHub did not return your profile. Try again in a moment.",
  "signin.error.failed": "GitHub sign-in failed. Try again.",

  // Add repository
  "addRepo.title": "Add repository",
  "addRepo.how": "How to add a repository",
  "addRepo.tab.github": "From GitHub",
  "addRepo.tab.manual": "Manual",
  "addRepo.githubOff":
    "Importing from GitHub needs GitHub sign-in on this server; register by URL under Manual.",

  // Repository forms and read state
  "repo.url": "Repository URL",
  "repo.urlRequired": "repository URL is required",
  "repo.name": "Name",
  "repo.nameHint": "Optional. Defaults to owner/repo from the URL.",
  "repo.token": "Access token",
  "repo.newToken": "New access token",
  "repo.tokenHint":
    "Optional, for a private GitHub repository. Stored encrypted; the board only shows whether one is set.",
  "repo.tokenRequired": "enter the token to save",
  "repo.register": "Register repository",
  "repo.registered": "Registered {name}",
  "repo.addUrl": "Add URL",
  "repo.urlAdded": "Added the URL to {name}",
  "repo.saveToken": "Save token",
  "repo.tokenSaved": "Saved the access token",
  "repo.read.ok": "Read",
  "repo.read.unreadable": "Unreadable",
  "repo.read.noUrl": "No URL",
  "repo.read.pending": "Not read yet",
  "repo.linked": "{name} now reads with your GitHub sign-in",
  "repo.openSetup": "Open Repo setup",
  "repo.useSignIn": "Use my GitHub sign-in",
  "repo.signInAgain": "Sign in to GitHub again",
  "repo.notice.link.setup":
    "GitHub does not show this repository to the server without a token, so its rules and merge checks wait. A private repository needs one: read it with your GitHub sign-in, or give it a token of its own in Repo setup.",
  "repo.notice.link.below":
    "GitHub does not show this repository to the server without a token, so its rules and merge checks wait. A private repository needs one: read it with your GitHub sign-in, or give it a token of its own below.",
  "repo.notice.addtoken.setup":
    "GitHub does not show this repository to the server without a token, so its rules and merge checks wait. A private repository needs one: give it an access token in Repo setup.",
  "repo.notice.addtoken.below":
    "GitHub does not show this repository to the server without a token, so its rules and merge checks wait. A private repository needs one: give it an access token below.",
  "repo.notice.relogin":
    "GitHub no longer accepts the sign-in token this repository reads with, so its rules and merge checks wait. Sign in to GitHub again to renew it; the server reads the repository again right after. A token of its own in Repo setup keeps it from depending on your sign-in.",
  "repo.notice.token.setup":
    "GitHub no longer accepts this repository's access token, so its rules and merge checks wait. Replace the token in Repo setup.",
  "repo.notice.token.below":
    "GitHub no longer accepts this repository's access token, so its rules and merge checks wait. Replace the token below.",

  // Import from GitHub
  "picker.title": "Import from GitHub",
  "picker.lead":
    "Repositories your GitHub account can reach, most recently pushed first. Imports read with your sign-in, private ones included.",
  "picker.loading": "Loading your repositories…",
  "picker.filter": "Filter by name or description",
  "picker.filterLabel": "Filter repositories",
  "picker.all": "Select all shown",
  "picker.allN": "Select all {n} shown",
  "picker.list": "Your GitHub repositories",
  "picker.more": "Load more",
  "picker.private": "Private",
  "picker.import": "Import repositories",
  "picker.importN.one": "Import {n} repository",
  "picker.importN.other": "Import {n} repositories",
  "picker.importing": "Importing",
  "picker.none": "No repositories on this GitHub account.",
  "picker.noMatch": "No repository matches “{query}”.",
  "picker.tooMany": "Pick at most {max} at a time; {n} are picked.",
  "picker.note.created": "Imported",
  "picker.note.linked": "Now reads with your sign-in",
  "picker.note.exists": "Already on the board",
  "picker.note.onBoard": "On the board",
  "picker.note.failed": "import failed",
  "picker.sum.created.one": "Imported {n} repository",
  "picker.sum.created.other": "Imported {n} repositories",
  "picker.sum.linked.one": "{n} now read with your GitHub sign-in",
  "picker.sum.linked.other": "{n} now read with your GitHub sign-in",
  "picker.sum.exists.one": "{n} already on the board",
  "picker.sum.exists.other": "{n} already on the board",
  "picker.sum.error.one": "{n} failed",
  "picker.sum.error.other": "{n} failed",

  // Repo setup
  "setup.loading": "Loading repo setup…",
  "setup.cards.one": "{n} card",
  "setup.cards.other": "{n} cards",
  "setup.exported.one": "Exported {n} card",
  "setup.exported.other": "Exported {n} cards",
  "setup.tabs": "Repo setup sections",
  "setup.tab.attention": "needs attention",
  "setup.tab.general": "General",
  "setup.tab.general.text":
    "This repository's name, key and cards, and the language this browser shows.",
  "setup.tab.rules": "Rules",
  "setup.tab.rules.text":
    "The rules agents follow when they work this repository's cards.",
  "setup.tab.agents": "Agents",
  "setup.tab.agents.text":
    "Connect a coding agent to this server, or register another repository.",
  "setup.tab.tokens": "Tokens",
  "setup.tab.tokens.text":
    "Create your own token for a coding agent, and revoke the ones you no longer use.",
  "setup.tab.source": "Connection",
  "setup.tab.source.text":
    "Where the server reads this repository from, and the token it reads with.",
  "setup.tab.issues": "Integrations",
  "setup.tab.issues.text":
    "Bring this repository's open GitHub issues onto the board.",
  "setup.tab.data": "Data",
  "setup.tab.data.text":
    "Take the cards out as CSV, and choose what search engines see.",
  "setup.tab.danger": "Danger zone",
  "setup.tab.danger.text": "What happens here cannot be undone.",
  "setup.keyPrefix": "Key prefix",
  "setup.nextCard": "Next card",
  "setup.perStatus": "Cards per status",
  "setup.install.title": "Install for agents",
  "setup.install.text":
    "Paste the prompt into your coding agent. It reads the index and installs the skill itself, MCP server included.",
  "setup.install.prompt": "Prompt for your agent",
  "setup.install.promptWhat": "install prompt",
  "setup.install.mcp": "MCP server only",
  "setup.install.mcpWhat": "MCP command",
  "setup.copy": "Copy",
  "setup.copied": "Copied {what}",
  "tokens.title": "Your agent tokens",
  "tokens.text":
    "Give a coding agent its own token for MCP and the API in this workspace. It reaches at most what you reach, and loses a repository as soon as you do.",
  "tokens.name": "Name",
  "tokens.nameRequired": "Name the token.",
  "tokens.access": "Access",
  "tokens.access.write": "Read and write",
  "tokens.access.read": "Read only",
  "tokens.daysLabel": "Expires in (days)",
  "tokens.days": "A token lasts 1 to {max} days.",
  "tokens.allRepos": "Every repository you can reach",
  "tokens.repos": "Repositories",
  "tokens.reposRequired": "Pick at least one repository, or every one.",
  "tokens.create": "Create token",
  "tokens.created": "Created token {name}",
  "tokens.once":
    "Copy the token now: it is shown only this once, and the server keeps only its hash.",
  "tokens.what": "agent token",
  "tokens.none": "You hold no agent tokens in this workspace.",
  "tokens.expires": "Expires",
  "tokens.expired": "Expired",
  "tokens.lastUsed": "last used",
  "tokens.neverUsed": "never used",
  "tokens.revoke": "Revoke {name}",
  "tokens.more": "More actions for {name}",
  "tokens.revoked": "Revoked token {name}",
  "setup.tab.members": "Members",
  "setup.tab.members.text":
    "Who belongs to this workspace, and the role each of them holds. Changes apply at once.",
  "setup.tab.access": "Access",
  "setup.tab.access.text":
    "Which repositories each member and viewer reaches. Owners and admins reach every one.",
  "setup.tab.audit": "Audit log",
  "setup.tab.audit.text":
    "Who changed this workspace's members, roles, access, agent tokens, installation, plan, keys, rules and repositories, and when. Kept until the workspace is deleted.",
  "audit.title": "Audit log",
  "audit.text": "Newest first. Token values are never recorded.",
  "audit.empty": "Nothing recorded yet.",
  "audit.more": "Load more",
  "audit.by": "by {actor}, {at}",
  "audit.system": "CardOut",
  "audit.action.workspace.create": "Workspace created",
  "audit.action.workspace.state": "Plan state changed",
  "audit.action.member.add": "Member added",
  "audit.action.member.role": "Member role changed",
  "audit.action.member.remove": "Member removed",
  "audit.action.grant.set": "Access granted",
  "audit.action.grant.remove": "Access taken back",
  "audit.action.token.create": "Agent token created",
  "audit.action.token.revoke": "Agent token revoked",
  "audit.action.installation.link": "GitHub App linked",
  "audit.action.plan.assign": "Plan changed",
  "audit.action.datakey.create": "Data key created",
  "audit.action.datakey.rewrap": "Data key sealed with a new secret",
  "audit.action.datakey.replace": "Unreadable data key replaced",
  "audit.action.datakey.reseal": "Repository token moved onto the data key",
  "audit.action.rules.change": "Rules changed",
  "audit.action.repo.visibility": "Repository visibility changed",
  "audit.action.repo.create": "Repository added",
  "audit.action.repo.update": "Repository settings changed",
  "audit.action.repo.delete": "Repository deleted",
  "app.title": "GitHub App",
  "app.text":
    "Install the GitHub App on your account or organization and link it here: the repositories it covers then read with the App, without anyone's personal token.",
  "app.install": "Install or link the GitHub App",
  "app.off": "This server has no GitHub App configured.",
  "app.none": "No installation is linked to this workspace yet.",
  "app.linked": "Linked to the installation on {account}.",
  "app.done": "Linked the GitHub App installation on {account}",
  "app.expired":
    "That install link expired or belongs to another session; start it again here.",
  "app.requested":
    "GitHub asked an organization owner to approve the install; link it here once they have.",
  "members.title": "Members",
  "members.text":
    "Owners manage everything; admins manage members, grants and repositories but not owners; members work the repositories granted to them; viewers only read them.",
  "members.none": "This workspace has no members yet.",
  "members.you": "(you)",
  "members.role": "Role",
  "members.roleOf": "Role of {login}",
  "members.role.owner": "Owner",
  "members.role.admin": "Admin",
  "members.role.member": "Member",
  "members.role.viewer": "Viewer",
  "members.lastOwner":
    "The only owner: make someone else an owner before changing or removing this one.",
  "members.ownerByAdmin": "Only an owner can change or remove an owner.",
  "members.changed": "{login} is now {role}",
  "members.remove": "Remove {login}",
  "members.more": "More actions for {login}",
  "members.ask": "Remove from this workspace?",
  "members.removeConfirm": "Remove {login} for good",
  "members.keep": "Keep",
  "members.removed": "Removed {login}",
  "members.inviteTitle": "Invite someone",
  "members.login": "GitHub login",
  "members.loginRequired": "Type a GitHub login.",
  "members.inviteHint":
    "They join at once and see this workspace from their next sign-in.",
  "members.invite": "Invite",
  "members.added": "Added {login} as {role}",
  "access.title": "Repository access",
  "access.text":
    "Read lets them see a repository and its cards; write also lets them file, edit, queue and close cards.",
  "access.none": "No access",
  "access.read": "Read",
  "access.write": "Read and write",
  "access.viewer": "A viewer only reads, so write is not offered.",
  "access.noSubjects":
    "No members or viewers yet: invite one on the Members tab. Owners and admins reach every repository.",
  "access.noRepos": "This workspace has no repositories to grant yet.",
  "access.granted": "{login}: {access} on {repo}",
  "access.revoked": "{login} no longer reaches {repo}",
  "setup.copyBlocked":
    "Copy blocked by the browser. The line is selected; copy it with your keyboard.",
  "setup.public": "Public",
  "setup.private": "Private",
  "setup.private.unknown": "Private (not registered on this server)",
  "setup.seo.title": "Search engines",
  "setup.seo.visibility": "Visibility",
  "setup.seo.files": "Search engine files",
  "setup.seo.page": "Public repo page",
  "setup.seo.what": "YAML snippet",
  "setup.seo.text":
    "To make this repo public, add to .cardout.yaml and land it on the default branch; the agent syncs it on its next run.",
  "setup.lastRead": "Last read ",
  "setup.readError": "the server could not read the repository",
  "setup.register.title": "Register a repository",
  "setup.register.github":
    "Import several of yours from GitHub at once, or add one by its git URL. A repository added by URL opens its setup.",
  "setup.register.local":
    "Add another repository to this server by its git URL. Its setup opens once it is registered.",
  "setup.source.title": "Source",
  "setup.source.addTitle": "Add repository URL",
  "setup.source.noUrl.before":
    "This repository was registered without its git URL, so the server cannot read its ",
  "setup.source.noUrl.after":
    " or check merges itself. Add the URL it is hosted at.",
  "setup.source.url": "URL",
  "setup.source.readStatus": "Read status",
  "setup.source.readError":
    ". Rules and merge checks stay on the last good read until it can.",
  "setup.demo.before": "Demo data comes from ",
  "setup.demo.after": ".",

  // Rules
  "rules.title": "Rules",
  "rules.from": "Rules come from ",
  "rules.from.remote":
    " on the default branch. The server reads it on register, on each merge check, and when you refresh.",
  "rules.from.agent":
    " on the default branch; the agent syncs them on each run.",
  "rules.source": "Source: ",
  "rules.source.sentBy": ", sent by ",
  "rules.source.agent":
    ". The default branch has no .cardout.yaml, so the copy an agent sent with repo_sync stays in force until one is pushed.",
  "rules.source.missing":
    ". The default branch has no .cardout.yaml: the defaults apply until an agent sends its local copy.",
  "rules.refresh": "Refresh rules",
  "rules.refreshing": "Refreshing",
  "rules.refreshed": "Refreshed rules",
  "rules.none": "This server has no rules for the repository.",
  "rules.change":
    "To change a rule, edit .cardout.yaml and land it on the default branch. Editing rules here comes later.",
  "rules.defaultBranch": "Default branch",
  "rules.trailer": "Commit trailer",
  "rules.verify": "Verify commands",
  "rules.verify.none": "None, acceptance criteria only",
  "rules.maxRetries": "Failed verifications before blocked",
  "rules.maxReviewRounds": "Requested changes before blocked",
  "rules.missingAc": "Card without acceptance criteria",
  "rules.missingAc.block": "Blocked when picked",
  "rules.missingAc.work": "Worked as is",
  "rules.handleTime": "Handle time",
  "rules.parallel": "Parallel agents",
  "rules.language": "Card language",
  "rules.language.none": "Not set, each agent's own",
  "rules.skills": "Required skills",
  "rules.skills.none": "None, each agent's own",
  "rules.autoMerge": "Agents merge passed pull requests",
  "rules.autoMerge.on": "Yes, the agent merges",
  "rules.autoMerge.off": "No, left for a human",
  "rules.autoQueuedBy": "Cards auto mode works",
  "rules.autoQueuedBy.human": "Queued by a human",
  "rules.autoQueuedBy.any": "Queued by anyone",
  "rules.origin.built-in": "built-in",
  "rules.origin.home": "home",
  "rules.origin.repo": "repo",
  "rules.defaultsBy":
    "Some rules come from the home defaults (~/.cardout.yaml) sent by ",
  "rules.mergeInterval": "Merge check interval",
  "rules.mergeLimit": "Merge checks before blocked",
  "rules.visibility": "Search visibility",

  // GitHub issues import
  "issues.title": "Import GitHub issues",
  "issues.text":
    "File every open issue of {name} as an initial card linked to its issue: the title becomes the subject, the body the summary, and a bug label makes it a bug. Pull requests stay out, and an issue already on a card is skipped. Add acceptance criteria before you queue them.",
  "issues.import": "Import issues",
  "issues.signIn": "Sign in to import",
  "issues.imported.one": "Imported {n} issue",
  "issues.imported.other": "Imported {n} issues",
  "issues.skip.one": "{n} issue already on a card",
  "issues.skip.other": "{n} issues already on a card",
  "issues.importedSkipped": "{done}; skipped {skip}",
  "issues.nothingNew": "Nothing new: {skip}",
  "issues.none": "No open issues to import",

  // Access token line
  "token.set": "Set",
  "token.notSet": "Not set",
  "token.add": "Add token",
  "token.replace": "Replace",
  "token.remove": "Remove",
  "token.more": "More token actions",
  "token.removeConfirm": "Remove token",
  "token.keep": "Keep it",
  "token.ask": "Remove the token? A private repository becomes unreadable.",
  "token.removed": "Removed the access token",

  // Export
  "export.title": "Export cards",
  "export.text":
    "Download the cards of {name} as a CSV file, in board order, closed and blocked cards included.",
  "export.types": "Types to export",
  "export.csv": "Export CSV",
  "export.selected": "{cards} selected",

  // Rename repository
  "rename.button": "Save name",
  "rename.hint":
    "Shown on the board only; the hash and card keys stay. Leave it empty for {fallback}.",
  "rename.hintNoUrl": "Shown on the board only; the hash and card keys stay.",
  "rename.yaml": "A repo.name in .cardout.yaml replaces it at the next read.",
  "rename.required": "Name is required until the repository has a URL",
  "rename.tooLong": "Name is {n} characters, the limit is {max}",
  "rename.done": "Renamed to {name}",

  // Delete repository
  "delete.title": "Delete repository",
  "delete.text":
    "Removes {name} from CardOut for good. The git repository itself is not touched. This deletes:",
  "delete.what.cards": "its {cards}, with their comments and history",
  "delete.what.links": "their branches, pull request links and dependencies",
  "delete.what.runs": "its run reports and the rules read from it",
  "delete.what.token": "its stored access token",
  "delete.export":
    "Deleted cards cannot be brought back. Export them first if you may need them:",
  "delete.exportLink": "Export cards",
  "delete.confirm": "Type {name} to confirm",
  "delete.mismatch": "Type the repository name exactly as shown",
  "delete.button": "Delete repository",
  "delete.done": "Deleted {name}",
};
