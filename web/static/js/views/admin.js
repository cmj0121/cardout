// The CardOut admin's control panel (#/admin), outside every workspace: the server's counts,
// its users (views/admin-users.js), every workspace's repositories with the review of new ones, the workspaces with their plans, the server-wide audit
// log and the alert channels (views/admin-alerts.js). Only a CardOut admin reaches it: app.js sends anyone else to the board, and the server
// refuses them too.
import { ADMIN_TABS } from "../lib/router.js";
import {
  clear,
  errorLine,
  fieldFor,
  h,
  iconAction,
  loadingIn,
  setBusy,
} from "../lib/dom.js";
import { formatDate, listText, t, tn } from "../lib/i18n.js";
import { isClosed } from "../lib/review.js";
import { alertsSection } from "./admin-alerts.js";
import { confirmDialog, usersSection } from "./admin-users.js";
import { auditSection, pagedList } from "./audit.js";
import { sentence } from "./create.js";
import { planRows, stateText } from "./plan.js";
import { readBadge } from "./repo-form.js";
import { setupTabs } from "./settings.js";

// Rows read per page of a list.
export const PAGE = 50;
// How long a typed search waits for the next key before it reads.
export const SEARCH_MS = 250;
// The read statuses the repository filter offers, each with the label the board gives it.
const READ_LABELS = {
  ok: "repo.read.ok",
  unreadable: "repo.read.unreadable",
  no_url: "repo.read.noUrl",
  unknown: "repo.read.pending",
};
// The review states the repository filter offers.
const REVIEWS = ["pending", "approved", "rejected"];
const LIMITS = ["maxRepos", "maxMembers", "maxCards"];
const LIMIT_LABELS = {
  maxRepos: "plan.repos",
  maxMembers: "plan.members",
  maxCards: "plan.cards",
};

// The panel's hash for tab `tab`: Overview is #/admin itself.
export const adminHash = (tab) =>
  !tab || tab === "overview" ? "#/admin" : `#/admin/${tab}`;

// The tab to open: the one the URL names when the panel shows it, else Overview.
export const adminTab = (asked, shown) =>
  shown.includes(asked) ? asked : "overview";

// The overview's counts, one tile each: { key, count, notes, tone }. tone "alarm" or "warn"
// marks a count that needs a look; a note is its text, or { text, href } when a link opens the
// rows behind it.
export function overviewTiles(o) {
  const waiting = o.pendingRepos ?? 0;
  const { grace, readOnly } = o.workspaces;
  const { unreadable } = o.repos;
  return [
    {
      key: "users",
      count: o.users.total,
      notes: [t("admin.count.deactivated", { n: o.users.deactivated })],
    },
    {
      key: "workspaces",
      count: o.workspaces.total,
      notes: [
        t("admin.count.grace", { n: grace }),
        t("admin.count.readOnly", { n: readOnly }),
      ],
      tone: readOnly > 0 ? "alarm" : grace > 0 ? "warn" : null,
    },
    {
      key: "repos",
      count: o.repos.total,
      notes: [
        waiting > 0 && {
          text: t("admin.count.waiting", { n: waiting }),
          href: `${adminHash("repos")}?review=pending`,
        },
        unreadable > 0
          ? {
              text: t("admin.count.unreadable", { n: unreadable }),
              href: `${adminHash("repos")}?status=unreadable`,
            }
          : t("admin.count.unreadable", { n: unreadable }),
      ].filter(Boolean),
      tone: unreadable > 0 ? "alarm" : waiting > 0 ? "warn" : null,
    },
    { key: "cards", count: o.cards, notes: [] },
    { key: "sessions", count: o.sessions, notes: [] },
    { key: "agentTokens", count: o.agentTokens, notes: [] },
  ];
}

const tile = (c) =>
  h(
    "li",
    { class: c.tone ? `admin-count admin-count-${c.tone}` : "admin-count" },
    h("span", { class: "admin-count-n" }, String(c.count)),
    h("span", { class: "admin-count-label" }, t(`admin.count.${c.key}`)),
    c.notes.map((note) =>
      h(
        "p",
        { class: "admin-count-note" },
        note.href ? h("a", { href: note.href }, note.text) : note,
      ),
    ),
  );

// A limit as the plan list shows it: the number, or no limit.
export const limitText = (max) =>
  max == null ? t("admin.plans.noLimit") : String(max);

