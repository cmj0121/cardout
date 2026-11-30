import { mock, test } from "node:test";
import assert from "node:assert/strict";

import { TYPES } from "../model.js";
import { mergeCheckBadge } from "./merge-check.js";
import { createFakeApi } from "../../../testdata/fake-api.js";
import {
  actionHash,
  activePick,
  assignMark,
  boardHash,
  carry,
  cardFace,
  cardMenu,
  closeMergedButton,
  closeMergedCopy,
  confirmCloseMerged,
  CLOSE_MERGED_LABEL,
  dropAction,
  glideFrom,
  heldRedraw,
  attentionAction,
  boardToolbar,
  iconAction,
  notifyToggle,
  toolbar,
  columnCounts,
  emptyCopy,
  expiryTimer,
  foldHint,
  foldable,
  loadOrShow,
  menuLabel,
  nestedUnder,
  nextExpiry,
  parseBoardQuery,
  pickLabel,
  pickRepo,
  pickTip,
  queuedText,
  settingsHash,
  sideCounts,
  sideHash,
  toggleFilter,
} from "./board.js";

const repos = [
  { hash: "3F9A1B2C", name: "cmj/cardout" },
  { hash: "A7C04E91", name: "cmj/wisdom" },
];
const q = (s) => new URLSearchParams(s);

test("pickRepo takes a known repo and falls back to the first", () => {
  assert.equal(pickRepo(q("repo=A7C04E91"), repos), "A7C04E91");
  assert.equal(pickRepo(q("repo=DEADBEEF"), repos), "3F9A1B2C");
  assert.equal(pickRepo(q(""), repos), "3F9A1B2C");
});

test("parseBoardQuery keeps known types in canonical order and ignores status", () => {
  assert.deepEqual(
    parseBoardQuery(
      q("repo=A7C04E91&status=merged,initial&type=bug,bogus,epic"),
      repos,
    ),
    { repo: "A7C04E91", type: ["epic", "bug"] },
  );
});

test("parseBoardQuery treats missing, unknown-only or full type lists as all", () => {
  for (const s of ["", "type=bogus", `type=${TYPES.join(",")}`])
    assert.deepEqual(parseBoardQuery(q(s), repos).type, [], s);
});

test("boardHash round-trips through parseBoardQuery", () => {
  const f = { repo: "A7C04E91", type: ["story", "bug"] };
  const hash = boardHash(f);
  assert.equal(hash, "#/board?repo=A7C04E91&type=story,bug");
  assert.deepEqual(parseBoardQuery(q(hash.split("?")[1]), repos), f);
  assert.equal(boardHash({ repo: "3F9A1B2C" }), "#/board?repo=3F9A1B2C");
});

test("toggleFilter turns one value off from all, back on, and never empties", () => {
  const all = ["a", "b", "c"];
  assert.deepEqual(toggleFilter([], "b", all), ["a", "c"]);
  assert.deepEqual(toggleFilter(["a", "c"], "b", all), []);
  assert.deepEqual(toggleFilter(["c"], "a", all), ["a", "c"]);
  assert.deepEqual(toggleFilter(["c"], "c", all), ["c"]);
});

test("pickLabel reads 'picked at <time> by <agent>'", () => {
  const at = "2026-11-20T14:05:00Z";
  const label = pickLabel({ agent: "claude-code", at }, new Date(at));
  assert.match(label, /^picked at \d\d:\d\d by claude-code$/);
  const older = pickLabel(
    { agent: "codex", at },
    new Date("2026-11-27T12:00:00Z"),
  );
  assert.match(older, /^picked at .+, \d\d:\d\d by codex$/);
});

test("pickTip is the sentence-case pick label", () => {
  const at = "2026-11-20T14:05:00Z";
  assert.match(
    pickTip({ agent: "claude-code", at }, new Date(at)),
    /^Picked at \d\d:\d\d by claude-code$/,
  );
});

const card = (status) => ({ key: "CO-3F9A1B2C-7", status });
const labels = (items) => items.map((m) => m.label);

test("cardMenu opens the card, with an action for each form", () => {
  const items = cardMenu(card("processing"));
  assert.deepEqual(labels(items), ["Open", "Comment", "Close"]);
  assert.deepEqual(
    items.map((m) => m.href),
    [
      "#/card/CO-3F9A1B2C-7",
      "#/card/CO-3F9A1B2C-7?action=comment",
      "#/card/CO-3F9A1B2C-7?action=close",
    ],
  );
});

test("cardMenu offers Close only when allowed and Unblock only when blocked", () => {
  assert.deepEqual(labels(cardMenu(card("merged"))), [
    "Open",
    "Comment",
    "Close",
  ]);
  assert.deepEqual(labels(cardMenu(card("closed"))), ["Open", "Comment"]);
  const blocked = cardMenu(card("blocked"));
  assert.deepEqual(labels(blocked), ["Open", "Comment", "Close", "Unblock…"]);
  assert.equal(blocked[3].href, "#/card/CO-3F9A1B2C-7?action=unblock");
});

const tile = (type, status, extra = {}) => ({
  key: "CO-3F9A1B2C-7",
  type,
  status,
  pick: null,
  ...extra,
});

