// Tests for views/settings.js: each Repo setup section and tab, who sees which,
// and what a redraw keeps.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { DEFAULT_RULES, createFakeApi } from "../support/fake-api.js";
import { STATUSES, TYPES } from "../../static/js/lib/model.js";
import {
  SETUP_STATUSES,
  cardsText,
  confirmsDelete,
  copyText,
  deleteForm,
  deleteSection,
  exportCards,
  exportedText,
  installLines,
  render,
  installSection,
  importedIssuesText,
  issuesSection,
  manageData,
  minutesText,
  MAX_REPO_NAME,
  readError,
  registerSection,
  renameForm,
  renameInput,
  ruleOrigin,
  rulesRows,
  rulesSection,
  rulesSource,
  SEO_SNIPPET,
  SETUP_TABS,
  initialTab,
  setupTabs,
  seoLinks,
  seoSection,
  sourceSection,
  statusRows,
  visibilityText,
} from "../../static/js/views/settings.js";
import { ownText, settle, tipOf, walker } from "../support/helpers.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
    this.style = { setProperty() {} };
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  getAttribute(k) {
    return this.attrs[k] ?? null;
  }
  querySelector() {
    return null;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get value() {
    return this.attrs.value ?? this._value ?? "";
  }
  set value(v) {
    this._value = v;
  }
  focus() {
    this.focused = true;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

const walk = walker(FakeNode);

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
  globalThis.FormData = class {
    constructor(form) {
      return walk(form)
        .filter((n) => n.tag === "input")
        .map((n) => [n.attrs.name, n.value]);
    }
  };
});

const ORIGIN = "http://127.0.0.1:8080";

test("SETUP_STATUSES lists board columns, then blocked and closed", () => {
  assert.deepEqual(SETUP_STATUSES, [
    "initial",
    "queued",
    "planning",
    "processing",
    "verifying",
    "merged",
    "blocked",
    "closed",
  ]);
  assert.deepEqual([...SETUP_STATUSES].sort(), [...STATUSES].sort());
});

test("statusRows gives every status its count, zero when missing", () => {
  const rows = statusRows({ initial: 3, blocked: 1 });
  assert.equal(rows.length, SETUP_STATUSES.length);
  assert.deepEqual(rows[0], { status: "initial", count: 3 });
  assert.deepEqual(rows.find((r) => r.status === "blocked").count, 1);
  assert.equal(rows.find((r) => r.status === "merged").count, 0);
});

test("exportCards keeps every card for [] and filters by type otherwise", () => {
  const cards = [
    { key: "a", type: "epic" },
    { key: "b", type: "bug" },
    { key: "c", type: "task" },
  ];
  assert.equal(exportCards(cards, []), cards);
  assert.deepEqual(
    exportCards(cards, ["bug", "epic"]).map((c) => c.key),
    ["a", "b"],
  );
});

test("exportedText counts cards with the right plural", () => {
  assert.equal(exportedText(0), "Exported 0 cards");
  assert.equal(exportedText(1), "Exported 1 card");
  assert.equal(exportedText(12), "Exported 12 cards");
  assert.equal(cardsText(1), "1 card");
});

test("installLines builds the prompt and the MCP command from the origin", () => {
  assert.deepEqual(
    installLines(ORIGIN).map((l) => l.text),
    [
      "Read http://127.0.0.1:8080/skill/ and install CardOut.",
      "claude mcp add --transport http cardout http://127.0.0.1:8080/mcp",
    ],
  );
});

test("installSection renders both lines, each with a copy button", async () => {
  const copied = [];
  const el = installSection(ORIGIN, (line) => copied.push(line.text));
  const nodes = walk(el);
  assert.match(el.textContent, /Install for agents/);
  assert.match(el.textContent, /reads the index and installs the skill itself/);
  assert.deepEqual(
    nodes.filter((n) => n.tag === "code").map((n) => n.textContent),
    installLines(ORIGIN).map((l) => l.text),
  );
  const buttons = nodes.filter((n) => n.tag === "button");
  assert.equal(buttons.length, 2);
  buttons.forEach((b) => b.listeners.click());
  assert.deepEqual(
    copied,
    installLines(ORIGIN).map((l) => l.text),
  );
});

test("copyText writes to the clipboard and reports failure", async () => {
  const written = [];
  assert.equal(
    await copyText("x", { writeText: async (t) => written.push(t) }),
    true,
  );
  assert.deepEqual(written, ["x"]);
  assert.equal(
    await copyText("x", {
      writeText: async () => {
        throw new Error("denied");
      },
    }),
    false,
  );
  assert.equal(await copyText("x", undefined), false);
});

test("visibilityText reads the rules, private when the server does not know the repo", () => {
  assert.equal(visibilityText({ visibility: "public" }), "Public");
  assert.equal(visibilityText({ visibility: "private" }), "Private");
  assert.equal(visibilityText(null), "Private (not registered on this server)");
});

test("seoLinks lists the crawler files, plus the repo page when public", () => {
  assert.deepEqual(
    seoLinks(ORIGIN, "AB12", "private").map((l) => l.href),
    [`${ORIGIN}/robots.txt`, `${ORIGIN}/sitemap.xml`, `${ORIGIN}/sitemap.txt`],
  );
  assert.equal(seoLinks(ORIGIN, "AB12", undefined).length, 3);
  assert.equal(
    seoLinks(ORIGIN, "AB12", "public").at(-1).href,
    `${ORIGIN}/w/default/r/AB12`,
  );
  assert.equal(
    seoLinks(ORIGIN, "AB12", "public", "acme").at(-1).href,
    `${ORIGIN}/w/acme/r/AB12`,
  );
});

test("seoSection shows visibility, new-tab links and a copyable snippet", () => {
  const copied = [];
  const el = seoSection(ORIGIN, "AB12", { visibility: "public" }, (line) =>
    copied.push(line.text),
  );
  const nodes = walk(el);
  assert.match(el.textContent, /Search engines/);
  assert.match(el.textContent, /Public/);
  assert.match(el.textContent, /land it on the default branch/);
  const links = nodes.filter((n) => n.tag === "a");
  assert.equal(links.length, 4);
  links.forEach((a) => {
    assert.equal(a.attrs.target, "_blank");
    assert.equal(a.attrs.rel, "noopener");
  });
  assert.equal(nodes.find((n) => n.tag === "code").textContent, SEO_SNIPPET);
  nodes.find((n) => n.tag === "button").listeners.click();
  assert.deepEqual(copied, ["seo:\n  visibility: public"]);

  const unknown = seoSection(ORIGIN, "AB12", null, () => {});
  assert.match(unknown.textContent, /not registered on this server/);
  assert.equal(walk(unknown).filter((n) => n.tag === "a").length, 3);
});

function mount(api, query = "", { params = {}, session } = {}) {
  const root = new FakeNode("div");
  const went = [];
  const toasts = [];
  const hashes = [];
  const stop = render(root, {
    api,
    route: { params, query: new URLSearchParams(query) },
    go: (hash) => went.push(hash),
    toast: (...args) => toasts.push(args),
    session,
    origin: ORIGIN,
    setHash: (hash) => hashes.push(hash),
  });
  return { root, went, toasts, hashes, stop };
}

const demoRepo = { hash: "AB12CD34", name: "me/demo" };

test("repo setup draws no bar of its own: the navbar carries the picker and actions", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  const { root, stop } = mount(api);
  await settle();
  assert.equal(root.children[0].className, "page setup-page");
  assert.equal(
    walk(root).some((n) => /toolbar|repo-picker/.test(n.className)),
    false,
  );
  stop();
});

test("render reads the repo from the API and points a sample repo at serve --demo", async () => {
  const api = createFakeApi({
    repos: [
      {
        ...demoRepo,
        url: "https://example.invalid/me/demo",
        readStatus: "unreadable",
      },
    ],
    cards: [
      {
        key: "CO-AB12CD34-1",
        repo: "AB12CD34",
        id: 1,
        type: "task",
        subject: "S",
      },
    ],
  });
  const { root, stop } = mount(api);
  await settle();
  const text = root.textContent;
  assert.match(text, /me\/demo/);
  assert.match(text, /1 card/);
  assert.match(text, /Demo data comes from cardout serve --demo/);
  assert.doesNotMatch(text, /Reset demo data/);
  // A sample repo's failed read is expected: nothing is marked, General opens.
  assert.equal(
    walk(root).filter((n) => /setup-tab-marked/.test(n.className ?? "")).length,
    0,
  );
  assert.equal(
    walk(root).find((n) => n.attrs.id === "setup-tab-general").attrs[
      "aria-selected"
    ],
    "true",
  );
  assert.deepEqual(api.calls.map((c) => c.method).sort(), [
    "counts",
    "listCards",
    "listRepos",
    "plan",
    "rules",
  ]);
  stop();
});

