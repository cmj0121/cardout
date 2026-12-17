// Tests for views/admin.js: the CardOut admin's panel, its tabs, the server's counts, the
// repository and workspace lists (the Users tab is in admin-users.test.js) with their filters and pages, changing a workspace's plan,
// editing a custom plan and the server-wide audit log.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import { parse } from "../../static/js/lib/router.js";
import {
  PAGE,
  adminHash,
  adminTab,
  limitText,
  overviewTiles,
  planInput,
  render,
  tokenText,
} from "../../static/js/views/admin.js";
import { ownText, settleAll as settle } from "../support/helpers.js";

afterEach(() => setLocale("en"));

const ADMIN = { authEnabled: true, user: { login: "root", admin: true } };

const repo = (n, extra = {}) => ({
  hash: `AAAA${String(n).padStart(4, "0")}`,
  name: `acme/repo-${n}`,
  url: `https://github.com/acme/repo-${n}`,
  readStatus: "ok",
  ...extra,
});

const WORKSPACES = [
  { slug: "default", name: "Default", createdAt: "2026-11-01T00:00:00Z" },
  {
    slug: "acme",
    name: "Acme",
    createdAt: "2026-11-02T00:00:00Z",
    plan: "free",
    owners: ["ann", "bea"],
    members: 2,
  },
];

const PLANS = [
  { name: "free", maxRepos: 3, maxMembers: 3, maxCards: 500 },
  { name: "unlimited", maxRepos: null, maxMembers: null, maxCards: null },
  { name: "team", maxRepos: 20, maxMembers: null, maxCards: 5000 },
];

function fakeApi(opts = {}) {
  return createFakeApi({
    session: ADMIN,
    workspaces: WORKSPACES,
    plans: PLANS,
    ...opts,
  });
}

// Mounts the panel at hash; → its root, the toasts and the hashes it set.
async function mount(t, api, hash = "#/admin") {
  const dom = installDom();
  t.after(dom.uninstall);
  const root = dom.doc.createElement("div");
  dom.doc.body.append(root);
  const toasts = [];
  const hashes = [];
  const stop = render(root, {
    api,
    route: parse(hash),
    toast: (...args) => toasts.push(args),
    setHash: (h) => hashes.push(h),
    delay: 0,
  });
  t.after(stop);
  await settle();
  return { root, toasts, hashes, doc: dom.doc };
}

const button = (node, label) =>
  [...node.querySelectorAll("button")].find(
    (b) => b.attrs["aria-label"] === label,
  );
const panel = (root, id) => root.querySelector(`#setup-panel-${id}`);
const texts = (node, selector) =>
  [...node.querySelectorAll(selector)].map((n) => n.textContent);
const change = (el, value) => {
  el.value = value;
  el.dispatchEvent({ type: "change" });
};
const type = (el, value) => {
  el.value = value;
  el.dispatchEvent({ type: "input" });
};

test("adminHash and adminTab: Overview is #/admin itself and the fallback", () => {
  assert.equal(adminHash("overview"), "#/admin");
  assert.equal(adminHash(undefined), "#/admin");
  assert.equal(adminHash("repos"), "#/admin/repos");
  const shown = ["overview", "repos"];
  assert.equal(adminTab("repos", shown), "repos");
  assert.equal(adminTab("users", shown), "overview");
  assert.equal(adminTab(undefined, shown), "overview");
});