test("cardMenu offers Queue on an initial task or bug and Unqueue on a queued one", () => {
  for (const type of ["task", "bug"]) {
    const queue = cardMenu(tile(type, "initial"));
    assert.deepEqual(labels(queue), ["Open", "Comment", "Queue", "Close"]);
    assert.equal(queue[2].run, "queue");
    assert.equal(queue[2].href, undefined, "it acts at once");
    const unqueue = cardMenu(tile(type, "queued"));
    assert.deepEqual(labels(unqueue), ["Open", "Comment", "Unqueue", "Close"]);
    assert.equal(unqueue[2].run, "unqueue");
  }
  const picked = { agent: "codex", at: "2026-11-30T11:00:00Z" };
  assert.deepEqual(labels(cardMenu(tile("task", "queued", { pick: picked }))), [
    "Open",
    "Comment",
    "Close",
  ]);
  assert.deepEqual(labels(cardMenu(tile("task", "planning"))), [
    "Open",
    "Comment",
    "Close",
  ]);
});

test("cardMenu offers an epic or story Queue/Unqueue by its descendants only", () => {
  const below = [tile("task", "initial"), tile("bug", "queued")];
  for (const type of ["epic", "story"]) {
    for (const status of ["initial", "queued"]) {
      assert.deepEqual(
        labels(cardMenu(tile(type, status, { derived: true }), { below })),
        ["Open", "Comment", "Queue", "Unqueue", "Close"],
        `${type} ${status}`,
      );
      assert.deepEqual(
        labels(cardMenu(tile(type, status, { derived: true }))),
        ["Open", "Comment", "Close"],
        `${type} ${status} with nothing below`,
      );
    }
    assert.deepEqual(
      labels(
        cardMenu(tile(type, "queued"), {
          below: [tile("story", "initial"), tile("task", "processing")],
        }),
      ),
      ["Open", "Comment", "Close"],
    );
  }
});

test("nestedUnder lists every card below a key, at any depth", () => {
  const c = (key, parent = null) => ({ key, parent });
  const below = nestedUnder([
    c("E"),
    c("S1", "E"),
    c("T1", "S1"),
    c("T2", "E"),
    c("X"),
  ]);
  assert.deepEqual(
    below("E").map((x) => x.key),
    ["S1", "T1", "T2"],
  );
  assert.deepEqual(below("T1"), []);
  assert.deepEqual(below("missing"), []);
});

test("queuedText counts what Queue or Unqueue moved", () => {
  assert.equal(queuedText("queue", 1), "Card queued");
  assert.equal(queuedText("queue", 3), "3 cards queued");
  assert.equal(queuedText("unqueue", 1), "Card unqueued");
  assert.equal(queuedText("unqueue", 2), "2 cards unqueued");
});

test("cardMenu adds move up/down for movable tiles, disabled at the ends", () => {
  const items = cardMenu(card("initial"), {
    movable: true,
    first: true,
    last: false,
  });
  assert.deepEqual(items.slice(-2), [
    { label: "Move up", move: "up", disabled: true },
    { label: "Move down", move: "down", disabled: false },
  ]);
});

test("settingsHash points at the repo setup route for that repo", () => {
  assert.equal(settingsHash("A7C04E91"), "#/repo/settings?repo=A7C04E91");
  assert.equal(settingsHash("a&b"), "#/repo/settings?repo=a%26b");
  assert.equal(settingsHash(null), "#/repo/settings");
  assert.equal(settingsHash(""), "#/repo/settings");
});

test("menuLabel names the card key", () => {
  assert.equal(menuLabel(card("initial")), "Card actions for CO-3F9A1B2C-7");
});

test("sideHash keeps the repo and type filter for the list views", () => {
  assert.equal(
    sideHash("blocked", { repo: "A7C04E91", type: ["bug"] }),
    "#/status/blocked?repo=A7C04E91&type=bug",
  );
  assert.equal(
    sideHash("closed", { repo: "3F9A1B2C" }),
    "#/status/closed?repo=3F9A1B2C",
  );
  const back = parseBoardQuery(q("repo=A7C04E91&type=story,bug"), repos);
  assert.equal(boardHash(back), "#/board?repo=A7C04E91&type=story,bug");
});

test("sideCounts counts blocked and closed among the given cards", () => {
  const cards = ["blocked", "closed", "blocked", "initial"].map(card);
  assert.deepEqual(sideCounts(cards), { blocked: 2, closed: 1 });
  assert.deepEqual(sideCounts([]), { blocked: 0, closed: 0 });
});

test("emptyCopy gives each column its own line and a filter miss its own", () => {
  assert.deepEqual(emptyCopy("queued", false), {
    icon: "tray",
    text: "Agents take the top card",
  });
  assert.deepEqual(emptyCopy("initial", false), {
    icon: "chevron",
    text: "Queue a card to hand it to agents",
  });
  assert.equal(emptyCopy("planning", false).text, "Nothing being planned");
  assert.equal(emptyCopy("processing", false).text, "No work in progress");
  assert.equal(
    emptyCopy("verifying", false).text,
    "Nothing waiting for checks",
  );
  assert.equal(emptyCopy("merged", false).text, "Landed work shows here");
  for (const s of ["initial", "merged"])
    assert.deepEqual(emptyCopy(s, true), {
      art: "no-match",
      text: "No cards match this filter",
    });
});

test("columnCounts counts each board column in order", () => {
  const cards = [
    { status: "initial" },
    { status: "merged" },
    { status: "initial" },
    { status: "blocked" },
    { status: "queued" },
  ];
  assert.deepEqual(columnCounts(cards), [
    { status: "initial", count: 2 },
    { status: "queued", count: 1 },
    { status: "planning", count: 0 },
    { status: "processing", count: 0 },
    { status: "verifying", count: 0 },
    { status: "merged", count: 1 },
  ]);
});