test("a chip toggle redraws the page but keeps the add-URL form and register section", async () => {
  const { root, stop } = mount(createFakeApi({ repos: [demoRepo] }));
  await settle();
  const main = walk(root).find((n) => n.tag === "main");
  const forms = walk(root).filter((n) => n.tag === "form");
  assert.equal(
    forms.length,
    4,
    "the rename, workspace import, add-URL and delete forms; registering is in a dialog",
  );
  const url = walk(root).find((n) => n.attrs.name === "url");
  url.value = "https://github.com/me/half";
  const register = walk(root).find((n) => n.attrs.id === "setup-register");
  walk(root)
    .find((n) => n.className === "chip")
    .listeners.click();
  await settle();
  const after = walk(root);
  assert.deepEqual(
    after.filter((n) => n.tag === "form"),
    forms,
  );
  assert.equal(url.value, "https://github.com/me/half");
  assert.equal(
    after.find((n) => n.attrs.id === "setup-register"),
    register,
  );
  assert.notEqual(
    after.find((n) => n.tag === "main"),
    main,
  );
  stop();
});

test("render sends an empty server to the board's register form", async () => {
  const { went, stop } = mount(createFakeApi());
  await settle();
  assert.deepEqual(went, ["#/board"]);
  stop();
});

test("render toasts a failed load and offers a retry", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  api.counts = async () => {
    throw new Error("cannot reach the CardOut server");
  };
  const { root, toasts, stop } = mount(api);
  await settle();
  assert.deepEqual(toasts, [["Cannot reach the CardOut server", "error"]]);
  assert.match(root.textContent, /Cannot load this page/);
  assert.ok(
    walk(root).some((n) => n.tag === "button" && n.textContent === "Try again"),
  );
  stop();
});

test("minutesText reads minutes as minutes and hours", () => {
  assert.equal(minutesText(1), "1 minute");
  assert.equal(minutesText(30), "30 minutes");
  assert.equal(minutesText(60), "1 hour");
  assert.equal(minutesText(90), "1 hour 30 minutes");
  assert.equal(minutesText(1440), "24 hours");
});

const synced = {
  defaultBranch: "trunk",
  trailer: "Card-Key",
  verify: ["make test", "go vet ./..."],
  maxRetries: 2,
  maxReviewRounds: 5,
  autoMerge: true,
  mergeMethod: "squash",
  autoQueuedBy: "any",
  onMissingAc: false,
  handleTimeMinutes: 90,
  parallel: 4,
  language: "zh-TW",
  skills: ["wisdom:code", "wisdom:review"],
  mergeIntervalMinutes: 15,
  mergeLimit: 7,
  visibility: "public",
  issueSync: "all",
};

test("rulesRows covers every rule with its .cardout.yaml key", () => {
  const rows = rulesRows(synced, "AB12CD34");
  assert.deepEqual(
    rows.map((r) => r.key),
    [
      "git.default_branch",
      "git.trailer",
      "verify",
      "blocked.max_retries",
      "blocked.max_review_rounds",
      "blocked.on_missing_ac",
      "handle_time",
      "agents.parallel",
      "agents.language",
      "agents.skills",
      "agents.auto_merge",
      "agents.merge_method",
      "agents.auto_queued_by",
      "merge_check.interval",
      "merge_check.limit",
      "seo.visibility",
      "github.issue_sync",
    ],
  );
  const text = (r) => r.value.textContent ?? r.value;
  assert.deepEqual(rows.map(text), [
    "trunk",
    "Card-Key: CO-AB12CD34-42",
    ["make test", "go vet ./..."],
    "2",
    "5",
    "Worked as is",
    "1 hour 30 minutes",
    "4",
    "zh-TW",
    "wisdom:codewisdom:review",
    "Yes, the agent merges",
    "Squash into one commit",
    "Queued by anyone",
    "15 minutes",
    "7",
    "Public",
    "Also creates an issue for every new card",
  ]);
  assert.equal(
    text(rulesRows(DEFAULT_RULES, "AB12CD34")[5]),
    "Blocked when picked",
  );
  assert.equal(text(rulesRows(DEFAULT_RULES, "AB12CD34")[7]), "3");
  assert.equal(text(rulesRows(DEFAULT_RULES, "X")[10]), "No, left for a human");
  assert.equal(text(rulesRows(DEFAULT_RULES, "X")[11]), "Merge commit (no-ff)");
  assert.equal(
    text(rulesRows({ ...DEFAULT_RULES, mergeMethod: "rebase" }, "X")[11]),
    "Rebase, no merge commit",
  );
  assert.equal(
    text(rulesRows({ ...DEFAULT_RULES, mergeMethod: "bogus" }, "X")[11]),
    "Merge commit (no-ff)",
  );
  assert.equal(text(rulesRows(DEFAULT_RULES, "X")[12]), "Queued by a human");
  for (const [issueSync, want] of [
    ["off", "Off, nothing is written to GitHub"],
    ["linked", "Comments and closing go to linked issues"],
    [undefined, "Comments and closing go to linked issues"],
    ["bogus", "Comments and closing go to linked issues"],
  ])
    assert.equal(
      text(rulesRows({ ...DEFAULT_RULES, issueSync }, "X").at(-1)),
      want,
    );
  const language = rulesRows(synced, "AB12CD34")[8].value;
  assert.equal(language.tag, "code");
  assert.equal(language.attrs.lang, "zh-TW");
  const unset = rulesRows(DEFAULT_RULES, "AB12CD34")[8].value;
  assert.equal(unset.tag, "span");
  assert.equal(unset.className, "rules-none");
  assert.equal(unset.textContent, "Not set, each agent's own");
  assert.equal(
    text(rulesRows({ ...DEFAULT_RULES, language: undefined }, "X")[8]),
    "Not set, each agent's own",
  );
  const skills = rulesRows(synced, "AB12CD34")[9].value;
  assert.equal(skills.tag, "ol");
  assert.equal(skills.className, "rules-verify rules-skills");
  assert.deepEqual(
    skills.children.map((li) => [li.tag, li.children[0].tag, li.textContent]),
    [
      ["li", "code", "wisdom:code"],
      ["li", "code", "wisdom:review"],
    ],
  );
  for (const rules of [
    DEFAULT_RULES,
    { ...DEFAULT_RULES, skills: undefined },
  ]) {
    const none = rulesRows(rules, "X")[9].value;
    assert.equal(none.tag, "span");
    assert.equal(none.className, "rules-none");
    assert.equal(none.textContent, "None, each agent's own");
  }
});

test("rulesSection shows the rules read-only, verify as a code list, and where they come from", () => {
  const el = rulesSection(synced, "AB12CD34");
  const nodes = walk(el);
  assert.match(
    el.textContent,
    /come from \.cardout\.yaml on the default branch/,
  );
  assert.match(el.textContent, /agent syncs them on each run/);
  assert.doesNotMatch(el.textContent, /until then/);
  assert.match(el.textContent, /Editing rules here comes later/);
  assert.deepEqual(
    nodes
      .filter((n) => n.tag === "li")
      .map((n) => [n.children[0].tag, n.textContent]),
    [
      ["code", "make test"],
      ["code", "go vet ./..."],
      ["code", "wisdom:code"],
      ["code", "wisdom:review"],
    ],
  );
  assert.ok(
    !nodes.some((n) => ["input", "button", "select", "form"].includes(n.tag)),
  );
  assert.match(
    rulesSection(DEFAULT_RULES, "X").textContent,
    /None, acceptance criteria only/,
  );
  assert.match(
    rulesSection(DEFAULT_RULES, "X").textContent,
    /None, each agent's own/,
  );
  assert.match(
    rulesSection(null, "X").textContent,
    /no rules for the repository/,
  );
});

test("rulesSection names each rule's source and who sent the home defaults", () => {
  const sources = Object.fromEntries(
    rulesRows(synced, "X").map((r) => [r.key, "built-in"]),
  );
  sources["agents.parallel"] = "home";
  sources["verify"] = "repo";
  const el = rulesSection(
    { ...synced, sources, defaultsBy: "claude-x-1" },
    "AB12CD34",
  );
  const origins = walk(el).filter((n) =>
    String(n.className ?? "").startsWith("rules-origin"),
  );
  assert.equal(origins.length, rulesRows(synced, "X").length);
  assert.deepEqual(
    origins
      .filter((n) => n.className !== "rules-origin rules-origin-built-in")
      .map((n) => [n.className, n.textContent]),
    [
      ["rules-origin rules-origin-repo", "repo"],
      ["rules-origin rules-origin-home", "home"],
    ],
  );
  assert.match(
    el.textContent,
    /home defaults \(~\/\.cardout\.yaml\) sent by claude-x-1/,
  );
  // Rules synced before sources were kept show none.
  const legacy = rulesSection(synced, "AB12CD34");
  assert.ok(
    !walk(legacy).some((n) =>
      String(n.className ?? "").startsWith("rules-origin"),
    ),
  );
  assert.doesNotMatch(legacy.textContent, /home defaults/);
  assert.equal(ruleOrigin("elsewhere"), null);
});

