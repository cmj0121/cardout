// Tests for views/navbar.js: the navbar's views, links and More actions, and
// how a redraw keeps focus.
import { test } from "node:test";
import assert from "node:assert/strict";

import { parse } from "../../static/js/lib/router.js";
import {
  NAV_VIEWS,
  REPO_VIEWS,
  createNavbar,
  currentView,
  foldActions,
  viewHash,
} from "../../static/js/views/navbar.js";
import { settle, walker } from "../support/helpers.js";

// A DOM node with what the navbar touches, parent links included so moving
// a node keeps one copy of it.
class Node {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
      parentNode: null,
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
  getAttribute(k) {
    return this.attrs[k] ?? null;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  contains(node) {
    for (let n = node; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  focus() {
    document.activeElement = this;
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n instanceof Node) {
        n.parentNode?.children.splice(n.parentNode.children.indexOf(n), 1);
        n.parentNode = this;
      }
      this.children.push(n);
    }
  }
  replaceChildren(...nodes) {
    for (const c of this.children) if (c instanceof Node) c.parentNode = null;
    this.children = [];
    this.append(...nodes);
  }
  replaceChild(next, old) {
    old.replaceWith(next);
    return old;
  }
  replaceWith(node) {
    const parent = this.parentNode;
    const at = parent.children.indexOf(this);
    node.parentNode?.children.splice(node.parentNode.children.indexOf(node), 1);
    parent.children[at] = node;
    node.parentNode = parent;
    this.parentNode = null;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

globalThis.document = {
  createElement: (tag) => new Node(tag),
  createElementNS: (_ns, tag) => new Node(tag),
  createTextNode: (text) => ({ text }),
};

const walk = walker(Node);
// The navbar's own nodes, without the icons it redraws for the current view.
const frame = (node, out = []) => {
  if (node instanceof Node && node.tag !== "svg") {
    out.push(node);
    node.children.forEach((c) => frame(c, out));
  }
  return out;
};
const labels = (node) =>
  walk(node)
    .filter((n) => n.attrs["aria-label"] && n.attrs.role !== "toolbar")
    .map((n) => n.attrs["aria-label"]);

const REPOS = [
  {
    hash: "3F9A1B2C",
    name: "cmj/cardout",
    readStatus: "ok",
    lastCheckAt: "2026-11-30T10:00:00Z",
    nextCheckAt: "2026-11-30T10:05:00Z",
  },
  { hash: "A7C04E91", name: "cmj/wisdom", readStatus: "unreadable" },
];

function fakeMedia(matches = false) {
  return {
    matches,
    addEventListener(_type, fn) {
      this.fire = fn;
    },
    removeEventListener() {
      this.fire = null;
    },
  };
}

function notifyWindow() {
  return {
    Notification: class {
      static permission = "default";
    },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  };
}

function setup({ repos = REPOS, phone = false } = {}) {
  const listeners = new Set();
  const api = {
    reads: 0,
    repos,
    async listRepos() {
      this.reads++;
      return structuredClone(this.repos);
    },
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    change: () => listeners.forEach((fn) => fn()),
  };
  const went = [];
  const opened = [];
  const media = fakeMedia(phone);
  const badge = new Node("span");
  const nav = createNavbar({
    api,
    go: (hash) => went.push(hash),
    badge,
    win: notifyWindow(),
    media,
    open: (ctx, preset) => opened.push({ ctx, preset }),
  });
  const show = async (hash) => {
    nav.show({ route: parse(hash), ctx: { api } });
    await settle();
  };
  return { api, nav, went, opened, media, badge, show };
}

const actionsOf = (nav) =>
  nav.el.children.find((n) => n.attrs.role === "toolbar");
const current = (nav) =>
  walk(nav.el)
    .filter((n) => n.attrs["aria-current"] === "page")
    .map((n) => n.dataset.view);

const VIEWS = [
  ["#/overview", "overview"],
  ["#/board?repo=A7C04E91&type=bug", "board"],
  ["#/deps?repo=A7C04E91&type=bug", "deps"],
  ["#/repo/settings?repo=A7C04E91", "settings"],
  ["#/status/blocked?repo=A7C04E91", "blocked"],
  ["#/status/closed?repo=A7C04E91", "closed"],
];

test("currentView and viewHash name the six navbar views", () => {
  assert.deepEqual(
    VIEWS.map(([hash]) => currentView(parse(hash))),
    ["overview", "board", "deps", "settings", "blocked", "closed"],
  );
  const f = { repo: "A7C04E91", type: ["bug"] };
  assert.deepEqual(
    NAV_VIEWS.map(([view]) => viewHash(view, f)),
    [
      "#/overview",
      "#/board?repo=A7C04E91&type=bug",
      "#/deps?repo=A7C04E91&type=bug",
      "#/status/blocked?repo=A7C04E91&type=bug",
      "#/status/closed?repo=A7C04E91&type=bug",
      "#/repo/settings?repo=A7C04E91",
    ],
  );
  assert.equal(viewHash("closed", { repo: null, type: [] }), "#/status/closed");
  assert.equal(viewHash("deps", { repo: null, type: [] }), "#/deps");
  assert.equal(viewHash("overview", { repo: null, type: [] }), "#/overview");
});

test("the navbar is the same on the overview, board, flow, Repo setup and status pages", async () => {
  const { nav, show, badge } = setup();
  await show(VIEWS[1][0]);
  const first = {
    order: nav.el.children.map((n) => n.className),
    nodes: frame(nav.el),
    labels: labels(nav.el),
  };
  assert.deepEqual(first.order, [
    "brand",
    "repo-picker",
    "spacer",
    "",
    "toolbar-actions navbar-actions",
    "account-menu",
  ]);
  assert.equal(nav.el.children[3], badge);
  assert.deepEqual(first.labels, [
    "More actions",
    "More actions",
    "Merge checker",
    "Notify me of changes while this tab is hidden",
    "Overview",
    "Board",
    "Dependencies",
    "Blocked",
    "Closed",
    "Repo setup",
    "Repository unreadable",
    "New card",
  ]);

  // The overview names no repo, so it shows the first one's actions.
  for (const [hash, view] of VIEWS.slice(1)) {
    await show(hash);
    assert.deepEqual(current(nav), [view], hash);
    const nodes = frame(nav.el);
    assert.equal(nodes.length, first.nodes.length, hash);
    nodes.forEach((n, i) => assert.equal(n, first.nodes[i], `${hash} #${i}`));
    assert.deepEqual(labels(nav.el), first.labels, hash);
  }
  await show("#/overview");
  assert.deepEqual(current(nav), ["overview"]);
  nav.stop();
});

test("switching views keeps the checker and bell and does not reread repos", async () => {
  const { nav, show, api } = setup();
  await show("#/board?repo=3F9A1B2C");
  const checker = walk(nav.el).find((n) => /check-badge/.test(n.className));
  const bell = walk(nav.el).find((n) => /notify-toggle/.test(n.className));
  assert.equal(api.reads, 1);
  await show("#/repo/settings?repo=3F9A1B2C");
  await show("#/status/blocked?repo=3F9A1B2C");
  assert.equal(api.reads, 1);
  assert.equal(
    walk(nav.el).find((n) => /check-badge/.test(n.className)),
    checker,
  );
  assert.equal(
    walk(nav.el).find((n) => /notify-toggle/.test(n.className)),
    bell,
  );

  api.change();
  await settle();
  assert.equal(api.reads, 2);
  assert.equal(
    walk(nav.el).find((n) => /check-badge/.test(n.className)),
    checker,
    "an unchanged repo keeps its checker",
  );
  api.repos = [{ ...REPOS[0], readStatus: "unreadable" }, REPOS[1]];
  api.change();
  await settle();
  assert.notEqual(
    walk(nav.el).find((n) => /check-badge/.test(n.className)),
    checker,
  );
  assert.ok(labels(nav.el).includes("Repository unreadable"));
  nav.stop();
});

test("an imported repo to re-link is marked in the picker and flagged until read", async () => {
  const { nav, show, api } = setup();
  api.repos = [{ ...REPOS[0], needsRelink: true }, REPOS[1]];
  await show("#/board?repo=3F9A1B2C");
  const options = () =>
    walk(nav.el)
      .filter((n) => n.tag === "option")
      .map((o) => o.textContent);
  assert.deepEqual(options(), [
    `${REPOS[0].name} (needs re-linking)`,
    REPOS[1].name,
  ]);
  assert.ok(
    labels(nav.el).includes("Imported: set a token or link the GitHub App"),
  );
  api.repos = [{ ...REPOS[0], needsRelink: false }, REPOS[1]];
  api.change();
  await settle();
  assert.deepEqual(options(), [REPOS[0].name, REPOS[1].name]);
  assert.ok(
    !labels(nav.el).includes("Imported: set a token or link the GitHub App"),
  );
  nav.stop();
});

test("links carry the repo and type filter; picking a repo stays in the view", async () => {
  const { nav, show, went } = setup();
  await show("#/board?repo=3F9A1B2C&type=bug");
  const hrefs = Object.fromEntries(
    walk(nav.el)
      .filter((n) => n.dataset.view)
      .map((n) => [n.dataset.view, n.attrs.href]),
  );
  assert.deepEqual(hrefs, {
    overview: "#/overview",
    board: "#/board?repo=3F9A1B2C&type=bug",
    deps: "#/deps?repo=3F9A1B2C&type=bug",
    blocked: "#/status/blocked?repo=3F9A1B2C&type=bug",
    closed: "#/status/closed?repo=3F9A1B2C&type=bug",
    settings: "#/repo/settings?repo=3F9A1B2C",
  });
  const select = walk(nav.el).find((n) => n.tag === "select");
  assert.deepEqual(
    select.children.map((o) => [o.attrs.value, o.selected]),
    [
      ["3F9A1B2C", true],
      ["A7C04E91", false],
    ],
  );
  const pick = (hash) => select.listeners.change({ target: { value: hash } });
  pick("A7C04E91");
  await show("#/deps?repo=3F9A1B2C&type=bug");
  pick("A7C04E91");
  await show("#/repo/settings?repo=3F9A1B2C");
  pick("A7C04E91");
  await show("#/status/closed?repo=3F9A1B2C");
  pick("A7C04E91");
  await show("#/overview");
  pick("A7C04E91");
  assert.deepEqual(went, [
    "#/board?repo=A7C04E91&type=bug",
    "#/deps?repo=A7C04E91&type=bug",
    "#/repo/settings?repo=A7C04E91",
    "#/status/closed?repo=A7C04E91",
    "#/board?repo=A7C04E91",
  ]);
  nav.stop();
});

test("the board's filters go to the flow and back", async () => {
  const { nav, show } = setup();
  const query =
    "repo=A7C04E91&type=bug&parent=CO-A7C04E91-3&agent=smith&picked=yes&q=log";
  await show(`#/board?${query}`);
  const flow = nav.href("deps");
  assert.deepEqual(
    parse(flow).query.toString(),
    parse(nav.href("board")).query.toString(),
  );
  assert.equal(parse(flow).query.get("parent"), "CO-A7C04E91-3");
  assert.equal(parse(flow).query.get("agent"), "smith");
  await show(flow);
  assert.equal(nav.href("board"), flow.replace("#/deps", "#/board"));
  nav.stop();
});

test("Overview shows only while there are two or more repos", async () => {
  const { nav, show, api } = setup({ repos: [REPOS[0]] });
  const overview = () =>
    walk(nav.el).find((n) => n.dataset.view === "overview");
  await show("#/board?repo=3F9A1B2C");
  assert.equal(overview(), undefined);
  api.repos = REPOS;
  api.change();
  await settle();
  assert.equal(overview().attrs.href, "#/overview");
  assert.equal(overview().attrs["aria-label"], "Overview");
  assert.equal(
    overview().children.at(-1).className,
    "tip",
    "a tip names it on hover and focus",
  );
  api.repos = [REPOS[1]];
  api.change();
  await settle();
  assert.equal(overview(), undefined);
  nav.stop();
});

test("the logo leads home: the overview with many repos, else the board", async () => {
  const { nav, show, api } = setup({ repos: [REPOS[0]] });
  const brand = () => nav.el.children.find((n) => n.className === "brand");
  await show("#/board?repo=3F9A1B2C&type=bug");
  assert.equal(brand().attrs.href, "#/board?repo=3F9A1B2C&type=bug");
  api.repos = REPOS;
  api.change();
  await settle();
  assert.equal(brand().attrs.href, "#/overview");
  await show("#/status/blocked?repo=A7C04E91");
  assert.equal(brand().attrs.href, "#/overview");
  api.repos = [REPOS[1]];
  api.change();
  await settle();
  assert.equal(brand().attrs.href, "#/board?repo=A7C04E91");
  nav.stop();
});

test("at 360px the earlier actions fold into More actions, keeping the last two", async () => {
  const { nav, show, media } = setup({ repos: [REPOS[0]], phone: true });
  await show("#/repo/settings?repo=3F9A1B2C");
  const actions = actionsOf(nav);
  const [more, ...row] = actions.children;
  assert.equal(more.className, "menu toolbar-more");
  const [button, panel] = more.children;
  assert.equal(button.attrs["aria-label"], "More actions");
  assert.equal(button.attrs["aria-haspopup"], "menu");
  const list = panel.children[0];
  assert.equal(list.attrs.role, "menu");
  assert.ok(list.children.every((n) => n.attrs.role === "menuitem"));
  assert.deepEqual(labels(list).slice(1), [
    "Merge checker",
    "Notify me of changes while this tab is hidden",
    "Board",
    "Dependencies",
    "Blocked",
    "Closed",
  ]);
  assert.deepEqual(
    row.map((n) => n.attrs["aria-label"]),
    ["Repo setup", "New card"],
  );
  assert.equal(
    row[0].attrs["aria-current"],
    "page",
    "Repo setup stays marked on the row",
  );

  const kept = walk(actions);
  media.matches = false;
  media.fire();
  assert.equal(actions.children[0], more, "the checker and bell stay in More");
  assert.deepEqual(labels(list).slice(1), [
    "Merge checker",
    "Notify me of changes while this tab is hidden",
  ]);
  assert.equal(actions.children[1].attrs.role, undefined);
  assert.equal(actions.children.length, 7);
  for (const n of actions.children) assert.ok(kept.includes(n));
  nav.stop();
});

test("New card works on every view and only moves to the board from it", async () => {
  const { nav, show, opened, went } = setup();
  await show("#/repo/settings?repo=A7C04E91");
  const neu = walk(nav.el).find((n) => n.attrs["aria-label"] === "New card");
  assert.equal(neu.attrs["aria-disabled"], undefined);
  neu.listeners.click();
  assert.deepEqual(opened[0].preset, { repo: "A7C04E91" });
  opened[0].ctx.onCreated({ repo: "3F9A1B2C", type: "task" });
  await show("#/deps?repo=A7C04E91&type=bug");
  neu.listeners.click();
  assert.deepEqual(opened[1].preset, { repo: "A7C04E91" });
  opened[1].ctx.onCreated({ repo: "A7C04E91", type: "task" });
  assert.deepEqual(went, []);

  await show("#/board?repo=A7C04E91&type=bug");
  neu.listeners.click();
  opened[2].ctx.onCreated({ repo: "A7C04E91", type: "task" });
  assert.deepEqual(went, ["#/board?repo=A7C04E91"]);
  nav.stop();
});

test("with no repository the picker hides and what needs one is off, the board the way in", async () => {
  const { nav, show, opened, api } = setup({ repos: [] });
  await show("#/board");
  const picker = nav.el.children.find((n) => n.className === "repo-picker");
  assert.equal(picker.hidden, true);
  const neu = walk(nav.el).find(
    (n) => n.attrs["aria-label"] === "New card: add a repository first",
  );
  assert.equal(neu.attrs["aria-disabled"], "true");
  assert.equal(
    neu.children.at(-1).textContent,
    "New card: add a repository first",
  );
  const view = (name) => walk(nav.el).find((n) => n.dataset?.view === name);
  for (const name of REPO_VIEWS) {
    const link = view(name);
    assert.equal(link.attrs["aria-disabled"], "true", name);
    let refused = 0;
    link.listeners.click({
      currentTarget: link,
      preventDefault: () => refused++,
    });
    assert.equal(refused, 1, `${name} leads nowhere`);
    assert.match(link.attrs["aria-label"], /: add a repository first$/);
  }
  assert.equal(view("board").attrs["aria-disabled"], undefined);
  assert.equal(view("board").attrs.href, "#/board");
  neu.listeners.click();
  assert.equal(opened.length, 0);
  assert.equal(
    walk(nav.el).some((n) => /check-badge/.test(n.className)),
    false,
  );

  // The first repository added: each control is back on, as a plain link.
  api.repos = [REPOS[0]];
  api.change();
  await settle();
  for (const name of REPO_VIEWS) {
    const link = view(name);
    assert.equal(link.attrs["aria-disabled"], undefined, name);
    assert.match(link.attrs.href, /repo=3F9A1B2C/, name);
    let refused = 0;
    link.listeners.click({
      currentTarget: link,
      preventDefault: () => refused++,
    });
    assert.equal(refused, 0, `${name} goes there again`);
  }
  assert.equal(view("closed").attrs["aria-label"], "Closed");
  const back = walk(nav.el).find((n) => n.attrs["aria-label"] === "New card");
  assert.equal(back.attrs["aria-disabled"], undefined);
  nav.stop();
});

test("a redraw keeps focus held in More actions, on the button or the moved action", async () => {
  const { nav, show, media, api } = setup({ repos: [REPOS[0]], phone: true });
  await show("#/repo/settings?repo=3F9A1B2C");
  const [more] = actionsOf(nav).children;
  const [button, panel] = more.children;
  const board = panel.children[0].children.find(
    (n) => n.dataset.view === "board",
  );
  board.focus();
  api.change();
  await settle();
  assert.equal(document.activeElement, board, "a live redraw");
  // The bell, the merge checker or a folded action changed.
  api.repos = [{ ...REPOS[0], lastCheckAt: "2026-11-30T10:05:00Z" }];
  api.change();
  await settle();
  assert.equal(document.activeElement, button, "a redraw of the items");
  board.focus();
  media.matches = false;
  media.fire();
  assert.equal(document.activeElement, board, "unfolded onto the row");
  assert.equal(board.attrs.role, undefined);
  nav.stop();
});

test("a redraw that changes nothing leaves the actions in place, so a press gets its click", async () => {
  const { nav, show, api } = setup();
  await show("#/board?repo=3F9A1B2C");
  const actions = actionsOf(nav);
  const icons = () =>
    actions.children
      .slice(1)
      .flatMap((n) => walk(n))
      .filter((n) => n.tag === "svg");
  const before = icons();
  let moves = 0;
  const replace = actions.replaceChildren;
  actions.replaceChildren = function (...nodes) {
    moves++;
    replace.apply(this, nodes);
  };
  api.change();
  await settle();
  // A new merge check changes only what More holds.
  api.repos = [{ ...REPOS[0], lastCheckAt: "2026-11-30T10:05:00Z" }, REPOS[1]];
  api.change();
  await settle();
  assert.equal(moves, 0);
  assert.ok(
    icons().every((n, i) => n === before[i]),
    "nor are the icons, which a press lands on",
  );
  nav.stop();
});

test("a repo's attention mark stays in place until what it says changes", async () => {
  const at = (extra) => [{ ...REPOS[0], readStatus: "no_url", ...extra }];
  const { nav, show, api } = setup({ repos: at({ nextId: 7 }) });
  await show("#/board?repo=3F9A1B2C");
  const mark = () =>
    actionsOf(nav).children.find((n) => /icon-button-alarm/.test(n.className));
  const before = mark();
  assert.ok(before);
  api.repos = at({ nextId: 8 });
  api.change();
  await settle();
  assert.equal(mark(), before, "a card was filed");
  api.repos = at({ nextId: 8, readStatus: "unreadable" });
  api.change();
  await settle();
  assert.notEqual(mark(), before, "another reason");
  assert.notEqual(mark().attrs["aria-label"], before.attrs["aria-label"]);
  nav.stop();
});

test("setMenu gives focus held in the old account menu to the new one", () => {
  const { nav } = setup();
  const old = new Node("span");
  const inside = new Node("button");
  old.append(inside);
  nav.setMenu(old);
  inside.focus();
  const fresh = new Node("span");
  const trigger = new Node("button");
  trigger.className = "menu-button";
  fresh.append(trigger);
  fresh.querySelector = (sel) => (sel === ".menu-button" ? trigger : null);
  nav.setMenu(fresh);
  assert.equal(document.activeElement, trigger);
  nav.stop();
});

test("setMenu swaps the account menu in place", () => {
  const { nav } = setup();
  const menu = new Node("details");
  menu.className = "menu";
  nav.setMenu(menu);
  assert.equal(nav.el.children.at(-1), menu);
  nav.setMenu(menu);
  assert.equal(nav.el.children.filter((n) => n === menu).length, 1);
  nav.stop();
});

test("foldActions folds only when a phone row would hold more than three", () => {
  assert.deepEqual(foldActions([1, 2, 3], true), [[], [1, 2, 3]]);
  assert.deepEqual(foldActions([1, 2, 3, 4], false), [[], [1, 2, 3, 4]]);
  assert.deepEqual(foldActions([1, 2, 3, 4], true), [
    [1, 2],
    [3, 4],
  ]);
});

const solid = (node) => /\bicon-solid\b/.test(node.children[0].attrs.class);

test("the current view's icon is solid and the others are outline", async () => {
  const { nav, show } = setup();
  for (const [hash, view] of VIEWS) {
    await show(hash);
    const links = walk(nav.el).filter((n) => n.dataset.view);
    assert.equal(links.length, NAV_VIEWS.length, hash);
    for (const link of links) {
      const mine = link.dataset.view === view;
      assert.equal(solid(link), mine, `${hash} ${link.dataset.view}`);
      assert.equal(link.attrs["aria-current"], mine ? "page" : undefined);
    }
  }
  nav.stop();
});

test("Overview, Board, Dependencies, Blocked and Closed show their own view icons, solid when current", async () => {
  assert.deepEqual(
    NAV_VIEWS.map(([view, name]) => [view, name]),
    [
      ["overview", "overview"],
      ["board", "board"],
      ["deps", "deps"],
      ["blocked", "blocked"],
      ["closed", "closed"],
      ["settings", "gear"],
    ],
  );
  const { nav, show } = setup();
  for (const [hash, view] of VIEWS) {
    await show(hash);
    const links = walk(nav.el).filter((n) => n.dataset.view);
    for (const link of links) {
      const mine = link.dataset.view;
      const name = NAV_VIEWS.find(([v]) => v === mine)[1];
      assert.equal(
        link.children[0].attrs.class,
        mine === view ? `icon icon-${name} icon-solid` : `icon icon-${name}`,
        `${hash} ${mine}`,
      );
    }
  }
  nav.stop();
});

test("More actions turns solid while it holds the current view", async () => {
  const { nav, show, media } = setup({ repos: [REPOS[0]], phone: true });
  await show("#/board?repo=3F9A1B2C");
  const details = actionsOf(nav).children[0];
  const more = () => details.children[0];
  assert.equal(solid(more()), true, "Board is folded");
  await show("#/repo/settings?repo=3F9A1B2C");
  assert.equal(solid(more()), false, "Repo setup stays on the row");
  await show("#/deps?repo=3F9A1B2C");
  assert.equal(solid(more()), true, "Dependencies is folded");
  await show("#/status/closed?repo=3F9A1B2C");
  assert.equal(solid(more()), true, "Closed is folded");
  media.matches = false;
  media.fire();
  assert.equal(solid(more()), false, "nothing is folded on a wide row");
  nav.stop();
});

test("a renamed repo shows its new name in the picker on the next change", async () => {
  const { nav, show, api } = setup();
  await show("#/board?repo=A7C04E91");
  const options = () =>
    walk(nav.el)
      .find((n) => n.tag === "select")
      .children.map((o) => [o.attrs.value, o.textContent]);
  assert.deepEqual(options()[1], ["A7C04E91", "cmj/wisdom"]);
  api.repos = REPOS.map((r) =>
    r.hash === "A7C04E91" ? { ...r, name: "Wisdom" } : r,
  );
  api.change();
  await settle();
  assert.deepEqual(options(), [
    ["3F9A1B2C", "cmj/cardout"],
    ["A7C04E91", "Wisdom"],
  ]);
  nav.stop();
});

test("the workspace switcher sits after the brand, and a new workspace reloads the repos", async () => {
  let ws = null;
  const api = {
    reads: 0,
    async listRepos() {
      this.reads++;
      return structuredClone(REPOS);
    },
    workspace: () => ws,
    subscribe: () => () => {},
  };
  const switcher = new Node("label");
  switcher.className = "repo-picker workspace-picker";
  const nav = createNavbar({
    api,
    go: () => {},
    badge: new Node("span"),
    switcher,
    win: notifyWindow(),
    media: fakeMedia(),
  });
  const show = async (hash) => {
    nav.show({ route: parse(hash), ctx: { api } });
    await settle();
  };
  await show("#/w/acme/board?repo=3F9A1B2C");
  assert.deepEqual(
    nav.el.children.slice(0, 3).map((n) => n.className),
    ["brand", "repo-picker workspace-picker", "repo-picker"],
  );
  assert.equal(api.reads, 1);
  await show("#/w/acme/board?repo=3F9A1B2C");
  assert.equal(api.reads, 1, "same workspace: no reload");
  ws = "acme";
  await show("#/w/acme/board?repo=3F9A1B2C");
  assert.equal(api.reads, 2, "another workspace: reload");
});

test("the ? button opens the shortcut guide, before the account menu", async () => {
  let helped = 0;
  const nav = createNavbar({
    api: { listRepos: async () => [], subscribe: () => () => {} },
    go: () => {},
    badge: new Node("span"),
    win: notifyWindow(),
    media: fakeMedia(),
    onHelp: () => helped++,
  });
  const help = nav.el.children.at(-2);
  assert.equal(help.className, "icon-button guide-button");
  assert.equal(help.attrs["aria-label"], "Keyboard shortcuts");
  assert.equal(help.attrs["aria-keyshortcuts"], "?");
  help.listeners.click();
  assert.equal(helped, 1);
  assert.ok(!actionsOf(nav).children.includes(help));
});

test("href and create serve the hotkeys with the navbar's filter", async () => {
  const { nav, show, opened } = setup();
  await show("#/status/blocked?repo=A7C04E91&type=bug");
  assert.equal(nav.href("board"), "#/board?repo=A7C04E91&type=bug");
  assert.equal(nav.href("deps"), "#/deps?repo=A7C04E91&type=bug");
  assert.equal(nav.href("settings"), "#/repo/settings?repo=A7C04E91");
  assert.equal(nav.href("overview"), "#/overview");
  nav.create();
  assert.deepEqual(
    opened.map((o) => o.preset),
    [{ repo: "A7C04E91" }],
  );
});

test("New card is a plain icon on every view, its name in its tip", async () => {
  const { nav, show } = setup();
  const primaries = () =>
    walk(nav.el).filter((n) => /\bnav-new\b/.test(n.className));
  for (const [hash] of VIEWS) {
    await show(hash);
    assert.deepEqual(
      primaries().map((n) => [n.attrs["aria-label"], n.className]),
      [["New card", "icon-button nav-new"]],
      hash,
    );
    assert.equal(
      walk(nav.el).filter((n) => /\bicon-button-primary\b/.test(n.className))
        .length,
      0,
      hash,
    );
    const [tip] = primaries()[0].children.filter((c) => c.className === "tip");
    assert.equal(tip.textContent, "New card");
    assert.equal(primaries()[0].children[0].attrs.class, "icon icon-deal");
  }
  nav.stop();
});

test("Blocked counts the repo's blocked cards and names them in its label", async () => {
  const { nav, show, api } = setup();
  const counts = { "3F9A1B2C": { blocked: 2 }, A7C04E91: { blocked: 0 } };
  api.counts = async ({ repo }) => counts[repo];
  const blocked = () => walk(nav.el).find((n) => n.dataset.view === "blocked");
  const badge = () =>
    blocked().children.find((n) => n.className === "nav-count");
  await show("#/board?repo=3F9A1B2C");
  await settle();
  assert.equal(badge().hidden, false);
  assert.equal(badge().textContent, "2");
  assert.equal(blocked().className, "icon-button nav-view nav-hot");
  assert.equal(
    blocked().attrs["aria-label"],
    "Blocked: 2 cards need a decision",
  );
  await show("#/board?repo=A7C04E91");
  await settle();
  assert.equal(badge().hidden, true);
  assert.equal(blocked().className, "icon-button nav-view");
  assert.equal(blocked().attrs["aria-label"], "Blocked");
  // A live change reads the count again.
  counts.A7C04E91.blocked = 1;
  api.change();
  await settle();
  assert.equal(badge().textContent, "1");
  assert.equal(
    blocked().attrs["aria-label"],
    "Blocked: 1 card needs a decision",
  );
  nav.stop();
});

test("on the overview the picker names every repo and a pick opens its board", async () => {
  const { nav, show, went } = setup();
  await show("#/overview");
  const picker = nav.el.children.find((n) => n.className === "repo-picker");
  const select = picker.children.find((n) => n.tag === "select");
  assert.deepEqual(
    select.children.map((o) => [o.attrs.value, o.textContent, o.selected]),
    [
      ["", "All repositories", true],
      ["3F9A1B2C", "cmj/cardout", false],
      ["A7C04E91", "cmj/wisdom", false],
    ],
  );
  select.listeners.change({ target: { value: "A7C04E91" } });
  assert.deepEqual(went, ["#/board?repo=A7C04E91"]);
  await show("#/board?repo=A7C04E91");
  assert.deepEqual(
    select.children.map((o) => [o.attrs.value, o.selected]),
    [
      ["3F9A1B2C", false],
      ["A7C04E91", true],
    ],
  );
  nav.stop();
});

test("the merge checker's detail and the bell sit in More actions on a wide row", async () => {
  const { nav, show } = setup();
  await show("#/board?repo=3F9A1B2C");
  const [more, ...row] = actionsOf(nav).children;
  assert.equal(more.className, "menu toolbar-more");
  const list = more.children[1].children[0];
  const checker = list.children.find((n) => /check-badge/.test(n.className));
  const bell = list.children.find((n) => /notify-toggle/.test(n.className));
  assert.equal(checker.attrs.role, "menuitem");
  assert.equal(bell.attrs.role, "menuitem");
  assert.ok(
    walk(checker).some((n) => n.className === "tip"),
    "its detail lines show in the menu",
  );
  assert.deepEqual(
    row.map((n) => n.attrs["aria-label"]),
    [
      "Overview",
      "Board",
      "Dependencies",
      "Blocked",
      "Closed",
      "Repo setup",
      "New card",
    ],
  );
  nav.stop();
});