test("overviewTiles marks what needs a look and links the waiting and unreadable repositories", () => {
  const counts = (o) => ({
    users: { total: 4, deactivated: 1 },
    workspaces: { total: 3, grace: 0, readOnly: 0 },
    repos: { total: 7, unreadable: 0 },
    cards: 90,
    sessions: 5,
    agentTokens: 2,
    ...o,
  });
  const calm = overviewTiles(counts());
  assert.deepEqual(
    calm.map((c) => [c.key, c.count, c.tone ?? null]),
    [
      ["users", 4, null],
      ["workspaces", 3, null],
      ["repos", 7, null],
      ["cards", 90, null],
      ["sessions", 5, null],
      ["agentTokens", 2, null],
    ],
  );
  assert.deepEqual(calm[2].notes, ["0 unreadable"]);
  assert.deepEqual(calm[0].notes, ["1 deactivated"]);
  const grace = overviewTiles(
    counts({ workspaces: { total: 3, grace: 2, readOnly: 0 } }),
  );
  assert.equal(grace[1].tone, "warn");
  const hot = overviewTiles(
    counts({
      workspaces: { total: 3, grace: 2, readOnly: 1 },
      repos: { total: 7, unreadable: 2 },
    }),
  );
  assert.equal(hot[1].tone, "alarm");
  assert.equal(hot[2].tone, "alarm");
  const unreadable = {
    text: "2 unreadable",
    href: "#/admin/repos?status=unreadable",
  };
  const waiting = {
    text: "3 waiting for approval",
    href: "#/admin/repos?review=pending",
  };
  assert.deepEqual(hot[2].notes, [unreadable]);
  const asked = overviewTiles(counts({ pendingRepos: 3 }));
  assert.equal(asked[2].tone, "warn");
  assert.deepEqual(asked[2].notes, [waiting, "0 unreadable"]);
  const both = overviewTiles(
    counts({ repos: { total: 7, unreadable: 2 }, pendingRepos: 3 }),
  );
  assert.equal(both[2].tone, "alarm");
  assert.deepEqual(both[2].notes, [waiting, unreadable]);
});

test("limitText, tokenText and planInput", () => {
  assert.equal(limitText(null), "No limit");
  assert.equal(limitText(0), "0");
  assert.equal(tokenText("login"), "A member's GitHub sign-in");
  assert.equal(tokenText("app"), "app");
  assert.deepEqual(
    planInput({
      name: " team ",
      maxRepos: "10",
      maxMembers: "",
      maxCards: "0",
    }),
    { name: "team", limits: { maxRepos: 10, maxCards: 0 } },
  );
  assert.throws(() => planInput({ name: " " }), { field: "name" });
  for (const bad of ["-1", "1.5", "ten", NaN])
    assert.throws(() => planInput({ name: "x", maxCards: bad }), {
      field: "maxCards",
      message: "A limit is a whole number of 0 or more",
    });
  // The server takes no plan below one member.
  assert.throws(() => planInput({ name: "x", maxMembers: "0" }), {
    field: "maxMembers",
    message: "Members is a whole number of 1 or more",
  });
  assert.deepEqual(planInput({ name: "x", maxMembers: "1" }).limits, {
    maxMembers: 1,
  });
  setLocale("zh-TW");
  assert.equal(limitText(null), "不限");
});

test("the panel opens on Overview with the server's counts", async (t) => {
  const api = fakeApi({
    repos: [repo(1), repo(2, { readStatus: "unreadable" })],
    users: [{ userId: 1, login: "root", sessions: 1, agentTokens: 0 }],
  });
  const { root } = await mount(t, api);
  assert.equal(root.querySelector("h1").textContent, "CardOut admin");
  const tablist = root.querySelector("[role=tablist]");
  assert.equal(tablist.attrs["aria-label"], "CardOut admin sections");
  assert.deepEqual(texts(tablist, "[role=tab]"), [
    "Overview",
    "Users",
    "Repositories",
    "Workspaces",
    "Audit log",
    "Alerts",
  ]);
  assert.equal(
    root.querySelector("#setup-tab-overview").attrs["aria-selected"],
    "true",
  );
  const tiles = [...root.querySelectorAll(".admin-count")];
  assert.deepEqual(
    tiles.map((c) => c.querySelector(".admin-count-label").textContent),
    [
      "Users",
      "Workspaces",
      "Repositories",
      "Cards",
      "Signed-in sessions",
      "Live agent tokens",
    ],
  );
  assert.equal(tiles[2].querySelector(".admin-count-n").textContent, "2");
  assert.equal(tiles[2].className, "admin-count admin-count-alarm");
  assert.equal(
    tiles[2].querySelector("a").attrs.href,
    "#/admin/repos?status=unreadable",
  );
  // Only the tab on screen has read.
  assert.deepEqual(
    api.calls.map((c) => c.method),
    ["adminOverview"],
  );
});