// How a repository reads: its own token, a borrowed sign-in, or none.
export function tokenText(source) {
  const key = `admin.repos.token.${source}`;
  const text = t(key);
  return text === key ? String(source) : text;
}

// Label and value pairs under a row's name.
export const facts = (pairs) =>
  h(
    "dl",
    { class: "fields admin-facts" },
    pairs.map(([label, value]) =>
      h("div", {}, h("dt", {}, label), h("dd", {}, value)),
    ),
  );

export const section = (id, title, ...body) =>
  h(
    "section",
    { class: "setup-section", "aria-labelledby": id },
    h("h2", { class: "setup-title", id }, title),
    ...body,
  );

// A failed read, with a retry.
const failure = (err, retry) =>
  h(
    "div",
    { class: "list-error", role: "alert" },
    h("p", { class: "list-error-text" }, sentence(err.message)),
    iconAction("button", {
      name: "retry",
      label: t("common.retry"),
      onClick: retry,
    }),
  );

// Reads into slot: the loader while it waits, then draw(value)'s nodes, or the error with a
// retry.
export async function fill(slot, read, draw) {
  slot.replaceChildren();
  const stop = loadingIn(slot, t("load.loading"));
  try {
    const value = await read();
    slot.replaceChildren(...[draw(value)].flat());
  } catch (err) {
    slot.replaceChildren(failure(err, () => fill(slot, read, draw)));
  } finally {
    stop();
  }
}

// A page of an offset-paged admin list, as pagedList reads it; key names the list's items.
export const offsetPage = (read, key) => async (cursor) => {
  const offset = cursor ?? 0;
  const out = await read(offset);
  const items = out[key] ?? [];
  const at = offset + items.length;
  return {
    items,
    total: out.total,
    next: items.length > 0 && at < out.total ? at : null,
  };
};

// A search box that reads a moment after the last key, or at once on Enter.
export function searchBox(id, onSearch, delay) {
  let timer = null;
  const input = h("input", {
    id,
    type: "search",
    name: "q",
    autocomplete: "off",
    spellcheck: "false",
    maxlength: "200",
  });
  input.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(onSearch, delay);
  });
  const stop = () => clearTimeout(timer);
  return {
    input,
    field: fieldFor(id, t("admin.search"), input),
    value: () => input.value.trim(),
    now: () => {
      stop();
      onSearch();
    },
    stop,
  };
}

export const filters = (label, search, ...fields) =>
  h(
    "form",
    {
      class: "admin-filters",
      role: "search",
      "aria-label": label,
      novalidate: true,
      onSubmit: (e) => {
        e.preventDefault();
        search.now();
      },
    },
    search.field,
    fields,
  );

export function overviewSection({ api }) {
  const slot = h("div", { class: "admin-overview" });
  const node = section("admin-overview", t("admin.overview.title"), slot);
  const load = () =>
    fill(
      slot,
      () => api.adminOverview(),
      (o) =>
        h(
          "ul",
          { class: "admin-counts", "aria-label": t("admin.overview.title") },
          overviewTiles(o).map(tile),
        ),
    );
  return { node, load };
}

// Who asked for repo's review and when, then who decided it and when; either may be unknown.
function reviewFacts(repo) {
  const who = (login) => login || t("admin.repos.unknown");
  const when = (at) => (at ? formatDate(at) : t("admin.repos.unknown"));
  const { reviewRequestedBy, reviewRequestedAt, reviewedBy, reviewedAt } = repo;
  const closed = isClosed(repo);
  return [
    ...(closed || reviewRequestedBy || reviewRequestedAt
      ? [
          [t("admin.repos.askedBy"), who(reviewRequestedBy)],
          [t("admin.repos.askedAt"), when(reviewRequestedAt)],
        ]
      : []),
    ...(repo.review !== "pending" && (reviewedBy || reviewedAt)
      ? [
          [
            t(closed ? "admin.repos.rejectedBy" : "admin.repos.approvedBy"),
            who(reviewedBy),
          ],
          [t("admin.repos.decidedAt"), when(reviewedAt)],
        ]
      : []),
  ];
}