test("registerSection posts the repo and opens its setup", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  const went = [];
  const toasts = [];
  const dialog = new FakeNode("dialog");
  dialog.showModal = () => (dialog.open = true);
  dialog.close = () => (dialog.open = false);
  globalThis.document.getElementById = () => dialog;
  const el = registerSection({
    api,
    toast: (...a) => toasts.push(a),
    go: (hash) => went.push(hash),
  });
  assert.match(el.textContent, /Register a repository/);
  assert.match(el.textContent, /by its git URL/);
  assert.ok(!walk(el).some((n) => n.tag === "form"));
  walk(el)
    .find((n) => n.tag === "button" && n.textContent === "Add repository")
    .listeners.click();
  assert.ok(dialog.open);
  const nodes = walk(dialog);
  assert.ok(!nodes.some((n) => n.attrs.name === "hash"));
  nodes.find((n) => n.attrs.name === "url").value =
    "git@github.com:me/next.git";
  await nodes
    .find((n) => n.tag === "form")
    .listeners.submit({ preventDefault() {} });
  assert.deepEqual(api.calls.at(-1), {
    method: "createRepo",
    args: [{ url: "git@github.com:me/next.git" }],
  });
  const created = (await api.listRepos()).at(-1);
  assert.equal(created.name, "me/next");
  assert.deepEqual(toasts, [["Registered me/next"]]);
  assert.deepEqual(went, [`#/repo/settings?repo=${created.hash}`]);
  assert.ok(!dialog.open);
});

test("registerSection opens the new repo's setup in the workspace shown", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  api.setWorkspace("acme");
  const went = [];
  const dialog = new FakeNode("dialog");
  dialog.showModal = () => (dialog.open = true);
  dialog.close = () => (dialog.open = false);
  globalThis.document.getElementById = () => dialog;
  const el = registerSection({
    api,
    toast: () => {},
    go: (hash) => went.push(hash),
  });
  walk(el)
    .find((n) => n.tag === "button" && n.textContent === "Add repository")
    .listeners.click();
  const nodes = walk(dialog);
  nodes.find((n) => n.attrs.name === "url").value =
    "git@github.com:me/next.git";
  await nodes
    .find((n) => n.tag === "form")
    .listeners.submit({ preventDefault() {} });
  assert.equal(went.length, 1);
  assert.match(went[0], /^#\/w\/acme\/repo\/settings\?repo=\w+$/);
});

const GH = "https://github.com/me/demo";
const read = (extra = {}) => ({
  hash: "AB12CD34",
  name: "me/demo",
  nextId: 1,
  url: GH,
  hasToken: false,
  defaultBranch: "main",
  readStatus: "ok",
  lastReadError: null,
  lastReadAt: "2026-11-28T01:00:00Z",
  rulesHash: "AB12CD34",
  ...extra,
});

function sourceFixture(
  repo,
  { signIn = false, workspace = null, appHref = null } = {},
) {
  const forms = {
    source: new FakeNode("form"),
    token: new FakeNode("form"),
  };
  forms.token.attrs.hidden = "";
  const api = createFakeApi({ repos: [repo] });
  api.setWorkspace(workspace);
  const toasts = [];
  const el = sourceSection(repo, {
    api,
    toast: (...a) => toasts.push(a),
    forms,
    signIn,
    appHref,
  });
  const button = (text) =>
    walk(el).find((n) => n.tag === "button" && n.textContent === text);
  return { el, forms, api, toasts, button };
}

test("sourceSection shows the URL, default branch and read status", () => {
  const { el } = sourceFixture(read());
  const nodes = walk(el);
  assert.match(el.textContent, /^Source/);
  const link = nodes.find((n) => n.tag === "a");
  assert.deepEqual(link.attrs, { href: GH, target: "_blank", rel: "noopener" });
  assert.match(el.textContent, /Default branch/);
  assert.equal(
    nodes.find((n) => n.className === "read-badge read-ok").textContent,
    "Read",
  );
  assert.ok(nodes.some((n) => n.tag === "time"));
  assert.ok(!nodes.some((n) => n.className === "read-error"));
});

test("an unreadable repo shows its badge and the last error", () => {
  const { el } = sourceFixture(
    read({ readStatus: "unreadable", lastReadError: "auth: bad credentials" }),
  );
  const nodes = walk(el);
  assert.equal(
    ownText(
      nodes.find((n) => n.className === "read-badge read-alarm tip-host"),
    ),
    "Unreadable",
  );
  assert.equal(
    nodes.find((n) => n.className === "read-error").textContent,
    "Auth: bad credentials. Rules and merge checks stay on the last good read until it can.",
  );
});

test("a refused sign-in token offers to sign in to GitHub again", () => {
  const repo = read({
    hasToken: true,
    tokenSource: "login",
    readStatus: "unreadable",
    lastReadError: "repository unreadable: auth",
  });
  const { el } = sourceFixture(repo, { signIn: true });
  const relogin = walk(el).find(
    (n) => n.tag === "a" && n.textContent === "Sign in to GitHub again",
  );
  assert.equal(
    relogin.attrs.href,
    "/auth/github/login?next=%23%2Frepo%2Fsettings%2Fsource%3Frepo%3DAB12CD34",
  );
  assert.ok(walk(el).some((n) => n.className === "auth-notice"));

  const other = sourceFixture(
    { ...repo, lastReadError: "repository unreadable: rate_limited" },
    { signIn: true },
  );
  assert.ok(!walk(other.el).some((n) => n.className === "auth-notice"));

  const own = sourceFixture({ ...repo, tokenSource: "repo" }, { signIn: true });
  assert.match(own.el.textContent, /Replace the token below/);
  assert.ok(!own.el.textContent.includes("Sign in to GitHub again"));

  const acme = sourceFixture(repo, { signIn: true, workspace: "acme" });
  assert.equal(
    walk(acme.el).find(
      (n) => n.tag === "a" && n.textContent === "Sign in to GitHub again",
    ).attrs.href,
    `/auth/github/login?next=${encodeURIComponent("#/w/acme/repo/settings/source?repo=AB12CD34")}`,
  );
});

test("a GitHub token shows only as set or not set, with replace and remove", async () => {
  const unset = sourceFixture(read());
  assert.match(unset.el.textContent, /Access tokenNot set/);
  assert.equal(unset.button("Remove"), undefined);
  unset.button("Add token").listeners.click();
  assert.ok(!("hidden" in unset.forms.token.attrs));

  const set = sourceFixture(read({ hasToken: true }));
  assert.match(set.el.textContent, /Access tokenSet/);
  assert.ok(set.button("Replace"));
  assert.ok(!set.el.textContent.includes("ghp_"));
});

test("Remove asks in place first; Keep it backs out without a request", async () => {
  const set = sourceFixture(read({ hasToken: true }));
  // Remove waits in the token's More menu.
  assert.equal(set.button("Remove").attrs.role, "menuitem");
  assert.equal(set.button("More token actions").attrs["aria-haspopup"], "menu");
  set.button("Remove").listeners.click();
  assert.match(set.el.textContent, /Remove the token\?/);
  assert.ok(set.button("Keep it").focused);
  set.button("Keep it").listeners.click();
  assert.deepEqual(set.api.calls, []);
  assert.match(set.el.textContent, /Access tokenSet/);
  assert.ok(set.button("More token actions").focused);

  set.button("Remove").listeners.click();
  const remove = set.button("Remove token");
  const pending = remove.listeners.click();
  assert.equal(remove.disabled, true);
  assert.equal(set.button("Keep it").disabled, true);
  await pending;
  assert.deepEqual(set.api.calls, [
    { method: "updateRepo", args: ["AB12CD34", { token: null }] },
  ]);
  assert.equal((await set.api.listRepos())[0].hasToken, false);
  assert.deepEqual(set.toasts, [["Removed the access token"]]);
});

test("readError falls back to a plain sentence when the server gave none", () => {
  assert.equal(
    readError(read({ lastReadError: "repository unreadable: network." })),
    "Repository unreadable: network",
  );
  assert.equal(
    readError(read({ lastReadError: null })),
    "The server could not read the repository",
  );
});

test("a non-GitHub repo has no token row", () => {
  const { el, forms } = sourceFixture(
    read({ url: "https://gitlab.com/me/demo" }),
  );
  assert.doesNotMatch(el.textContent, /Access token/);
  assert.ok(!walk(el).includes(forms.token));
});

test("a legacy repo without a URL is prompted to add one", () => {
  const { el, forms } = sourceFixture(
    read({ url: null, readStatus: "no_url", defaultBranch: null }),
  );
  assert.match(el.textContent, /^Add repository URL/);
  assert.match(el.textContent, /cannot read its \.cardout\.yaml/);
  assert.ok(walk(el).includes(forms.source));
});

