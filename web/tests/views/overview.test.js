// Tests for views/overview.js: every repo's counts on one sheet, their links
// and the live redraw.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { parse } from "../../static/js/lib/router.js";
import {
  COUNTED,
  countHash,
  home,
  landing,
  many,
  overviewTable,
  render,
  repoRows,
} from "../../static/js/views/overview.js";
import { ownText, settle, tipOf } from "../support/helpers.js";

// A DOM node with what the overview touches; focus() marks the active one.
class Node {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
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
  hasAttribute(k) {
    return k in this.attrs;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = [...nodes];
  }
  replaceChild(next, old) {
    this.children[this.children.indexOf(old)] = next;
  }
  querySelector(sel) {
    const m = /^\[data-focus="(.+)"\]$/.exec(sel);
    return walk(this).find((n) => m && n.dataset.focus === m[1]) ?? null;
  }
  focus() {
    globalThis.document.activeElement = this;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

globalThis.document = {
  activeElement: null,
  createElement: (tag) => new Node(tag),
  createElementNS: (_ns, tag) => new Node(tag),
  createTextNode: (text) => ({ text }),
};

function walk(node, out = []) {
  if (node instanceof Node) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
}
const find = (node, pred) => walk(node).find(pred);
const byClass = (node, cls) =>
  walk(node).filter((n) => n.className.split(" ").includes(cls));

const A = "3F9A1B2C";
const B = "A7C04E91";
const counts = (n = {}) => ({
  initial: 0,
  merged: 0,
  queued: 0,
  planning: 0,
  processing: 0,
  verifying: 0,
  blocked: 0,
  ...n,
});
const CARDOUT = {
  hash: A,
  name: "cmj/cardout",
  counts: counts({ queued: 6, planning: 1, processing: 1, verifying: 3 }),
  blocked: [],
};
const BATON = {
  hash: B,
  name: "cmj/baton",
  counts: counts({ verifying: 1, blocked: 2 }),
  blocked: [
    {
      key: `CO-${B}-12`,
      subject: "Migrate config loader",
      reason: "needs a token",
      at: "2026-11-30T10:00:00Z",
    },
    { key: `CO-${B}-13`, subject: "Other", reason: "", at: null },
  ],
};

test("many counts two or more repos", () => {
  assert.equal(many(null), false);
  assert.equal(many([CARDOUT]), false);
  assert.equal(many([CARDOUT, BATON]), true);
});

test("home is the overview with many repos, else the board it is given", () => {
  const board = "#/board?repo=" + A;
  assert.equal(home([CARDOUT, BATON], board), "#/overview");
  assert.equal(home([CARDOUT], board), board);
  assert.equal(home([], board), board);
  assert.equal(home(null), "#/board");
  assert.equal(home([CARDOUT]), "#/board");
});

test("landing is the overview with many repos, else the board", async () => {
  const two = createFakeApi({
    repos: [
      { hash: A, name: "a" },
      { hash: B, name: "b" },
    ],
  });
  const one = createFakeApi({ repos: [{ hash: A, name: "a" }] });
  assert.equal(await landing(two), "#/overview");
  assert.equal(await landing(one), "#/board");
  assert.equal(await landing(createFakeApi()), "#/board");
  assert.equal(parse(await landing(two)).name, "overview");
});

test("a count opens the repo's board on its column; blocked opens its list", () => {
  assert.equal(countHash(A, "queued"), `#/board?repo=${A}&column=queued`);
  assert.equal(countHash(A, "verifying"), `#/board?repo=${A}&column=verifying`);
  assert.equal(countHash(A, "blocked"), `#/status/blocked?repo=${A}`);
  assert.equal(parse(countHash(A, "planning")).query.get("column"), "planning");
});

test("the table has a repo column and the seven counts, one row per repo", () => {
  const table = overviewTable([CARDOUT, BATON]);
  const heads = find(table, (n) => n.tag === "thead");
  assert.deepEqual(
    walk(heads)
      .filter((n) => n.tag === "th")
      .map((n) => [n.attrs.scope, n.textContent]),
    [
      ["col", "Repository"],
      ["col", "Initial"],
      ["col", "Queued"],
      ["col", "Planning"],
      ["col", "Processing"],
      ["col", "Verifying"],
      ["col", "Merged"],
      ["col", "Blocked"],
    ],
  );
  const bodies = table.children.filter((n) => n.tag === "tbody");
  assert.deepEqual(
    bodies.map((b) => b.dataset.repo),
    [A, B],
  );
  const row = bodies[0].children[0];
  const name = find(row, (n) => n.tag === "th");
  assert.equal(name.attrs.scope, "row");
  assert.equal(name.children[0].attrs.href, `#/board?repo=${A}`);
  assert.equal(ownText(name.children[0]), "cmj/cardout");
  assert.equal(tipOf(name.children[0]), "Open the cmj/cardout board");
  const links = byClass(row, "overview-count");
  assert.deepEqual(
    links.map((l) => [l.textContent, l.attrs.href]),
    COUNTED.map((s) => [String(CARDOUT.counts[s]), countHash(A, s)]),
  );
  assert.equal(links[1].attrs["aria-label"], "cmj/cardout, Queued: 6");
  assert.equal(links[0].attrs.href, `#/board?repo=${A}&column=initial`);
  assert.equal(links[5].attrs.href, `#/board?repo=${A}&column=merged`);
  assert.ok(links[6].className.includes("is-zero"));
  assert.deepEqual(
    byClass(row, "overview-cell").map((c) => c.dataset.label),
    [
      "Initial",
      "Queued",
      "Planning",
      "Processing",
      "Verifying",
      "Merged",
      "Blocked",
    ],
  );
});

test("a repo with nothing blocked has no disclosure or list", () => {
  const body = repoRows(CARDOUT);
  assert.equal(byClass(body, "overview-toggle").length, 0);
  assert.equal(byClass(body, "overview-detail").length, 0);
});

test("blocked is hot and opens a list of key, subject and reason, each opening its card", () => {
  const open = new Set();
  const onToggle = (hash) => {
    if (open.has(hash)) open.delete(hash);
    else open.add(hash);
    return open.has(hash);
  };
  const body = repoRows(BATON, { onToggle });
  const [count] = byClass(body, "overview-count").slice(-1);
  assert.ok(count.className.includes("is-hot"));
  const [toggle] = byClass(body, "overview-toggle");
  const [detail] = byClass(body, "overview-detail");
  assert.equal(toggle.tag, "button");
  assert.equal(toggle.attrs["aria-expanded"], "false");
  assert.equal(toggle.attrs["aria-controls"], detail.attrs.id);
  assert.equal(toggle.attrs["aria-label"], "Show blocked cards in cmj/baton");
  assert.equal("hidden" in detail.attrs, true);

  toggle.listeners.click();
  assert.deepEqual([...open], [B]);
  assert.equal(toggle.attrs["aria-expanded"], "true");
  assert.equal(toggle.attrs["aria-label"], "Hide blocked cards in cmj/baton");
  assert.equal(toggle.children.at(-1).textContent, toggle.attrs["aria-label"]);
  assert.equal("hidden" in detail.attrs, false);

  const items = byClass(detail, "overview-blocked-item");
  assert.deepEqual(
    items.map((li) => {
      const a = find(li, (n) => n.tag === "a");
      return [
        a.attrs.href,
        byClass(a, "tile-key")[0].textContent,
        byClass(a, "overview-subject")[0].textContent,
        byClass(li, "block-reason")[0].textContent,
      ];
    }),
    [
      [
        `#/card/CO-${B}-12`,
        `CO-${B}-12`,
        "Migrate config loader",
        "needs a token",
      ],
      [`#/card/CO-${B}-13`, `CO-${B}-13`, "Other", "No block reason recorded"],
    ],
  );

  toggle.listeners.click();
  assert.equal(toggle.attrs["aria-expanded"], "false");
  assert.equal("hidden" in detail.attrs, true);
});

test("a list drawn open stays open", () => {
  const body = repoRows(BATON, { open: true });
  assert.equal(
    byClass(body, "overview-toggle")[0].attrs["aria-expanded"],
    "true",
  );
  assert.equal("hidden" in byClass(body, "overview-detail")[0].attrs, false);
});

const blockedCard = (repo, id, text) => ({
  key: `CO-${repo}-${id}`,
  repo,
  type: "task",
  subject: `Card ${id}`,
  status: "blocked",
  activity: [
    {
      at: "2026-11-30T10:00:00Z",
      kind: "status",
      from: "processing",
      to: "blocked",
      text,
    },
  ],
});

function fakeApi(cards = []) {
  return createFakeApi({
    repos: [
      { hash: A, name: "cmj/cardout" },
      { hash: B, name: "cmj/baton" },
    ],
    cards,
  });
}

test("render sends fewer than two repos to the board", async () => {
  for (const repos of [[], [{ hash: A, name: "a" }]]) {
    const api = createFakeApi({ repos });
    const went = [];
    const root = new Node("div");
    const stop = render(root, { api, go: (h) => went.push(h), toast() {} });
    await settle();
    assert.deepEqual(went, ["#/board"]);
    stop();
  }
});

test("render draws the table and redraws live, keeping open lists and focus", async () => {
  const api = fakeApi([blockedCard(B, 1, "waits on a human")]);
  const root = new Node("div");
  const went = [];
  const stop = render(root, { api, go: (h) => went.push(h), toast() {} });
  await settle();
  assert.deepEqual(went, []);
  const blockedCount = () =>
    byClass(root, "overview-count").filter((n) =>
      n.dataset.focus.endsWith(":blocked"),
    );
  assert.deepEqual(
    blockedCount().map((n) => n.textContent),
    ["0", "1"],
  );
  byClass(root, "overview-toggle")[0].listeners.click();
  byClass(root, "overview-toggle")[0].focus();

  const card = await api.createCard({ repo: A, type: "task", subject: "new" });
  await api.queueCard(card.key);
  await settle();
  const queued = byClass(root, "overview-count").find(
    (n) => n.dataset.focus === `${A}:queued`,
  );
  assert.equal(queued.textContent, "1", "a change redraws the counts");
  const toggle = byClass(root, "overview-toggle")[0];
  assert.equal(toggle.attrs["aria-expanded"], "true", "the list stays open");
  assert.equal(globalThis.document.activeElement, toggle, "focus is kept");

  api.calls.length = 0;
  stop();
  await api.createCard({ repo: A, type: "task", subject: "after" });
  await settle();
  assert.deepEqual(
    api.calls.map((c) => c.method),
    ["createCard"],
    "a stopped view does not reload",
  );
});

test("a rename redraws the overview with the new name", async () => {
  const api = createFakeApi({
    repos: [
      { hash: A, name: "cmj/cardout", url: "https://github.com/cmj/cardout" },
      { hash: B, name: "cmj/baton", url: "https://github.com/cmj/baton" },
    ],
  });
  const root = new Node("div");
  const stop = render(root, { api, go() {}, toast() {} });
  await settle();
  assert.match(root.textContent, /cmj\/baton/);
  await api.updateRepo(B, { name: "Baton" });
  await settle();
  assert.match(root.textContent, /Baton/);
  assert.doesNotMatch(root.textContent, /cmj\/baton/);
  await api.updateRepo(B, { name: "" });
  await settle();
  assert.match(root.textContent, /cmj\/baton/, "a blank name is owner/repo");
  stop();
});