// A repository's row. onDecide(repo, approve, button) runs its Approve or Reject, offered while
// it is closed and has the URL an approval is about; the second click of a double click, which
// may land on a row that just moved here, does nothing. why says what a refused decision ran into.
export function repoRow(repo, { onDecide = null, why = null } = {}) {
  const decide = (approve) => {
    const button = iconAction("button", {
      name: approve ? "check" : "close",
      label: t(approve ? "admin.repos.approveOne" : "admin.repos.rejectOne", {
        name: repo.name,
      }),
      className: approve ? "icon-button-primary" : "admin-user-danger",
      dataset: { action: approve ? "approve" : "reject" },
      onClick: (e) => {
        if (!(e.detail > 1)) onDecide(repo, approve, button);
      },
    });
    return button;
  };
  const closed = isClosed(repo);
  return h(
    "li",
    {
      class: closed ? `admin-row admin-review-${repo.review}` : "admin-row",
      dataset: { repo: repo.hash },
      tabindex: "-1",
    },
    h(
      "div",
      { class: "admin-main" },
      h("strong", { class: "admin-name" }, repo.name),
      repo.url
        ? h("code", { class: "admin-url" }, repo.url)
        : h("span", { class: "admin-meta" }, t("repo.read.noUrl")),
      why && h("p", { class: "admin-flag" }, why),
      facts([
        [t("admin.repos.workspace"), repo.workspace],
        ...reviewFacts(repo),
        [t("admin.repos.token"), tokenText(repo.tokenSource)],
        [
          t("admin.repos.checked"),
          repo.lastCheckAt ? formatDate(repo.lastCheckAt) : t("admin.never"),
        ],
      ]),
      repo.readStatus === "unreadable" &&
        repo.lastReadError &&
        h("p", { class: "admin-meta" }, repo.lastReadError),
      repo.linkDeactivated &&
        h("p", { class: "admin-flag" }, t("admin.repos.linkDeactivated")),
      closed &&
        !repo.url &&
        h("p", { class: "admin-meta" }, t("admin.repos.needsUrl")),
    ),
    readBadge(repo),
    closed &&
      repo.url &&
      onDecide &&
      h(
        "div",
        { class: "admin-controls admin-decide" },
        repo.review === "pending" && decide(false),
        decide(true),
      ),
  );
}

// Why a decision on repo, as it was shown, was refused, from what it is now: null when it is
// gone, undefined when that could not be read.
export function refusedText(repo, now, approve) {
  if (now === null) return t("admin.repos.changed.gone", { name: repo.name });
  if (now && !now.url) return t("admin.repos.changed.noUrl");
  if (now && now.url !== repo.url) return t("admin.repos.changed.url");
  if (!approve && now?.review === "approved")
    return t("admin.repos.changed.approved");
  return t("admin.repos.changed.unclear");
}

// How long a decision's question waits before its action works: longer than a double click.
const ARM_MS = 700;