test("a failed read shows why, and Try again reads again", async (t) => {
  let fail = true;
  const api = fakeApi();
  const real = api.adminOverview;
  api.adminOverview = async () => {
    if (fail) throw new Error("the admin API takes a CardOut admin");
    return real();
  };
  const { root } = await mount(t, api);
  const error = root.querySelector(".admin-overview .list-error");
  assert.equal(error.attrs.role, "alert");
  assert.match(error.textContent, /The admin API takes a CardOut admin/);
  fail = false;
  button(error, "Try again").click();
  await settle();
  assert.equal(root.querySelector(".admin-overview .list-error"), null);
  assert.equal(root.querySelectorAll(".admin-count").length, 6);
});

test("switching tabs shows each in the address bar and reads it once", async (t) => {
  const api = fakeApi({
    serverAudit: [
      {
        seq: 1,
        at: "2026-12-01T08:00:00Z",
        actor: { kind: "human", name: "root" },
        action: "plan.set",
        detail: { plan: "team" },
      },
    ],
  });
  const { root, hashes } = await mount(t, api);
  root.querySelector("#setup-tab-audit").click();
  await settle();
  root.querySelector("#setup-tab-overview").click();
  root.querySelector("#setup-tab-audit").click();
  await settle();
  assert.deepEqual(hashes, ["#/admin/audit", "#/admin", "#/admin/audit"]);
  assert.equal(api.calls.filter((c) => c.method === "adminAudit").length, 1);
  const audit = panel(root, "audit");
  assert.equal(audit.querySelector("h2").textContent, "Server audit log");
  assert.deepEqual(texts(audit, ".audit-row strong"), ["Plan defined"]);
});

test("Repositories lists every workspace's, with read status and a deactivated link", async (t) => {
  const api = fakeApi({
    repos: [
      repo(1, {
        workspace: "acme",
        tokenSource: "repo",
        lastCheckAt: "2026-12-01T08:00:00Z",
      }),
      repo(2, {
        readStatus: "unreadable",
        lastReadError: "GitHub answered 404",
        tokenSource: "none",
        linkDeactivated: true,
      }),
    ],
  });
  const { root } = await mount(t, api, "#/admin/repos");
  const list = panel(root, "repos");
  const rows = list.querySelectorAll(".admin-row");
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-1", "acme/repo-2"]);
  assert.match(rows[0].textContent, /Its own token/);
  assert.match(rows[0].textContent, /acme/);
  assert.equal(rows[0].querySelector(".read-badge").textContent, "Read");
  assert.equal(rows[0].querySelector(".admin-flag"), null);
  assert.equal(ownText(rows[1].querySelector(".read-badge")), "Unreadable");
  assert.match(rows[1].textContent, /GitHub answered 404/);
  assert.match(rows[1].textContent, /Never/);
  assert.match(rows[1].querySelector(".admin-flag").textContent, /deactivated/);
  assert.equal(list.querySelector(".list-count").textContent, "2 of 2 shown");
  // The workspace filter offers every workspace.
  assert.deepEqual(texts(list, "#admin-repo-workspace option"), [
    "Every workspace",
    "Default",
    "Acme",
  ]);
});