test("foldable folds only Merged, and only on the wide board", () => {
  assert.equal(foldable("merged", false), true);
  assert.equal(foldable("merged", true), false);
  for (const s of ["initial", "queued", "planning", "processing", "verifying"])
    assert.equal(foldable(s, false), false, s);
});

test("foldHint says how many cards the folded list hides", () => {
  assert.equal(foldHint(0), "No cards");
  assert.equal(foldHint(1), "1 card hidden");
  assert.equal(foldHint(4), "4 cards hidden");
});

test("activePick hides a pick once its lease has passed", () => {
  const now = new Date("2026-11-28T12:00:00Z");
  const pick = (leaseUntil) => ({
    pick: { at: "2026-11-28T11:00:00Z", agent: "codex", leaseUntil },
  });
  const live = pick("2026-11-28T12:30:00Z");
  assert.equal(activePick(live, now), live.pick);
  assert.equal(activePick(pick("2026-11-28T11:59:59Z"), now), null);
  assert.equal(activePick(pick("2026-11-28T12:00:00Z"), now), null);
  assert.equal(activePick({ pick: null }, now), null);
});

const leased = (leaseUntil) => ({
  pick: { at: "2026-11-28T11:00:00Z", agent: "codex", leaseUntil },
});

test("nextExpiry is the time to the first lease still running", () => {
  const now = new Date("2026-11-28T12:00:00Z");
  const cards = [
    leased("2026-11-28T12:10:00Z"),
    leased("2026-11-28T12:05:00Z"),
    leased("2026-11-28T11:00:00Z"),
    { pick: null },
  ];
  assert.equal(nextExpiry(cards, now), 5 * 60 * 1000);
  assert.equal(nextExpiry([leased("2026-11-28T11:00:00Z")], now), null);
  assert.equal(nextExpiry([], now), null);
  assert.equal(nextExpiry([leased("2099-01-01T00:00:00Z")], now), 2 ** 31 - 1);
});

test("expiryTimer keeps one redraw at the next expiry and stops on demand", () => {
  mock.timers.enable({
    apis: ["setTimeout", "Date"],
    now: new Date("2026-11-28T12:00:00Z"),
  });
  try {
    let redraws = 0;
    const timer = expiryTimer(() => redraws++);
    timer.set([leased("2026-11-28T12:01:00Z")]);
    timer.set([leased("2026-11-28T12:02:00Z")]);
    mock.timers.tick(60 * 1000);
    assert.equal(redraws, 0, "the replaced timer does not fire");
    mock.timers.tick(60 * 1000);
    assert.equal(redraws, 1);
    timer.set([leased("2026-11-28T12:03:00Z")]);
    timer.stop();
    mock.timers.tick(5 * 60 * 1000);
    assert.equal(redraws, 1);
  } finally {
    mock.timers.reset();
  }
});

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  get firstChild() {
    return this.children[0] ?? null;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
}

test("loadOrShow shows the loader, with its label, while a first load is slow", async () => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
  const root = new FakeNode("div");
  const ctx = { toast() {}, live: () => true, label: "Loading the board…" };
  let finish;
  const pending = loadOrShow(
    root,
    ctx,
    () => new Promise((resolve) => (finish = resolve)),
    () => {},
  );
  await new Promise((resolve) => setTimeout(resolve, 250));
  const [shown] = root.children;
  assert.equal(shown.attrs.role, "status");
  assert.match(shown.textContent, /Loading the board…/);
  finish("data");
  assert.equal(await pending, "data");

  const quick = new FakeNode("div");
  await loadOrShow(
    quick,
    ctx,
    async () => "fast",
    () => {},
  );
  await new Promise((resolve) => setTimeout(resolve, 250));
  assert.equal(quick.children.length, 0, "a fast load never shows it");
});

test("loadOrShow passes data through and turns an API error into a toast and retry", async () => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
  const api = createFakeApi({ repos: [{ hash: "AB12CD34", name: "me/demo" }] });
  const root = new FakeNode("div");
  const toasts = [];
  const ctx = { toast: (...a) => toasts.push(a), live: () => true };
  let retried = 0;
  const retry = () => retried++;
  const load = (repo) => () => api.listCards({ repo });

  assert.deepEqual(await loadOrShow(root, ctx, load("AB12CD34"), retry), []);
  assert.deepEqual(toasts, []);

  assert.equal(await loadOrShow(root, ctx, load("DEADBEEF"), retry), null);
  assert.deepEqual(toasts, [["Repository DEADBEEF not found", "error"]]);
  const [page] = root.children;
  assert.match(page.textContent, /Cannot load this page/);
  page.children.at(-1).listeners.click();
  assert.equal(retried, 1);

  const stale = { ...ctx, live: () => false };
  assert.equal(await loadOrShow(root, stale, load("DEADBEEF"), retry), null);
  assert.equal(toasts.length, 1);
});

const BOARD = [
  "initial",
  "queued",
  "planning",
  "processing",
  "verifying",
  "merged",
];
const OK = (row) => BOARD.filter((to) => dropAction(...row(to)) !== null);

test("dropAction: Queued queues an unpicked initial task or bug, Initial unqueues a queued one", () => {
  for (const type of ["task", "bug"]) {
    assert.equal(dropAction(tile(type, "initial"), "queued"), "queue");
    assert.equal(dropAction(tile(type, "queued"), "initial"), "unqueue");
    assert.deepEqual(
      OK((to) => [tile(type, "initial"), to]),
      ["queued"],
    );
    assert.deepEqual(
      OK((to) => [tile(type, "queued"), to]),
      ["initial"],
    );
  }
  const picked = tile("task", "initial", {
    pick: { agent: "a", at: "2026-11-20T00:00:00Z" },
  });
  assert.equal(dropAction(picked, "queued"), null);
});