// Every workspace's repositories, searched and filtered by workspace, read status and review;
// query is the URL's, whose status, workspace, review and q start the filters. Opened with no
// filter while repositories wait for approval, it shows those first. onChanged() runs after a
// decision.
export function reposSection({
  api,
  toast,
  query = new URLSearchParams(),
  delay = SEARCH_MS,
  arm = ARM_MS,
  dialog = () => document.getElementById("dialog"),
  onChanged = () => {},
}) {
  const search = searchBox("admin-repo-q", () => paged.load(), delay);
  search.input.value = query.get("q") ?? "";
  const status = h(
    "select",
    { id: "admin-repo-status", name: "status" },
    h("option", { value: "" }, t("admin.repos.anyStatus")),
    Object.entries(READ_LABELS).map(([value, key]) =>
      h("option", { value }, t(key)),
    ),
  );
  status.value = Object.hasOwn(READ_LABELS, query.get("status"))
    ? query.get("status")
    : "";
  const review = h(
    "select",
    { id: "admin-repo-review", name: "review" },
    h("option", { value: "" }, t("admin.repos.anyReview")),
    REVIEWS.map((value) => h("option", { value }, t(`review.${value}`))),
  );
  review.value = REVIEWS.includes(query.get("review"))
    ? query.get("review")
    : "";
  const waiting = h("p", {
    class: "admin-waiting",
    role: "status",
    tabindex: "-1",
  });
  // The rows a decision took out of the list since its first page, by hash: a page asked for
  // before the decision may still hold them.
  const gone = new Set();
  const any = () => h("option", { value: "" }, t("admin.repos.anyWorkspace"));
  const asked = query.get("workspace") ?? "";
  const workspace = h(
    "select",
    { id: "admin-repo-workspace", name: "workspace" },
    any(),
    asked && h("option", { value: asked }, asked),
  );
  workspace.value = asked;
  const filtered = () =>
    Boolean(search.value() || status.value || workspace.value || review.value);
  const page = (offset, limit) =>
    api.adminRepos({
      q: search.value(),
      workspace: workspace.value,
      status: status.value,
      review: review.value,
      limit,
      offset,
    });
  // The next rows. Decisions, of this admin or another, move the server's list under the
  // offset, so a later page is found in two passes that each go one way only. First backward,
  // a window at a time from a page before the offset, until a window holds a row already shown
  // or the list's start is reached. Then forward from there, never back again, until a window
  // gives rows that are not on screen or the list ends. No row comes twice, and none that was
  // in the list at its first page is skipped. A repository that starts to wait meanwhile and
  // sorts before rows already on screen appears only after a reload or a change of filter.
  // The reads are counted against what the list's length allows, so a list that keeps moving
  // ends the load with an error.
  async function more(cursor) {
    if (cursor == null) {
      gone.clear();
      return offsetPage((offset) => page(offset, PAGE), "repos")(null);
    }
    const size = 2 * PAGE;
    const seen = new Set([...list.children].map((el) => el.dataset.repo));
    // Each pass reads a window once at most, of the list as long as the first read found it.
    let reads = 0;
    let most = null;
    const read = async (at) => {
      const out = await page(at, size);
      most ??= Math.ceil(Math.max(out.total, cursor) / size) + 2;
      if (++reads > most) throw new Error(t("admin.repos.moreFailed"));
      return out;
    };
    let at = Math.max(0, cursor - PAGE);
    let out = await read(at);
    while (at > 0 && !out.repos.some((r) => seen.has(r.hash))) {
      at = Math.max(0, at - size);
      out = await read(at);
    }
    for (;;) {
      const items = out.repos.filter(
        (r) => !seen.has(r.hash) && !gone.has(r.hash),
      );
      at += out.repos.length;
      const ended = out.repos.length === 0 || at >= out.total;
      if (items.length > 0 || ended)
        return { items, total: out.total, next: ended ? null : at };
      out = await read(at);
    }
  }
  const paged = pagedList({
    read: more,
    row: (repo) => repoRow(repo, { onDecide }),
    empty: () => t(filtered() ? "admin.repos.noMatch" : "admin.repos.empty"),
    listClass: "admin-list",
    toast,
  });
  status.addEventListener("change", () => paged.load());
  workspace.addEventListener("change", () => paged.load());
  review.addEventListener("change", () => {
    note();
    paged.load();
  });
  const list = paged.nodes[0];
  const node = section(
    "admin-repos",
    t("admin.repos.title"),
    waiting,
    filters(
      t("admin.repos.filters"),
      search,
      fieldFor("admin-repo-workspace", t("admin.repos.workspace"), workspace),
      fieldFor("admin-repo-review", t("admin.repos.review"), review),
      fieldFor("admin-repo-status", t("admin.repos.status"), status),
    ),
    ...paged.nodes,
  );
  node.querySelector(".setup-title").setAttribute("tabindex", "-1");

  // How many repositories of the whole server wait, null while no read has said. The line says
  // so while one does or the filter asks for them; a server that reviews nothing shows none. A
  // failed read keeps the last count, and never stands for none.
  let pending = null;
  let counting = 0;
  function note() {
    const text =
      pending == null
        ? ""
        : pending > 0
          ? tn("admin.repos.waiting", pending)
          : review.value === "pending"
            ? t("admin.repos.waitingNone")
            : "";
    if (waiting.textContent !== text) waiting.textContent = text;
  }
  async function count() {
    const mine = ++counting;
    const total = await api.adminRepos({ review: "pending", limit: 1 }).then(
      (out) => out.total,
      () => null,
    );
    if (mine !== counting || total == null) return;
    pending = total;
    note();
  }

  const rowOf = (hash) =>
    [...list.children].find((el) => el.dataset?.repo === hash);
  // Where focus goes once a decision on hash is over: its row, else a line above the list.
  // Never a button, so a key still held decides nothing more.
  const spot = (hash) =>
    rowOf(hash) ??
    (waiting.textContent ? waiting : node.querySelector(".setup-title"));

  // Shows repo as it is now in its row, without reading the list again: the row leaves once the
  // filter no longer asks for it, unless why, which then says what a decision ran into. Focus
  // follows only when it was in the row.
  function redraw(repo, why = null) {
    const old = rowOf(repo.hash);
    if (!old) return;
    const had = old.contains(document.activeElement);
    const fits = !review.value || review.value === repo.review;
    if (fits || why) old.replaceWith(repoRow(repo, { onDecide, why }));
    else {
      gone.add(repo.hash);
      paged.drop(old);
    }
    if (had) spot(repo.hash).focus();
  }

  // Takes out the row of a repository that is no longer there.
  function remove(hash) {
    const old = rowOf(hash);
    if (!old) return;
    const had = old.contains(document.activeElement);
    gone.add(hash);
    paged.drop(old);
    if (had) spot(hash).focus();
  }

  // Sends the decision on the URL the question showed. A repository that changed meanwhile is
  // read again by its hash, and its row says why nothing was decided.
  async function settle(repo, approve) {
    try {
      const fresh = await (approve ? api.approveRepo : api.rejectRepo)(
        repo.hash,
        repo.url,
      );
      toast(
        t(approve ? "admin.repos.approved" : "admin.repos.rejected", {
          name: repo.name,
        }),
      );
      redraw(fresh);
    } catch (err) {
      if (err.code !== "conflict" && err.code !== "not_found") throw err;
      // null: it is gone; undefined: it could not be read.
      const now = await api.adminRepos({ repo: repo.hash, limit: 1 }).then(
        (out) => out.repos[0] ?? null,
        () => undefined,
      );
      const why = refusedText(repo, now, approve);
      toast(why, "error");
      if (now === null) remove(repo.hash);
      else redraw(now ?? repo, why);
    }
    onChanged();
    count();
  }

  // Asks before a decision, showing the whole URL it is about. The question opens on Cancel and
  // its action waits a moment, so the rest of a double click or a held key confirms nothing.
  function onDecide(repo, approve, opener) {
    const kind = approve ? "approve" : "reject";
    let tried = false;
    const c = confirmDialog(dialog(), {
      title: t(`admin.repos.${kind}.title`, { name: repo.name }),
      action: t(`admin.repos.${kind}One`, { name: repo.name }),
      icon: approve ? "check" : "close",
      danger: !approve,
      opener: null,
      fallback: () => (!tried && opener.isConnected ? opener : spot(repo.hash)),
      toast,
      arm,
      run: () => {
        tried = true;
        return settle(repo, approve);
      },
    });
    c.slot.append(
      h("code", { class: "admin-url" }, repo.url),
      h("p", { class: "admin-confirm-text" }, t(`admin.repos.${kind}.text`)),
    );
  }

  async function load() {
    const workspaces = loadWorkspaces();
    await count();
    // Unknown is not none: the waiting ones still come first.
    if (pending !== 0 && !filtered()) review.value = "pending";
    note();
    await Promise.all([workspaces, paged.load()]);
  }

  // The workspace filter offers the first page of every workspace, and the asked one
  // whether or not it is on that page; without the page, only the asked one.
  async function loadWorkspaces() {
    let out;
    try {
      out = await api.adminWorkspaces({ limit: 200 });
    } catch {
      return;
    }
    const want = workspace.value;
    const listed = out.workspaces.some((w) => w.workspace === want);
    workspace.replaceChildren(
      any(),
      want && !listed && h("option", { value: want }, want),
      ...out.workspaces.map((w) =>
        h(
          "option",
          { value: w.workspace },
          w.name && w.name.toLowerCase() !== w.workspace
            ? `${w.name} (${w.workspace})`
            : w.name || w.workspace,
        ),
      ),
    );
    workspace.value = want;
  }

  return {
    node,
    load,
    stop: search.stop,
  };
}