test("Repositories starts from the URL's filters, and each filter reads again", async (t) => {
  const api = fakeApi({
    repos: [
      repo(1, { workspace: "acme" }),
      repo(2, { readStatus: "unreadable" }),
      repo(3, { readStatus: "unreadable", workspace: "acme" }),
    ],
  });
  const { root } = await mount(t, api, "#/admin/repos?status=unreadable");
  const list = panel(root, "repos");
  assert.equal(list.querySelector("#admin-repo-status").value, "unreadable");
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-2", "acme/repo-3"]);

  change(list.querySelector("#admin-repo-workspace"), "acme");
  await settle();
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-3"]);

  type(list.querySelector("#admin-repo-q"), "repo-9");
  await new Promise((r) => setTimeout(r, 5));
  await settle();
  assert.deepEqual(texts(list, ".admin-name"), []);
  const none = list.querySelector(".audit-empty");
  assert.equal(none.attrs.hidden, undefined);
  assert.equal(none.textContent, "No repository matches these filters.");
  assert.equal(list.querySelector(".list-count").attrs.hidden, "");

  list.querySelector("#admin-repo-q").value = "";
  list.querySelector("form").dispatchEvent({ type: "submit" });
  await settle();
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-3"]);
  assert.deepEqual(
    api.calls.filter((c) => c.method === "adminRepos").at(-1).args,
    [
      {
        q: "",
        workspace: "acme",
        status: "unreadable",
        review: "",
        limit: PAGE,
        offset: 0,
      },
    ],
  );
});

test("Repositories reads a page at a time, and says when there are none", async (t) => {
  const many = Array.from({ length: PAGE + 2 }, (_, i) => repo(i + 1));
  const { root } = await mount(t, fakeApi({ repos: many }), "#/admin/repos");
  const list = panel(root, "repos");
  assert.equal(list.querySelectorAll(".admin-row").length, PAGE);
  assert.equal(
    list.querySelector(".list-count").textContent,
    `${PAGE} of ${PAGE + 2} shown`,
  );
  const more = button(list, "Load more");
  more.click();
  await settle();
  assert.equal(list.querySelectorAll(".admin-row").length, PAGE + 2);
  assert.equal(more.attrs.hidden, "");

  const empty = await mount(t, fakeApi(), "#/admin/repos");
  const none = panel(empty.root, "repos").querySelector(".audit-empty");
  assert.equal(none.textContent, "No workspace has a repository yet.");
});

test("a workspace filter that cannot be read keeps the asked workspace", async (t) => {
  const api = fakeApi({ repos: [repo(1, { workspace: "acme" })] });
  api.adminWorkspaces = async () => {
    throw new Error("down");
  };
  const { root } = await mount(t, api, "#/admin/repos?workspace=acme");
  const list = panel(root, "repos");
  assert.deepEqual(texts(list, "#admin-repo-workspace option"), [
    "Every workspace",
    "acme",
  ]);
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-1"]);
});

test("Workspaces lists each one's plan, usage, state and owners", async (t) => {
  const api = fakeApi({
    repos: [1, 2, 3, 4].map((n) => repo(n, { workspace: "acme" })),
  });
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const [def, acme] = tab
    .querySelectorAll(".admin-list")[0]
    .querySelectorAll(".admin-row");
  assert.equal(def.querySelector(".admin-name").textContent, "Default");
  assert.match(def.textContent, /No owner/);
  assert.equal(acme.className, "admin-row admin-state-grace");
  assert.match(acme.textContent, /ann and bea/);
  assert.match(acme.textContent, /4 of 3/);
  assert.match(acme.textContent, /in a grace period/);
  const select = acme.querySelector("select");
  assert.equal(select.attrs["aria-label"], "Plan of Acme");
  assert.equal(select.value, "free");
  assert.deepEqual(texts(select, "option"), ["free", "unlimited", "team"]);
  // The plans were read before the workspaces, so the rows offer them.
  const order = api.calls.map((c) => c.method);
  assert.ok(order.indexOf("adminPlans") < order.indexOf("adminWorkspaces"));
});