test("dropAction: Planning, Processing, Verifying and Merged never accept", () => {
  for (const from of [...BOARD, "blocked"])
    for (const type of ["epic", "story", "task", "bug"])
      for (const to of [
        "planning",
        "processing",
        "verifying",
        "merged",
        "blocked",
      ])
        assert.equal(dropAction(tile(type, from), to), null, `${from}→${to}`);
  for (const from of ["planning", "processing", "verifying", "merged"])
    assert.deepEqual(
      OK((to) => [tile("task", from), to]),
      [],
      from,
    );
});

test("dropAction: an epic or story moves only when its descendants can", () => {
  const kid = (status, extra) => tile("task", status, { key: "K", ...extra });
  const epic = tile("epic", "initial");
  assert.equal(dropAction(epic, "queued", []), null);
  assert.equal(dropAction(epic, "queued", [kid("initial")]), "queue");
  assert.equal(dropAction(epic, "initial", [kid("initial")]), null);
  const story = tile("story", "queued");
  assert.equal(dropAction(story, "initial", [kid("queued")]), "unqueue");
  assert.equal(
    dropAction(story, "initial", [
      kid("queued", { pick: { agent: "a", at: "2026-11-20T00:00:00Z" } }),
    ]),
    null,
  );
});

test("dropAction: Closed opens close for any card that may close", () => {
  for (const from of [
    "initial",
    "queued",
    "planning",
    "processing",
    "verifying",
    "merged",
    "blocked",
  ])
    assert.equal(dropAction(tile("task", from), "closed"), "close", from);
  assert.equal(dropAction(tile("task", "closed"), "closed"), null);
  assert.equal(dropAction(undefined, "closed"), null);
});

test("dropAction: a blocked card unblocks onto Initial or Queued, unless derived", () => {
  assert.equal(dropAction(tile("bug", "blocked"), "initial"), "unblock");
  assert.equal(dropAction(tile("task", "blocked"), "queued"), "unblock");
  assert.deepEqual(
    OK((to) => [tile("task", "blocked"), to]),
    ["initial", "queued"],
  );
  const derived = tile("epic", "blocked", { derived: true });
  assert.equal(dropAction(derived, "initial"), null);
  assert.equal(dropAction(derived, "closed"), "close");
});

test("actionHash opens a form, with the unblock target when given", () => {
  assert.equal(
    actionHash("CO-3F9A1B2C-7", "close"),
    "#/card/CO-3F9A1B2C-7?action=close",
  );
  assert.equal(
    actionHash("CO-3F9A1B2C-7", "unblock", "queued"),
    "#/card/CO-3F9A1B2C-7?action=unblock&to=queued",
  );
});

function carryCtx(cards) {
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards: cards.map(([id, status, type = "task"]) => ({
      id,
      key: `CO-3F9A1B2C-${id}`,
      repo: "3F9A1B2C",
      type,
      subject: `card ${id}`,
      status,
    })),
  });
  const toasts = [];
  const hashes = [];
  const ctx = {
    api,
    cards: Object.fromEntries(
      cards.map(([id, status, type = "task"]) => [
        id,
        { key: k(id), status, type },
      ]),
    ),
    actor: { kind: "human", name: "cmj" },
    toast: (...a) => toasts.push(a),
    go: (h) => hashes.push(h),
  };
  const order = async (status) =>
    (await api.listCards({ repo: "3F9A1B2C" }))
      .filter((c) => c.status === status)
      .map((c) => c.id);
  return { api, ctx, toasts, hashes, order };
}

const k = (id) => `CO-3F9A1B2C-${id}`;
const c = (ctx, id) => ctx.cards[id];

test("carry queues the card, then places it at the drop position", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial"],
    [2, "queued"],
    [3, "queued"],
  ]);
  await carry(ctx, c(ctx, 1), "queue", "queued", { after: k(2) });
  assert.deepEqual(await order("queued"), [2, 1, 3]);
  assert.deepEqual(toasts, [["Card queued"]]);
});

test("carry unqueues the card, and keeps its rank with no target", async () => {
  const a = carryCtx([
    [1, "initial"],
    [2, "queued"],
  ]);
  await carry(a.ctx, c(a.ctx, 2), "unqueue", "initial", { before: k(1) });
  assert.deepEqual(await a.order("initial"), [2, 1]);
  assert.deepEqual(a.toasts, [["Card unqueued"]]);

  const b = carryCtx([[1, "queued"]]);
  await carry(b.ctx, c(b.ctx, 1), "unqueue", "initial", null);
  assert.deepEqual(await b.order("initial"), [1]);
  assert.ok(!b.ctx.api.calls.some((c) => c.method === "moveCard"));
});

test("carry toasts a refused queue and does not move the card", async () => {
  const { ctx, toasts } = carryCtx([
    [1, "planning"],
    [2, "queued"],
  ]);
  await carry(ctx, c(ctx, 1), "queue", "queued", { after: k(2) });
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0][1], "error");
  assert.ok(!ctx.api.calls.some((c) => c.method === "moveCard"));
});

test("carry opens the close or unblock form instead of acting", async () => {
  const { ctx, hashes } = carryCtx([[1, "blocked"]]);
  await carry(ctx, c(ctx, 1), "close", "closed", null);
  await carry(ctx, c(ctx, 1), "unblock", "queued", null);
  assert.deepEqual(hashes, [
    `#/card/${k(1)}?action=close`,
    `#/card/${k(1)}?action=unblock&to=queued`,
  ]);
  assert.ok(!ctx.api.calls.some((c) => /close|unblock/.test(c.method)));
});