// The workspaces with their plan, usage, state and owners; each one's plan is changed from
// the plans list. onAssigned() runs after a plan change.
export function workspacesSection({
  api,
  toast,
  delay = SEARCH_MS,
  onAssigned = () => {},
}) {
  let plans = [];
  // Whether a row on screen was drawn before the plans were read, so offers none.
  let unoffered = false;
  const search = searchBox("admin-workspace-q", () => paged.load(), delay);

  function row(ws) {
    const slug = ws.workspace;
    const name = ws.name || slug;
    // Not admin-plan-…: the plan form's own ids sit there, and a slug may be "name".
    const id = `admin-ws-plan-${slug}`;
    if (plans.length === 0) unoffered = true;
    const names = plans.map((p) => p.name);
    if (!names.includes(ws.plan.name)) names.unshift(ws.plan.name);
    const select = h(
      "select",
      {
        id,
        name: "plan",
        "aria-label": t("admin.workspaces.planOf", { name }),
        disabled: plans.length === 0,
      },
      names.map((n) => h("option", { value: n }, n)),
    );
    select.value = ws.plan.name;
    const node = h(
      "li",
      { class: `admin-row admin-state-${ws.state}` },
      h(
        "div",
        { class: "admin-main" },
        h("strong", { class: "admin-name" }, name),
        h("code", { class: "admin-meta" }, slug),
        facts([
          [
            t("admin.workspaces.owners"),
            ws.owners?.length
              ? listText(ws.owners)
              : t("admin.workspaces.noOwner"),
          ],
          ...planRows(ws).map((r) => [r.label, r.text]),
          [t("plan.state"), stateText(ws)],
        ]),
      ),
      h(
        "div",
        { class: "admin-controls" },
        fieldFor(id, t("plan.name"), select),
      ),
    );
    select.addEventListener("change", () => assign(ws, node, select));
    return node;
  }

  async function assign(ws, node, select) {
    const plan = select.value;
    if (plan === ws.plan.name) return;
    setBusy(select, true);
    try {
      const out = await api.assignPlan(ws.workspace, plan);
      const fresh = row({ ...ws, ...out });
      node.replaceWith(fresh);
      fresh.querySelector("select")?.focus();
      toast(
        t("admin.workspaces.assigned", { name: ws.name || ws.workspace, plan }),
      );
      onAssigned();
    } catch (err) {
      select.value = ws.plan.name;
      toast(sentence(err.message), "error");
    } finally {
      setBusy(select, false);
    }
  }

  const paged = pagedList({
    read: offsetPage(
      (offset) =>
        api.adminWorkspaces({ q: search.value(), limit: PAGE, offset }),
      "workspaces",
    ),
    row,
    empty: () =>
      t(search.value() ? "admin.workspaces.noMatch" : "admin.workspaces.empty"),
    listClass: "admin-list",
    toast,
  });
  const node = section(
    "admin-workspaces",
    t("admin.workspaces.title"),
    filters(t("admin.workspaces.filters"), search),
    ...paged.nodes,
  );
  return {
    node,
    load: paged.load,
    // The plans a workspace may be put on; rows drawn without them are read again.
    setPlans: (list) => {
      plans = list;
      if (!unoffered || list.length === 0) return;
      unoffered = false;
      paged.load();
    },
    stop: search.stop,
  };
}