test("rulesSection offers Refresh rules for a repo with a URL", () => {
  const refreshed = [];
  const el = rulesSection(DEFAULT_RULES, "AB12CD34", {
    repo: read({ rulesHash: null }),
    onRefresh: (b) => refreshed.push(b),
  });
  assert.match(el.textContent, /The server reads it on register/);
  assert.match(el.textContent, /Last read/);
  assert.doesNotMatch(el.textContent, /repo\.hash/);
  const button = walk(el).find(
    (n) => n.tag === "button" && n.textContent === "Refresh rules",
  );
  button.listeners.click({ currentTarget: button });
  assert.deepEqual(refreshed, [button]);

  const legacy = rulesSection(DEFAULT_RULES, "AB12CD34", {
    repo: read({ url: null, readStatus: "no_url" }),
  });
  assert.ok(!walk(legacy).some((n) => n.tag === "button"));
});

test("Refresh rules re-reads the repo and toasts how it went", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "me/demo", url: GH }],
    unreadable: { [GH]: "repository unreadable: not_found" },
  });
  const { root, toasts, stop } = mount(api);
  await settle();
  const button = walk(root).find(
    (n) => n.tag === "button" && n.textContent === "Refresh rules",
  );
  const glyph = button.children[0];
  await button.listeners.click({ currentTarget: button });
  assert.deepEqual(
    api.calls.filter((c) => c.method === "refreshRepo"),
    [{ method: "refreshRepo", args: ["AB12CD34"] }],
  );
  assert.equal(button.children[0], glyph, "the icon stays");
  assert.equal(button.attrs["aria-label"], "Refresh rules");
  assert.equal(button.textContent, "Refresh rules");
  assert.deepEqual(toasts.at(-1), [
    "Repository unreadable: not_found",
    "error",
  ]);
  await settle();
  assert.match(root.textContent, /Unreadable/);
  stop();
});

test("render shows the synced rules, the register form and exports every server card", async () => {
  const card = (id, status, extra = {}) => ({
    key: `CO-AB12CD34-${id}`,
    repo: "AB12CD34",
    id,
    type: "task",
    subject: `S${id}`,
    status,
    ...extra,
  });
  const api = createFakeApi({
    repos: [demoRepo],
    rules: { AB12CD34: synced },
    cards: [
      card(1, "closed"),
      card(2, "blocked", { branch: "feat/two", pr: "https://x/pr/2" }),
      card(3, "initial"),
    ],
  });
  const exported = [];
  const realCreate = globalThis.URL.createObjectURL;
  const blobs = [];
  globalThis.URL.createObjectURL = (b) => (blobs.push(b), "blob:x");
  const createElement = document.createElement;
  document.body = { append() {} };
  document.createElement = (tag) => {
    const n = createElement(tag);
    if (tag === "a")
      Object.assign(n, { click: () => exported.push(n), remove() {} });
    return n;
  };
  try {
    const { root, toasts, stop } = mount(api);
    await settle();
    const text = root.textContent;
    assert.match(text, /Card-Key: CO-AB12CD34-42/);
    assert.match(text, /1 hour 30 minutes/);
    assert.match(text, /Register a repository/);
    assert.match(text, /Install for agents/);
    assert.match(text, /Search engines/);
    assert.deepEqual(api.calls.find((c) => c.method === "listCards").args, [
      { repo: "AB12CD34" },
    ]);
    walk(root)
      .find((n) => n.tag === "button" && n.textContent === "Export CSV")
      .listeners.click();
    assert.equal(exported.length, 1);
    const csv = await blobs[0].text();
    const lines = csv.replace("\ufeff", "").split("\r\n");
    assert.match(lines[0], /Branch,Pull request/);
    assert.deepEqual(
      lines.slice(1, 4).map((l) => l.split(",")[0]),
      ["CO-AB12CD34-1", "CO-AB12CD34-2", "CO-AB12CD34-3"],
    );
    assert.match(lines[2], /,blocked,.*feat\/two,https:\/\/x\/pr\/2,/);
    assert.deepEqual(toasts.at(-1), ["Exported 3 cards"]);
    stop();
  } finally {
    globalThis.URL.createObjectURL = realCreate;
    document.createElement = createElement;
  }
});

test("a CSV export of some types keeps each card's place on the whole board as its Rank", async () => {
  const card = (id, type, rank) => ({
    key: `CO-AB12CD34-${id}`,
    repo: "AB12CD34",
    id,
    type,
    subject: `S${id}`,
    rank,
  });
  const api = createFakeApi({
    repos: [demoRepo],
    rules: { AB12CD34: synced },
    cards: [
      card(1, "bug", 131072),
      card(2, "task", -65536),
      card(3, "bug", 0),
      card(4, "task", 65536),
    ],
  });
  const realCreate = globalThis.URL.createObjectURL;
  const blobs = [];
  globalThis.URL.createObjectURL = (blob) => blobs.push(blob);
  const createElement = document.createElement;
  document.body = { append() {} };
  document.createElement = (tag) => {
    const n = createElement(tag);
    if (tag === "a") Object.assign(n, { click() {}, remove() {} });
    return n;
  };
  try {
    const { root, stop } = mount(api);
    await settle();
    // Every type is on at first: turning bug off leaves the two tasks.
    const types = walk(root).find((n) => n.className === "setup-types");
    walk(types)
      .filter((n) => n.className === "chip")
      [TYPES.indexOf("bug")].listeners.click();
    await settle();
    walk(root)
      .find((n) => n.tag === "button" && n.textContent === "Export CSV")
      .listeners.click();
    const csv = await blobs[0].text();
    const rows = csv
      .replace("\ufeff", "")
      .split("\r\n")
      .slice(1, -1)
      .map((l) => l.split(","));
    const rank = rows.map((r) => [r[0], r[7]]);
    assert.deepEqual(rank, [
      ["CO-AB12CD34-2", "0"],
      ["CO-AB12CD34-4", "2"],
    ]);
    stop();
  } finally {
    globalThis.URL.createObjectURL = realCreate;
    document.createElement = createElement;
  }
});

test("importedIssuesText counts what an issue import did", () => {
  const cards = (n) => Array.from({ length: n }, (_, i) => ({ key: `k${i}` }));
  assert.equal(
    importedIssuesText({ imported: cards(2), skipped: 1 }),
    "Imported 2 issues; skipped 1 issue already on a card",
  );
  assert.equal(
    importedIssuesText({ imported: cards(1), skipped: 0 }),
    "Imported 1 issue",
  );
  assert.equal(
    importedIssuesText({ imported: [], skipped: 3 }),
    "Nothing new: 3 issues already on a card",
  );
  assert.equal(
    importedIssuesText({ imported: [], skipped: 0 }),
    "No open issues to import",
  );
});

const OCTO = { login: "octocat", name: "", avatarUrl: "" };

function issuesFixture({
  session,
  repo = read(),
  workspace = null,
  ...opts
} = {}) {
  const api = createFakeApi({
    repos: [repo],
    session,
    ...opts,
  });
  api.setWorkspace(workspace);
  const toasts = [];
  const notes = [];
  const el = issuesSection(repo, {
    api,
    session,
    toast: (...a) => toasts.push(a),
    onImported: (text) => notes.push(text),
  });
  return { el, api, toasts, notes };
}

test("issuesSection imports the open issues and shows the counts", async () => {
  const session = { authEnabled: true, user: OCTO };
  const issues = {
    AB12CD34: [
      { number: 1, title: "Crash", body: "It breaks", labels: ["bug"] },
      { number: 2, title: "Fix", pullRequest: true },
      { number: 3, title: "Idea" },
    ],
  };
  const { el, api, toasts, notes } = issuesFixture({ session, issues });
  assert.match(el.textContent, /^Import GitHub issues/);
  assert.match(el.textContent, /Pull requests stay out/);
  const button = walk(el).find(
    (n) => n.tag === "button" && n.textContent === "Import issues",
  );
  await button.listeners.click();
  assert.deepEqual(api.calls.at(-1), {
    method: "importIssues",
    args: ["AB12CD34"],
  });
  const line = "Imported 2 issues";
  assert.equal(
    walk(el).find((n) => n.attrs.role === "status").textContent,
    line,
  );
  assert.deepEqual(toasts, [[line]]);
  assert.deepEqual(notes, [line]);
  const cards = await api.listCards({ repo: "AB12CD34" });
  assert.deepEqual(
    cards.map((c) => [c.type, c.subject, c.status, c.issue.number]),
    [
      ["bug", "Crash", "initial", 1],
      ["task", "Idea", "initial", 3],
    ],
  );
  assert.equal(button.disabled, false);

  await button.listeners.click();
  assert.deepEqual(toasts.at(-1), ["Nothing new: 2 issues already on a card"]);
  assert.equal((await api.listCards({ repo: "AB12CD34" })).length, 2);
});