test("a workspace's plan is changed from its row", async (t) => {
  const api = fakeApi({
    repos: [1, 2, 3, 4].map((n) => repo(n, { workspace: "acme" })),
  });
  const { root, toasts, doc } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  change(tab.querySelector("#admin-ws-plan-acme"), "team");
  await settle();
  assert.deepEqual(api.calls.find((c) => c.method === "assignPlan").args, [
    "acme",
    "team",
  ]);
  assert.deepEqual(toasts, [["Put Acme on the team plan"]]);
  const row = tab.querySelector("#admin-ws-plan-acme").closest(".admin-row");
  assert.equal(row.className, "admin-row admin-state-ok");
  assert.match(row.textContent, /4 of 20/);
  assert.equal(doc.activeElement, tab.querySelector("#admin-ws-plan-acme"));
  // The plans list counts it on its new plan.
  const plans = texts(tab, ".admin-plans .admin-row");
  assert.match(plans[2], /team.*1 workspace/);
});

test("a refused plan change puts the select back and says why", async (t) => {
  const api = fakeApi();
  api.assignPlan = async () => {
    throw new Error("plan gone");
  };
  const { root, toasts } = await mount(t, api, "#/admin/workspaces");
  const select = panel(root, "workspaces").querySelector("#admin-ws-plan-acme");
  change(select, "team");
  await settle();
  assert.equal(select.value, "free");
  assert.deepEqual(toasts, [["Plan gone", "error"]]);
  // The same plan again changes nothing.
  change(select, "free");
  await settle();
  assert.equal(toasts.length, 1);
});

test("without the plans list a row offers only its own plan, disabled", async (t) => {
  const api = fakeApi();
  api.adminPlans = async () => {
    throw new Error("down");
  };
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const select = tab.querySelector("#admin-ws-plan-acme");
  assert.equal(select.disabled, true);
  assert.deepEqual(texts(select, "option"), ["free"]);
  assert.ok(tab.querySelector(".admin-plans .list-error"));
});

test("Workspaces is searched", async (t) => {
  const api = fakeApi();
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  type(tab.querySelector("#admin-workspace-q"), "ACM");
  await new Promise((r) => setTimeout(r, 5));
  await settle();
  assert.deepEqual(
    texts(tab.querySelectorAll(".admin-list")[0], ".admin-name"),
    ["Acme"],
  );
  type(tab.querySelector("#admin-workspace-q"), "zzz");
  await new Promise((r) => setTimeout(r, 5));
  await settle();
  assert.equal(
    tab.querySelector(".audit-empty").textContent,
    "No workspace matches this search.",
  );
});

test("a built-in plan cannot be edited; a custom one is, from a form filled from the list", async (t) => {
  const api = fakeApi();
  const { root, toasts, doc } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const rows = [
    ...tab.querySelector(".admin-plans").querySelectorAll(".admin-row"),
  ];
  assert.deepEqual(
    rows.map((r) => r.querySelector(".admin-name").textContent),
    ["free", "unlimited", "team"],
  );
  assert.match(rows[0].textContent, /Built in/);
  assert.equal(rows[0].querySelector("button"), null);
  assert.equal(rows[1].querySelector("button"), null);
  assert.match(rows[1].textContent, /No limit/);
  assert.match(rows[1].textContent, /1 workspace/);

  const form = tab.querySelector(".admin-plan-form");
  assert.equal(form.attrs.hidden, "");
  button(rows[2], "Edit team").click();
  assert.equal(form.attrs.hidden, undefined);
  assert.equal(form.querySelector("h3").textContent, "Edit the team plan");
  const box = (k) => form.querySelector(`#admin-plan-${k}`);
  assert.equal(box("name").value, "team");
  assert.equal(box("name").attrs.readonly, "");
  assert.equal(box("maxRepos").value, 20);
  assert.equal(box("maxMembers").value, "");
  assert.equal(box("maxCards").value, 5000);
  assert.equal(doc.activeElement, box("maxRepos"));

  box("maxCards").value = "x";
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.equal(
    form.querySelector(".form-error").textContent,
    "A limit is a whole number of 0 or more",
  );
  assert.equal(box("maxCards").attrs["aria-invalid"], "true");
  assert.equal(doc.activeElement, box("maxCards"));

  box("maxCards").value = "";
  box("maxMembers").value = "8";
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.deepEqual(api.calls.find((c) => c.method === "setPlan").args, [
    "team",
    { maxRepos: 20, maxMembers: 8 },
  ]);
  assert.deepEqual(toasts, [["Saved the team plan"]]);
  assert.equal(form.attrs.hidden, "");
  const team = tab
    .querySelector(".admin-plans")
    .querySelectorAll(".admin-row")[2];
  assert.match(team.textContent, /8/);
  // The workspaces are read again, so their rows show the new limits.
  assert.equal(
    api.calls.filter((c) => c.method === "adminWorkspaces").length,
    2,
  );
});