const invalid = (message, field) =>
  Object.assign(new Error(message), { field });

// The plan form's values → { name, limits }: a limit for each filled box, a whole number of 0
// or more (members 1 or more, as the server checks); an empty box is no limit. A box the
// browser could not read as a number is given as NaN. Throws an error naming its field for a
// bad one.
export function planInput(values) {
  const name = String(values.name ?? "").trim();
  if (name === "") throw invalid(t("admin.plans.nameRequired"), "name");
  const limits = {};
  for (const key of LIMITS) {
    const v = String(values[key] ?? "").trim();
    if (v === "") continue;
    const least = key === "maxMembers" ? 1 : 0;
    if (!/^\d+$/.test(v) || Number(v) < least)
      throw invalid(
        t(least ? "admin.plans.membersInvalid" : "admin.plans.limitInvalid"),
        key,
      );
    limits[key] = Number(v);
  }
  return { name, limits };
}

// The plans with their limits and how many workspaces are on each; a custom plan is edited
// in a form filled from the list, since a limit left out of the save is removed. onPlans(list)
// runs after each read, onSaved() after a save.
export function plansSection({
  api,
  toast,
  onPlans = () => {},
  onSaved = () => {},
}) {
  const slot = h("div", { class: "admin-plans" });
  let opener = null;
  const heading = h("h3", { class: "setup-subtitle", id: "admin-plan-form" });
  const name = h("input", {
    id: "admin-plan-name",
    name: "name",
    type: "text",
    autocomplete: "off",
    spellcheck: "false",
    maxlength: "40",
    "aria-describedby": "admin-plan-error",
  });
  const boxes = Object.fromEntries(
    LIMITS.map((key) => [
      key,
      h("input", {
        id: `admin-plan-${key}`,
        name: key,
        type: "number",
        min: key === "maxMembers" ? "1" : "0",
        step: "1",
        inputmode: "numeric",
        "aria-describedby": "admin-plan-hint admin-plan-error",
      }),
    ]),
  );
  const error = errorLine("admin-plan-error");
  const save = iconAction("button", {
    type: "submit",
    name: "check",
    label: t("admin.plans.save"),
    className: "icon-button-primary icon-button-labelled",
  });
  const cancel = iconAction("button", {
    name: "close",
    label: t("common.cancel"),
    onClick: () => close(),
  });
  const form = h(
    "form",
    {
      class: "admin-plan-form",
      "aria-labelledby": "admin-plan-form",
      novalidate: true,
      hidden: true,
      onSubmit: (e) => {
        e.preventDefault();
        submit();
      },
    },
    heading,
    fieldFor("admin-plan-name", t("admin.plans.name"), name),
    h(
      "div",
      { class: "admin-plan-limits" },
      LIMITS.map((key) =>
        fieldFor(`admin-plan-${key}`, t(LIMIT_LABELS[key]), boxes[key]),
      ),
    ),
    h(
      "p",
      { class: "field-hint", id: "admin-plan-hint" },
      t("admin.plans.hint"),
    ),
    error,
    h("div", { class: "setup-actions" }, save, cancel),
  );
  const add = iconAction("button", {
    name: "add",
    label: t("admin.plans.new"),
    // Hidden until the plans are read: a new plan's name is checked against them.
    hidden: true,
    onClick: () => open(null, add),
  });

  // The plans last read, and the one the form edits (null for a new one).
  let known = [];
  let editing = null;
  const fields = [name, ...Object.values(boxes)];
  const unmark = () => fields.forEach((f) => f.removeAttribute("aria-invalid"));

  // Opens the form for plan (null for a new one), filled with its limits.
  function open(plan, from) {
    opener = from;
    editing = plan;
    error.textContent = "";
    unmark();
    heading.textContent = plan
      ? t("admin.plans.editing", { name: plan.name })
      : t("admin.plans.new");
    name.value = plan?.name ?? "";
    if (plan) name.setAttribute("readonly", "");
    else name.removeAttribute("readonly");
    for (const key of LIMITS) boxes[key].value = plan?.[key] ?? "";
    form.removeAttribute("hidden");
    (plan ? boxes.maxRepos : name).focus();
  }

  function close() {
    form.setAttribute("hidden", "");
    (opener?.isConnected ? opener : add).focus();
    opener = null;
  }

  async function submit() {
    error.textContent = "";
    unmark();
    let input;
    try {
      input = planInput({
        name: name.value,
        // A typo in a number box reads as "", which would remove the limit.
        ...Object.fromEntries(
          LIMITS.map((k) => [
            k,
            boxes[k].validity?.badInput ? NaN : boxes[k].value,
          ]),
        ),
      });
      // Saving a new plan under a known name would replace that plan's limits.
      if (!editing && known.some((p) => p.name === input.name))
        throw invalid(t("admin.plans.taken", { name: input.name }), "name");
    } catch (err) {
      const field = err.field === "name" ? name : boxes[err.field];
      error.textContent = err.message;
      field.setAttribute("aria-invalid", "true");
      field.focus();
      return;
    }
    setBusy(save, true);
    try {
      await api.setPlan(input.name, input.limits);
      toast(t("admin.plans.saved", { name: input.name }));
      opener = null;
      form.setAttribute("hidden", "");
      add.focus();
      await onSaved();
    } catch (err) {
      error.textContent = sentence(err.message);
    } finally {
      setBusy(save, false);
    }
  }

  const planRow = (plan) => {
    const edit =
      !plan.builtin &&
      iconAction("button", {
        name: "edit",
        label: t("admin.plans.edit", { name: plan.name }),
        onClick: () => open(plan, edit),
      });
    return h(
      "li",
      { class: "admin-row" },
      h(
        "div",
        { class: "admin-main" },
        h("strong", { class: "admin-name" }, plan.name),
        plan.builtin &&
          h("span", { class: "admin-meta" }, t("admin.plans.builtin")),
        facts([
          ...LIMITS.map((key) => [t(LIMIT_LABELS[key]), limitText(plan[key])]),
          [
            t("admin.plans.on"),
            tn("admin.plans.workspaces", plan.workspaces ?? 0),
          ],
        ]),
      ),
      edit && h("div", { class: "admin-controls" }, edit),
    );
  };

  const load = () =>
    fill(
      slot,
      async () => {
        try {
          return (await api.adminPlans()).plans ?? [];
        } catch (err) {
          add.setAttribute("hidden", "");
          throw err;
        }
      },
      (list) => {
        known = list;
        add.removeAttribute("hidden");
        onPlans(list);
        return list.length
          ? h("ul", { class: "admin-list" }, list.map(planRow))
          : h("p", { class: "audit-empty" }, t("admin.plans.empty"));
      },
    );

  const node = section(
    "admin-plans",
    t("admin.plans.title"),
    h("p", { class: "setup-text" }, t("admin.plans.text")),
    slot,
    form,
    h("div", { class: "setup-actions" }, add),
  );
  return { node, load };
}