test("a failed issue import shows its reason and files nothing", async () => {
  const session = { authEnabled: true, user: OCTO };
  const { el, api, toasts, notes } = issuesFixture({
    session,
    issues: { AB12CD34: [{ number: 1, title: "Crash" }] },
    issueErrors: {
      AB12CD34:
        "GitHub refused the repository's token: replace it under Source, or sign in with GitHub again",
    },
  });
  await walk(el)
    .find((n) => n.tag === "button" && n.textContent === "Import issues")
    .listeners.click();
  assert.deepEqual(toasts, [
    [
      "GitHub refused the repository's token: replace it under Source, or sign in with GitHub again",
      "error",
    ],
  ]);
  assert.deepEqual(notes, []);
  assert.equal((await api.listCards({ repo: "AB12CD34" })).length, 0);
});

test("issuesSection asks to sign in first, and needs GitHub sign-in on a GitHub repo", () => {
  const { el } = issuesFixture({ session: { authEnabled: true, user: null } });
  const nodes = walk(el);
  assert.ok(!nodes.some((n) => n.tag === "button"));
  const link = nodes.find((n) => n.tag === "a");
  assert.equal(link.attrs["aria-label"], "Sign in to import");
  assert.equal(
    link.attrs.href,
    "/auth/github/login?next=%23%2Frepo%2Fsettings%2Fissues%3Frepo%3DAB12CD34",
  );
  const acme = issuesFixture({
    session: { authEnabled: true, user: null },
    workspace: "acme",
  });
  assert.equal(
    walk(acme.el).find((n) => n.tag === "a").attrs.href,
    `/auth/github/login?next=${encodeURIComponent("#/w/acme/repo/settings/issues?repo=AB12CD34")}`,
  );
  assert.equal(
    issuesFixture({ session: { authEnabled: false, user: null } }).el,
    null,
  );
  assert.equal(
    issuesFixture({
      session: { authEnabled: true, user: OCTO },
      repo: read({ url: "https://gitlab.com/me/demo" }),
    }).el,
    null,
  );
  assert.equal(
    issuesFixture({
      session: { authEnabled: true, user: OCTO },
      repo: read({ url: null, readStatus: "no_url" }),
    }).el,
    null,
  );
});

test("rulesSection shows where the rules came from and who sent them", () => {
  const agent = rulesSection(DEFAULT_RULES, "AB12CD34", {
    repo: read({
      rulesFile: "missing",
      rulesSource: "agent",
      rulesSyncedBy: "claude-x-1",
      rulesSyncedAt: "2026-11-28T02:00:00Z",
    }),
    onRefresh: () => {},
  });
  const line = walk(agent).find(
    (n) => n.className === "setup-hint rules-source",
  );
  assert.ok(line);
  assert.match(line.textContent, /^Source: agent, sent by claude-x-1 /);
  assert.match(
    line.textContent,
    /default branch has no \.cardout\.yaml, so the copy an agent sent/,
  );
  assert.ok(walk(line).some((n) => n.tag === "time"));

  const remote = rulesSource(
    read({
      rulesFile: "present",
      rulesSource: "remote",
      rulesSyncedBy: "merge-check",
    }),
  );
  assert.equal(remote.textContent, "Source: remote");
  const missing = rulesSource(
    read({ rulesFile: "missing", rulesSource: "remote" }),
  );
  assert.match(
    missing.textContent,
    /^Source: remote\. The default branch has no \.cardout\.yaml: the defaults apply/,
  );
  assert.equal(rulesSource(read()), null);
  assert.equal(rulesSource(undefined), null);
});

test("confirmsDelete wants the repo name exactly, spaces around it aside", () => {
  const repo = { hash: "AB12CD34", name: "me/demo" };
  assert.equal(confirmsDelete(repo, ""), false);
  assert.equal(confirmsDelete(repo, "me/dem"), false);
  assert.equal(confirmsDelete(repo, "ME/DEMO"), false);
  assert.equal(confirmsDelete(repo, "AB12CD34"), false);
  assert.equal(confirmsDelete(repo, " me/demo "), true);
});

// The delete form of repo, with what it called and where it went.
function deleteFixture(repo, api = createFakeApi({ repos: [repo] })) {
  const toasts = [];
  let deleted = 0;
  const form = deleteForm({
    api,
    toast: (...args) => toasts.push(args),
    repo,
    onDeleted: () => deleted++,
  });
  const input = walk(form).find((n) => n.tag === "input");
  const button = walk(form).find((n) => n.tag === "button");
  const type = (text) => {
    input.value = text;
    input.listeners.input();
  };
  const submit = () => form.listeners.submit({ preventDefault() {} });
  return {
    api,
    form,
    input,
    button,
    type,
    submit,
    toasts,
    deleted: () => deleted,
  };
}

test("Delete stays off until the repo name is typed, and asks the server only then", async () => {
  const repo = { hash: "AB12CD34", name: "me/demo" };
  const d = deleteFixture(repo);
  assert.match(d.form.textContent, /Type me\/demo to confirm/);
  assert.equal(d.button.attrs["aria-label"], "Delete repository");
  assert.ok("disabled" in d.button.attrs || d.button.disabled);
  d.type("me/dem");
  assert.equal(d.button.disabled, true);
  await d.submit();
  assert.match(d.form.textContent, /Type the repository name exactly/);
  assert.deepEqual(
    d.api.calls.filter((c) => c.method === "deleteRepo"),
    [],
  );

  d.type("me/demo");
  assert.equal(d.button.disabled, false);
  await d.submit();
  assert.deepEqual(
    d.api.calls.filter((c) => c.method === "deleteRepo"),
    [{ method: "deleteRepo", args: ["AB12CD34"] }],
  );
  assert.deepEqual(await d.api.listRepos(), []);
  assert.deepEqual(d.toasts, [["Deleted me/demo"]]);
  assert.equal(d.deleted(), 1);
});

test("a refused delete says why and leaves the repo", async () => {
  const repo = { hash: "AB12CD34", name: "me/demo" };
  const api = createFakeApi({ repos: [repo] });
  api.deleteRepo = async () => {
    throw new Error("only a person on the board can delete a repository");
  };
  const d = deleteFixture(repo, api);
  d.type("me/demo");
  await d.submit();
  assert.deepEqual(d.toasts, [
    ["Only a person on the board can delete a repository", "error"],
  ]);
  assert.match(d.form.textContent, /Only a person on the board/);
  assert.equal(d.button.disabled, false);
  assert.equal(d.deleted(), 0);
});

test("deleteSection says what goes, points at the export and holds the form", () => {
  const repo = { hash: "AB12CD34", name: "me/demo" };
  let exported = 0;
  const form = new FakeNode("form");
  const el = deleteSection(repo, {
    total: 3,
    form,
    onExport: () => exported++,
  });
  const text = el.textContent;
  assert.match(text, /Delete repository/);
  assert.match(text, /Removes me\/demo from CardOut for good/);
  assert.match(text, /its 3 cards, with their comments and history/);
  assert.match(text, /stored access token/);
  assert.ok(el.children.includes(form));
  walk(el)
    .find((n) => n.tag === "button" && n.attrs["aria-label"] === "Export cards")
    .listeners.click();
  assert.equal(exported, 1);
});

test("an unreadable repo can be deleted from settings, and the page then leaves for home", async () => {
  const api = createFakeApi({
    repos: [
      { hash: "AB12CD34", name: "me/broken", readStatus: "unreadable" },
      { hash: "CD34EF56", name: "me/other" },
      { hash: "EF56AB12", name: "me/third" },
    ],
  });
  const { root, went, stop } = mount(api, "repo=AB12CD34");
  await settle();
  const section = walk(root).find((n) => n.attrs.id === "setup-delete");
  assert.ok(section, "the delete section shows for an unreadable repo");
  const form = walk(root).find((n) => n.className === "delete-form");
  const input = walk(form).find((n) => n.tag === "input");
  input.value = "me/broken";
  input.listeners.input();
  await form.listeners.submit({ preventDefault() {} });
  await settle();
  assert.deepEqual(
    (await api.listRepos()).map((r) => r.hash),
    ["CD34EF56", "EF56AB12"],
  );
  assert.deepEqual(went, ["#/overview"]);
  stop();
});

test("a redraw keeps the delete form and what is typed in it", async () => {
  const { root, stop } = mount(createFakeApi({ repos: [demoRepo] }));
  await settle();
  const form = walk(root).find((n) => n.className === "delete-form");
  walk(form).find((n) => n.tag === "input").value = "me/de";
  walk(root)
    .find((n) => n.className === "chip")
    .listeners.click();
  await settle();
  const again = walk(root).find((n) => n.className === "delete-form");
  assert.equal(again, form);
  assert.equal(walk(again).find((n) => n.tag === "input").value, "me/de");
  stop();
});

