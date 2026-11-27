import { test } from "node:test";
import assert from "node:assert/strict";

import { TYPES } from "../store.js";
import {
  boardHash,
  cardMenu,
  columnCounts,
  emptyCopy,
  foldHint,
  foldable,
  menuLabel,
  parseBoardQuery,
  pickLabel,
  pickRepo,
  pickTip,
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
  assert.deepEqual(emptyCopy("initial", false), {
    icon: "tray",
    text: "Agents take the top card",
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
  ];
  assert.deepEqual(columnCounts(cards), [
    { status: "initial", count: 2 },
    { status: "planning", count: 0 },
    { status: "processing", count: 0 },
    { status: "verifying", count: 0 },
    { status: "merged", count: 1 },
  ]);
});

test("foldable folds only Merged, and only on the wide board", () => {
  assert.equal(foldable("merged", false), true);
  assert.equal(foldable("merged", true), false);
  for (const s of ["initial", "planning", "processing", "verifying"])
    assert.equal(foldable(s, false), false, s);
});

test("foldHint says how many cards the folded list hides", () => {
  assert.equal(foldHint(0), "No cards");
  assert.equal(foldHint(1), "1 card hidden");
  assert.equal(foldHint(4), "4 cards hidden");
});