test("carry says a queued card was not placed when the move fails", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial"],
    [2, "queued"],
  ]);
  await carry(ctx, c(ctx, 1), "queue", "queued", { after: "CO-3F9A1B2C-99" });
  assert.deepEqual(await order("queued"), [1, 2]);
  assert.equal(toasts.length, 1);
  assert.match(toasts[0][0], /^Card queued, but not placed there\. [A-Z]/);
  assert.equal(toasts[0][1], "error");
});

test("carry queues an epic's descendants and leaves the epic's rank alone", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial", "epic"],
    [2, "queued"],
  ]);
  await ctx.api.createCard({
    repo: "3F9A1B2C",
    type: "task",
    subject: "kid",
    parent: k(1),
  });
  await carry(ctx, c(ctx, 1), "queue", "queued", { after: k(2) });
  assert.deepEqual(toasts, [["Card queued"]]);
  assert.ok(!ctx.api.calls.some((x) => x.method === "moveCard"));
  // The epic now reads queued but keeps its rank ahead of 2.
  assert.deepEqual(await order("queued"), [1, 2, 3]);
});

// A drag that the test starts and ends by hand.
function fakeDrag() {
  const waiting = new Set();
  const drag = {
    on: false,
    carrying: () => drag.on,
    afterCarry: (fn) => (drag.on ? waiting.add(fn) : fn()),
    end(ended) {
      drag.on = false;
      for (const fn of waiting) fn(ended);
      waiting.clear();
    },
  };
  return drag;
}

test("heldRedraw holds live changes during a drag, then redraws once", () => {
  const drag = fakeDrag();
  let draws = 0;
  const held = heldRedraw(() => draws++, drag);
  held.onChange();
  assert.equal(draws, 1, "no drag: at once");
  drag.on = true;
  held.onChange();
  held.onChange();
  assert.equal(draws, 1, "held while dragging");
  drag.end();
  assert.equal(draws, 2, "exactly one redraw after");
  held.stop();
  held.onChange();
  assert.equal(draws, 2, "nothing after stop");
});

test("heldRedraw keeps a cancelled drag's card out of the next animation", () => {
  const drag = fakeDrag();
  let draws = 0;
  const held = heldRedraw(() => draws++, drag);
  drag.on = true;
  held.onChange();
  assert.equal(draws, 0, "held while dragging");
  drag.end({ key: "CO-1", accepted: false });
  assert.equal(draws, 1, "the held update still redraws");
  assert.equal(held.quietKey(), "CO-1");
  assert.equal(held.quietKey(), null, "read once");

  drag.on = true;
  held.onChange();
  drag.end({ key: "CO-2", accepted: true });
  assert.equal(held.quietKey(), null, "an accepted drop still animates");
});

test("glideFrom drops a cancelled card and does not seed its landing", () => {
  const before = new Map([
    ["CO-1", { left: 10, top: 20 }],
    ["CO-2", { left: 10, top: 120 }],
  ]);
  const landing = { key: "CO-1", left: 300, top: 60, at: 1000 };
  const quiet = glideFrom(before, landing, "CO-1", 1200);
  assert.equal(quiet.has("CO-1"), false, "that card is not animated");
  assert.deepEqual(quiet.get("CO-2"), { left: 10, top: 120 });
  assert.deepEqual(before.get("CO-1"), { left: 10, top: 20 }, "measure kept");

  const seeded = glideFrom(before, landing, null, 1200);
  assert.deepEqual(seeded.get("CO-1"), { left: 300, top: 60 });
  assert.deepEqual(seeded.get("CO-2"), { left: 10, top: 120 });

  const other = glideFrom(before, landing, "CO-2", 1200);
  assert.deepEqual(other.get("CO-1"), { left: 300, top: 60 });
  assert.equal(other.has("CO-2"), false);

  assert.equal(glideFrom(null, landing, "CO-1", 1200), null);
  assert.equal(glideFrom(before, null, null, 1200), before);
});

test("heldRedraw redraws once, after a dropped queue is placed", async () => {
  const { ctx } = carryCtx([
    [1, "initial"],
    [2, "queued"],
  ]);
  const seen = [];
  const held = heldRedraw(
    () => seen.push(ctx.api.calls.map((x) => x.method)),
    fakeDrag(),
  );
  ctx.api.subscribe(held.onChange);
  await held.hold(carry(ctx, c(ctx, 1), "queue", "queued", { after: k(2) }));
  assert.equal(seen.length, 1);
  assert.deepEqual(seen[0].slice(-2), ["queueCard", "moveCard"]);
});