test("renameInput trims the name, sends blank for owner/repo and refuses too long", () => {
  const repo = {
    hash: "AB12CD34",
    name: "me/demo",
    url: "https://github.com/me/demo",
  };
  assert.deepEqual(renameInput(repo, "  Demo board  "), { name: "Demo board" });
  assert.deepEqual(renameInput(repo, "   "), { name: "" });
  assert.deepEqual(renameInput(repo, "x".repeat(MAX_REPO_NAME)), {
    name: "x".repeat(MAX_REPO_NAME),
  });
  assert.deepEqual(renameInput(repo, "名".repeat(MAX_REPO_NAME)), {
    name: "名".repeat(MAX_REPO_NAME),
  });
  assert.throws(
    () => renameInput(repo, "x".repeat(MAX_REPO_NAME + 1)),
    /Name is 201 characters, the limit is 200/,
  );
  assert.throws(
    () => renameInput({ hash: "AB12CD34", name: "legacy", url: null }, ""),
    /Name is required until the repository has a URL/,
  );
});

// The rename form of repo, with what it called and toasted.
function renameFixture(repo, api = createFakeApi({ repos: [repo] })) {
  const toasts = [];
  const form = renameForm({
    api,
    toast: (...args) => toasts.push(args),
    repo,
  });
  const input = walk(form).find((n) => n.tag === "input");
  const error = walk(form).find((n) => n.className === "form-error");
  const type = (text) => {
    input.value = text;
    input.listeners.input();
  };
  const submit = () => form.listeners.submit({ preventDefault() {} });
  const sent = () => api.calls.filter((c) => c.method === "updateRepo");
  return { api, form, input, error, type, submit, toasts, sent };
}

const namedRepo = {
  hash: "AB12CD34",
  name: "me/demo",
  url: "https://github.com/me/demo",
};

test("the rename form saves the new name and keeps the hash", async () => {
  const d = renameFixture({ ...namedRepo });
  assert.equal(d.input.value, "me/demo");
  assert.equal(d.input.attrs.placeholder, "me/demo");
  assert.match(d.form.textContent, /Leave it empty for me\/demo/);
  assert.match(d.form.textContent, /repo\.name in \.cardout\.yaml/);
  d.type("  Demo board ");
  await d.submit();
  assert.deepEqual(d.sent(), [
    { method: "updateRepo", args: ["AB12CD34", { name: "Demo board" }] },
  ]);
  const [repo] = await d.api.listRepos();
  assert.equal(repo.hash, "AB12CD34");
  assert.equal(repo.name, "Demo board");
  assert.deepEqual(d.toasts, [["Renamed to Demo board"]]);
  assert.equal(d.error.textContent, "");
});

test("an empty name goes back to owner/repo", async () => {
  const d = renameFixture({ ...namedRepo, name: "Demo board" });
  d.type("");
  await d.submit();
  assert.deepEqual(d.sent(), [
    { method: "updateRepo", args: ["AB12CD34", { name: "" }] },
  ]);
  assert.equal((await d.api.listRepos())[0].name, "me/demo");
  assert.deepEqual(d.toasts, [["Renamed to me/demo"]]);
});

test("an invalid name shows its error by the field and is not sent", async () => {
  const d = renameFixture({ ...namedRepo });
  d.type("x".repeat(MAX_REPO_NAME + 1));
  await d.submit();
  assert.deepEqual(d.sent(), []);
  assert.match(d.error.textContent, /the limit is 200/);
  assert.equal(d.input.attrs["aria-invalid"], "true");
  assert.ok(d.input.focused);
  assert.match(d.input.attrs["aria-describedby"], /rename-AB12CD34-error/);
  d.type("ok");
  assert.equal(d.error.textContent, "");
  assert.equal("aria-invalid" in d.input.attrs, false);

  const legacy = renameFixture({ hash: "AB12CD34", name: "legacy", url: null });
  legacy.type(" ");
  await legacy.submit();
  assert.deepEqual(legacy.sent(), []);
  assert.match(legacy.error.textContent, /Name is required/);
});

test("a refused rename says why by the field", async () => {
  const api = createFakeApi({ repos: [{ ...namedRepo }] });
  api.updateRepo = async () => {
    throw new Error("only a person on the board can rename a repository");
  };
  const d = renameFixture({ ...namedRepo }, api);
  d.type("Other");
  await d.submit();
  assert.match(d.error.textContent, /Only a person on the board/);
  assert.deepEqual(d.toasts, [
    ["Only a person on the board can rename a repository", "error"],
  ]);
});

test("an unreadable repo can be renamed from settings and the page shows the new name", async () => {
  const api = createFakeApi({
    repos: [{ ...namedRepo, name: "me/broken", readStatus: "unreadable" }],
  });
  const { root, toasts, stop } = mount(api, "repo=AB12CD34");
  await settle();
  const form = walk(root).find((n) => n.className === "rename-form");
  assert.ok(form, "the rename form shows for an unreadable repo");
  const input = walk(form).find((n) => n.tag === "input");
  input.value = "Broken but named";
  input.listeners.input();
  await form.listeners.submit({ preventDefault() {} });
  await settle();
  assert.deepEqual(toasts, [["Renamed to Broken but named"]]);
  const again = walk(root).find((n) => n.className === "rename-form");
  assert.notEqual(again, form, "a new name gets a fresh form");
  assert.equal(
    walk(again).find((n) => n.tag === "input").value,
    "Broken but named",
  );
  assert.match(root.textContent, /Type Broken but named to confirm/);
  stop();
});

test("a redraw keeps the rename form and what is typed in it", async () => {
  const { root, stop } = mount(createFakeApi({ repos: [{ ...namedRepo }] }));
  await settle();
  const form = walk(root).find((n) => n.className === "rename-form");
  walk(form).find((n) => n.tag === "input").value = "half typ";
  walk(root)
    .find((n) => n.className === "chip")
    .listeners.click();
  await settle();
  const again = walk(root).find((n) => n.className === "rename-form");
  assert.equal(again, form);
  assert.equal(walk(again).find((n) => n.tag === "input").value, "half typ");
  stop();
});

const tabFixture = (selected = "b") => {
  const picked = [];
  const ui = setupTabs(
    ["a", "b", "c"].map((id) => ({
      id,
      label: id.toUpperCase(),
      text: `about ${id}`,
      mark: id === "c",
      wide: id === "a",
      body: [new FakeNode("section")],
    })),
    selected,
    (id) => picked.push(id),
  );
  const tabs = ui.tablist.children;
  const shownPanels = () =>
    ui.panels.filter((p) => !("hidden" in p.attrs)).map((p) => p.attrs.id);
  const key = (target, k) => {
    let prevented = false;
    ui.tablist.listeners.keydown({
      key: k,
      target,
      preventDefault: () => (prevented = true),
    });
    return prevented;
  };
  return { ui, tabs, picked, shownPanels, key };
};

test("setupTabs builds a WAI-ARIA tablist with one labelled panel per tab", () => {
  const { ui, tabs, shownPanels, picked } = tabFixture();
  assert.equal(ui.tablist.attrs.role, "tablist");
  assert.equal(ui.tablist.attrs["aria-label"], "Repo setup sections");
  assert.deepEqual(
    tabs.map((b) => [
      b.attrs.role,
      b.attrs.id,
      b.attrs["aria-controls"],
      b.attrs["aria-selected"],
      b.attrs.tabindex,
    ]),
    [
      ["tab", "setup-tab-a", "setup-panel-a", "false", "-1"],
      ["tab", "setup-tab-b", "setup-panel-b", "true", "0"],
      ["tab", "setup-tab-c", "setup-panel-c", "false", "-1"],
    ],
  );
  assert.deepEqual(
    ui.panels.map((p) => [p.attrs.role, p.attrs["aria-labelledby"]]),
    [
      ["tabpanel", "setup-tab-a"],
      ["tabpanel", "setup-tab-b"],
      ["tabpanel", "setup-tab-c"],
    ],
  );
  assert.deepEqual(shownPanels(), ["setup-panel-b"]);
  assert.equal(ui.panels[0].children[0].textContent, "about a");
  assert.equal(ui.panels[0].children[1].className, "setup-cols setup-cols-2");
  assert.equal(ui.panels[1].children[1].className, "setup-cols");
  assert.equal(ui.selected(), "b");
  assert.deepEqual(picked, [], "the first selection is not a change");
});

test("setupTabs marks a tab for a sighted and a screen reader user alike", () => {
  const { tabs } = tabFixture();
  assert.equal(tabs[2].className, "setup-tab setup-tab-marked");
  assert.equal(tabs[2].textContent, "C, needs attention");
  assert.equal(tabs[0].className, "setup-tab");
  assert.equal(tabs[0].textContent, "A");
});

