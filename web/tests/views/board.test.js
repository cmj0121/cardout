// Tests for views/board.js: the board's pure helpers (hashes, counts, filters,
// drop rules) and its rendering, search, menus, drag and live redraws on the
// fake DOM and API.
import { mock, test } from "node:test";
import assert from "node:assert/strict";

import { iconAction } from "../../static/js/lib/dom.js";
import { TYPES } from "../../static/js/lib/model.js";
import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { readCss } from "../support/sources.js";
import {
  actionHash,
  activePick,
  afterCreate,
  assignMark,
  routineMark,
  hierarchyMark,
  waitBadge,
  waitMark,
  tileTip,
  boardHash,
  carry,
  cardFace,
  cardMenu,
  chips,
  closeMergedButton,
  closeMergedCopy,
  confirmCloseMerged,
  closeMergedLabel,
  dropAction,
  announce,
  crossRefused,
  crossTarget,
  keyCross,
  placeText,
  glideFrom,
  heldRedraw,
  attentionAction,
  boardBar,
  syncBoardBar,
  boardNotice,
  noticeKind,
  applySearch,
  familyOf,
  filterChoices,
  filterMenu,
  filterStep,
  isFiltered,
  matchesFilter,
  placeTarget,
  undoMove,
  undoQueue,
  columnPicker,
  withParam,
  searchBox,
  withSearch,
  searchHits,
  notifyToggle,
  subbar,
  columnCounts,
  emptyCopy,
  expiryTimer,
  foldHint,
  foldable,
  loadOrShow,
  menuLabel,
  nestedUnder,
  nextExpiry,
  frontColumn,
  parseBoardQuery,
  patchCards,
  pickLabel,
  pickRepo,
  pickTip,
  queuedText,
  settingsHash,
  sideCounts,
  sideHash,
  depsHash,
  sideLinks,
  SIDE_TIP_MAX,
  blockedOf,
  LABELS,
  parentMark,
  pile,
  render,
  stageName,
  stageTip,
  toggleFilter,
  typeMark,
  blockedBadge,
} from "../../static/js/views/board.js";
import { BOARD_STATUSES, SIDE_STATUSES } from "../../static/js/lib/model.js";
import { setLocale, t } from "../../static/js/lib/i18n.js";
import en from "../../static/js/locales/en.js";
import zhTW from "../../static/js/locales/zh-TW.js";
import { ownText, settle, tipOf } from "../support/helpers.js";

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

test("frontColumn takes a board column from column=, else null", () => {
  const q = (s) => new URLSearchParams(s);
  assert.equal(frontColumn(q("repo=AB&column=processing")), "processing");
  assert.equal(frontColumn(q("column=blocked")), null);
  assert.equal(frontColumn(q("column=nope")), null);
  assert.equal(frontColumn(q("")), null);
});

test("parseBoardQuery keeps known types in canonical order and ignores status", () => {
  assert.deepEqual(
    parseBoardQuery(
      q("repo=A7C04E91&status=merged,initial&type=bug,bogus,epic"),
      repos,
    ),
    {
      repo: "A7C04E91",
      type: ["epic", "bug"],
      agent: "",
      picked: "",
      parent: "",
    },
  );
});

test("parseBoardQuery treats missing, unknown-only or full type lists as all", () => {
  for (const s of ["", "type=bogus", `type=${TYPES.join(",")}`])
    assert.deepEqual(parseBoardQuery(q(s), repos).type, [], s);
});

test("boardHash round-trips through parseBoardQuery", () => {
  const f = {
    repo: "A7C04E91",
    type: ["story", "bug"],
    agent: "",
    picked: "",
    parent: "",
  };
  const hash = boardHash(f);
  assert.equal(hash, "#/board?repo=A7C04E91&type=story,bug");
  assert.deepEqual(parseBoardQuery(q(hash.split("?")[1]), repos), f);
  const narrow = {
    ...f,
    agent: "codex",
    picked: "yes",
    parent: "CO-A7C04E91-3",
  };
  const wide = boardHash(narrow);
  assert.equal(
    wide,
    "#/board?repo=A7C04E91&type=story,bug&agent=codex&picked=yes&parent=CO-A7C04E91-3",
  );
  assert.deepEqual(parseBoardQuery(q(wide.split("?")[1]), repos), narrow);
  assert.equal(parseBoardQuery(q("picked=maybe"), repos).picked, "", "unknown");
  assert.equal(boardHash({ repo: "3F9A1B2C" }), "#/board?repo=3F9A1B2C");
});

test("matchesFilter keeps one agent's cards, picked or not, and one parent's family", () => {
  const now = new Date("2026-12-01T10:00:00Z");
  const pick = (agent) => ({
    agent,
    at: "2026-12-01T09:00:00Z",
    leaseUntil: "2026-12-01T11:00:00Z",
  });
  const epic = { key: "E", type: "epic" };
  const story = { key: "S", type: "story", parent: "E" };
  const task = { key: "T", type: "task", parent: "S", agent: "codex" };
  const loose = { key: "L", type: "task", pick: pick("claude-1") };
  const below = nestedUnder([epic, story, task, loose]);
  const any = { type: [], agent: "", picked: "", parent: "" };
  const keep = (f) =>
    [epic, story, task, loose]
      .filter((c) => matchesFilter(c, f, familyOf(f, below), now))
      .map((c) => c.key);
  assert.deepEqual(keep(any), ["E", "S", "T", "L"]);
  assert.deepEqual(keep({ ...any, agent: "codex" }), ["T"], "assigned");
  assert.deepEqual(keep({ ...any, agent: "claude-1" }), ["L"], "picking");
  assert.deepEqual(keep({ ...any, picked: "yes" }), ["L"]);
  assert.deepEqual(keep({ ...any, picked: "no" }), ["E", "S", "T"]);
  assert.deepEqual(
    keep({ ...any, parent: "E" }),
    ["E", "S", "T"],
    "at any depth",
  );
  assert.deepEqual(keep({ ...any, parent: "S" }), ["S", "T"]);
  assert.deepEqual(keep({ ...any, parent: "E", agent: "codex" }), ["T"]);
  const lapsed = new Date("2026-12-01T12:00:00Z");
  assert.equal(
    matchesFilter(loose, { ...any, picked: "yes" }, null, lapsed),
    false,
  );
  assert.equal(familyOf(any, below), null);
  assert.deepEqual([...familyOf({ ...any, parent: "S" }, below)], ["S", "T"]);
});

test("isFiltered is on for a type, agent, pick state or parent", () => {
  const any = { type: [], agent: "", picked: "", parent: "" };
  assert.equal(isFiltered(any), false);
  assert.equal(isFiltered({ ...any, type: ["bug"] }), true);
  assert.equal(isFiltered({ ...any, agent: "codex" }), true);
  assert.equal(isFiltered({ ...any, picked: "no" }), true);
  assert.equal(isFiltered({ ...any, parent: "E" }), true);
});

test("filterChoices lists each agent once and the open epics and stories in board order", () => {
  const now = new Date("2026-12-01T10:00:00Z");
  const cards = [
    { key: "E", type: "epic", status: "processing", agent: "grok" },
    { key: "S", type: "story", status: "closed" },
    { key: "S2", type: "story", status: "queued" },
    {
      key: "T",
      type: "task",
      status: "processing",
      agent: "codex",
      pick: { agent: "codex", at: "x", leaseUntil: "2026-12-01T11:00:00Z" },
    },
    {
      key: "B",
      type: "bug",
      status: "processing",
      pick: { agent: "claude-1", at: "x", leaseUntil: "2026-12-01T11:00:00Z" },
    },
  ];
  const c = filterChoices(cards, now);
  assert.deepEqual(c.agents, ["claude-1", "codex", "grok"]);
  assert.deepEqual(
    c.parents.map((p) => p.key),
    ["E", "S2"],
  );
});

test("filterMenu is a funnel of three pickers, solid with a count while a filter is on", () => {
  const { uninstall } = installDom();
  try {
    const f = { repo: "3F9A1B2C", type: [], agent: "", picked: "", parent: "" };
    const choices = {
      agents: ["codex"],
      parents: [{ key: FULL86, shortKey: "CO-86", subject: "Short keys" }],
    };
    const picked = [];
    const off = filterMenu(f, choices, (next) => picked.push(next));
    const button = off.querySelector(".menu-button");
    assert.equal(button.getAttribute("aria-label"), "Filter cards");
    assert.equal(button.className, "menu-button icon-button filter-button");
    assert.equal(button.querySelector(".filter-count"), null);
    const selects = [...off.querySelectorAll(".filter-select")];
    assert.deepEqual(
      selects.map((el) => el.getAttribute("name")),
      ["agent", "picked", "parent"],
    );
    assert.deepEqual(
      [...selects[2].querySelectorAll("option")].map((o) => o.textContent),
      ["Any", "CO-86 · Short keys"],
    );
    assert.equal(off.querySelector(".filter-clear"), null);
    selects[0].value = "codex";
    selects[0].dispatchEvent({ type: "change" });
    assert.deepEqual(picked, [{ ...f, agent: "codex" }]);

    const on = filterMenu(
      { ...f, agent: "codex", parent: FULL86 },
      choices,
      (next) => picked.push(next),
    );
    const solid = on.querySelector(".menu-button");
    assert.equal(
      solid.getAttribute("aria-label"),
      "Filter cards: 2 filters on",
    );
    assert.match(solid.className, /filter-on/);
    assert.equal(solid.querySelector(".filter-count").textContent, "2");
    assert.match(solid.children[0].attrs.class, /icon-solid/);
    const lost = filterMenu({ ...f, agent: "gone" }, choices, () => {});
    const agent = lost.querySelector(".filter-select");
    assert.equal(agent.value, "gone", "a URL value the board no longer offers");
    assert.deepEqual(
      [...agent.querySelectorAll("option")].map((o) => o.textContent),
      ["Any", "codex", "gone"],
    );
    on.querySelector(".filter-clear").click();
    assert.deepEqual(picked.at(-1), { ...f });
  } finally {
    uninstall();
  }
});

test("withParam sets or drops one parameter of the hash", () => {
  assert.equal(
    withParam("#/board?repo=A", "column", "merged"),
    "#/board?repo=A&column=merged",
  );
  assert.equal(
    withParam("#/board?repo=A&column=queued", "column", "merged"),
    "#/board?repo=A&column=merged",
  );
  assert.equal(withParam("#/board?column=queued", "column", ""), "#/board");
  assert.equal(
    withParam("#/board", "column", "initial"),
    "#/board?column=initial",
  );
});

test("columnPicker shows each column as its icon and count, named in its tip", () => {
  const { uninstall } = installDom();
  try {
    const picked = [];
    const cards = [
      { key: "A", status: "queued" },
      { key: "B", status: "queued" },
      { key: "C", status: "merged" },
    ];
    const el = columnPicker(cards, (s) => picked.push(s), "queued");
    const options = [...el.querySelectorAll(".column-option")];
    assert.deepEqual(
      options.map((o) => o.dataset.status),
      ["initial", "queued", "planning", "processing", "verifying", "merged"],
    );
    const queued = options[1];
    assert.equal(queued.querySelector(".column-name"), null, "no text label");
    assert.equal(queued.children[1].attrs.class, "icon icon-tray");
    assert.equal(queued.querySelector(".count").textContent, "2");
    assert.equal(tipOf(queued), "Queued");
    const radio = queued.querySelector("input");
    assert.equal(radio.getAttribute("aria-label"), "Queued");
    assert.equal(radio.getAttribute("checked"), "");
    assert.equal(
      options[0].querySelector("input").getAttribute("checked"),
      null,
    );
    options[5].querySelector("input").dispatchEvent({ type: "change" });
    assert.deepEqual(picked, ["merged"]);
  } finally {
    uninstall();
  }
});

test("afterCreate drops the agent, pick and parent filters a new card may miss", () => {
  const went = [];
  const f = {
    repo: "A7C04E91",
    type: ["task"],
    agent: "codex",
    picked: "",
    parent: "",
  };
  afterCreate(f, (hash) => went.push(hash))({ repo: "A7C04E91", type: "task" });
  assert.deepEqual(went, ["#/board?repo=A7C04E91&type=task"]);
});

test("afterCreate opens the board of a new card the filter would hide", () => {
  const went = [];
  const go = (hash) => went.push(hash);
  const f = { repo: "A7C04E91", type: ["story"] };
  afterCreate(f, go)({ repo: "A7C04E91", type: "story" });
  assert.deepEqual(went, [], "a card the board shows stays put");
  afterCreate(f, go)({ repo: "3F9A1B2C", type: "story" });
  afterCreate(f, go)({ repo: "A7C04E91", type: "bug" });
  afterCreate(
    { repo: "A7C04E91", type: [] },
    go,
    "acme",
  )({
    repo: "3F9A1B2C",
    type: "bug",
  });
  assert.deepEqual(went, [
    boardHash({ repo: "3F9A1B2C", type: ["story"] }),
    boardHash({ repo: "A7C04E91" }),
    boardHash({ repo: "3F9A1B2C" }, "acme"),
  ]);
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
        cardMenu(tile(type, "queued", { derived: true }), {
          below: [
            tile("story", "initial", { derived: true }),
            tile("task", "processing"),
          ],
        }),
      ),
      ["Open", "Comment", "Close"],
    );
  }
});