test("a new plan is defined from an empty form, and a refused save says why", async (t) => {
  const api = fakeApi();
  const { root, doc } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const form = tab.querySelector(".admin-plan-form");
  const add = button(tab, "New plan");
  add.click();
  const name = form.querySelector("#admin-plan-name");
  assert.equal(form.querySelector("h3").textContent, "New plan");
  assert.equal(name.attrs.readonly, undefined);
  assert.equal(doc.activeElement, name);

  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.equal(form.querySelector(".form-error").textContent, "Name the plan");

  // A known name, built in or custom, would replace that plan: it is refused before sending.
  for (const taken of ["free", "team"]) {
    name.value = taken;
    form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(
      form.querySelector(".form-error").textContent,
      `A plan named ${taken} exists already: edit it in the list instead`,
    );
    assert.equal(name.attrs["aria-invalid"], "true");
  }
  assert.equal(api.calls.filter((c) => c.method === "setPlan").length, 0);
  assert.equal(form.attrs.hidden, undefined);

  name.value = "solo";
  form.querySelector("#admin-plan-maxRepos").value = "1";
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.deepEqual(
    api.calls.filter((c) => c.method === "setPlan").at(-1).args,
    ["solo", { maxRepos: 1 }],
  );
  assert.deepEqual(texts(tab.querySelector(".admin-plans"), ".admin-name"), [
    "free",
    "unlimited",
    "team",
    "solo",
  ]);
  assert.equal(doc.activeElement, add);
  assert.deepEqual(texts(tab.querySelector("#admin-ws-plan-acme"), "option"), [
    "free",
    "unlimited",
    "team",
    "solo",
  ]);

  add.click();
  button(form, "Cancel").click();
  assert.equal(form.attrs.hidden, "");
  assert.equal(doc.activeElement, add);
});

test("the panel reads in zh-TW", async (t) => {
  setLocale("zh-TW");
  const { root } = await mount(t, fakeApi());
  assert.equal(root.querySelector("h1").textContent, "CardOut 管理");
  assert.equal(root.querySelector("#setup-tab-repos").textContent, "儲存庫");
});

test("a number box the browser could not read is refused, not saved as no limit", async (t) => {
  const api = fakeApi();
  const { root, doc } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const team = tab
    .querySelector(".admin-plans")
    .querySelectorAll(".admin-row")[2];
  button(team, "Edit team").click();
  const form = tab.querySelector(".admin-plan-form");
  const cards = form.querySelector("#admin-plan-maxCards");
  // A browser reports "" for "5e" typed in a number box, and says so in validity.
  cards.value = "";
  cards.validity = { badInput: true };
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.equal(api.calls.filter((c) => c.method === "setPlan").length, 0);
  assert.equal(
    form.querySelector(".form-error").textContent,
    "A limit is a whole number of 0 or more",
  );
  assert.equal(cards.attrs["aria-invalid"], "true");
  assert.equal(doc.activeElement, cards);
});