test("setupTabs switches on a click and reports each change once", () => {
  const { ui, tabs, picked, shownPanels } = tabFixture();
  tabs[0].listeners.click();
  assert.deepEqual(shownPanels(), ["setup-panel-a"]);
  assert.equal(tabs[0].attrs["aria-selected"], "true");
  assert.equal(tabs[1].attrs.tabindex, "-1");
  tabs[0].listeners.click();
  ui.select("nope");
  assert.deepEqual(picked, ["a"]);
});

test("setupTabs moves selection and focus with the arrow keys, Home and End", () => {
  const { ui, tabs, picked, key } = tabFixture();
  assert.equal(key(tabs[1], "ArrowRight"), true);
  assert.equal(ui.selected(), "c");
  assert.equal(tabs[2].focused, true);
  key(tabs[2], "ArrowRight");
  assert.equal(ui.selected(), "a", "the right arrow wraps to the first tab");
  key(tabs[0], "ArrowLeft");
  assert.equal(ui.selected(), "c", "the left arrow wraps to the last tab");
  key(tabs[2], "Home");
  assert.equal(ui.selected(), "a");
  key(tabs[0], "End");
  assert.equal(ui.selected(), "c");
  assert.deepEqual(picked, ["c", "a", "c", "a", "c"]);
  assert.equal(key(tabs[2], "Enter"), false, "other keys keep their default");
  assert.equal(key(ui.tablist, "ArrowLeft"), false, "only a tab moves");
  assert.equal(ui.selected(), "c");
});

test("initialTab opens the URL's tab, else Connection for a repo with a problem", () => {
  const all = SETUP_TABS;
  const ok = { readStatus: "ok" };
  const bad = { readStatus: "unreadable" };
  assert.equal(initialTab("rules", all, ok), "rules");
  assert.equal(initialTab("rules", all, bad), "rules");
  assert.equal(initialTab(null, all, ok), "general");
  assert.equal(initialTab(null, all, bad), "source");
  assert.equal(initialTab(null, all, { readStatus: "no_url" }), "source");
  assert.equal(initialTab("issues", ["general", "source"], ok), "general");
  assert.equal(initialTab("nope", all, bad), "source");
});

const sectionIds = (root) =>
  walk(root)
    .filter((n) => n.tag === "section")
    .map((n) => n.attrs["aria-labelledby"]);

const panelOf = (root, id) =>
  walk(root).find((n) => n.attrs.id === `setup-panel-${id}`);

test("render sorts every section into its tab, the delete alone in the danger zone", async () => {
  const repo = { ...demoRepo, url: "https://github.com/me/demo" };
  const { root, stop } = mount(createFakeApi({ repos: [repo] }), "", {
    session: { authEnabled: true, user: { login: "me" } },
  });
  await settle();
  await settle();
  const tabs = walk(root).filter((n) => n.attrs.role === "tab");
  assert.deepEqual(
    tabs.map((n) => n.attrs.id.replace("setup-tab-", "")),
    SETUP_TABS,
  );
  assert.deepEqual(
    tabs.map((n) => n.textContent),
    [
      "General",
      "Rules",
      "Agents",
      "Tokens",
      "Members",
      "Access",
      "Audit log",
      "Connection",
      "Integrations",
      "Data",
      "Danger zone",
    ],
  );
  const inTab = Object.fromEntries(
    SETUP_TABS.map((id) => [id, sectionIds(panelOf(root, id))]),
  );
  assert.deepEqual(inTab, {
    general: [
      "setup-repo",
      "setup-plan",
      "setup-ws-export",
      "setup-ws-import",
      "setup-language",
    ],
    rules: ["setup-rules"],
    agents: ["setup-install", "setup-register"],
    tokens: ["setup-tokens"],
    members: ["setup-members", "setup-app"],
    access: ["setup-access"],
    audit: ["setup-audit"],
    source: ["setup-source"],
    issues: ["setup-issues"],
    data: ["setup-export", "setup-seo"],
    danger: ["setup-delete"],
  });
  // A repo of its own says nothing of demo data.
  assert.equal(
    walk(root).some((n) => n.className === "setup-note setup-demo"),
    false,
  );
  stop();
});

const tabIds = (root) =>
  walk(root)
    .filter((n) => n.attrs.role === "tab")
    .map((n) => n.attrs.id.replace("setup-tab-", ""));

test("manageData reads members and grants for owners and admins only", async () => {
  const user = { login: "me" };
  const ws = (role, slug = "default") => [
    { slug, name: slug, role, createdAt: "2026-11-01T00:00:00Z" },
  ];
  const on = { authEnabled: true, user };
  const members = [{ userId: 1, login: "me", role: "admin" }];
  for (const role of ["owner", "admin"])
    assert.deepEqual(
      await manageData(createFakeApi({ workspaces: ws(role), members }), on),
      { role, members, grants: [] },
    );
  for (const role of ["member", "viewer"])
    assert.equal(
      await manageData(createFakeApi({ workspaces: ws(role) }), on),
      null,
    );
  assert.equal(await manageData(createFakeApi(), { authEnabled: false }), null);
  assert.equal(
    await manageData(createFakeApi(), { authEnabled: true, user: null }),
    null,
  );
  // The workspace shown decides the role.
  const many = createFakeApi({
    workspaces: [...ws("viewer"), ...ws("owner", "acme")],
  });
  assert.equal(await manageData(many, on), null);
  many.setWorkspace("acme");
  assert.equal((await manageData(many, on)).role, "owner");
  // A read that fails leaves the tabs out instead of failing the page.
  const broken = createFakeApi({ workspaces: ws("owner") });
  broken.listGrants = () => Promise.reject(new Error("boom"));
  assert.equal(await manageData(broken, on), null);
});

test("render shows Members and Access to an owner and manages from them", async () => {
  const api = createFakeApi({
    repos: [demoRepo],
    session: { authEnabled: true, user: { login: "me" } },
    members: [
      { userId: 1, login: "me", role: "owner" },
      { userId: 3, login: "bob", role: "member" },
    ],
  });
  const { root, hashes, toasts, stop } = mount(api, "", {
    params: { tab: "access" },
    session: { authEnabled: true, user: { login: "me" } },
  });
  await settle();
  await settle();
  root.querySelector = (selector) => {
    const id = selector.startsWith("#") ? selector.slice(1) : null;
    return walk(root).find((n) => id && n.attrs.id === id) ?? null;
  };
  const selected = () =>
    walk(root)
      .find((n) => n.attrs["aria-selected"] === "true")
      .attrs.id.replace("setup-tab-", "");
  assert.equal(selected(), "access");
  const grant = walk(root).find((n) => n.attrs.id === "grant-3-AB12CD34");
  grant.value = "write";
  await grant.listeners.change({ currentTarget: grant });
  await settle();
  await settle();
  assert.deepEqual(toasts.at(-1), ["bob: Read and write on me/demo"]);
  // The redraw keeps the tab and moves focus back to the changed choice.
  assert.equal(selected(), "access");
  const again = walk(root).find((n) => n.attrs.id === "grant-3-AB12CD34");
  assert.equal(
    again.children.find((o) => "selected" in o.attrs).value,
    "write",
  );
  assert.equal(again.focused, true);

  walk(root)
    .find((n) => n.attrs.id === "setup-tab-members")
    .listeners.click();
  assert.equal(hashes.at(-1), "#/repo/settings/members?repo=AB12CD34");
  const lock = walk(root).find((n) => n.attrs.id === "member-role-1");
  assert.ok("disabled" in lock.attrs);
  stop();
});

test("render leaves Members and Access out for a member, a viewer and sign-in off", async () => {
  for (const [role, session] of [
    ["member", { authEnabled: true, user: { login: "me" } }],
    ["viewer", { authEnabled: true, user: { login: "me" } }],
    ["owner", { authEnabled: false, user: null }],
  ]) {
    const api = createFakeApi({
      repos: [demoRepo],
      session,
      workspaces: [
        { slug: "default", name: "Default", role, createdAt: "2026-11-01" },
      ],
    });
    const { root, stop } = mount(api, "", {
      params: { tab: "members" },
      session,
    });
    await settle();
    await settle();
    const ids = tabIds(root);
    assert.ok(
      !ids.includes("members") &&
        !ids.includes("access") &&
        !ids.includes("audit"),
      role,
    );
    // The URL's members tab is not shown, so the page opens its usual tab.
    assert.equal(
      walk(root).find((n) => n.attrs["aria-selected"] === "true").attrs.id,
      "setup-tab-source",
    );
    assert.equal(
      api.calls.some((c) => c.method === "listMembers"),
      false,
      role,
    );
    stop();
  }
});