class FaceNode {
  constructor(tag, ns) {
    Object.assign(this, {
      tag,
      ns,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

function faceDocument() {
  globalThis.document = {
    createElement: (tag) => new FaceNode(tag),
    createElementNS: (ns, tag) => new FaceNode(tag, ns),
    createTextNode: (text) => ({ text }),
  };
}

const findAll = (node, keep, out = []) => {
  if (node && typeof node === "object") {
    if (keep(node)) out.push(node);
    for (const c of node.children ?? []) findAll(c, keep, out);
  }
  return out;
};
const cls = (node) => node.className || node.attrs?.class || "";
const badgeOf = (face) =>
  findAll(face, (n) => cls(n) === "pick-badge")[0] ?? null;

test("cardFace's pick badge shows the picked icon, the agent's logo and names the agent", () => {
  faceDocument();
  const at = new Date().toISOString();
  for (const [agent, kind] of [
    ["grok", "grok"],
    ["claude-code", "claude"],
    ["codex-cli", "codex"],
    ["gemini", "generic"],
  ]) {
    const face = cardFace({
      key: "CO-3F9A1B2C-7",
      type: "task",
      status: "processing",
      subject: "s",
      pick: { agent, at },
    });
    const badge = badgeOf(face);
    assert.equal(badge.attrs["aria-label"], `Picked by ${agent}`);
    assert.equal(badge.attrs.role, "img");
    const [pickedIcon, logo] = badge.children;
    assert.equal(pickedIcon.attrs.class, "icon icon-picked");
    assert.equal(logo.attrs.class, `agent-logo agent-${kind}`);
    const [tip] = findAll(badge, (n) => cls(n) === "pick-tip");
    assert.equal(badge.attrs["aria-describedby"], tip.attrs.id);
    const time = tip.children[0];
    assert.match(
      time.children[0].text,
      new RegExp(`^Picked at .+ by ${agent}$`),
    );
  }
});

test("cardFace shows no pick badge once the lease has expired", () => {
  faceDocument();
  const face = cardFace({
    key: "CO-3F9A1B2C-7",
    type: "task",
    status: "processing",
    subject: "s",
    pick: {
      agent: "grok",
      at: "2026-11-28T11:00:00Z",
      leaseUntil: "2026-11-28T11:30:00Z",
    },
  });
  assert.equal(badgeOf(face), null);
  assert.equal(findAll(face, (n) => /agent-logo/.test(cls(n))).length, 0);
});

// A window whose Notification records each permission request.
function notifyWindow(permission, answer = "granted") {
  const asked = [];
  const data = new Map();
  class Notification {
    static permission = permission;
    static async requestPermission() {
      asked.push(true);
      Notification.permission = answer;
      return answer;
    }
  }
  return {
    Notification,
    asked,
    localStorage: {
      getItem: (k) => data.get(k) ?? null,
      setItem: (k, v) => data.set(k, v),
      removeItem: (k) => data.delete(k),
    },
  };
}

test("notifyToggle is absent without Notification and asks only on click", async () => {
  faceDocument();
  assert.equal(notifyToggle({}), null);

  const win = notifyWindow("default");
  const button = notifyToggle(win);
  assert.equal(win.asked.length, 0, "building the board asks nothing");
  assert.equal(button.attrs["aria-pressed"], "false");
  await button.listeners.click();
  assert.equal(win.asked.length, 1);
  assert.equal(button.attrs["aria-pressed"], "true");
  await button.listeners.click();
  assert.equal(button.attrs["aria-pressed"], "false");
  assert.equal(win.asked.length, 1);
});

test("notifyToggle is disabled when the browser denied notifications", async () => {
  faceDocument();
  const win = notifyWindow("denied");
  const button = notifyToggle(win);
  assert.equal(button.attrs["aria-disabled"], "true");
  assert.equal(button.disabled, undefined);
  assert.match(button.attrs["aria-label"], /blocked/);
  const tip = button.children.find((c) => c.attrs.role === "tooltip");
  assert.equal(tip.attrs["aria-hidden"], "true");
  assert.match(tip.textContent, /blocked/);
  await button.listeners.click();
  assert.equal(win.asked.length, 0, "a blocked bell does not ask again");
});

const actionLabels = (node) =>
  findAll(
    node,
    (n) => n.attrs?.["aria-label"] && n.attrs.role !== "toolbar",
  ).map((n) => n.attrs["aria-label"]);

function boardBar({ phone, attention = null, notify = true }) {
  faceDocument();
  const repos = [{ hash: "3F9A1B2C", name: "cmj/cardout" }];
  const checker = mergeCheckBadge({ hash: "3F9A1B2C", readStatus: "ok" });
  const bar = boardToolbar({
    repos,
    filter: { repo: "3F9A1B2C", type: ["bug"] },
    side: [{ status: "blocked" }],
    go() {},
    checker: checker.el,
    attention,
    notify: notify ? notifyToggle(notifyWindow("default")) : null,
    onCreate() {},
    phone,
  });
  checker.stop();
  return bar;
}

test("board toolbar keeps filters on the left and icon actions on the right", () => {
  const bar = boardBar({
    phone: false,
    attention: attentionAction(
      { readStatus: "unreadable", lastReadError: "auth: 401" },
      "#/repo/settings?repo=3F9A1B2C",
    ),
  });
  const [lead, actions] = bar.children;
  assert.equal(lead.className, "toolbar-lead");
  assert.equal(actions.className, "toolbar-actions");
  assert.equal(actions.attrs.role, "toolbar");
  assert.equal(actions.attrs["aria-label"], "Actions");
  assert.equal(findAll(lead, (n) => n.className === "repo-picker").length, 1);
  assert.equal(findAll(lead, (n) => n.className === "chips").length, 1);
  assert.equal(findAll(lead, (n) => n.className === "side-links").length, 1);
  assert.equal(
    findAll(lead, (n) => n.attrs?.["aria-label"] === "New card").length,
    0,
  );
  assert.equal(findAll(actions, (n) => n.tag === "details").length, 0);

  const named = findAll(
    actions,
    (n) => n.attrs?.["aria-label"] && n.attrs.role !== "toolbar",
  );
  assert.deepEqual(actionLabels(actions), [
    "Merge checker",
    "Notify me of changes while this tab is hidden",
    "Repo setup",
    "Repository unreadable. auth: 401",
    "New card",
  ]);
  for (const el of named) {
    assert.match(el.className, /icon-button/);
    const tip = el.children.find((c) => c.attrs?.role === "tooltip");
    assert.equal(tip.attrs.role, "tooltip");
    if (el.attrs["aria-label"] === "Merge checker") {
      assert.equal(el.tag, "span");
      assert.equal(el.attrs.role, "img");
      assert.equal(el.attrs.tabindex, "0");
      assert.equal(el.attrs["aria-describedby"], tip.attrs.id);
    } else {
      assert.ok(el.tag === "button" || el.tag === "a");
      assert.equal(tip.attrs["aria-hidden"], "true");
      assert.equal(tip.textContent, el.attrs["aria-label"]);
    }
  }
  const neu = named.at(-1);
  assert.equal(neu.attrs.type, "button");
  assert.equal(neu.children[0].attrs.class, "icon icon-add");
  assert.doesNotMatch(neu.className, /button-primary/);
  const setup = named.find((n) => n.attrs["aria-label"] === "Repo setup");
  assert.equal(setup.tag, "a");
  assert.equal(setup.attrs.href, "#/repo/settings?repo=3F9A1B2C");
  assert.equal(setup.children[0].attrs.class, "icon icon-gear");
});

test("phone toolbar folds earlier actions into More actions and keeps the last two", () => {
  const bar = boardBar({ phone: true, notify: true });
  const actions = bar.children[1];
  const more = actions.children.find((n) => n.tag === "details");
  assert.equal(more.className, "toolbar-more");
  assert.equal(more.children[0].tag, "summary");
  assert.equal(more.children[0].attrs["aria-label"], "More actions");
  assert.equal(more.children[0].children[0].attrs.class, "icon icon-more");
  assert.deepEqual(actionLabels(more.children[1]), [
    "Merge checker",
    "Notify me of changes while this tab is hidden",
  ]);
  assert.deepEqual(
    actions.children
      .filter((n) => n !== more)
      .map((n) => n.attrs["aria-label"]),
    ["Repo setup", "New card"],
  );
  const bell = findAll(more, (n) => /notify-toggle/.test(n.className))[0];
  assert.match(bell.attrs["aria-label"], /hidden/);
});

test("three phone actions stay on the row, with no More menu", () => {
  const bar = boardBar({ phone: true, notify: false });
  const actions = bar.children[1];
  assert.equal(findAll(actions, (n) => n.tag === "details").length, 0);
  assert.deepEqual(actionLabels(actions), [
    "Merge checker",
    "Repo setup",
    "New card",
  ]);
});

test("iconAction is a keyboard control whose tip repeats its accessible name", () => {
  faceDocument();
  const link = iconAction("a", {
    name: "columns",
    label: "Board",
    href: "#/board?repo=3F9A1B2C",
  });
  assert.equal(link.tag, "a");
  assert.equal(link.attrs.href, "#/board?repo=3F9A1B2C");
  assert.equal(link.attrs["aria-label"], "Board");
  assert.match(link.className, /icon-button/);
  assert.equal(link.children[0].attrs.class, "icon icon-columns");
  assert.equal(link.children[1].textContent, "Board");

  let hit = 0;
  const button = iconAction("button", {
    name: "add",
    label: "New card",
    onClick: () => hit++,
  });
  assert.equal(button.attrs.type, "button");
  button.listeners.click();
  assert.equal(hit, 1);

  const wide = toolbar(
    [iconAction("a", { name: "columns", label: "Board", href: "#/b" })],
    [iconAction("button", { name: "add", label: "New card" })],
  );
  assert.equal(wide.children[0].className, "toolbar-lead");
  assert.equal(wide.children[1].className, "toolbar-actions");
  assert.deepEqual(actionLabels(wide.children[0]), ["Board"]);
  assert.deepEqual(actionLabels(wide.children[1]), ["New card"]);
});

// A DOM node with what the close-merged button and dialog touch.
class DialogNode {
  constructor(tag, ns) {
    Object.assign(this, {
      tag,
      ns,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
      open: false,
      disabled: false,
      focused: false,
      ownText: "",
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  addEventListener(type, fn) {
    (this.listeners[type] ??= []).push(fn);
  }
  fire(type, e = {}) {
    for (const fn of this.listeners[type] ?? []) fn(e);
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  focus() {
    this.focused = true;
  }
  showModal() {
    this.open = true;
  }
  close() {
    if (!this.open) return;
    this.open = false;
    this.fire("close");
  }
  set textContent(text) {
    this.ownText = text;
    this.children = [];
  }
  get textContent() {
    return (
      this.ownText +
      this.children.map((c) => c.textContent ?? c.text ?? "").join("")
    );
  }
}

function dialogDocument() {
  globalThis.document = {
    createElement: (tag) => new DialogNode(tag),
    createElementNS: (ns, tag) => new DialogNode(tag, ns),
    createTextNode: (text) => ({ text }),
  };
}

const byTag = (node, tag) => findAll(node, (n) => n.tag === tag);
const buttonNamed = (node, text) =>
  byTag(node, "button").find((b) => b.textContent === text);

function mergedFake() {
  const R = "3F9A1B2C";
  const k = (id) => `CO-${R}-${id}`;
  const api = createFakeApi({
    repos: [{ hash: R, name: "cmj/cardout" }],
    cards: [
      {
        key: k(1),
        repo: R,
        id: 1,
        type: "task",
        subject: "a",
        status: "merged",
      },
      {
        key: k(2),
        repo: R,
        id: 2,
        type: "bug",
        subject: "b",
        status: "merged",
      },
      {
        key: k(3),
        repo: R,
        id: 3,
        type: "task",
        subject: "c",
        status: "queued",
      },
    ],
  });
  return { R, k, api };
}

test("closeMergedButton shows only when the column has a card, named and with a tooltip", () => {
  dialogDocument();
  assert.equal(
    closeMergedButton(0, () => {}),
    null,
  );
  let opened = 0;
  const button = closeMergedButton(2, () => opened++);
  assert.equal(button.tag, "button");
  assert.equal(button.attrs.type, "button");
  assert.equal(button.attrs["aria-label"], CLOSE_MERGED_LABEL);
  assert.equal(button.attrs.title, CLOSE_MERGED_LABEL);
  assert.equal(CLOSE_MERGED_LABEL, "Close all merged cards");
  assert.match(button.className, /icon-button/);
  assert.equal(button.children[0].attrs.class, "icon icon-archive");
  button.fire("click");
  assert.equal(opened, 1);
});

test("closeMergedCopy states how many cards will be closed", () => {
  assert.deepEqual(closeMergedCopy(1), {
    title: "Close the merged card?",
    text: "This closes the merged card in this repository. Each keeps its merge record in its activity log.",
    confirm: "Close 1 card",
    done: "Card closed",
  });
  const many = closeMergedCopy(3);
  assert.equal(many.title, "Close all 3 merged cards?");
  assert.equal(many.confirm, "Close 3 cards");
  assert.equal(many.done, "3 cards closed");
});

test("confirmCloseMerged: Cancel and Escape change nothing", async () => {
  dialogDocument();
  const { R, k, api } = mergedFake();
  const dialog = new DialogNode("dialog");
  const toasts = [];
  const ctx = { api, toast: (...a) => toasts.push(a) };

  const form = confirmCloseMerged(dialog, ctx, { repo: R, count: 2 });
  assert.equal(dialog.open, true);
  assert.equal(dialog.attrs["aria-labelledby"], "close-merged-title");
  assert.match(form.textContent, /Close all 2 merged cards\?/);
  assert.match(
    form.textContent,
    /This closes the 2 merged cards in this repository/,
  );
  assert.equal(buttonNamed(form, "Close 2 cards").focused, true);
  buttonNamed(form, "Cancel").fire("click");
  assert.equal(dialog.open, false);
  assert.equal(dialog.attrs["aria-labelledby"], undefined);

  // Escape: the browser closes the modal dialog without a submit.
  confirmCloseMerged(dialog, ctx, { repo: R, count: 2 });
  dialog.close();
  assert.equal(dialog.open, false);
  assert.deepEqual(
    api.calls.map((c) => c.method),
    [],
  );
  assert.equal((await api.getCard(k(1))).status, "merged");
  assert.deepEqual(toasts, []);
});

test("confirmCloseMerged: Confirm closes every merged card and notifies the board", async () => {
  dialogDocument();
  const { R, k, api } = mergedFake();
  const dialog = new DialogNode("dialog");
  const toasts = [];
  let changes = 0;
  api.subscribe(() => changes++);
  const form = confirmCloseMerged(
    dialog,
    { api, toast: (...a) => toasts.push(a) },
    { repo: R, count: 2 },
  );
  await form.listeners.submit[0]({ preventDefault() {} });
  assert.deepEqual(
    api.calls.map((c) => [c.method, c.args[0]]),
    [["closeMerged", R]],
  );
  assert.equal(dialog.open, false);
  assert.deepEqual(toasts, [["2 cards closed"]]);
  assert.equal(changes, 1, "the board redraws on the change");
  const merged = await api.listCards({ repo: R, status: "merged" });
  assert.deepEqual(merged, []);
  const closed = await api.getCard(k(2));
  assert.equal(closed.status, "closed");
  assert.equal(closed.activity.at(-1).from, "merged");
  assert.equal((await api.getCard(k(3))).status, "queued");
});

test("confirmCloseMerged keeps the dialog open with the reason when the close fails", async () => {
  dialogDocument();
  const dialog = new DialogNode("dialog");
  const api = {
    closeMerged: async () => {
      throw new Error("only a human can close merged cards");
    },
  };
  const form = confirmCloseMerged(
    dialog,
    { api, toast: () => assert.fail("no toast") },
    { repo: "3F9A1B2C", count: 1 },
  );
  await form.listeners.submit[0]({ preventDefault() {} });
  assert.equal(dialog.open, true);
  assert.match(form.textContent, /Only a human can close merged cards/);
  assert.equal(buttonNamed(form, "Close 1 card").disabled, false);
});

test("cardFace shows the card's agent and model only when they are set", () => {
  faceDocument();
  const base = {
    key: "CO-3F9A1B2C-7",
    type: "task",
    status: "queued",
    subject: "s",
  };
  const marks = (face) => findAll(face, (n) => cls(n) === "assign-mark");
  assert.equal(marks(cardFace(base)).length, 0);
  assert.equal(
    marks(cardFace({ ...base, agent: null, model: null })).length,
    0,
  );
  assert.equal(assignMark(base), null);

  const [both] = marks(cardFace({ ...base, agent: "codex", model: "gpt-5" }));
  assert.equal(both.attrs.title, "For codex agents, model gpt-5");
  assert.deepEqual(
    both.children.map((n) => [cls(n), n.children[0].text]),
    [
      ["assign-agent", "codex"],
      ["assign-model", "gpt-5"],
    ],
  );
  const [model] = marks(cardFace({ ...base, model: "haiku" }));
  assert.equal(model.attrs.title, "model haiku");
  assert.deepEqual(
    findAll(model, (n) => cls(n) === "assign-agent"),
    [],
  );
});