test("the members box asks for at least one member", async (t) => {
  const api = fakeApi();
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  button(tab, "New plan").click();
  const form = tab.querySelector(".admin-plan-form");
  assert.equal(form.querySelector("#admin-plan-maxMembers").attrs.min, "1");
  assert.equal(form.querySelector("#admin-plan-maxRepos").attrs.min, "0");
  form.querySelector("#admin-plan-name").value = "solo";
  form.querySelector("#admin-plan-maxMembers").value = "0";
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.equal(api.calls.filter((c) => c.method === "setPlan").length, 0);
  assert.equal(
    form.querySelector("#admin-plan-maxMembers").attrs["aria-invalid"],
    "true",
  );
  assert.match(
    form.querySelector("#admin-plan-hint").textContent,
    /at least 1 member/,
  );
});

test("a retried plans read offers the plans in the rows drawn without them", async (t) => {
  let fail = true;
  const api = fakeApi();
  const real = api.adminPlans;
  api.adminPlans = async () => {
    if (fail) throw new Error("down");
    return real();
  };
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  assert.equal(tab.querySelector("#admin-ws-plan-acme").disabled, true);
  fail = false;
  button(tab.querySelector(".admin-plans"), "Try again").click();
  await settle();
  const select = tab.querySelector("#admin-ws-plan-acme");
  assert.equal(select.disabled, false);
  assert.deepEqual(texts(select, "option"), ["free", "unlimited", "team"]);
});

test("a workspace's plan select never takes an id of the plan form", async (t) => {
  const api = fakeApi({
    workspaces: [
      ...WORKSPACES,
      { slug: "name", name: "Name", createdAt: "2026-11-03T00:00:00Z" },
      { slug: "form", name: "Form", createdAt: "2026-11-03T00:00:00Z" },
    ],
  });
  const { root } = await mount(t, api, "#/admin/workspaces");
  const ids = [...root.querySelectorAll("[id]")].map((n) => n.id);
  assert.deepEqual(
    ids.filter((id, i) => ids.indexOf(id) !== i),
    [],
  );
  assert.equal(root.querySelector("#admin-plan-name").tag, "input");
  assert.equal(root.querySelector("#admin-plan-form").tag, "h3");
});

test("an asked workspace past the filter's first page stays offered", async (t) => {
  const api = fakeApi({ repos: [repo(1, { workspace: "zeta" })] });
  const { root } = await mount(t, api, "#/admin/repos?workspace=zeta");
  const list = panel(root, "repos");
  assert.deepEqual(texts(list, "#admin-repo-workspace option"), [
    "Every workspace",
    "zeta",
    "Default",
    "Acme",
  ]);
  assert.equal(list.querySelector("#admin-repo-workspace").value, "zeta");
  assert.deepEqual(texts(list, ".admin-name"), ["acme/repo-1"]);
});

test("a save the server refuses says why and keeps the form open", async (t) => {
  const api = fakeApi();
  api.setPlan = async () => {
    throw new Error("maxCards must be 0 or more");
  };
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  button(tab, "New plan").click();
  const form = tab.querySelector(".admin-plan-form");
  form.querySelector("#admin-plan-name").value = "solo";
  form.dispatchEvent({ type: "submit" });
  await settle();
  assert.equal(
    form.querySelector(".form-error").textContent,
    "MaxCards must be 0 or more",
  );
  assert.equal(form.attrs.hidden, undefined);
  assert.equal(button(form, "Save plan").disabled, false);
});

test("New plan waits for the plans list, which its name is checked against", async (t) => {
  let fail = true;
  const api = fakeApi();
  const real = api.adminPlans;
  api.adminPlans = async () => {
    if (fail) throw new Error("down");
    return real();
  };
  const { root } = await mount(t, api, "#/admin/workspaces");
  const tab = panel(root, "workspaces");
  const add = button(tab, "New plan");
  assert.equal(add.attrs.hidden, "");
  fail = false;
  button(tab.querySelector(".admin-plans"), "Try again").click();
  await settle();
  assert.equal(add.attrs.hidden, undefined);
  // A later failed read hides it again.
  fail = true;
  change(tab.querySelector("#admin-ws-plan-acme"), "team");
  await settle();
  assert.equal(add.attrs.hidden, "");
});