test("render shows the workspace export and import to owners, admins and sign-in off only", async () => {
  const on = { authEnabled: true, user: { login: "me" } };
  for (const [role, session, shown] of [
    ["owner", on, true],
    ["admin", on, true],
    ["member", on, false],
    ["viewer", on, false],
    ["owner", { authEnabled: false, user: null }, true],
  ]) {
    const api = createFakeApi({
      repos: [demoRepo],
      session,
      workspaces: [
        { slug: "default", name: "Default", role, createdAt: "2026-11-01" },
      ],
    });
    const { root, stop } = mount(api, "", {
      params: { tab: "general" },
      session,
    });
    await settle();
    await settle();
    const general = sectionIds(panelOf(root, "general"));
    assert.equal(general.includes("setup-ws-export"), shown, role);
    assert.equal(general.includes("setup-ws-import"), shown, role);
    const button = walk(root).find(
      (n) => n.attrs["aria-label"] === "Export workspace",
    );
    assert.equal(button != null, shown, role);
    const file = walk(root).find((n) => n.attrs.type === "file");
    assert.equal(file != null, shown, role);
    stop();
  }
});

test("render leaves the Integrations tab out when there is nothing to import", async () => {
  const { root, stop } = mount(createFakeApi({ repos: [demoRepo] }));
  await settle();
  assert.equal(
    walk(root).some((n) => n.attrs.id === "setup-tab-issues"),
    false,
  );
  stop();
});

test("render opens the URL's tab and writes a switch to the URL without remounting", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  const { root, hashes, went, stop } = mount(api, "repo=AB12CD34", {
    params: { tab: "rules" },
  });
  await settle();
  const selected = () =>
    walk(root).find(
      (n) => n.attrs.role === "tab" && n.attrs["aria-selected"] === "true",
    ).attrs.id;
  assert.equal(selected(), "setup-tab-rules");
  assert.equal("hidden" in panelOf(root, "rules").attrs, false);
  assert.equal("hidden" in panelOf(root, "general").attrs, true);
  const calls = api.calls.length;
  walk(root)
    .find((n) => n.attrs.id === "setup-tab-data")
    .listeners.click();
  assert.deepEqual(hashes, ["#/repo/settings/data?repo=AB12CD34"]);
  assert.deepEqual(went, []);
  assert.equal(api.calls.length, calls, "a switch fetches nothing");
  assert.equal(selected(), "setup-tab-data");
  // A live redraw keeps the tab on screen.
  walk(root)
    .find((n) => n.className === "chip")
    .listeners.click();
  await settle();
  assert.equal(selected(), "setup-tab-data");
  stop();
});

test("render marks Connection and opens it for an unreadable repo", async () => {
  const repo = {
    ...demoRepo,
    url: "https://git.example.com/me/demo",
    readStatus: "unreadable",
    lastReadError: "unreadable: not_found",
  };
  const { root, stop } = mount(createFakeApi({ repos: [repo] }));
  await settle();
  const source = walk(root).find((n) => n.attrs.id === "setup-tab-source");
  assert.equal(source.attrs["aria-selected"], "true");
  assert.equal(source.className, "setup-tab setup-tab-marked");
  assert.match(source.textContent, /needs attention/);
  assert.equal(
    walk(root).filter((n) => /setup-tab-marked/.test(n.className ?? "")).length,
    1,
  );
  stop();
});

test("render keeps the workspace shown in the tab it writes to the address bar", async () => {
  const api = createFakeApi({
    repos: [{ ...demoRepo, workspace: "acme" }],
    workspaces: [
      { slug: "default", name: "Default", role: "owner" },
      { slug: "acme", name: "Acme", role: "owner" },
    ],
  });
  api.setWorkspace("acme");
  const { root, hashes, stop } = mount(api);
  await settle();
  walk(root)
    .find((n) => n.attrs.id === "setup-tab-data")
    .listeners.click();
  assert.deepEqual(hashes, ["#/w/acme/repo/settings/data?repo=AB12CD34"]);
  stop();
});

test("render's delete points at the export by opening the Data tab", async () => {
  const { root, hashes, stop } = mount(createFakeApi({ repos: [demoRepo] }));
  await settle();
  const exportButton = walk(panelOf(root, "danger")).find(
    (n) => n.tag === "button" && n.textContent === "Export cards",
  );
  assert.ok(exportButton, "the delete's export button");
  exportButton.listeners.click();
  assert.equal("hidden" in panelOf(root, "data").attrs, false);
  assert.deepEqual(hashes, ["#/repo/settings/data?repo=AB12CD34"]);
  stop();
});

test("render keeps focus on the focused tab across a live redraw", async () => {
  const api = createFakeApi({ repos: [demoRepo] });
  const { root, stop } = mount(api);
  await settle();
  root.querySelector = (selector) => {
    if (selector === "[role='tab']:focus") return { id: "setup-tab-rules" };
    const id = selector.startsWith("#") ? selector.slice(1) : null;
    return walk(root).find((n) => id && n.attrs.id === id) ?? null;
  };
  await api.updateRepo("AB12CD34", { name: "me/demo" });
  await settle();
  assert.equal(
    walk(root).find((n) => n.attrs.id === "setup-tab-rules").focused,
    true,
  );
  stop();
});

// The buttons and links a tab's panel shows once selected, each with whether
// it sits in a menu; a hidden subtree (the closed token form) shows none.
const panelActions = (panel) => panel.children.flatMap((c) => shownActions(c));
const shownActions = (node, inMenu = false, out = []) => {
  if (!(node instanceof FakeNode) || "hidden" in node.attrs) return out;
  if (/icon-button/.test(node.className ?? "")) out.push({ node, inMenu });
  const menu = inMenu || node.attrs.role === "menu";
  for (const c of node.children) shownActions(c, menu, out);
  return out;
};

test("each tab has at most one primary action and danger only in a menu or the danger zone", async () => {
  const repo = { ...demoRepo, url: "https://github.com/me/demo" };
  const api = createFakeApi({
    repos: [{ ...repo, hasToken: true }],
    session: { authEnabled: true, user: { login: "me" } },
    members: [
      { userId: 1, login: "me", role: "owner" },
      { userId: 3, login: "bob", role: "member" },
    ],
  });
  await api.createToken({ name: "ci", access: "read", allRepos: true });
  const { root, stop } = mount(api, "", {
    session: { authEnabled: true, user: { login: "me" } },
  });
  await settle();
  await settle();
  await settle();
  const label = (n) => n.attrs["aria-label"];
  const primary = {};
  for (const id of SETUP_TABS) {
    const shown = panelActions(panelOf(root, id));
    primary[id] = shown
      .filter((a) => /icon-button-primary/.test(a.node.className))
      .map((a) => label(a.node));
    const danger = shown.filter((a) =>
      /icon-button-danger|menu-danger/.test(a.node.className),
    );
    for (const a of danger)
      assert.ok(id === "danger" || a.inMenu, `${id}: ${label(a.node)}`);
  }
  assert.deepEqual(primary, {
    general: ["Save name"],
    rules: ["Refresh rules"],
    agents: ["Copy"],
    tokens: ["Create token"],
    members: ["Invite"],
    access: [],
    audit: [],
    source: [],
    issues: ["Import issues"],
    data: ["Export CSV"],
    danger: [],
  });
  // The row actions that remove things wait in their menus.
  const inMenu = (id, text) =>
    panelActions(panelOf(root, id)).find((a) => label(a.node) === text)?.inMenu;
  assert.equal(inMenu("members", "Remove bob"), true);
  assert.equal(inMenu("tokens", "Revoke ci"), true);
  assert.equal(inMenu("source", "Remove"), true);
  stop();
});

test("an imported repo to re-link offers its token form and the GitHub App", () => {
  const repo = read({ needsRelink: true, tokenSource: "none" });
  const { el, forms, button } = sourceFixture(repo, {
    appHref: "#/repo/settings/members?repo=AB12CD34",
  });
  assert.match(el.textContent, /came in with a workspace import/);
  const app = walk(el).find(
    (n) => n.tag === "a" && n.textContent === "Link the GitHub App",
  );
  assert.equal(app.attrs.href, "#/repo/settings/members?repo=AB12CD34");
  const notice = walk(el).find((n) => n.className === "auth-notice");
  const add = walk(notice).find(
    (n) => n.tag === "button" && n.textContent === "Add token",
  );
  assert.ok("hidden" in forms.token.attrs);
  add.listeners.click();
  assert.ok(!("hidden" in forms.token.attrs));
  assert.ok(button("Add token"));

  // once read, the note is gone
  const done = sourceFixture(read({ needsRelink: false }));
  assert.ok(!/workspace import/.test(done.el.textContent));
});

test("initialTab opens Connection for an imported repo to re-link", () => {
  assert.equal(
    initialTab(null, ["general", "source"], {
      readStatus: "ok",
      needsRelink: true,
    }),
    "source",
  );
});
