import { mock, test } from "node:test";
import assert from "node:assert/strict";

import { TYPES } from "../model.js";
import { createFakeApi } from "../../../testdata/fake-api.js";
import {
  activePick,
  boardHash,
  cardMenu,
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
  assert.deepEqual(labels(cardMenu(card("merged"))), ["Open", "Comment"]);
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