test("cardMenu offers an empty goal Queue or Unqueue by its own status", () => {
  for (const type of ["epic", "story"]) {
    assert.deepEqual(labels(cardMenu(tile(type, "initial"))), [
      "Open",
      "Comment",
      "Queue",
      "Close",
    ]);
    assert.deepEqual(labels(cardMenu(tile(type, "queued"))), [
      "Open",
      "Comment",
      "Unqueue",
      "Close",
    ]);
    assert.deepEqual(labels(cardMenu(tile(type, "planning"))), [
      "Open",
      "Comment",
      "Close",
    ]);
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
  assert.equal(
    settingsHash("A7C04E91", "rules"),
    "#/repo/settings/rules?repo=A7C04E91",
  );
  assert.equal(settingsHash(null, "data"), "#/repo/settings/data");
});

test("the hash builders keep the workspace shown", () => {
  assert.equal(
    settingsHash("A7C04E91", "audit", "acme"),
    "#/w/acme/repo/settings/audit?repo=A7C04E91",
  );
  assert.equal(
    boardHash({ repo: "A7C04E91", type: ["bug"] }, "acme"),
    "#/w/acme/board?repo=A7C04E91&type=bug",
  );
  assert.equal(
    sideHash("blocked", { repo: "A7C04E91" }, "acme"),
    "#/w/acme/status/blocked?repo=A7C04E91",
  );
  assert.deepEqual(
    cardMenu(card("processing"), { workspace: "acme" }).map((m) => m.href),
    [
      "#/w/acme/card/CO-3F9A1B2C-7",
      "#/w/acme/card/CO-3F9A1B2C-7?action=comment",
      "#/w/acme/card/CO-3F9A1B2C-7?action=close",
    ],
  );
});

test("menuLabel names the card key", () => {
  assert.equal(menuLabel(card("initial")), "Card actions for CO-7");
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

test("depsHash keeps the repo and the filter, and is bare without a repo", () => {
  assert.equal(
    depsHash({ repo: "A7C04E91", type: ["bug"], parent: "CO-A7C04E91-1" }),
    "#/deps?repo=A7C04E91&type=bug&parent=CO-A7C04E91-1",
  );
  assert.equal(
    depsHash({ repo: "A7C04E91" }, "acme"),
    "#/w/acme/deps?repo=A7C04E91",
  );
  assert.equal(depsHash({ repo: null, type: [] }), "#/deps");
  assert.equal(depsHash({ repo: null }, "acme"), "#/w/acme/deps");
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
      icon: "unfilter",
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
    createElementNS: (_ns, tag) => new FakeNode(tag),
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
    createElementNS: (_ns, tag) => new FakeNode(tag),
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

test("crossTarget: Alt+right queues an initial card, Alt+left unqueues a queued one", () => {
  assert.deepEqual(crossTarget(tile("task", "initial"), "initial", 1), {
    to: "queued",
    action: "queue",
  });
  assert.deepEqual(crossTarget(tile("bug", "queued"), "queued", -1), {
    to: "initial",
    action: "unqueue",
  });
});

test("crossTarget: a column that refuses the drop refuses the key too", () => {
  assert.deepEqual(crossTarget(tile("task", "queued"), "queued", 1), {
    to: "planning",
    action: null,
  });
  const picked = tile("task", "queued", {
    pick: {
      agent: "a",
      at: new Date().toISOString(),
      leaseUntil: "2999-01-01T00:00:00Z",
    },
  });
  assert.equal(
    crossTarget(picked, "queued", -1).action,
    dropAction(picked, "initial"),
  );
  for (const from of ["planning", "processing", "verifying", "merged"])
    for (const dir of [-1, 1])
      assert.equal(
        crossTarget(tile("task", from), from, dir)?.action ?? null,
        null,
        `${from} ${dir}`,
      );
});

test("crossTarget: no column past either end", () => {
  assert.equal(crossTarget(tile("task", "initial"), "initial", -1), null);
  assert.equal(crossTarget(tile("task", "merged"), "merged", 1), null);
  assert.equal(crossTarget(tile("task", "closed"), "closed", 1), null);
});

test("keyCross carries an allowed move like a drop, at the card's own rank", () => {
  const carried = [];
  const toasts = [];
  const card = tile("task", "initial");
  keyCross(
    { toast: (...a) => toasts.push(a), onCarry: (...a) => carried.push(a) },
    card,
    { to: "queued", action: "queue" },
  );
  assert.deepEqual(carried, [[card, "queue", "queued", null]]);
  assert.deepEqual(toasts, []);
});

test("keyCross refuses without calling the API, and says why", async () => {
  const api = createFakeApi();
  const toasts = [];
  const card = tile("task", "queued");
  for (const cross of [{ to: "planning", action: null }, null])
    keyCross(
      {
        toast: (...a) => toasts.push(a),
        onCarry: (...a) => carry({ api, actor: {}, toast() {}, go() {} }, ...a),
      },
      card,
      cross,
    );
  assert.deepEqual(api.calls, []);
  assert.deepEqual(
    toasts.map(([, kind]) => kind),
    ["warning", "warning"],
  );
  assert.match(toasts[0][0], /Planning/i);
});

test("crossRefused names the refusing column, or says there is none", () => {
  assert.match(crossRefused({ to: "planning", action: null }), /Planning/i);
  assert.match(crossRefused(null), /No column/);
});

test("placeText says the column and the place, counted from one", () => {
  assert.equal(placeText("queued", 1, 5), "Queued, card 2 of 5");
});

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
  const epic = tile("epic", "initial", { derived: true });
  assert.equal(dropAction(epic, "queued", []), null);
  assert.equal(dropAction(epic, "queued", [kid("initial")]), "queue");
  assert.equal(dropAction(epic, "initial", [kid("initial")]), null);
  const story = tile("story", "queued", { derived: true });
  assert.equal(dropAction(story, "initial", [kid("queued")]), "unqueue");
  assert.equal(
    dropAction(story, "initial", [
      kid("queued", { pick: { agent: "a", at: "2026-11-20T00:00:00Z" } }),
    ]),
    null,
  );
});

test("dropAction: an empty goal drags to Queued and back like a task", () => {
  for (const type of ["epic", "story"]) {
    assert.equal(dropAction(tile(type, "initial"), "queued"), "queue", type);
    assert.equal(dropAction(tile(type, "queued"), "initial"), "unqueue", type);
    assert.equal(dropAction(tile(type, "initial"), "initial"), null, type);
    assert.equal(dropAction(tile(type, "planning"), "queued"), null, type);
  }
  const epic = tile("epic", "initial", { derived: true });
  assert.equal(
    dropAction(epic, "queued", [tile("story", "initial")]),
    "queue",
    "an epic queues its empty story",
  );
});

test("dropAction: a blocked empty goal unblocks onto Initial or Queued", () => {
  for (const type of ["epic", "story"])
    assert.deepEqual(
      OK((to) => [tile(type, "blocked"), to]),
      ["initial", "queued"],
      type,
    );
  assert.equal(dropAction(tile("story", "blocked"), "queued"), "unblock");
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

test("dropAction: a blocked card unblocks onto Initial or Queued, an epic or story not", () => {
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
  assert.deepEqual(
    toasts.map(([text]) => text),
    ["Card queued"],
  );
});

test("placeTarget names the neighbour that puts a card back in its column", () => {
  const cards = [
    { key: "A", status: "queued" },
    { key: "X", status: "initial" },
    { key: "B", status: "queued" },
    { key: "C", status: "queued" },
  ];
  assert.deepEqual(placeTarget(cards, "A"), { before: "B" });
  assert.deepEqual(placeTarget(cards, "B"), { before: "C" });
  assert.deepEqual(placeTarget(cards, "C"), { after: "B" }, "the last");
  assert.equal(placeTarget(cards, "X"), null, "alone in its column");
  assert.equal(placeTarget(cards, "nope"), null);
});

test("a queue's Undo unqueues the card and puts it back in its place", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial"],
    [2, "initial"],
    [3, "queued"],
  ]);
  const place = placeTarget(
    await ctx.api.listCards({ repo: "3F9A1B2C" }),
    k(1),
  );
  assert.deepEqual(place, { before: k(2) });
  await carry({ ...ctx, place }, c(ctx, 1), "queue", "queued", { after: k(3) });
  assert.deepEqual(await order("queued"), [3, 1]);
  const [[text, kind, { undo }]] = toasts;
  assert.equal(text, "Card queued");
  assert.equal(kind, "info");
  await undo();
  assert.deepEqual(await order("queued"), [3]);
  assert.deepEqual(await order("initial"), [1, 2], "back above 2");
});

test("undoQueue queues back an unqueued card; a refusal toasts why", async () => {
  const { ctx, toasts, order } = carryCtx([[1, "queued"]]);
  const moved = await ctx.api.unqueueCard(k(1));
  await undoQueue(ctx, c(ctx, 1), "unqueue", null, moved)();
  assert.deepEqual(await order("queued"), [1]);
  await undoQueue(ctx, c(ctx, 1), "unqueue", null, moved)();
  assert.equal(toasts.at(-1)[1], "error", "already queued: refused");
});

test("an epic's Undo takes back only the cards its unqueue moved", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial", "epic"],
    [2, "queued"],
  ]);
  for (const subject of ["was queued", "stayed initial"])
    await ctx.api.createCard({
      repo: "3F9A1B2C",
      type: "task",
      subject,
      parent: k(1),
    });
  await ctx.api.queueCard(k(3));
  const epic = { ...c(ctx, 1), derived: true };
  await carry(ctx, epic, "unqueue", "initial", null);
  assert.ok(!(await order("queued")).includes(3));
  await toasts[0][2].undo();
  assert.ok((await order("queued")).includes(3), "3 is queued again");
  assert.ok((await order("initial")).includes(4), "4 stays in initial");
});

test("undoMove moves a card back; a refusal toasts why", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "queued"],
    [2, "queued"],
  ]);
  await ctx.api.moveCard(k(1), { after: k(2) });
  assert.deepEqual(await order("queued"), [2, 1]);
  await undoMove(ctx, k(1), { before: k(2) })();
  assert.deepEqual(await order("queued"), [1, 2]);
  await undoMove(ctx, k(1), { before: "CO-3F9A1B2C-99" })();
  assert.equal(toasts.at(-1)[1], "error");
});

test("carry unqueues the card, and keeps its rank with no target", async () => {
  const a = carryCtx([
    [1, "initial"],
    [2, "queued"],
  ]);
  await carry(a.ctx, c(a.ctx, 2), "unqueue", "initial", { before: k(1) });
  assert.deepEqual(await a.order("initial"), [2, 1]);
  assert.deepEqual(
    a.toasts.map(([text]) => text),
    ["Card unqueued"],
  );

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
  const epic = { ...c(ctx, 1), derived: true };
  await carry(ctx, epic, "queue", "queued", { after: k(2) });
  assert.deepEqual(
    toasts.map(([text]) => text),
    ["Card queued"],
  );
  assert.ok(!ctx.api.calls.some((x) => x.method === "moveCard"));
  // The epic now reads queued but keeps its rank ahead of 2.
  assert.deepEqual(await order("queued"), [1, 2, 3]);
});

