// The CardOut admin's control panel (#/admin), outside every workspace: the server's counts,
// its users (views/admin-users.js), every workspace's repositories, the workspaces with their plans, the server-wide audit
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
import { alertsSection } from "./admin-alerts.js";
import { usersSection } from "./admin-users.js";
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

// The overview's counts, one tile each: { key, count, notes, tone, link }. tone "alarm" or
// "warn" marks a count that needs a look; link opens the rows behind a note.
export function overviewTiles(o) {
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
      notes: [t("admin.count.unreadable", { n: unreadable })],
      tone: unreadable > 0 ? "alarm" : null,
      link: unreadable > 0 ? `${adminHash("repos")}?status=unreadable` : null,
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
    c.notes.map((note, i) =>
      h(
        "p",
        { class: "admin-count-note" },
        c.link && i === c.notes.length - 1
          ? h("a", { href: c.link }, note)
          : note,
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
      className: "icon-button-labelled",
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

export function repoRow(repo) {
  return h(
    "li",
    { class: "admin-row" },
    h(
      "div",
      { class: "admin-main" },
      h("strong", { class: "admin-name" }, repo.name),
      h("span", { class: "admin-meta" }, repo.url ?? t("repo.read.noUrl")),
      facts([
        [t("admin.repos.workspace"), repo.workspace],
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
    ),
    readBadge(repo),
  );
}

// Every workspace's repositories, searched and filtered by workspace and read status; query
// is the URL's, whose status, workspace and q start the filters.
export function reposSection({
  api,
  toast,
  query = new URLSearchParams(),
  delay = SEARCH_MS,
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
    Boolean(search.value() || status.value || workspace.value);
  const paged = pagedList({
    read: offsetPage(
      (offset) =>
        api.adminRepos({
          q: search.value(),
          workspace: workspace.value,
          status: status.value,
          limit: PAGE,
          offset,
        }),
      "repos",
    ),
    row: repoRow,
    empty: () => t(filtered() ? "admin.repos.noMatch" : "admin.repos.empty"),
    listClass: "admin-list",
    toast,
  });
  status.addEventListener("change", () => paged.load());
  workspace.addEventListener("change", () => paged.load());
  const node = section(
    "admin-repos",
    t("admin.repos.title"),
    filters(
      t("admin.repos.filters"),
      search,
      fieldFor("admin-repo-workspace", t("admin.repos.workspace"), workspace),
      fieldFor("admin-repo-status", t("admin.repos.status"), status),
    ),
    ...paged.nodes,
  );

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
    load: () => Promise.all([loadWorkspaces(), paged.load()]),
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
    className: "icon-button-labelled",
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
    className: "icon-button-labelled",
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
        className: "icon-button-labelled",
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
  { api, session, route, toast, setHash = replaceHash, delay = SEARCH_MS },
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
  const repos = reposSection({ api, toast, query: route.query, delay });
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