// The address bar shows the tab without a hashchange, so switching tabs keeps what each one
// read and what is typed in it.
const replaceHash = (next) => history.replaceState(null, "", next);

export function render(
  root,
  {
    api,
    session,
    route,
    toast,
    setHash = replaceHash,
    delay = SEARCH_MS,
    arm = ARM_MS,
  },
) {
  const overview = overviewSection({ api });
  const users = usersSection({
    api,
    toast,
    me: session?.user?.login ?? null,
    query: route.params?.tab === "users" ? route.query : undefined,
    delay,
    // The counts change with a user: Overview reads them again when it is next opened.
    onChanged: () => opened.delete("overview"),
  });
  const repos = reposSection({
    api,
    toast,
    query: route.query,
    delay,
    arm,
    onChanged: () => opened.delete("overview"),
  });
  const plans = plansSection({
    api,
    toast,
    onPlans: (list) => workspaces.setPlans(list),
    onSaved: async () => {
      await plans.load();
      await workspaces.load();
    },
  });
  const workspaces = workspacesSection({
    api,
    toast,
    delay,
    onAssigned: () => plans.load(),
  });
  const audit = auditSection({
    api,
    toast,
    read: (before) => api.adminAudit(before),
    id: "admin-audit",
    title: t("admin.audit.title"),
    text: t("admin.audit.text"),
  });
  const alerts = alertsSection({ api });
  const bodies = {
    overview: [overview.node],
    users: [users.node],
    repos: [repos.node],
    workspaces: [workspaces.node, plans.node],
    audit: [audit.node],
    alerts: [alerts.node],
  };
  const loads = {
    overview: overview.load,
    users: users.load,
    repos: repos.load,
    // The plans first, so each workspace's row offers them.
    workspaces: async () => {
      await plans.load();
      await workspaces.load();
    },
    audit: audit.load,
    alerts: alerts.load,
  };
  // Each tab reads once, when it is first opened.
  const opened = new Set();
  const open = (id) => {
    if (opened.has(id)) return;
    opened.add(id);
    loads[id]();
  };
  const shown = ["overview", ...ADMIN_TABS].filter((id) => bodies[id]);
  const tab = adminTab(route.params?.tab, shown);
  const tabs = setupTabs(
    shown.map((id) => ({
      id,
      label: t(`admin.tab.${id}`),
      text: t(`admin.tab.${id}.text`),
      body: bodies[id],
    })),
    tab,
    (id) => {
      setHash(adminHash(id));
      open(id);
    },
    t("admin.tabs"),
  );
  open(tab);
  clear(root);
  root.append(
    h(
      "main",
      { class: "page setup-page admin-page" },
      h("h1", { class: "page-title" }, t("admin.title")),
      tabs.tablist,
      tabs.panels,
    ),
  );
  return () => {
    users.stop();
    repos.stop();
    workspaces.stop();
  };
}