test("carry queues an empty story and places it like a task", async () => {
  const { ctx, toasts, order } = carryCtx([
    [1, "initial", "story"],
    [2, "queued"],
  ]);
  await carry(ctx, c(ctx, 1), "queue", "queued", { after: k(2) });
  assert.deepEqual(
    toasts.map(([text]) => text),
    ["Card queued"],
  );
  assert.deepEqual(await order("queued"), [2, 1]);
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

test("glideFrom keeps a cancelled card still and does not seed its landing", () => {
  const before = new Map([
    ["CO-1", { left: 10, top: 20 }],
    ["CO-2", { left: 10, top: 120 }],
  ]);
  const landing = { key: "CO-1", left: 300, top: 60, at: 1000 };
  const quiet = glideFrom(before, landing, "CO-1", 1200);
  assert.deepEqual(
    quiet.get("CO-1"),
    { left: 10, top: 20, still: true },
    "that card is not animated",
  );
  assert.deepEqual(quiet.get("CO-2"), { left: 10, top: 120 });
  assert.deepEqual(before.get("CO-1"), { left: 10, top: 20 }, "measure kept");

  const seeded = glideFrom(before, landing, null, 1200);
  assert.deepEqual(seeded.get("CO-1"), { left: 300, top: 60 });
  assert.deepEqual(seeded.get("CO-2"), { left: 10, top: 120 });

  const other = glideFrom(before, landing, "CO-2", 1200);
  assert.deepEqual(other.get("CO-1"), { left: 300, top: 60 });
  assert.equal(other.get("CO-2").still, true);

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
  getAttribute(k) {
    return this.attrs[k] ?? null;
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
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  replaceChild(next, old) {
    this.children[this.children.indexOf(old)] = next;
    return old;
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
// Whether a node carries class c among others (a tip host adds tip-host).
const has = (node, c) => cls(node).split(" ").includes(c);
const badgeOf = (face) =>
  findAll(face, (n) => cls(n) === "pick-badge")[0] ?? null;

test("cardFace's pick badge shows the agent's logo and name and names the agent", () => {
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
    const [logo, ...rest] = badge.children;
    assert.equal(logo.attrs.class, `agent-logo agent-${kind}`);
    assert.deepEqual(
      rest.map(cls),
      ["tip"],
      "the logo alone: the label and the tip name the agent",
    );
    const [tip] = findAll(badge, (n) => cls(n) === "tip");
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
  const bell = () => button.children[0].attrs.class;
  assert.equal(button.attrs["aria-pressed"], "false");
  assert.equal(bell(), "icon icon-bell");
  await button.listeners.click();
  assert.equal(win.asked.length, 1);
  assert.equal(button.attrs["aria-pressed"], "true");
  assert.equal(bell(), "icon icon-bell icon-solid", "on draws a solid bell");
  await button.listeners.click();
  assert.equal(button.attrs["aria-pressed"], "false");
  assert.equal(bell(), "icon icon-bell");
  assert.equal(win.asked.length, 1);
});

test("side links draw the current list's icon solid and the others outline", () => {
  faceDocument();
  const f = { repo: "3F9A1B2C", type: [] };
  const counts = { blocked: 1, closed: 2 };
  const icons = (current) =>
    sideLinks(counts, f, current).children.map((a) => [
      a.dataset.status,
      a.attrs["aria-current"] ?? null,
      a.children[0].attrs.class,
    ]);
  assert.deepEqual(icons(null), [
    ["blocked", null, "icon icon-blocked"],
    ["closed", null, "icon icon-closed"],
  ]);
  assert.deepEqual(icons("closed"), [
    ["blocked", null, "icon icon-blocked"],
    ["closed", "page", "icon icon-closed icon-solid"],
  ]);
  assert.deepEqual(icons("blocked")[0], [
    "blocked",
    "page",
    "icon icon-blocked icon-solid",
  ]);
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

test("board bar holds the type filter and off-board links, not the navbar's parts", () => {
  faceDocument();
  const bar = boardBar({
    filter: { repo: "3F9A1B2C", type: ["bug"] },
    side: [{ status: "blocked" }],
    go() {},
  });
  assert.equal(bar.className, "toolbar subbar");
  assert.equal(bar.children.length, 1);
  const [lead] = bar.children;
  assert.equal(lead.className, "toolbar-lead");
  assert.deepEqual(
    lead.children.map((n) => n.className),
    ["chips", "side-links"],
  );
  assert.equal(
    findAll(bar, (n) => /repo-picker|icon-button/.test(cls(n))).length,
    0,
  );
  const blocked = findAll(bar, (n) => n.dataset?.status === "blocked")[0];
  assert.equal(blocked.attrs.href, "#/status/blocked?repo=3F9A1B2C&type=bug");
  assert.match(blocked.className, /side-hot/);
});

test("board bar and piles link under the workspace shown", () => {
  faceDocument();
  const bar = boardBar({
    filter: { repo: "3F9A1B2C", type: [] },
    side: [],
    go() {},
    workspace: "acme",
  });
  assert.deepEqual(
    findAll(bar, (n) => n.dataset?.status).map((a) => a.attrs.href),
    [
      "#/w/acme/status/blocked?repo=3F9A1B2C",
      "#/w/acme/status/closed?repo=3F9A1B2C",
    ],
  );
  FaceNode.prototype.querySelector = function (sel) {
    return findAll(this, (n) => `.${cls(n)}` === sel)[0] ?? null;
  };
  try {
    const tile = { ...card("initial"), type: "task", subject: "s" };
    const panel = pile("initial", [tile], {
      below: () => [],
      single: false,
      workspace: "acme",
    });
    const hrefs = findAll(panel, (n) => n.attrs?.href).map((n) => n.attrs.href);
    assert.ok(hrefs.length > 0);
    for (const href of hrefs) assert.match(href, /^#\/w\/acme\/card\//);
  } finally {
    delete FaceNode.prototype.querySelector;
  }
});

test("attentionAction links the warning to Repo setup", () => {
  faceDocument();
  const warn = attentionAction(
    { readStatus: "unreadable", lastReadError: "auth: 401" },
    "#/repo/settings?repo=3F9A1B2C",
  );
  assert.equal(warn.tag, "a");
  assert.equal(warn.attrs["aria-label"], "Repository unreadable. auth: 401");
  assert.equal(warn.attrs.href, "#/repo/settings?repo=3F9A1B2C");
  assert.match(warn.className, /icon-button-alarm/);
  const relink = attentionAction(
    { readStatus: "ok", needsRelink: true },
    "#/repo/settings?repo=3F9A1B2C",
  );
  assert.equal(
    relink.attrs["aria-label"],
    "Imported: set a token or link the GitHub App",
  );
  assert.equal(
    attentionAction({ readStatus: "no_url" }, "#/x").attrs["aria-label"],
    "Repository has no URL",
  );
});

test("iconAction is a keyboard control whose tip repeats its accessible name", () => {
  faceDocument();
  const link = iconAction("a", {
    name: "board",
    label: "Board",
    href: "#/board?repo=3F9A1B2C",
  });
  assert.equal(link.tag, "a");
  assert.equal(link.attrs.href, "#/board?repo=3F9A1B2C");
  assert.equal(link.attrs["aria-label"], "Board");
  assert.match(link.className, /icon-button/);
  assert.equal(link.children[0].attrs.class, "icon icon-board");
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

  const bar = subbar(link, null);
  assert.equal(bar.children[0].className, "toolbar-lead");
  assert.deepEqual(bar.children[0].children, [link]);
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
  assert.equal(button.attrs["aria-label"], closeMergedLabel());
  assert.equal(button.attrs.title, undefined, "the tip names it, not a title");
  assert.equal(button.children[1].className, "tip");
  assert.equal(button.children[1].textContent, closeMergedLabel());
  assert.equal(closeMergedLabel(), "Close all merged cards");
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
  const marks = (face) => findAll(face, (n) => has(n, "assign-mark"));
  assert.equal(marks(cardFace(base)).length, 0);
  assert.equal(
    marks(cardFace({ ...base, agent: null, model: null })).length,
    0,
  );
  assert.equal(assignMark(base), null);

  const [both] = marks(cardFace({ ...base, agent: "codex", model: "gpt-5" }));
  assert.equal(tipOf(both), "For codex agents, model gpt-5");
  assert.deepEqual(
    both.children.filter((n) => !has(n, "tip")).map(cls),
    ["agent-logo agent-codex"],
    "the agent's logo alone; the model is in the tip",
  );
  const [model] = marks(cardFace({ ...base, model: "haiku" }));
  assert.equal(tipOf(model), "model haiku");
  assert.deepEqual(
    model.children.filter((n) => !has(n, "tip")).map(cls),
    ["icon icon-model"],
    "a model alone shows the chip",
  );
});

test("parentMark links a card to its parent, an icon in the parent's colour", () => {
  faceDocument();
  const epic = {
    key: "CO-3F9A1B2C-12",
    type: "epic",
    status: "processing",
    subject: "Ship the board",
  };
  const child = {
    key: "CO-3F9A1B2C-13",
    type: "story",
    status: "queued",
    subject: "s",
    parent: epic.key,
  };
  const parentOf = (key) => (key === epic.key ? epic : undefined);
  assert.equal(parentMark({ ...child, parent: null }, parentOf), null);

  const mark = parentMark(child, parentOf);
  assert.equal(mark.tag, "a");
  assert.equal(mark.attrs.href, "#/card/CO-3F9A1B2C-12");
  assert.equal(mark.attrs.draggable, "false");
  assert.equal(cls(mark), "type type-epic tile-parent tip-host");
  assert.equal(mark.attrs["aria-label"], "Parent: Epic CO-12 · Ship the board");
  assert.equal(tipOf(mark), "Parent: Epic CO-12 · Ship the board");
  assert.equal(ownText(mark), "", "an icon alone on the tile");
  assert.equal(findAll(mark, (n) => cls(n) === "icon icon-epic").length, 1);
  const [tipEl] = findAll(mark, (n) => has(n, "tip"));
  assert.ok(has(tipEl, "tip-fixed"), "it escapes the scrolling column");

  const far = parentMark(child);
  assert.equal(cls(far), "tile-parent tip-host");
  assert.equal(far.attrs["aria-label"], "Parent: CO-12");
  assert.equal(findAll(far, (n) => cls(n) === "icon icon-up").length, 1);

  const face = cardFace(child, { parentOf });
  const foot = findAll(face, (n) => cls(n) === "tile-foot")[0];
  assert.deepEqual(
    foot.children.slice(0, 3).map(cls),
    [
      "type type-story tile-type tip-host",
      "tile-key",
      "type type-epic tile-parent tip-host",
    ],
    "the parent sits right after the key",
  );
  assert.equal(
    findAll(cardFace({ ...child, parent: null }), (n) => has(n, "tile-parent"))
      .length,
    0,
  );
  setLocale("zh-TW");
  try {
    assert.equal(
      parentMark(child, parentOf).attrs["aria-label"],
      "上層：Epic CO-12 · Ship the board",
    );
  } finally {
    setLocale("en");
  }
});

test("cardFace marks a routine task with ↻ and the round it is on", () => {
  faceDocument();
  const base = {
    key: "CO-3F9A1B2C-9",
    type: "task",
    status: "queued",
    subject: "Weekly Dependabot",
  };
  const marks = (face) => findAll(face, (n) => has(n, "routine-mark"));
  assert.equal(marks(cardFace(base)).length, 0);
  assert.equal(routineMark({ ...base, routine: false, round: 3 }), null);

  const [first] = marks(cardFace({ ...base, routine: true, round: 0 }));
  assert.equal(ownText(first), "\u21bb1");
  assert.equal(
    first.attrs["aria-label"],
    "Routine task, round 1, 0 rounds done",
  );

  const [third] = marks(cardFace({ ...base, routine: true, round: 2 }));
  assert.equal(
    findAll(third, (n) => cls(n) === "routine-round")[0].textContent,
    "3",
  );
  assert.equal(tipOf(third), "Routine task, round 3, 2 rounds done");
  assert.equal(
    tipOf(routineMark({ ...base, routine: true, round: 1 })),
    "Routine task, round 2, 1 round done",
  );
});

test("the routine badge reads in zh-TW", () => {
  faceDocument();
  setLocale("zh-TW");
  try {
    const mark = routineMark({
      key: "CO-3F9A1B2C-9",
      type: "task",
      status: "initial",
      subject: "s",
      routine: true,
      round: 1,
    });
    assert.equal(tipOf(mark), "例行任務，第 2 輪、已完成 1 輪");
  } finally {
    setLocale("en");
  }
});

test("a routine task adds no board column", () => {
  assert.deepEqual(BOARD_STATUSES, [
    "initial",
    "queued",
    "planning",
    "processing",
    "verifying",
    "merged",
  ]);
});

test("cardFace marks a card misplaced in the hierarchy, with the reason as its tip", () => {
  faceDocument();
  const base = {
    key: "CO-3F9A1B2C-8",
    type: "task",
    status: "initial",
    subject: "s",
  };
  const marks = (face) => findAll(face, (n) => has(n, "hierarchy-mark"));
  assert.equal(hierarchyMark(base), null);
  assert.equal(hierarchyMark({ ...base, hierarchyViolation: null }), null);
  assert.equal(marks(cardFace(base)).length, 0);
  const reason = "a task can sit only beneath a story, not beneath an epic";
  const [mark] = marks(cardFace({ ...base, hierarchyViolation: reason }));
  assert.equal(tipOf(mark), reason);
  assert.equal(mark.children[0].text, "Misplaced in the hierarchy");
  assert.equal(
    mark.attrs["aria-label"],
    `Misplaced in the hierarchy: ${reason}`,
  );
});

test("cardFace marks what a card waits on, and a closed dependency as the reason", () => {
  faceDocument();
  const base = {
    key: "CO-3F9A1B2C-7",
    type: "task",
    status: "queued",
    subject: "s",
  };
  const marks = (face) => findAll(face, (n) => cls(n) === "wait-mark");
  const lines = (face) =>
    findAll(face, (n) => /^wait-dep/.test(cls(n))).map((n) => [
      cls(n),
      n.children[0].text,
    ]);
  assert.equal(marks(cardFace(base)).length, 0);
  assert.equal(marks(cardFace({ ...base, waitingOn: [] })).length, 0);
  assert.equal(waitMark(base), null);
  assert.deepEqual(
    lines(
      cardFace({
        ...base,
        dependsOn: ["CO-3F9A1B2C-5", "CO-3F9A1B2C-6", "CO-3F9A1B2C-8"],
        waitingOn: ["CO-3F9A1B2C-5", "CO-3F9A1B2C-6"],
        closedDeps: ["CO-3F9A1B2C-6"],
      }),
    ),
    [
      ["wait-dep", "Waiting on CO-5"],
      ["wait-dep wait-closed", "CO-6 was closed"],
    ],
  );
});

test("waitBadge is an hourglass on the tile, its count past one, alarm once a dependency closed", () => {
  faceDocument();
  const base = {
    key: "CO-3F9A1B2C-7",
    type: "task",
    status: "queued",
    subject: "s",
  };
  const badges = (face) => findAll(face, (n) => has(n, "wait-badge"));
  assert.equal(waitBadge(base), null);
  assert.equal(waitBadge({ ...base, waitingOn: [] }), null);
  assert.equal(badges(cardFace(base)).length, 0);

  const one = waitBadge({ ...base, waitingOn: ["CO-3F9A1B2C-5"] });
  assert.equal(cls(one), "wait-badge tip-host");
  assert.equal(one.attrs.role, "img");
  assert.equal(one.attrs["aria-label"], "Waiting on CO-5");
  assert.equal(findAll(one, (n) => cls(n) === "icon icon-wait").length, 1);
  assert.deepEqual(
    findAll(one, (n) => cls(n) === "wait-count"),
    [],
  );
  assert.equal(tipOf(one), "Waiting on CO-5");
  const [tipEl] = findAll(one, (n) => has(n, "tip"));
  assert.ok(has(tipEl, "tip-fixed"), "it escapes the scrolling column");

  const [stuck] = badges(
    cardFace({
      ...base,
      waitingOn: ["CO-3F9A1B2C-5", "CO-3F9A1B2C-6"],
      closedDeps: ["CO-3F9A1B2C-6"],
    }),
  );
  assert.equal(cls(stuck), "wait-badge wait-badge-closed tip-host");
  assert.equal(stuck.attrs["aria-label"], "Waiting on CO-5, CO-6 was closed");
  assert.equal(
    findAll(stuck, (n) => cls(n) === "wait-count")[0].textContent,
    "2",
  );
});

test("typeMark shows each type's own icon before its name, solid when active", () => {
  faceDocument();
  const label = { epic: "Epic", story: "Story", task: "Task", bug: "Bug" };
  for (const type of TYPES) {
    const mark = typeMark(type);
    assert.equal(cls(mark), `type type-${type}`);
    const [glyph, name] = mark.children;
    assert.equal(glyph.attrs.class, `icon icon-${type}`);
    assert.equal(name.text, label[type]);
    const solid = typeMark(type, { active: true }).children[0];
    assert.equal(solid.attrs.class, `icon icon-${type} icon-solid`);
  }
});

test("a type chip draws its icon solid while pressed and as an outline when left out", () => {
  faceDocument();
  const group = chips("Types", TYPES, ["bug"], () => {}, typeMark);
  const glyphs = group.children.map((chip) => chip.children[0].children[0]);
  assert.deepEqual(
    glyphs.map((g) => g.attrs.class),
    TYPES.map((t) =>
      t === "bug" ? `icon icon-${t} icon-solid` : `icon icon-${t}`,
    ),
  );
  const none = chips("Types", TYPES, [], () => {}, typeMark);
  for (const chip of none.children)
    assert.match(chip.children[0].children[0].attrs.class, /icon-solid$/);
});

test("an icon-only chip shows its type's icon alone, named by its label and the one tip", () => {
  faceDocument();
  const label = { epic: "Epic", story: "Story", task: "Task", bug: "Bug" };
  const group = chips("Types", TYPES, ["bug"], () => {}, typeMark, {
    iconOnly: true,
  });
  for (const [i, chip] of group.children.entries()) {
    const type = TYPES[i];
    assert.ok(has(chip, "chip") && has(chip, "chip-icon"), cls(chip));
    assert.ok(has(chip, "tip-host"));
    assert.equal(chip.attrs["aria-label"], label[type]);
    assert.equal(chip.attrs["aria-pressed"], String(type === "bug"));
    assert.equal(chip.dataset.holdTip, "", "a long press shows the label");
    const [mark, tipNode] = chip.children;
    assert.equal(cls(mark), `type type-${type}`);
    assert.deepEqual(
      mark.children.map((n) => n.attrs?.class ?? n.text),
      [`icon icon-${type}${type === "bug" ? " icon-solid" : ""}`],
      "no name beside the icon, so nothing pushes it off centre",
    );
    assert.equal(tipOf(chip), label[type]);
    assert.equal(tipNode.attrs["aria-hidden"], "true", "the name is read once");
  }
});

test("syncBoardBar presses the icon-only type chips in place, keeping each chip and its tip", () => {
  const { uninstall } = installDom();
  try {
    const bar = boardBar({
      filter: { repo: "3F9A1B2C", type: [] },
      side: [],
      go() {},
    });
    const before = [...bar.querySelectorAll(".chip")];
    const tips = before.map((chip) => chip.querySelector(".tip"));
    assert.ok(before.every((chip) => chip.classList.contains("chip-icon")));
    syncBoardBar(bar, {
      filter: { repo: "3F9A1B2C", type: ["story"] },
      side: [],
    });
    assert.deepEqual([...bar.querySelectorAll(".chip")], before);
    assert.deepEqual(
      before.map((chip) => chip.getAttribute("aria-pressed")),
      TYPES.map((t) => String(t === "story")),
    );
    assert.deepEqual(
      before.map((chip) => chip.querySelector(".tip")),
      tips,
    );
  } finally {
    uninstall();
  }
});

test("the settings chips keep their written names", () => {
  faceDocument();
  const group = chips("Types", TYPES, [], () => {}, typeMark);
  for (const chip of group.children) {
    assert.equal(cls(chip), "chip");
    assert.equal(chip.attrs["aria-label"], undefined);
    assert.equal(chip.children.length, 1);
    assert.equal(chip.children[0].children.length, 2);
  }
});

test("the stylesheet centres an icon-only chip's icon and floats its name in a tip", () => {
  const css = readCss();
  assert.match(
    css,
    /\.chip-icon \{[^}]*display: inline-grid;[^}]*place-items: center;[^}]*width: 2\.25rem;[^}]*height: 2\.25rem;[^}]*padding: 0;/,
  );
  assert.match(css, /\.chip-icon > \.tip \{[^}]*left: 50%;/);
  assert.doesNotMatch(
    css,
    /\.chip \.type \{\s*font-size: 0;/,
    "no zero-size label left to push the icon aside",
  );
  assert.match(
    css,
    /@media \(prefers-reduced-motion: reduce\) \{\s*\.chip-icon \{\s*transition: none;/,
  );
});

test("cardFace carries its type for the stacked container look and shows its type icon", () => {
  faceDocument();
  for (const type of TYPES) {
    const face = cardFace({
      key: "CO-3F9A1B2C-7",
      type,
      status: "closed",
      subject: "s",
    });
    assert.equal(face.dataset.type, type);
    assert.equal(face.dataset.key, "CO-3F9A1B2C-7");
    const [glyph] = findAll(face.children[1], (n) =>
      cls(n).startsWith("icon icon-"),
    );
    assert.equal(glyph.attrs.class, `icon icon-${type}`, "on the tile itself");
  }
});

test("announce writes into one polite live region kept across calls", () => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
  const body = new FakeNode("body");
  const doc = { ...globalThis.document, body };
  const first = announce("Queued, card 1 of 2", doc);
  first.isConnected = true;
  const again = announce("Initial, card 3 of 3", doc);
  assert.equal(first, again);
  assert.equal(body.children.length, 1);
  assert.equal(again.attrs["aria-live"], "polite");
  assert.equal(again.attrs.role, "status");
  assert.equal(again.textContent, "Initial, card 3 of 3");
});

// A full key; a named constant keeps secret scanners quiet.
const FULL86 = "CO-3F9A1B2C-86";

test("a movable tile's tip names the keys that move it; the subject has no title", () => {
  faceDocument();
  const card = { key: FULL86, type: "task", status: "queued", subject: "s" };
  const keysOf = (face) =>
    findAll(face, (n) => cls(n) === "tile-tip-keys").map((n) => n.textContent);
  const moving = cardFace(card, { movable: true });
  const subject = findAll(moving, (n) => cls(n) === "card-subject")[0];
  assert.equal(subject.attrs.title, undefined);
  assert.equal(keysOf(moving).length, 1);
  assert.match(keysOf(moving)[0], /Alt/);
  assert.deepEqual(keysOf(cardFace(card)), [], "a fixed card has no keys");
});

test("a movable tile carries a grip that shows where to drag it; a fixed one has none", () => {
  faceDocument();
  const card = { key: FULL86, type: "task", status: "queued", subject: "s" };
  const grips = (face) => findAll(face, (n) => has(n, "tile-grip"));
  const [grip] = grips(cardFace(card, { movable: true }));
  assert.equal(
    grip.attrs["aria-hidden"],
    "true",
    "the keys are named elsewhere",
  );
  assert.equal(findAll(grip, (n) => cls(n) === "icon icon-grip").length, 1);
  assert.match(tipOf(grip), /^Drag to move the card/);
  const [tipEl] = findAll(grip, (n) => has(n, "tip"));
  assert.ok(has(tipEl, "tip-fixed"));
  assert.deepEqual(grips(cardFace(card)), []);
});

test("a tile shows the short key CO-<ID> and keeps the full key for its link and data", () => {
  faceDocument();
  const face = cardFace({
    key: FULL86,
    shortKey: "CO-86",
    type: "task",
    status: "queued",
    subject: "s",
  });
  const key = findAll(face, (n) => cls(n) === "tile-key")[0];
  assert.equal(key.textContent, "CO-86");
  assert.equal(key.attrs.title, undefined, "the tile's tip holds the full key");
  assert.equal(
    findAll(face, (n) => cls(n) === "tile-tip-key")[0].textContent,
    FULL86,
  );
  assert.equal(face.dataset.key, FULL86);
  const link = findAll(face, (n) => cls(n) === "card-subject")[0];
  assert.equal(link.attrs.href, "#/card/CO-3F9A1B2C-86");
});

test("the board bar holds the search box between the type filter and the off-board links", () => {
  faceDocument();
  const searched = [];
  const search = searchBox("CO-86", (q) => searched.push(q));
  const bar = boardBar({
    filter: { repo: "3F9A1B2C", type: [] },
    side: [],
    go() {},
    search,
  });
  assert.deepEqual(
    bar.children[0].children.map((n) => cls(n)),
    ["chips", "board-search", "side-links"],
  );
  assert.equal(search.attrs.role, "search");
  const input = findAll(search, (n) => n.tag === "input")[0];
  assert.equal(input.attrs.type, "search");
  assert.equal(input.attrs["aria-label"], "Search cards");
  assert.equal(input.attrs.id, "board-search-input");
  const [magnifier] = search.children;
  assert.equal(magnifier.tag, "label");
  assert.equal(
    magnifier.attrs.for,
    "board-search-input",
    "a click opens the box",
  );
  assert.equal(tipOf(magnifier), "Search cards");
  assert.equal(
    findAll(magnifier, (n) => cls(n) === "icon icon-search").length,
    1,
  );
  assert.equal(input.value ?? input.attrs.value, "CO-86");
  input.value = "86";
  input.listeners.input();
  assert.deepEqual(searched, ["86"]);
});

const SEARCHED = [
  { key: FULL86, repo: "3F9A1B2C", id: 86, subject: "Short keys" },
  { key: "CO-3F9A1B2C-8", repo: "3F9A1B2C", id: 8, subject: "Search box" },
];

test("searchHits keeps the cards a search names by CO-<ID>, ID or subject", () => {
  assert.deepEqual([...searchHits(SEARCHED, "CO-86")], [FULL86]);
  assert.deepEqual([...searchHits(SEARCHED, "86")], [FULL86]);
  assert.deepEqual([...searchHits(SEARCHED, "search")], ["CO-3F9A1B2C-8"]);
  assert.equal(searchHits(SEARCHED, "").size, 2);
});

test("withSearch writes the search into the hash's q=, and drops it when empty", () => {
  assert.equal(
    withSearch("#/board?repo=AB", "CO-86"),
    "#/board?repo=AB&q=CO-86",
  );
  assert.equal(
    withSearch("#/board?repo=AB&q=old", "new"),
    "#/board?repo=AB&q=new",
  );
  assert.equal(withSearch("#/board?repo=AB&q=old", "  "), "#/board?repo=AB");
  assert.equal(withSearch("#/board", "x y"), "#/board?q=x+y");
  assert.equal(withSearch("#/board?q=x", ""), "#/board");
  assert.equal(
    withSearch("#/board?repo=AB&type=task,bug", "s"),
    "#/board?repo=AB&type=task,bug&q=s",
  );
});

test("a search counts each column's shown tiles and marks a column it empties", async () => {
  const b = await boardWith(
    [1, 2, 3].map((id) => ({
      id,
      key: k(id),
      repo: "3F9A1B2C",
      type: "task",
      subject: id === 3 ? "needle" : `card ${id}`,
      status: id === 3 ? "initial" : "queued",
    })),
  );
  try {
    const pile = (s) => b.root.querySelector(`.pile-${s}`);
    const count = (s) =>
      pile(s).querySelector(".pile-title .count").textContent;
    const miss = (s) => pile(s).querySelector(".search-miss");
    assert.equal(count("queued"), "2");
    assert.equal(miss("queued").hidden, true);
    const input = b.root.querySelector(".board-search-input");
    input.value = "needle";
    input.dispatchEvent({ type: "input" });
    assert.equal(count("initial"), "1");
    assert.equal(count("queued"), "0");
    assert.equal(miss("queued").hidden, false, "its every tile is hidden");
    assert.equal(miss("queued").textContent, "No cards match this filter");
    assert.equal(
      miss("planning").hidden,
      true,
      "an empty column says nothing more",
    );
    input.value = "";
    input.dispatchEvent({ type: "input" });
    assert.equal(count("queued"), "2");
    assert.equal(miss("queued").hidden, true);
  } finally {
    b.done();
  }
});

test("the search is kept in the URL as typed, with no new history entry", async () => {
  const replaced = [];
  globalThis.history = {
    state: null,
    replaceState: (state, _title, url) => replaced.push(url),
  };
  globalThis.location = { hash: "#/board?repo=3F9A1B2C" };
  const b = await boardWith([
    {
      id: 1,
      key: k(1),
      repo: "3F9A1B2C",
      type: "task",
      subject: "card 1",
      status: "queued",
    },
  ]);
  try {
    const input = b.root.querySelector(".board-search-input");
    input.value = "card";
    input.dispatchEvent({ type: "input" });
    assert.deepEqual(replaced, ["#/board?repo=3F9A1B2C&q=card"]);
    globalThis.location.hash = replaced.at(-1);
    input.value = "";
    input.dispatchEvent({ type: "input" });
    assert.deepEqual(replaced.at(-1), "#/board?repo=3F9A1B2C");
  } finally {
    b.done();
    delete globalThis.history;
    delete globalThis.location;
  }
});

test("a phone's column pick is kept in column=, and its counts follow the search", async () => {
  const replaced = [];
  globalThis.history = {
    state: null,
    replaceState: (state, _title, url) => replaced.push(url),
  };
  globalThis.location = { hash: "#/board?repo=3F9A1B2C" };
  const card = (id, status) => ({
    id,
    key: k(id),
    repo: "3F9A1B2C",
    type: "task",
    subject: `card ${id}`,
    status,
  });
  const b = await boardWith(
    [card(1, "queued"), card(2, "queued"), card(3, "initial")],
    "repo=3F9A1B2C",
    { narrow: true },
  );
  try {
    const option = (status) =>
      b.root.querySelector(`.column-option[data-status="${status}"]`);
    assert.equal(option("queued").querySelector(".count").textContent, "2");
    option("queued").querySelector("input").dispatchEvent({ type: "change" });
    assert.deepEqual(replaced, ["#/board?repo=3F9A1B2C&column=queued"]);
    assert.ok(
      b.root.querySelector(".pile-queued").classList.contains("is-current"),
    );
    globalThis.location.hash = replaced.at(-1);
    const input = b.root.querySelector(".board-search-input");
    input.value = "card 1";
    input.dispatchEvent({ type: "input" });
    assert.equal(option("queued").querySelector(".count").textContent, "1");
    assert.equal(option("initial").querySelector(".count").textContent, "0");
    input.value = "";
    input.dispatchEvent({ type: "input" });
    assert.equal(option("queued").querySelector(".count").textContent, "2");
  } finally {
    b.done();
    delete globalThis.history;
    delete globalThis.location;
  }
});

test("applySearch hides the tiles a search misses and says how many match", () => {
  const tile = (key) => ({ dataset: { key }, hidden: false });
  const tiles = SEARCHED.map((c) => tile(c.key));
  const status = { textContent: "" };
  const root = {
    querySelectorAll: (sel) => (sel === ".board-card" ? tiles : []),
    querySelector: () => status,
  };
  assert.equal(applySearch(root, SEARCHED, "CO-86"), 1);
  assert.deepEqual(
    tiles.map((t) => t.hidden),
    [false, true],
  );
  assert.equal(status.textContent, "1 card matches");
  assert.equal(applySearch(root, SEARCHED, "CO-99"), 0);
  assert.equal(status.textContent, "0 cards match");
  assert.equal(applySearch(root, SEARCHED, ""), 2);
  assert.deepEqual(
    tiles.map((t) => t.hidden),
    [false, false],
  );
  assert.equal(status.textContent, "");
});

const STAGES = [...BOARD_STATUSES, ...SIDE_STATUSES];
const stageKeys = (messages) =>
  Object.keys(messages)
    .filter((k) => k.startsWith("stage."))
    .sort();

test("every status has a stage explanation, in en and zh-TW alike", () => {
  const want = STAGES.map((s) => `stage.${s}`).sort();
  assert.deepEqual(stageKeys(en), want);
  assert.deepEqual(stageKeys(zhTW), want);
  for (const messages of [en, zhTW])
    for (const key of want) assert.ok(messages[key].trim().length > 20, key);
});

// The tip is the host's direct child, hidden from its name and linked as
// its description, so hover and keyboard focus both show it.
function assertStageHost(host, status) {
  const tips = host.children.filter((c) => cls(c) === "tip");
  assert.equal(tips.length, 1, status);
  const [tip] = tips;
  assert.equal(tip.attrs.role, "tooltip");
  assert.equal(tip.attrs["aria-hidden"], "true");
  assert.ok(tip.attrs.id);
  assert.equal(host.attrs["aria-describedby"], tip.attrs.id);
  assert.equal(tip.textContent, t(`stage.${status}`));
}

test("stageName names a status and explains it on hover and keyboard focus", () => {
  faceDocument();
  for (const status of STAGES) {
    const host = stageName(status, {
      tipId: `tip-${status}`,
      className: "extra",
      id: "named",
    });
    assert.equal(host.className, "stage extra");
    assert.equal(host.attrs.tabindex, "0");
    assert.equal(host.attrs.id, "named");
    assert.equal(host.children[0].text, LABELS[status]);
    assertStageHost(host, status);
  }
  assert.equal(stageName("queued", { tipId: "x" }).className, "stage");
  assert.equal(stageTip("merged", "y").attrs.id, "y");
});

test("stage explanations follow the locale", () => {
  faceDocument();
  try {
    setLocale("zh-TW");
    const tip = stageTip("verifying", "z");
    assert.equal(tip.textContent, zhTW["stage.verifying"]);
  } finally {
    setLocale("en");
  }
});

test("every column header explains its status, the folding Merged one too", () => {
  faceDocument();
  FaceNode.prototype.querySelector = function (sel) {
    return findAll(this, (n) => `.${cls(n)}` === sel)[0] ?? null;
  };
  try {
    const opts = { below: () => null, single: false };
    for (const status of BOARD_STATUSES) {
      const panel = pile(status, [], opts);
      const title = findAll(panel, (n) => cls(n) === "pile-title")[0];
      const host =
        status === "merged"
          ? findAll(title, (n) => cls(n) === "pile-toggle")[0]
          : findAll(title, (n) => cls(n) === "stage")[0];
      assert.equal(host.attrs.id, `pile-${status}`);
      assert.equal(panel.attrs["aria-labelledby"], `pile-${status}`);
      assertStageHost(host, status);
      if (status === "merged") assert.equal(host.tag, "button");
      else assert.equal(host.attrs.tabindex, "0");
    }
  } finally {
    delete FaceNode.prototype.querySelector;
  }
});

// The whole board on a fake DOM, over two queued cards of one repo.
async function boardOnScreen() {
  const { doc, uninstall } = installDom();
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards: [1, 2].map((id) => ({
      id,
      key: k(id),
      repo: "3F9A1B2C",
      type: "task",
      subject: `card ${id}`,
      status: "queued",
    })),
  });
  const toasts = [];
  const root = doc.createElement("div");
  root.className = "view";
  doc.body.append(root);
  const stop = render(root, {
    api,
    session: null,
    route: { query: new URLSearchParams("repo=3F9A1B2C") },
    go() {},
    toast: (...a) => toasts.push(a),
  });
  await settle();
  const done = () => {
    stop();
    uninstall();
  };
  return { doc, api, root, toasts, done };
}
const tileOf = (root, id) => root.querySelector(`.board [data-key="${k(id)}"]`);

test("a failed refetch keeps the board on screen and toasts why", async () => {
  const b = await boardOnScreen();
  try {
    const board = b.root.querySelector(".board");
    assert.ok(tileOf(b.root, 1), "the board is drawn");
    b.api.listCards = async () => {
      throw new Error("the server is unavailable");
    };
    await b.api.comment(k(2), "a change elsewhere");
    await settle();
    assert.ok(b.root.querySelector(".board") === board, "the board stays");
    assert.ok(!b.root.querySelector(".load-error"));
    assert.deepEqual(b.toasts, [["The server is unavailable", "error"]]);
  } finally {
    b.done();
  }
});

test("patchCards puts the cards read again into the board, in the server's order", () => {
  const at = (id, rank, extra = {}) => ({ key: k(id), id, rank, ...extra });
  const all = [at(1, 0), at(2, 10), at(3, 20), at(4, 30)];
  const ids = (cards) => cards.map((c) => c.id);
  // A card moved, one changed in place, one new, one gone, one named that the
  // board never held, and one the server sent along without it being named.
  const got = [at(3, -5), at(5, 15), at(2, 10, { status: "queued" })];
  const out = patchCards(all, [k(3), k(5), k(4), k(9)], got);
  assert.deepEqual(ids(out), [3, 1, 2, 5]);
  assert.equal(out[2].status, "queued");
  assert.deepEqual(ids(all), [1, 2, 3, 4], "the board it patched is left");
  assert.deepEqual(ids(patchCards(all, [], [])), [1, 2, 3, 4]);
  // An old board repeats a rank: the id breaks the tie, as in the full list.
  assert.deepEqual(ids(patchCards(all, [k(4)], [at(4, 10)])), [1, 2, 4, 3]);
});

// A board over a story (1) holding task 2, task 3 that depends on task 2, and
// the loose queued tasks 4 and 5, ranked a gap apart as the server files
// them, so a move writes one card; `media` stands in for matchMedia;
// `since()` are the calls made after it was last called, as method names
// with listCards's touched keys.
async function liveBoard({ media = null } = {}) {
  const { doc, uninstall } = installDom();
  if (media) globalThis.window.matchMedia = media;
  const card = (id, type, extra = {}) => ({
    id,
    key: k(id),
    repo: "3F9A1B2C",
    type,
    subject: `card ${id}`,
    rank: id * 65536,
    ...extra,
  });
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards: [
      card(1, "story"),
      card(2, "task", { parent: k(1) }),
      card(3, "task", { parent: k(1), dependsOn: [k(2)] }),
      card(4, "task", { status: "queued" }),
      card(5, "task", { status: "queued" }),
    ],
  });
  const toasts = [];
  const root = doc.createElement("div");
  root.className = "view";
  doc.body.append(root);
  const stop = render(root, {
    api,
    session: null,
    route: { query: new URLSearchParams("repo=3F9A1B2C") },
    go() {},
    toast: (...a) => toasts.push(a),
  });
  await settle();
  let from = api.calls.length;
  const since = () => {
    const calls = api.calls.slice(from);
    from = api.calls.length;
    return calls.map((c) =>
      c.args[0]?.touched ? [c.method, ...c.args[0].touched] : c.method,
    );
  };
  // What the board shows: each column's tiles, in order, with their text.
  const shown = () =>
    Object.fromEntries(
      [...root.querySelectorAll(".stack[data-status]")].map((list) => [
        list.dataset.status,
        [...list.querySelectorAll(".board-card")].map(
          (el) => `${el.dataset.key} ${el.className} ${el.textContent}`,
        ),
      ]),
    );
  const live = async (touched) => {
    api.remote.live(touched ? { repos: false, touched } : { repos: false });
    await settle();
  };
  since();
  return {
    doc,
    api,
    root,
    toasts,
    since,
    shown,
    live,
    remote: (work) => api.remote.quiet(work),
    // A filter change from the router: the board's update(route).
    update: (query) => stop.update({ query: new URLSearchParams(query) }),
    done() {
      stop();
      uninstall();
    },
  };
}
const FULL = ["listRepos", "listCards"];

// A change another client made, told by the stream with its cards: the board
// reads those cards alone, and shows what a full refetch then shows too.
async function patchesLikeARefetch(change, touched, differs) {
  const b = await liveBoard();
  try {
    const before = b.shown();
    await b.remote(() => change(b.api));
    b.since();
    await b.live(touched);
    assert.deepEqual(b.since(), [["listCards", ...touched]], "one read");
    const patched = b.shown();
    assert.notDeepEqual(patched, before, "the board changed");
    differs(before, patched);
    await b.live();
    assert.deepEqual(b.since(), FULL, "then everything is read again");
    assert.deepEqual(patched, b.shown(), "as a full refetch shows it");
    assert.deepEqual(b.toasts, []);
  } finally {
    b.done();
  }
}
const keysIn = (column) => column.map((tile) => tile.split(" ")[0]);

test("a live move is patched in and shows as a full refetch does", async () => {
  await patchesLikeARefetch(
    (api) => api.moveCard(k(5), { before: k(4) }),
    [k(5)],
    (before, after) => {
      assert.deepEqual(keysIn(before.queued), [k(4), k(5)]);
      assert.deepEqual(keysIn(after.queued), [k(5), k(4)]);
    },
  );
});

test("a live status change of a child is patched in with its parent's derived status", async () => {
  await patchesLikeARefetch(
    (api) => api.queueCard(k(2)),
    [k(2)],
    (before, after) => {
      assert.deepEqual(keysIn(before.initial), [k(1), k(2), k(3)]);
      assert.deepEqual(keysIn(after.initial), [k(3)]);
      assert.deepEqual(
        keysIn(after.queued),
        [k(1), k(2), k(4), k(5)],
        "the story follows its task into queued",
      );
    },
  );
});

test("a live pass of a dependency is patched in and clears what waited on it", async () => {
  const waits = (column) =>
    column.find((tile) => tile.startsWith(`${k(3)} `)).includes("Waiting");
  await patchesLikeARefetch(
    (api) => api.remote.land(k(2)),
    [k(2)],
    (before, after) => {
      assert.equal(waits(before.initial), true, "task 3 waits on task 2");
      assert.equal(waits(after.initial), false);
      assert.deepEqual(keysIn(after.merged), [k(2)]);
    },
  );
});

test("a card filed and a card gone are patched in and out", async () => {
  const b = await liveBoard();
  try {
    const filed = await b.remote(() =>
      b.api.createCard({
        repo: "3F9A1B2C",
        type: "task",
        subject: "new",
        place: "top",
      }),
    );
    await b.live([filed.key]);
    assert.deepEqual(b.since(), ["createCard", ["listCards", filed.key]]);
    assert.equal(keysIn(b.shown().initial)[0], filed.key);
    // The server no longer lists a named card: it leaves the board.
    const list = b.api.listCards;
    b.api.listCards = async (q) =>
      (await list(q)).filter((c) => c.key !== filed.key);
    await b.live([filed.key]);
    assert.deepEqual(keysIn(b.shown().initial), [k(1), k(2), k(3)]);
    assert.deepEqual(b.toasts, []);
  } finally {
    b.done();
  }
});

test("a live change that names no cards refetches the whole board", async () => {
  const b = await liveBoard();
  try {
    // ready, resync, rules, repos, an unflagged cards change and one of more
    // than 50 keys all reach the board without touched (lib/api.test.js).
    await b.remote(() => b.api.queueCard(k(2)));
    await b.live();
    assert.deepEqual(b.since(), ["queueCard", ...FULL]);
    assert.deepEqual(keysIn(b.shown().queued), [k(1), k(2), k(4), k(5)]);
    b.api.remote.live({ repos: true });
    await settle();
    assert.deepEqual(b.since(), FULL);
    b.api.remote.live({ repos: false, touched: [] });
    await settle();
    assert.deepEqual(b.since(), FULL, "no card named: everything");
    // An own write tells no cards either.
    await b.api.comment(k(4), "mine");
    await settle();
    assert.deepEqual(b.since(), ["comment", ...FULL]);
  } finally {
    b.done();
  }
});

test("a failed read of the touched cards refetches the whole board", async () => {
  const b = await liveBoard();
  try {
    const list = b.api.listCards;
    b.api.listCards = (q) =>
      q.touched ? Promise.reject(new Error("no such filter")) : list(q);
    await b.remote(() => b.api.queueCard(k(2)));
    b.since();
    await b.live([k(2)]);
    assert.deepEqual(b.since(), FULL, "the refused read is not logged");
    assert.deepEqual(keysIn(b.shown().queued), [k(1), k(2), k(4), k(5)]);
    assert.deepEqual(b.toasts, [], "the refetch that worked says nothing");
    // The board owes those cards nothing more: the next change is its own.
    b.api.listCards = list;
    await b.remote(() => b.api.unqueueCard(k(4)));
    b.since();
    await b.live([k(4)]);
    assert.deepEqual(b.since(), [["listCards", k(4)]]);
  } finally {
    b.done();
  }
});

test("when both reads fail the board stays and the next change reads everything", async () => {
  const b = await liveBoard();
  try {
    const board = b.root.querySelector(".board");
    const list = b.api.listCards;
    b.api.listCards = async () => {
      throw new Error("the server is unavailable");
    };
    await b.live([k(2)]);
    assert.ok(b.root.querySelector(".board") === board, "the board stays");
    assert.deepEqual(b.toasts, [["The server is unavailable", "error"]]);
    b.api.listCards = list;
    b.since();
    await b.live([k(4)]);
    assert.deepEqual(
      b.since(),
      [["listCards", k(4), k(2)]],
      "the cards it could not read are asked for again",
    );
  } finally {
    b.done();
  }
});

// Holds each read of touched cards until the test lets it answer with what
// the server held when it was asked.
function heldReads(api) {
  const list = api.listCards;
  const waiting = [];
  api.listCards = async (q) => {
    const got = await list(q);
    if (!q.touched) return got;
    return new Promise((resolve) => waiting.push(() => resolve(got)));
  };
  return {
    count: () => waiting.length,
    async answer(i) {
      waiting[i]();
      await settle();
    },
  };
}

test("a full refetch supersedes an older patch whose answer comes late", async () => {
  const b = await liveBoard();
  try {
    const reads = heldReads(b.api);
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    assert.equal(reads.count(), 1, "the patch is in flight");
    assert.deepEqual(keysIn(b.shown().queued), [k(4), k(5)], "not drawn yet");
    // Meanwhile the card is queued again, and a change without cards says so.
    await b.remote(() => b.api.queueCard(k(4)));
    await b.live();
    assert.deepEqual(keysIn(b.shown().queued), [k(4), k(5)]);
    const drawn = b.root.querySelector(".board");
    await reads.answer(0);
    assert.ok(b.root.querySelector(".board") === drawn, "no late redraw");
    assert.deepEqual(
      keysIn(b.shown().queued),
      [k(4), k(5)],
      "the older answer, card 4 in initial, is dropped",
    );
  } finally {
    b.done();
  }
});

test("a patch that supersedes another asks for the cards of both", async () => {
  const b = await liveBoard();
  try {
    const reads = heldReads(b.api);
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    await b.remote(() => b.api.unqueueCard(k(5)));
    b.since();
    await b.live([k(5)]);
    assert.deepEqual(b.since(), [["listCards", k(5), k(4)]]);
    await reads.answer(0);
    assert.deepEqual(keysIn(b.shown().queued), [k(4), k(5)], "dropped");
    await reads.answer(1);
    assert.deepEqual(keysIn(b.shown().queued), []);
    assert.deepEqual(keysIn(b.shown().initial), [k(1), k(2), k(3), k(4), k(5)]);
  } finally {
    b.done();
  }
});

// A listener of the document by event type, as the browser calls it.
const fire = (doc, type, event = {}) => {
  for (const fn of [...(doc.listeners[type] ?? [])]) fn(event);
};

test("a redraw waits for a pressed pointer, so the press still gets its click", async () => {
  const b = await liveBoard();
  try {
    const reads = heldReads(b.api);
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    const pressed = tileOf(b.root, 1);
    fire(b.doc, "pointerdown");
    await reads.answer(0);
    assert.ok(tileOf(b.root, 1) === pressed, "the pressed tile stays");
    fire(b.doc, "pointerup", { pointerType: "mouse" });
    assert.ok(tileOf(b.root, 1) === pressed, "and gets the click");
    await settle();
    assert.deepEqual(keysIn(b.shown().queued), [k(5)], "then it is drawn");
  } finally {
    b.done();
  }
});

test("a redraw does not wait for the open menu of a tile fading out", async () => {
  const b = await liveBoard();
  const proto = globalThis.Element.prototype;
  const box = proto.getBoundingClientRect;
  // Enough of a layout and of Element.animate for flip.js to leave a ghost.
  proto.getBoundingClientRect = () => ({
    left: 0,
    top: 0,
    right: 10,
    bottom: 10,
    width: 10,
    height: 10,
  });
  proto.animate = () => ({ addEventListener() {}, cancel() {} });
  proto.cloneNode = function () {
    const copy = b.doc.createElement(this.tag);
    copy.className = this.className;
    Object.assign(copy.attrs, this.attrs);
    Object.assign(copy.dataset, this.dataset);
    for (const c of this.children)
      copy.append(c.cloneNode?.() ?? b.doc.createTextNode(c.textContent));
    return copy;
  };
  try {
    tileOf(b.root, 1).querySelector(".tile-menu-button").click();
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    assert.deepEqual(keysIn(b.shown().queued), [k(4), k(5)], "held");
    b.update("repo=3F9A1B2C&type=task");
    assert.ok(
      b.root.querySelector('.flip-ghost [aria-expanded="true"]'),
      "the story fades out, its menu button as it was",
    );
    await settle();
    assert.deepEqual(keysIn(b.shown().queued), [k(5)], "drawn");
  } finally {
    proto.getBoundingClientRect = box;
    delete proto.animate;
    delete proto.cloneNode;
    b.done();
  }
});

test("a redraw held by a press that became a drag reads again once the drag ends", async () => {
  const b = await liveBoard();
  const raf = globalThis.requestAnimationFrame;
  globalThis.requestAnimationFrame = () => {};
  try {
    const reads = heldReads(b.api);
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    const dragged = tileOf(b.root, 5);
    fire(b.doc, "pointerdown");
    await reads.answer(0);
    dragged.dispatchEvent({
      type: "dragstart",
      dataTransfer: { setData() {} },
    });
    fire(b.doc, "pointercancel");
    await settle();
    assert.ok(tileOf(b.root, 5) === dragged, "the dragged tile stays");
    assert.equal(reads.count(), 1);
    dragged.dispatchEvent({ type: "dragend" });
    await settle();
    assert.equal(reads.count(), 2, "the drag ended");
    await reads.answer(1);
    assert.deepEqual(keysIn(b.shown().queued), [k(5)]);
  } finally {
    globalThis.requestAnimationFrame = raf;
    b.done();
  }
});

test("a redraw waits for an open tile menu, until it closes or a filter redraws", async () => {
  const b = await liveBoard();
  try {
    const open = async (id) => {
      const button = tileOf(b.root, id).querySelector(".tile-menu-button");
      button.click();
      assert.equal(button.getAttribute("aria-expanded"), "true");
      return button;
    };
    let button = await open(1);
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    assert.ok(b.root.contains(button), "the open menu stays");
    assert.deepEqual(keysIn(b.shown().queued), [k(4), k(5)]);
    button.click();
    b.root.dispatchEvent({ type: "toggle" });
    await settle();
    assert.deepEqual(keysIn(b.shown().queued), [k(5)], "closed: drawn");

    button = await open(1);
    await b.remote(() => b.api.unqueueCard(k(5)));
    await b.live([k(5)]);
    assert.deepEqual(keysIn(b.shown().queued), [k(5)]);
    // The menu goes with its board, so no toggle is heard.
    b.update("repo=3F9A1B2C&type=task");
    await settle();
    assert.deepEqual(keysIn(b.shown().queued), [], "refiltered: drawn");
  } finally {
    b.done();
  }
});

test("changes told while the tab is hidden are read together on return", async () => {
  const b = await liveBoard();
  try {
    const visible = (state) => {
      b.doc.visibilityState = state;
      for (const fn of [...b.doc.listeners.visibilitychange]) fn();
    };
    visible("hidden");
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.remote(() => b.api.unqueueCard(k(5)));
    b.since();
    await b.live([k(4)]);
    await b.live([k(5), k(4)]);
    assert.deepEqual(b.since(), [], "nothing is read while hidden");
    visible("visible");
    await settle();
    assert.deepEqual(b.since(), [["listCards", k(4), k(5)]]);
    assert.deepEqual(keysIn(b.shown().queued), []);
    // One change without cards among them makes it a full refetch.
    visible("hidden");
    await b.live([k(4)]);
    await b.live();
    await b.live([k(5)]);
    visible("visible");
    await settle();
    assert.deepEqual(b.since(), FULL);
  } finally {
    b.done();
  }
});

test("a live redraw leaves an open tile menu its focus, then keeps it on the button", async () => {
  const b = await boardOnScreen();
  try {
    const button = tileOf(b.root, 1).querySelector(".tile-menu-button");
    button.focus();
    button.click();
    const menu = tileOf(b.root, 1).querySelector(".tile-menu");
    assert.ok(menu.contains(b.doc.activeElement), "the menu has focus");
    await b.api.comment(k(2), "a change elsewhere");
    await settle();
    assert.ok(menu.contains(b.doc.activeElement), "and keeps it");
    button.click();
    b.root.dispatchEvent({ type: "toggle" });
    await settle();
    const fresh = tileOf(b.root, 1).querySelector(".tile-menu-button");
    assert.notEqual(fresh, button, "the board was redrawn");
    assert.equal(b.doc.activeElement, fresh);
    b.root.querySelector(".board").focus();
    await b.api.comment(k(2), "another change");
    await settle();
    assert.equal(
      b.doc.activeElement.closest?.(".tile-menu-button"),
      null,
      "focus elsewhere stays out of the menus",
    );
  } finally {
    b.done();
  }
});

test("a live redraw keeps focus on the same card's subject", async () => {
  const b = await boardOnScreen();
  try {
    const link = tileOf(b.root, 2).querySelector(".card-subject");
    link.focus();
    await b.api.comment(k(1), "a change elsewhere");
    await settle();
    const fresh = tileOf(b.root, 2).querySelector(".card-subject");
    assert.notEqual(fresh, link, "the board was redrawn");
    assert.equal(b.doc.activeElement, fresh);
  } finally {
    b.done();
  }
});

test("a move's focus and settled mark wait for the redraw of that move", async () => {
  const b = await boardOnScreen();
  try {
    let land;
    const move = b.api.moveCard;
    b.api.moveCard = (...args) =>
      new Promise((resolve) => (land = resolve)).then(() => move(...args));
    const list = tileOf(b.root, 1).parentElement;
    list.dispatchEvent({
      type: "keydown",
      key: "ArrowDown",
      altKey: true,
      target: tileOf(b.root, 1),
    });
    // Another card changes while the move is in flight.
    await b.api.comment(k(2), "a change elsewhere");
    await settle();
    assert.ok(!tileOf(b.root, 1).classList.contains("settled"));
    land();
    await settle();
    const tile = tileOf(b.root, 1);
    assert.deepEqual(
      [...b.root.querySelectorAll(".board [data-key]")].map(
        (n) => n.dataset.key,
      ),
      [k(2), k(1)],
    );
    assert.ok(tile.classList.contains("settled"));
    assert.ok(tile.contains(b.doc.activeElement), "focus follows the card");
  } finally {
    b.done();
  }
});

test("noticeKind: an empty board, a filter miss, or the columns", () => {
  const kind = (total, shown, filtered) =>
    noticeKind({ total, shown, filtered });
  assert.equal(kind(0, 0, false), "empty");
  assert.equal(kind(3, 3, false), null);
  assert.equal(kind(3, 0, true), "miss");
  assert.equal(kind(0, 0, true), "miss", "clearing the filter comes first");
  assert.equal(kind(3, 1, true), null);
});

const primaries = (node) =>
  findAll(node, (n) => /\bicon-button-primary\b/.test(cls(n)));

test("boardNotice offers one next step: New card, or Clear filter with the count", () => {
  faceDocument();
  let created = 0;
  let cleared = 0;
  const empty = boardNotice("empty", {
    onCreate: () => created++,
    onClear: () => cleared++,
  });
  const [neu] = byTag(empty, "button");
  assert.equal(byTag(empty, "button").length, 1);
  assert.equal(neu.attrs["aria-label"], "New card");
  assert.equal(cls(neu), "icon-button");
  assert.equal(cls(neu.children[0]), "icon icon-deal");
  assert.equal(neu.children[1].className, "tip");
  assert.equal(neu.children[1].textContent, "New card");
  assert.match(empty.textContent, /No cards yet/);
  assert.equal(empty.attrs["aria-labelledby"], "board-notice-title");
  const [title] = findAll(empty, (n) => n.attrs?.id === "board-notice-title");
  assert.equal(title?.textContent, "Empty board");
  neu.listeners.click();
  assert.equal(created, 1);

  const miss = boardNotice("miss", {
    total: 5,
    onCreate: () => created++,
    onClear: () => cleared++,
  });
  const buttons = byTag(miss, "button");
  assert.deepEqual(
    buttons.map((b) => b.attrs["aria-label"]),
    ["Clear filter"],
  );
  assert.equal(primaries(miss).length, 1);
  assert.match(miss.textContent, /^No matches/);
  const count = findAll(miss, (n) => cls(n) === "board-notice-count")[0];
  assert.equal(count.textContent, "0 of 5 cards match");
  buttons[0].listeners.click();
  assert.equal(cleared, 1);
});

test("no column offers a button of its own; a filtered empty column says so", () => {
  faceDocument();
  const opts = { below: () => null, single: false };
  const initial = pile("initial", [], opts);
  assert.equal(byTag(initial, "button").length, 0);
  const queued = pile("queued", [], { ...opts, filtered: true });
  assert.equal(byTag(queued, "button").length, 0);
  assert.match(queued.textContent, /No cards match this filter/);
});

test("a tile always shows its type and agent; its waits and full key are in its tip", () => {
  faceDocument();
  const face = cardFace({
    key: FULL86,
    shortKey: "CO-86",
    type: "task",
    status: "queued",
    subject: "s",
    agent: "codex",
    model: "gpt-5",
    waitingOn: ["CO-3F9A1B2C-85"],
    pick: {
      agent: "claude",
      at: new Date().toISOString(),
      leaseUntil: new Date(Date.now() + 60000).toISOString(),
    },
  });
  assert.deepEqual(
    face.children.map((n) => cls(n)),
    ["card-subject", "tile-foot", "tip tile-tip tip-fixed"],
  );
  const foot = face.children[1];
  assert.deepEqual(
    foot.children.map((n) => cls(n)),
    [
      "type type-task tile-type tip-host",
      "tile-key",
      "wait-badge tip-host",
      "assign-mark tip-host",
      "pick-badge",
      "menu-button icon-button tile-menu-button",
      "menu-panel tile-menu",
    ],
  );
  const [type, , wait, assign] = foot.children;
  assert.equal(wait.attrs["aria-label"], "Waiting on CO-85");
  assert.equal(type.attrs.role, "img");
  assert.equal(type.attrs["aria-label"], "Type: Task");
  assert.equal(type.attrs.title, undefined, "no native title");
  assert.equal(tipOf(type), "Type: Task");
  assert.equal(ownText(type), "", "the type shows as its icon only");
  assert.equal(findAll(type, (n) => cls(n) === "icon icon-task").length, 1);
  assert.equal(assign.attrs.role, "img");
  assert.equal(assign.attrs["aria-label"], "For codex agents, model gpt-5");
  assert.equal(
    tipOf(assign),
    "For codex agents, model gpt-5",
    "a truncated agent or model keeps its full text in the tip",
  );

  const tipEl = face.children[2];
  assert.equal(tipEl.attrs.role, "tooltip");
  assert.equal(tipEl.attrs.id, `tile-tip-${FULL86}`);
  assert.deepEqual(
    tipEl.children.map((n) => cls(n)),
    ["tile-tip-key"],
    "the waits moved to their own badge",
  );
  assert.doesNotMatch(tipEl.textContent, /Task|codex|gpt-5|Waiting/);
  assert.equal(tipEl.children[0].textContent, FULL86);
  const subject = face.children[0];
  assert.equal(subject.attrs["aria-describedby"], `tile-tip-${FULL86}`);
  assert.equal(face.dataset.holdTip, "", "a long press opens the tip");
  assert.equal(findAll(face, (n) => /\btile-detail\b/.test(cls(n))).length, 0);
});

test("a tile names its type and agent in zh-TW too", () => {
  faceDocument();
  setLocale("zh-TW");
  try {
    const face = cardFace({
      key: FULL86,
      type: "story",
      status: "queued",
      subject: "s",
      agent: "codex",
      waitingOn: ["CO-3F9A1B2C-85"],
    });
    const [type, , wait, assign] = face.children[1].children;
    assert.equal(type.attrs["aria-label"], `類型：${zhTW["label.story"]}`);
    assert.equal(wait.attrs["aria-label"], "等待 CO-85");
    assert.match(tipOf(wait), /等待 CO-85/);
    assert.equal(assign.attrs["aria-label"], "指定給 codex agent");
  } finally {
    setLocale("en");
  }
});

test("the stylesheet never toggles a tile's layout on hover or focus", () => {
  const css = readCss();
  assert.doesNotMatch(css, /tile-detail/);
  assert.doesNotMatch(
    css,
    /\.board-card:[^{]*(hover|focus)[^{]*\{[^}]*display:/,
  );
  assert.match(
    css,
    /\.tip\.tip-fixed \{\s*position: fixed;\s*top: var\(--tip-y, 0\);\s*left: var\(--tip-x, 0\);/,
  );
  assert.match(
    css,
    /\.board-card:has\(\.card-subject:focus-visible\) > \.tile-tip \{\s*opacity: 1;\s*visibility: visible;/,
  );
  assert.doesNotMatch(
    css,
    /\.assign-mark code|\.pick-agent/,
    "the agent and model show as glyphs, never as text on the tile",
  );
  assert.match(
    css,
    /\.tile-foot:has\(> \.tile-parent\) > \.tile-key \{\s*flex: none;/,
    "the parent sits right by the key",
  );
});

test("the stylesheet floats the notice over blurred columns, inside the stage, phone-wide at most", () => {
  const css = readCss();
  assert.doesNotMatch(css, /\.board\[hidden\]/, "the columns are never hidden");
  assert.match(css, /\.board-veiled \{[^}]*filter: blur\(/);
  assert.match(
    css,
    /\.board-notice-slot \{[^}]*grid-row: 1 \/ -1;[^}]*width: min\(28rem, 100% - 2 \* var\(--gutter\)\);/,
    "the notice spans the stage and never outgrows a 360px screen",
  );
  assert.doesNotMatch(
    css,
    /\.board-notice(-slot)? \{[^}]*position: (fixed|sticky)/,
    "the notice stays in the stage, under the navbar",
  );
  assert.match(
    css,
    /@media \(prefers-reduced-motion: reduce\) \{\s*\.board-notice \{\s*animation: none;\s*\}\s*\.board-stage > \.board,\s*\.board-stage > \.column-picker \{\s*transition: none;/,
  );
});

async function boardWith(
  cards,
  query = "repo=3F9A1B2C",
  { narrow = false } = {},
) {
  const { doc, uninstall } = installDom();
  // A phone-wide screen: one column at a time, under the column picker.
  if (narrow)
    globalThis.window.matchMedia = () => ({
      matches: true,
      addEventListener() {},
      removeEventListener() {},
    });
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards,
  });
  const root = doc.createElement("div");
  doc.body.append(root);
  const went = [];
  const stop = render(root, {
    api,
    session: null,
    route: { query: new URLSearchParams(query) },
    go: (hash) => went.push(hash),
    toast() {},
  });
  await settle();
  return {
    doc,
    root,
    went,
    done: () => {
      stop();
      uninstall();
    },
  };
}

test("a board opened with parent= shows that card's family alone, under a solid funnel", async () => {
  const card = (id, extra) => ({
    id,
    key: k(id),
    repo: "3F9A1B2C",
    type: "task",
    subject: `card ${id}`,
    status: "queued",
    ...extra,
  });
  const b = await boardWith(
    [
      card(1, { type: "story", status: "processing" }),
      card(2, { parent: k(1) }),
      card(3),
    ],
    `repo=3F9A1B2C&parent=${k(1)}`,
  );
  try {
    const keys = [...b.root.querySelectorAll(".board-card")].map(
      (el) => el.dataset.key,
    );
    assert.deepEqual(keys.sort(), [k(1), k(2)]);
    const funnel = b.root.querySelector(".filter-button");
    assert.match(funnel.className, /filter-on/);
    assert.equal(funnel.querySelector(".filter-count").textContent, "1");
    const parent = b.root.querySelector(".filter-select[name=parent]");
    assert.equal(parent.value, k(1));
    b.root.querySelector(".filter-clear").click();
    assert.deepEqual(b.went, ["#/board?repo=3F9A1B2C"]);
  } finally {
    b.done();
  }
});

const veiled = (el) =>
  el.classList.contains("board-veiled") && el.getAttribute("inert") === "";

test("an empty board keeps its columns, veiled and inert, under the notice with New card", async () => {
  const b = await boardWith([]);
  try {
    const board = b.root.querySelector(".board-stage > .board");
    assert.equal(board.hidden, false);
    assert.ok(veiled(board));
    assert.equal(board.querySelectorAll(".pile").length, 6, "every status");
    const notice = b.root.querySelector(".board-stage .board-notice");
    assert.ok(notice.classList.contains("board-notice-empty"));
    assert.equal(notice.parentElement.getAttribute("aria-live"), "polite");
    assert.equal(
      notice.querySelector(`#${notice.getAttribute("aria-labelledby")}`)
        .textContent,
      "Empty board",
    );
    const buttons = notice.querySelectorAll("button");
    assert.equal(buttons.length, 1);
    assert.equal(buttons[0].getAttribute("aria-label"), "New card");
  } finally {
    b.done();
  }
});

test("a search that misses veils the columns under Clear filter and the count, which clears both", async () => {
  const b = await boardWith(
    [1, 2].map((id) => ({
      id,
      key: k(id),
      repo: "3F9A1B2C",
      type: "task",
      subject: `card ${id}`,
      status: "queued",
    })),
  );
  try {
    const board = b.root.querySelector(".board");
    assert.equal(veiled(board), false);
    assert.equal(board.getAttribute("inert"), null);
    assert.equal(b.root.querySelector(".board-notice"), null);
    const input = b.root.querySelector(".board-search-input");
    input.value = "nothing like this";
    input.dispatchEvent({ type: "input" });
    assert.equal(board.hidden, false);
    assert.ok(veiled(board));
    assert.equal(board.querySelectorAll(".pile").length, 6, "every status");
    const notice = b.root.querySelector(".board-notice-miss");
    assert.equal(notice.parentElement.getAttribute("aria-live"), "polite");
    input.value = "nothing like this at all";
    input.dispatchEvent({ type: "input" });
    assert.equal(
      b.root.querySelector(".board-notice-miss"),
      notice,
      "a longer miss keeps the same notice",
    );
    assert.equal(
      notice.querySelector(".board-notice-title").textContent,
      "No matches",
    );
    assert.equal(
      notice.querySelector(".board-notice-count").textContent,
      "0 of 2 cards match",
    );
    notice.querySelector(".clear-filter").click();
    assert.equal(input.value, "");
    assert.equal(veiled(board), false);
    assert.equal(board.getAttribute("inert"), null);
    assert.equal(b.root.querySelector(".board-notice"), null);
    assert.equal(b.doc.activeElement, input);
    assert.deepEqual(b.went, [], "no type filter: nothing to navigate");
  } finally {
    b.done();
  }
});

test("blockedBadge counts an epic's blocked cards in red, links to Blocked and lists why", () => {
  const { uninstall } = installDom();
  try {
    const href = "#/status/blocked?repo=3F9A1B2C";
    assert.equal(blockedBadge([], href), null);
    assert.equal(blockedBadge(undefined, href), null);
    const blocked = [1, 2].map((i) => ({
      key: `CO-3F9A1B2C-${i}`,
      status: "blocked",
      blockCause: "question",
      lastBlock: { at: "2026-11-23T09:00:00Z", text: `Why ${i}?` },
    }));
    const badge = blockedBadge(blocked, href);
    assert.equal(badge.tag, "a");
    assert.equal(badge.className, "blocked-badge tip-host");
    assert.equal(badge.getAttribute("href"), href);
    assert.equal(badge.getAttribute("draggable"), "false");
    assert.equal(badge.getAttribute("aria-label"), "2 blocked cards below");
    assert.equal(badge.children[0].attrs.class, "icon icon-blocked");
    assert.equal(badge.querySelector(".blocked-count").textContent, "2");
    const tipEl = badge.querySelector(".tip");
    assert.equal(tipEl.className, "tip tip-fixed side-tip");
    assert.equal(
      badge.getAttribute("aria-describedby"),
      tipEl.id,
      "the reasons describe the link",
    );
    assert.deepEqual(
      [...tipEl.querySelectorAll(".side-tip-line")].map((l) => l.textContent),
      ["CO-1 Question for a human Why 1?", "CO-2 Question for a human Why 2?"],
    );
    assert.equal(
      blockedBadge(blocked.slice(0, 1), href).getAttribute("aria-label"),
      "1 blocked card below",
    );
  } finally {
    uninstall();
  }
});

test("an epic's tile shows the blocked badge for the blocked cards nested under it", () => {
  faceDocument();
  const epic = {
    key: "CO-3F9A1B2C-1",
    type: "epic",
    status: "processing",
    subject: "e",
  };
  const story = {
    ...epic,
    key: "CO-3F9A1B2C-2",
    type: "story",
    parent: epic.key,
  };
  const stuck = {
    key: "CO-3F9A1B2C-3",
    type: "task",
    status: "blocked",
    subject: "t",
    parent: story.key,
    blockCause: "question",
  };
  const below = nestedUnder([epic, story, stuck]);
  const blockedBelow = (key) =>
    below(key).filter((c) => c.status === "blocked");
  const opts = { blockedBelow, blockedHref: "#/status/blocked?repo=3F9A1B2C" };
  const badges = (face) => findAll(face, (n) => has(n, "blocked-badge"));
  const [badge] = badges(cardFace(epic, opts));
  assert.equal(badge.attrs.href, "#/status/blocked?repo=3F9A1B2C");
  assert.equal(badge.attrs["aria-label"], "1 blocked card below");
  assert.equal(badges(cardFace(story, opts)).length, 1, "at any depth");
  assert.equal(badges(cardFace(stuck, opts)).length, 0);
  assert.equal(badges(cardFace(epic)).length, 0, "nothing to look up");
});

test("the Blocked link lists each blocked card's key, cause and summary on hover", () => {
  const { uninstall } = installDom();
  try {
    const f = { repo: "3F9A1B2C", type: [] };
    const blocked = Array.from({ length: SIDE_TIP_MAX + 2 }, (_, i) => ({
      key: `CO-3F9A1B2C-${i + 1}`,
      status: "blocked",
      blockCause: i === 0 ? "missing_ac" : "question",
      lastBlock: {
        at: "2026-11-23T09:00:00Z",
        ...(i === 0 ? {} : { text: `Which **option** for ${i + 1}?` }),
      },
    }));
    const side = [...blocked, { key: "CO-3F9A1B2C-99", status: "closed" }];
    assert.deepEqual(blockedOf(side), blocked);
    const [link, closed] = sideLinks(
      { blocked: blocked.length, closed: 1 },
      f,
      null,
      null,
      blocked,
    ).children;
    assert.equal(link.attrs["aria-describedby"], "side-tip-blocked");
    assert.equal(link.dataset.holdTip, "");
    const tip = link.children.at(-1);
    assert.equal(tip.id, "side-tip-blocked");
    assert.equal(tip.className, "tip side-tip");
    assert.equal(tip.attrs.role, "tooltip");
    const lines = tip.querySelectorAll(".side-tip-line");
    assert.equal(lines.length, SIDE_TIP_MAX);
    assert.equal(
      lines[0].textContent,
      "CO-1 Missing acceptance criteria No block reason recorded",
    );
    assert.equal(
      lines[1].textContent,
      "CO-2 Question for a human Which option for 2?",
    );
    assert.equal(tip.querySelector(".side-tip-more").textContent, "+2 more");
    assert.equal(closed.attrs["aria-describedby"], undefined);
    assert.equal(closed.querySelector(".tip"), null);

    const none = sideLinks({ blocked: 0, closed: 1 }, f).children[0];
    assert.equal(none.attrs["aria-describedby"], undefined);
    assert.equal(none.dataset.holdTip, undefined);
    assert.equal(none.querySelector(".tip"), null);
  } finally {
    uninstall();
  }
});

test("filterStep keeps the cards of the filter's types and choices, and those off the board", () => {
  const c = (id, type, extra = {}) => ({ key: k(id), id, type, ...extra });
  const all = [
    c(1, "story"),
    c(2, "task", { parent: k(1), status: "blocked" }),
    c(3, "bug", { status: "queued" }),
    c(4, "task", { status: "closed" }),
  ];
  const f = { repo: "3F9A1B2C", type: [], agent: "", picked: "", parent: "" };
  const keys = (cards) => cards.map((x) => x.id);
  const every = filterStep(all, f);
  assert.equal(every.all, all);
  assert.equal(every.f, f);
  assert.deepEqual(keys(every.cards), [1, 2, 3, 4]);
  assert.deepEqual(keys(every.side), [2, 4]);
  const tasks = filterStep(all, { ...f, type: ["task"] });
  assert.deepEqual(keys(tasks.cards), [2, 4]);
  const family = filterStep(all, { ...f, parent: k(1) });
  assert.deepEqual(keys(family.cards), [1, 2]);
  assert.deepEqual(keys(family.side), [2]);
});

test("update refilters the board in place: no read, no loader, the bar kept and brought up to date", async () => {
  const b = await liveBoard();
  try {
    const bar = b.root.querySelector(".subbar");
    const stage = b.root.querySelector(".board-stage");
    const input = b.root.querySelector(".board-search-input");
    const chip = (type) =>
      [...b.root.querySelectorAll(".chip")][TYPES.indexOf(type)];
    assert.equal(chip("story").getAttribute("aria-pressed"), "true");
    assert.equal(b.update("repo=3F9A1B2C&type=story"), true);
    assert.deepEqual(b.since(), [], "nothing is read");
    assert.equal(b.root.querySelector(".loader"), null);
    assert.equal(b.root.querySelector(".subbar"), bar, "the bar stays");
    assert.equal(b.root.querySelector(".board-stage"), stage);
    assert.equal(b.root.querySelector(".board-search-input"), input);
    assert.equal(chip("story").getAttribute("aria-pressed"), "true");
    assert.equal(chip("task").getAttribute("aria-pressed"), "false");
    assert.deepEqual(keysIn(b.shown().initial), [k(1)]);
    assert.deepEqual(keysIn(b.shown().queued), []);
    assert.equal(b.update("repo=3F9A1B2C&parent=" + k(1)), true);
    const funnel = b.root.querySelector(".filter-button");
    assert.match(funnel.className, /filter-on/);
    assert.equal(funnel.querySelector(".filter-count").textContent, "1");
    assert.equal(
      b.root.querySelector(".filter-select[name=parent]").value,
      k(1),
    );
    assert.ok(b.root.querySelector(".filter-clear"));
    assert.deepEqual(keysIn(b.shown().initial), [k(1), k(2), k(3)]);
    assert.equal(b.update("repo=3F9A1B2C&q=card 4"), true);
    assert.equal(input.value, "card 4", "the search follows q=");
    assert.equal(b.root.querySelector(".filter-clear"), null);
    assert.equal(
      [...b.root.querySelectorAll(".board-card")].filter((el) => !el.hidden)
        .length,
      1,
    );
    assert.deepEqual(b.since(), []);
  } finally {
    b.done();
  }
});

test("update refreshes the off-board counts and the notice in place", async () => {
  const b = await liveBoard();
  try {
    const blocked = () =>
      b.root.querySelector(".side-link[data-status=blocked] .count");
    assert.equal(blocked().textContent, "0");
    assert.equal(b.update("repo=3F9A1B2C&type=bug"), true);
    const slot = b.root.querySelector(".board-notice-slot");
    assert.ok(slot.querySelector(".board-notice-miss"), "a filter miss");
    const veiled = () =>
      b.root.querySelector(".board").classList.contains("board-veiled");
    assert.ok(veiled());
    assert.equal(b.update("repo=3F9A1B2C"), true);
    assert.equal(b.root.querySelector(".board-notice-slot"), slot);
    assert.equal(slot.querySelector(".board-notice"), null);
    assert.ok(!veiled());
    assert.deepEqual(b.since(), []);
  } finally {
    b.done();
  }
});

test("update before the first draw, or for another repo, asks for a remount", async () => {
  const { doc, uninstall } = installDom();
  const api = createFakeApi({
    repos: [
      { hash: "3F9A1B2C", name: "cmj/cardout" },
      { hash: "A7C04E91", name: "cmj/wisdom" },
    ],
    cards: [],
  });
  const root = doc.createElement("div");
  doc.body.append(root);
  const stop = render(root, {
    api,
    session: null,
    route: { query: q("repo=3F9A1B2C") },
    go() {},
    toast() {},
  });
  try {
    assert.equal(stop.update({ query: q("repo=3F9A1B2C&type=bug") }), false);
    await settle();
    assert.equal(stop.update({ query: q("repo=A7C04E91") }), false);
    assert.equal(stop.update({ query: q("repo=3F9A1B2C&type=bug") }), true);
  } finally {
    stop();
    uninstall();
  }
});

test("update for a repository not in the list read asks for a remount", async () => {
  const b = await liveBoard();
  try {
    assert.equal(b.update("repo=A7C04E91"), false);
    assert.equal(b.update("repo=A7C04E91&type=story"), false);
    assert.equal(b.update(""), true, "no repo= is the first one, on screen");
    assert.equal(b.update("repo=3F9A1B2C"), true);
  } finally {
    b.done();
  }
});

test("a repo= that names no repository draws the first one and leaves the URL", async () => {
  const { doc, uninstall } = installDom();
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards: [],
  });
  const root = doc.createElement("div");
  doc.body.append(root);
  const went = [];
  const stop = render(root, {
    api,
    session: null,
    route: { query: q("repo=DEADBEEF") },
    go: (hash) => went.push(hash),
    toast() {},
  });
  try {
    await settle();
    assert.ok(root.querySelector(".board"));
    assert.deepEqual(went, [], "no navigation, so no further remount");
    assert.equal(stop.update({ query: q("repo=3F9A1B2C&type=bug") }), true);
  } finally {
    stop();
    uninstall();
  }
});

test("an open filter menu and its focus survive a filter update and a live redraw", async () => {
  const b = await liveBoard();
  try {
    const button = b.root.querySelector(".filter-button");
    button.click();
    assert.equal(button.getAttribute("aria-expanded"), "true");
    const agent = b.root.querySelector(".filter-select[name=agent]");
    assert.equal(b.doc.activeElement, agent);
    const parent = b.root.querySelector(".filter-select[name=parent]");
    parent.focus();
    assert.equal(b.update("repo=3F9A1B2C&parent=" + k(1)), true);
    assert.equal(b.root.querySelector(".filter-button"), button);
    assert.equal(button.getAttribute("aria-expanded"), "true");
    assert.equal(b.doc.activeElement, parent);
    assert.equal(parent.value, k(1));
    await b.live([k(2)]);
    assert.deepEqual(b.since(), [["listCards", k(2)]]);
    assert.equal(b.root.querySelector(".filter-button"), button);
    assert.equal(button.getAttribute("aria-expanded"), "true");
    assert.equal(b.doc.activeElement, parent);
    // Clear filter, the focus it had goes to the first picker.
    const clear = b.root.querySelector(".filter-clear");
    clear.focus();
    assert.equal(b.update("repo=3F9A1B2C"), true);
    assert.equal(b.root.querySelector(".filter-clear"), null);
    assert.equal(b.doc.activeElement, agent);
  } finally {
    b.done();
  }
});

test("a live patch after a filter update draws with the filter shown", async () => {
  const b = await liveBoard();
  try {
    assert.equal(b.update("repo=3F9A1B2C&type=story"), true);
    await b.remote(() => b.api.queueCard(k(2)));
    b.since();
    await b.live([k(2)]);
    assert.deepEqual(b.since(), [["listCards", k(2)]]);
    assert.deepEqual(keysIn(b.shown().queued), [k(1)]);
    assert.deepEqual(keysIn(b.shown().initial), []);
    await b.live();
    assert.deepEqual(b.since(), FULL);
    assert.deepEqual(keysIn(b.shown().queued), [k(1)]);
  } finally {
    b.done();
  }
});

test("a redraw in flight when the filter updates lands with the new filter", async () => {
  const b = await liveBoard();
  try {
    let release;
    const list = b.api.listCards;
    b.api.listCards = (...args) =>
      new Promise((done) => (release = () => done(list(...args))));
    b.api.remote.live({ repos: false });
    await settle();
    assert.equal(b.update("repo=3F9A1B2C&type=story"), true);
    release();
    await settle();
    assert.deepEqual(keysIn(b.shown().initial), [k(1)]);
    assert.deepEqual(keysIn(b.shown().queued), []);
    assert.equal(
      b.root.querySelector(".chip").getAttribute("aria-pressed"),
      "false",
    );
  } finally {
    b.done();
  }
});

test("a filter update tells of no change on return to the tab, a real one still does", async () => {
  // Under reduced motion the cards told of are marked instead of gliding.
  const b = await liveBoard({
    media: (query) => ({
      matches: query.includes("reduce"),
      addEventListener() {},
      removeEventListener() {},
    }),
  });
  try {
    const visible = (state) => {
      b.doc.visibilityState = state;
      for (const fn of [...b.doc.listeners.visibilitychange]) fn();
    };
    const marked = () =>
      [...b.root.querySelectorAll(".away-changed")].map((el) => el.dataset.key);
    assert.equal(b.update("repo=3F9A1B2C&type=story"), true);
    visible("hidden");
    visible("visible");
    await settle();
    assert.equal(b.update("repo=3F9A1B2C"), true);
    assert.deepEqual(marked(), [], "a filter change is no news");
    visible("hidden");
    await b.remote(() => b.api.unqueueCard(k(4)));
    await b.live([k(4)]);
    visible("visible");
    await settle();
    assert.deepEqual(marked(), [k(4)], "a card that moved while away is");
  } finally {
    b.done();
  }
});

test("update keeps the board's scroll", async () => {
  const b = await liveBoard();
  try {
    b.root.querySelector(".board").scrollLeft = 120;
    b.doc.scrollingElement.scrollTop = 40;
    assert.equal(b.update("repo=3F9A1B2C&type=task"), true);
    assert.equal(b.root.querySelector(".board").scrollLeft, 120);
    assert.equal(b.doc.scrollingElement.scrollTop, 40);
  } finally {
    b.done();
  }
});

test("a sync keeps the filter menu's Clear and the off-board links in place, with their focus", async () => {
  const b = await liveBoard();
  try {
    assert.equal(b.update("repo=3F9A1B2C&parent=" + k(1)), true);
    const clear = b.root.querySelector(".filter-clear");
    const panel = clear.parentElement;
    const at = panel.children.indexOf(clear);
    // Appending a node detaches it first: count every detach.
    let detached = 0;
    const remove = clear.remove.bind(clear);
    clear.remove = () => {
      detached++;
      remove();
    };
    clear.focus();
    const button = b.root.querySelector(".filter-button");
    button.classList.add("kept-by-sync");
    await b.live([k(2)]);
    assert.equal(b.update(`repo=3F9A1B2C&parent=${k(1)}&type=task`), true);
    assert.equal(b.root.querySelector(".filter-clear"), clear);
    assert.equal(clear.parentElement, panel, "Clear is not detached");
    assert.equal(panel.children.indexOf(clear), at, "nor appended again");
    assert.equal(detached, 0, "nor moved");
    assert.equal(b.doc.activeElement, clear);
    assert.ok(button.classList.contains("kept-by-sync"), "classes kept");
    assert.ok(button.classList.contains("filter-on"));
    assert.equal(b.update("repo=3F9A1B2C"), true);
    assert.ok(!button.classList.contains("filter-on"));
    assert.ok(button.classList.contains("kept-by-sync"));

    const link = b.root.querySelector(".side-link[data-status=blocked]");
    link.focus();
    assert.equal(b.update("repo=3F9A1B2C&type=task"), true);
    assert.equal(
      b.root.querySelector(".side-link[data-status=blocked]"),
      link,
      "the link is kept",
    );
    assert.equal(b.doc.activeElement, link);
    assert.equal(
      link.getAttribute("href"),
      "#/status/blocked?repo=3F9A1B2C&type=task",
    );
  } finally {
    b.done();
  }
});
