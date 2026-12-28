// Tests for live.js: the event stream's follower (open, reconnect, poll
// fallback, workspace change) and when a redraw is held for the user's edit.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  LIVE_TEXT,
  connect,
  EVERY,
  createFollower,
  editing,
  joinTouched,
  TOUCHED_MAX,
  touchedBy,
  trackDrag,
  trackPress,
} from "../../static/js/lib/live.js";
import { fakeDocument } from "../support/helpers.js";

// An EventSource stand-in: each instance is kept so a test can drive it.
function fakeEventSource() {
  const sources = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      this.closed = false;
      this.handlers = {};
      sources.push(this);
    }
    addEventListener(name, fn) {
      (this.handlers[name] ??= []).push(fn);
    }
    emit(name, data) {
      if (name === "ready") this.readyState = 1;
      for (const fn of this.handlers[name] ?? []) fn({ data });
    }
    drop() {
      this.readyState = 0;
      this.emit("error");
    }
    fail() {
      this.readyState = 2;
      this.emit("error");
    }
    close() {
      this.readyState = 2;
      this.closed = true;
    }
  }
  return {
    FakeEventSource,
    sources,
    open: () => sources.filter((s) => !s.closed),
  };
}

function setup(t, opts = {}) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const es = fakeEventSource();
  const doc = fakeDocument(opts.visibility);
  const changes = [];
  const statuses = [];
  const stop = connect({
    repo: "repo" in opts ? opts.repo : "3F9A1B2C",
    onChange: (c) => changes.push(c),
    onStatus: (s) => statuses.push(s),
    EventSourceImpl: es.FakeEventSource,
    doc,
    ...(opts.authorized && { authorized: opts.authorized }),
    ...(opts.keepHidden && { keepHidden: opts.keepHidden }),
  });
  return { es, doc, changes, statuses, stop };
}

const change = (kind, keys = []) =>
  JSON.stringify({ repo: "3F9A1B2C", kind, keys });

test("opens the repo's events stream", (t) => {
  const { es } = setup(t, { repo: "a/b" });
  assert.equal(es.sources.length, 1);
  assert.equal(es.sources[0].url, "/api/v1/repos/a%2Fb/events");
});

test("a null repo opens the every-repo events stream", (t) => {
  const { es } = setup(t, { repo: null });
  assert.deepEqual(
    es.sources.map((s) => s.url),
    ["/api/v1/events"],
  );
});

test("ready and change events refetch, debounced into one call", (t) => {
  const { es, changes, statuses } = setup(t);
  const s = es.sources[0];
  s.emit("ready", "{}");
  s.emit("change", change("cards", ["CO-3F9A1B2C-4"]));
  s.emit("change", change("rules"));
  assert.equal(changes.length, 0);
  t.mock.timers.tick(250);
  assert.deepEqual(changes, [
    {
      kinds: ["ready", "cards", "rules"],
      changes: [
        { kind: "ready", keys: [] },
        { kind: "cards", keys: ["CO-3F9A1B2C-4"] },
        { kind: "rules", keys: [] },
      ],
    },
  ]);
  s.emit("change", change("cards"));
  t.mock.timers.tick(250);
  assert.deepEqual(changes[1].kinds, ["cards"]);
  assert.deepEqual(statuses, ["connecting", "live"]);
});

test("a change the server marked complete says so, and only that one", (t) => {
  const { es, changes } = setup(t);
  const s = es.sources[0];
  const send = (data) =>
    s.emit("change", JSON.stringify({ repo: "3F9A1B2C", ...data }));
  send({ kind: "cards", keys: ["CO-3F9A1B2C-4"], complete: true });
  send({ kind: "cards", keys: ["CO-3F9A1B2C-5"] });
  send({ kind: "cards", keys: ["CO-3F9A1B2C-6"], complete: false });
  send({ kind: "cards", keys: ["CO-3F9A1B2C-7"], complete: "yes" });
  t.mock.timers.tick(250);
  assert.deepEqual(changes[0].changes, [
    { kind: "cards", keys: ["CO-3F9A1B2C-4"], complete: true },
    { kind: "cards", keys: ["CO-3F9A1B2C-5"] },
    { kind: "cards", keys: ["CO-3F9A1B2C-6"] },
    { kind: "cards", keys: ["CO-3F9A1B2C-7"] },
  ]);
});

const done = (...keys) => ({ kind: "cards", keys, complete: true });
const numbered = (n, from = 0) =>
  Array.from({ length: n }, (_, i) => `CO-3F9A1B2C-${from + i}`);

test("touchedBy names the cards of a burst of only complete cards changes", () => {
  assert.deepEqual(touchedBy([done("a")]), ["a"]);
  assert.deepEqual(touchedBy([done("a", "b"), done("b", "c")]), [
    "a",
    "b",
    "c",
  ]);
  assert.equal(touchedBy([done(...numbered(TOUCHED_MAX))]).length, TOUCHED_MAX);
  assert.equal(
    touchedBy([done(...numbered(30)), done(...numbered(30, 20))]).length,
    50,
    "keys named twice count once",
  );
});

test("touchedBy asks for everything on any other burst", () => {
  const everything = {
    "an empty burst": [],
    ready: [{ kind: "ready", keys: [] }],
    resync: [{ kind: "resync", keys: [] }],
    rules: [{ kind: "rules", keys: [] }],
    repos: [{ kind: "repos", keys: [] }],
    runs: [{ kind: "runs", keys: [] }],
    "cards without the flag": [{ kind: "cards", keys: ["a"] }],
    "cards with a flag that is not true": [
      { kind: "cards", keys: ["a"], complete: 1 },
    ],
    "complete cards that name none": [done()],
    "a complete change beside a ready": [
      done("a"),
      { kind: "ready", keys: [] },
    ],
    "a complete change beside one without the flag": [
      done("a"),
      { kind: "cards", keys: ["b"] },
    ],
    "a complete change of another kind": [
      { kind: "rules", keys: ["a"], complete: true },
    ],
    "more keys than the limit": [done(...numbered(TOUCHED_MAX + 1))],
    "more keys than the limit between them": [
      done(...numbered(30)),
      done(...numbered(30, 30)),
    ],
  };
  for (const [name, burst] of Object.entries(everything))
    assert.equal(touchedBy(burst), null, name);
});

test("joinTouched adds up what two sets of changes ask for", () => {
  assert.deepEqual(joinTouched([], []), []);
  assert.deepEqual(joinTouched([], ["a"]), ["a"]);
  assert.deepEqual(joinTouched(["a", "b"], ["b", "c"]), ["a", "b", "c"]);
  assert.equal(joinTouched(["a"], null), null);
  assert.equal(joinTouched(null, ["a"]), null);
  assert.equal(joinTouched(null, []), null);
  assert.equal(joinTouched(numbered(30), numbered(30, 30)), null);
  assert.equal(joinTouched(numbered(30), numbered(30, 20)).length, 50);
});

test("an unreadable change still refetches as a resync", (t) => {
  const { es, changes } = setup(t);
  es.sources[0].emit("change", "not json");
  t.mock.timers.tick(250);
  assert.deepEqual(changes, [
    { kinds: ["resync"], changes: [{ kind: "resync", keys: [] }] },
  ]);
});

test("a hidden tab closes the stream; showing it reopens and refetches", (t) => {
  const { es, doc, changes, statuses } = setup(t);
  doc.show("hidden");
  assert.equal(es.sources[0].closed, true);
  assert.equal(es.open().length, 0);
  assert.equal(statuses.at(-1), "paused");
  doc.show("visible");
  assert.equal(es.sources.length, 2);
  es.sources[1].emit("ready", "{}");
  t.mock.timers.tick(250);
  assert.deepEqual(
    changes.map((c) => c.kinds),
    [["ready"]],
  );
});

test("keepHidden keeps the stream open while hidden, still refetching", (t) => {
  let keep = true;
  const { es, doc, changes, statuses } = setup(t, { keepHidden: () => keep });
  es.sources[0].emit("ready", "{}");
  t.mock.timers.tick(250);
  doc.show("hidden");
  assert.equal(es.open().length, 1);
  assert.notEqual(statuses.at(-1), "paused");
  es.sources[0].emit("change", change("cards", ["CO-3F9A1B2C-1"]));
  t.mock.timers.tick(250);
  assert.equal(changes.length, 2);
  doc.show("visible");
  assert.equal(es.sources.length, 1, "no second stream on return");
  keep = false;
  doc.show("hidden");
  assert.equal(es.open().length, 0);
});

test("a tab hidden from the start opens no stream until shown", (t) => {
  const { es, doc, statuses } = setup(t, { visibility: "hidden" });
  assert.equal(es.sources.length, 0);
  assert.deepEqual(statuses, ["paused"]);
  doc.show("visible");
  assert.equal(es.open().length, 1);
});

test("a drop is left to the browser's own reconnect", (t) => {
  const { es, statuses } = setup(t);
  es.sources[0].emit("ready", "{}");
  es.sources[0].drop();
  assert.equal(statuses.at(-1), "reconnecting");
  t.mock.timers.tick(60000);
  assert.equal(es.sources.length, 1);
  es.sources[0].emit("ready", "{}");
  assert.equal(statuses.at(-1), "live");
});

test("a closed stream retries with backoff capped at 30s", (t) => {
  const { es } = setup(t);
  const gaps = [];
  for (let i = 0; i < 7; i++) {
    es.sources.at(-1).fail();
    const before = es.sources.length;
    let waited = 0;
    while (es.sources.length === before) {
      t.mock.timers.tick(1000);
      waited += 1000;
    }
    gaps.push(waited);
  }
  assert.deepEqual(gaps, [1000, 2000, 4000, 8000, 16000, 30000, 30000]);
  assert.equal(es.open().length, 1);
  // A successful connect resets the backoff.
  es.sources.at(-1).emit("ready", "{}");
  es.sources.at(-1).fail();
  const before = es.sources.length;
  t.mock.timers.tick(1000);
  assert.equal(es.sources.length, before + 1);
});

test("stop closes for good: no retry, no refetch, no visibility listener", (t) => {
  const { es, doc, changes, stop } = setup(t);
  es.sources[0].emit("change", change("cards"));
  stop();
  assert.equal(es.sources[0].closed, true);
  assert.equal(doc.listeners.size, 0);
  t.mock.timers.tick(60000);
  assert.equal(changes.length, 0);
  es.sources[0].emit("change", change("cards"));
  t.mock.timers.tick(250);
  assert.equal(changes.length, 0);
});

test("stop during a retry wait cancels the retry", (t) => {
  const { es, stop } = setup(t);
  es.sources[0].fail();
  stop();
  t.mock.timers.tick(60000);
  assert.equal(es.sources.length, 1);
});

test("a closed stream that answers 401 stops retrying, status null", async (t) => {
  const { es, doc, statuses, changes } = setup(t, {
    authorized: async () => false,
  });
  es.sources[0].emit("change", change("cards"));
  es.sources[0].fail();
  await Promise.resolve();
  await Promise.resolve();
  t.mock.timers.tick(60000);
  assert.equal(es.sources.length, 1);
  assert.equal(es.open().length, 0);
  assert.equal(statuses.at(-1), null);
  assert.equal(changes.length, 0);
  // Showing the tab again does not reopen it either.
  assert.equal(doc.listeners.size, 0);
});

test("a closed stream still authorized keeps its retry", async (t) => {
  let asked = 0;
  const { es, statuses } = setup(t, {
    authorized: async () => (asked++, true),
  });
  es.sources[0].fail();
  await Promise.resolve();
  t.mock.timers.tick(1000);
  assert.equal(asked, 1);
  assert.equal(es.sources.length, 2);
  assert.notEqual(statuses.at(-1), null);
});

test("a failed authorization check keeps the retry", async (t) => {
  const { es } = setup(t, {
    authorized: () => Promise.reject(new Error("offline")),
  });
  es.sources[0].fail();
  await Promise.resolve();
  t.mock.timers.tick(1000);
  assert.equal(es.sources.length, 2);
});

// A focused element: `field` says whether it is an input/textarea/select,
// `inside` lists the ancestors closest() finds ("dialog", "form", "form-ok").
function focused(field, inside = []) {
  const form = inside.includes("form-ok")
    ? { hasAttribute: (a) => a === "data-live-ok" }
    : inside.includes("form")
      ? { hasAttribute: () => false }
      : null;
  return {
    matches: () => field,
    closest: (sel) =>
      sel === "dialog[open]" ? (inside.includes("dialog") ? {} : null) : form,
  };
}

const docWith = (activeElement, dirty = false) => ({
  activeElement,
  querySelector: (sel) => (sel === "form[data-dirty]" && dirty ? {} : null),
});

test("editing: a focused field in a form or open dialog holds redraws", () => {
  assert.equal(editing(docWith(focused(true, ["form"]))), true);
  assert.equal(editing(docWith(focused(true, ["dialog"]))), true);
  assert.equal(editing(docWith(focused(true, ["dialog", "form-ok"]))), true);
});

test("editing: navigation controls do not hold redraws", () => {
  // The repo picker and filters sit outside any form.
  assert.equal(editing(docWith(focused(true))), false);
  assert.equal(editing(docWith(focused(true, ["form-ok"]))), false);
  assert.equal(editing(docWith(focused(false, ["form"]))), false);
  assert.equal(editing(docWith(null)), false);
});

test("editing: a form marked data-dirty holds redraws without focus", () => {
  assert.equal(editing(docWith(null, true)), true);
  assert.equal(editing(docWith(focused(true), true)), true);
});

function fakeTarget() {
  const handlers = {};
  return {
    addEventListener: (name, fn) => (handlers[name] ??= []).push(fn),
    removeEventListener: (name, fn) =>
      (handlers[name] = (handlers[name] ?? []).filter((f) => f !== fn)),
    fire: (name, e = {}) => (handlers[name] ?? []).forEach((fn) => fn(e)),
  };
}

test("trackDrag: true from dragstart until any end signal", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const doc = fakeTarget();
  const dragging = trackDrag(doc);
  assert.equal(dragging(), false);
  for (const end of ["dragend", "drop", "pointerup", "mouseup"]) {
    doc.fire("dragstart");
    assert.equal(dragging(), true);
    doc.fire(end);
    assert.equal(dragging(), false, end);
  }
});

test("trackDrag: a drag never reported as ended clears after the timeout", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const doc = fakeTarget();
  const dragging = trackDrag(doc, { timeoutMs: 10000 });
  doc.fire("dragstart");
  t.mock.timers.tick(9999);
  assert.equal(dragging(), true);
  t.mock.timers.tick(1);
  assert.equal(dragging(), false);
});

test("trackPress: a press lasts past its click, and every way it ends is told", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const doc = fakeTarget();
  let ends = 0;
  const press = trackPress(() => ends++, doc);
  doc.fire("pointerup");
  doc.fire("pointermove", { buttons: 0 });
  t.mock.timers.tick(0);
  assert.equal(ends, 0, "no press, no end");
  for (const [name, e] of [
    // A mouse's click runs with its release, so one without a click is over too.
    ["pointerup", { pointerType: "mouse" }],
    ["pointercancel"],
    ["dragstart"],
    // Let go outside the window: the pointer comes back with no button down.
    ["pointermove", { buttons: 0 }],
  ]) {
    ends = 0;
    doc.fire("pointerdown");
    doc.fire("pointermove", { buttons: 1 });
    t.mock.timers.tick(50);
    assert.equal(press.pressed(), true, name);
    doc.fire(name, e);
    assert.equal(press.pressed(), true, `${name}: its click is still to come`);
    t.mock.timers.tick(0);
    assert.deepEqual([press.pressed(), ends], [false, 1], name);
  }
});

test("trackPress: a tap lasts until its click, which comes in a later task", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const doc = fakeTarget();
  let ends = 0;
  const press = trackPress(() => ends++, doc);
  const tap = () => {
    doc.fire("pointerdown", { pointerType: "touch" });
    doc.fire("pointerup", { pointerType: "touch" });
  };
  tap();
  t.mock.timers.tick(100);
  assert.deepEqual([press.pressed(), ends], [true, 0], "its click is to come");
  doc.fire("click");
  assert.equal(press.pressed(), true, "the click runs first");
  t.mock.timers.tick(0);
  assert.deepEqual([press.pressed(), ends], [false, 1]);

  tap();
  t.mock.timers.tick(299);
  assert.equal(press.pressed(), true);
  t.mock.timers.tick(1);
  assert.deepEqual([press.pressed(), ends], [false, 2], "no click came");
  doc.fire("click");
  t.mock.timers.tick(0);
  assert.equal(ends, 2, "a click with no press ends nothing");
});

test("trackPress: a press never reported as ended ends after the timeout", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const doc = fakeTarget();
  let ends = 0;
  const press = trackPress(() => ends++, doc, { timeoutMs: 10000 });
  doc.fire("pointerdown");
  t.mock.timers.tick(9999);
  assert.equal(press.pressed(), true);
  t.mock.timers.tick(1);
  assert.deepEqual([press.pressed(), ends], [false, 1]);
  doc.fire("pointerdown");
  press.stop();
  doc.fire("pointerdown");
  t.mock.timers.tick(10000);
  assert.deepEqual([press.pressed(), ends], [false, 1], "stopped");
});

// An api stand-in whose listRepos calls resolve when the test says so, with
// the repos set at that moment; notify() fires the subscribers.
function followerApi(initial) {
  let repos = initial;
  const pending = [];
  const streams = [];
  const listeners = new Set();
  let workspace = null;
  const api = {
    workspace: () => workspace,
    setWorkspace: (slug) => (workspace = slug),
    listRepos: () =>
      new Promise((resolve) => pending.push(() => resolve(repos))),
    subscribe: (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    watch: (repo, opts) => {
      const s = { repo, workspace, opts, stopped: false };
      streams.push(s);
      return () => (s.stopped = true);
    },
  };
  const settle = async (i) => {
    pending[i]();
    await new Promise((r) => setImmediate(r));
  };
  const setRepos = (next) => (repos = next);
  const notify = (info) => listeners.forEach((fn) => fn(info));
  return { api, streams, settle, pending, setRepos, notify };
}

const pickFirst = (query, repos) =>
  (repos.find((r) => r.hash === query.get("repo")) ?? repos[0]).hash;
const at = (name, repo) => ({
  name,
  query: new URLSearchParams(repo ? { repo } : {}),
});
const ROUTES = ["board", "status", "settings"];
const REPOS = [{ hash: "AAAAAAAA" }, { hash: "BBBBBBBB" }];

test("follower: watches the repo a route shows, defaulting like the board", async () => {
  const { api, streams, settle } = followerApi(REPOS);
  const f = createFollower({ api, pickRepo: pickFirst, routes: ROUTES });
  f.follow(at("board"));
  await settle(0);
  assert.deepEqual(
    streams.map((s) => s.repo),
    ["AAAAAAAA"],
  );
  f.follow(at("status", "AAAAAAAA"));
  f.follow(at("board", "BBBBBBBB"));
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [
      ["AAAAAAAA", true],
      ["BBBBBBBB", false],
    ],
  );
});

test("follower: a newer route cancels a follow still loading repos", async () => {
  const { api, streams, settle } = followerApi(REPOS);
  const f = createFollower({ api, pickRepo: pickFirst, routes: ROUTES });
  f.follow(at("settings", "BBBBBBBB"));
  await settle(0);
  f.follow(at("board")); // waits on listRepos, would resolve to AAAAAAAA
  f.follow(at("board", "BBBBBBBB")); // already watched: must cancel the above
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [["BBBBBBBB", false]],
  );
});

test("follower: a workspace change reopens the every-repo stream", () => {
  const { api, streams } = followerApi(REPOS);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    wide: ["overview"],
  });
  f.follow(at("overview"));
  api.setWorkspace("acme");
  f.follow(at("overview"));
  f.follow(at("overview"));
  assert.deepEqual(
    streams.map((s) => [s.workspace, s.stopped]),
    [
      [null, true],
      ["acme", false],
    ],
  );
});

test("follower: a workspace change reopens a repo's stream", async () => {
  const { api, streams, settle } = followerApi(REPOS);
  const f = createFollower({ api, pickRepo: pickFirst, routes: ROUTES });
  f.follow(at("board", "AAAAAAAA"));
  await settle(0);
  api.setWorkspace("acme");
  f.follow(at("board", "AAAAAAAA"));
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.workspace, s.stopped]),
    [
      ["AAAAAAAA", null, true],
      ["AAAAAAAA", "acme", false],
    ],
  );
});

test("follower: a wide route watches every repo on one stream", async () => {
  const { api, streams, settle } = followerApi(REPOS);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    wide: ["overview"],
  });
  f.follow(at("overview"));
  f.follow(at("overview"));
  assert.equal(f.watching(), EVERY);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [[null, false]],
  );
  f.follow(at("board", "BBBBBBBB"));
  await settle(0);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [
      [null, true],
      ["BBBBBBBB", false],
    ],
  );
  f.follow(at("overview"));
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [
      [null, true],
      ["BBBBBBBB", true],
      [null, false],
    ],
  );
});

test("follower: other routes or no repos close the stream, status null", async () => {
  const statuses = [];
  const { api, streams, settle } = followerApi(REPOS);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    onStatus: (s) => statuses.push(s),
  });
  f.follow(at("board", "AAAAAAAA"));
  await settle(0);
  f.follow(at("authorize"));
  assert.equal(streams[0].stopped, true);
  assert.deepEqual(statuses, [null]);

  const empty = followerApi([]);
  const g = createFollower({
    api: empty.api,
    pickRepo: pickFirst,
    routes: ROUTES,
  });
  g.follow(at("board"));
  await empty.settle(0);
  assert.equal(empty.streams.length, 0);
  g.unwatch();
});

test("follower: repos appearing plus an api change opens one stream", async () => {
  const { api, streams, settle, pending, setRepos, notify } = followerApi([]);
  const f = createFollower({ api, pickRepo: pickFirst, routes: ROUTES });
  f.follow(at("board"));
  await settle(0);
  assert.equal(streams.length, 0);
  setRepos([{ hash: "AAAAAAAA" }]);
  notify();
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [["AAAAAAAA", false]],
  );
  notify();
  assert.equal(pending.length, 2);
  assert.equal(streams.length, 1);
});

test("follower: repos appearing without a notify are found by polling", async (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  const { api, streams, settle, pending, setRepos } = followerApi([]);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    pollMs: 100,
  });
  f.follow(at("status"));
  await settle(0);
  t.mock.timers.tick(100);
  await settle(1);
  assert.equal(streams.length, 0);
  setRepos([{ hash: "BBBBBBBB" }]);
  t.mock.timers.tick(100);
  await settle(2);
  assert.deepEqual(
    streams.map((s) => s.repo),
    ["BBBBBBBB"],
  );
  t.mock.timers.tick(1000);
  assert.equal(pending.length, 3);
  assert.equal(streams[0].opts.pollMs, undefined);
});

test("follower: a listRepos slower than pollMs is not cut short by polls", async (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  const { api, streams, settle, pending, setRepos, notify } = followerApi([]);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    pollMs: 100,
  });
  f.follow(at("board"));
  await settle(0);
  setRepos(REPOS);
  t.mock.timers.tick(100);
  t.mock.timers.tick(300);
  notify();
  assert.equal(pending.length, 2);
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [["AAAAAAAA", false]],
  );
});

test("follower: after unwatch() neither a notify nor a poll opens a stream", async (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  const { api, streams, settle, pending, setRepos, notify } = followerApi([]);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    pollMs: 100,
  });
  f.follow(at("board"));
  await settle(0);
  f.unwatch();
  setRepos(REPOS);
  notify();
  t.mock.timers.tick(1000);
  assert.equal(pending.length, 1);
  assert.equal(streams.length, 0);
});

test("follower: a route not followed then a notify opens no stream", async (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  const { api, streams, settle, pending, setRepos, notify } = followerApi([]);
  const f = createFollower({
    api,
    pickRepo: pickFirst,
    routes: ROUTES,
    pollMs: 100,
  });
  f.follow(at("board"));
  await settle(0);
  f.follow(at("card"));
  setRepos(REPOS);
  notify();
  t.mock.timers.tick(1000);
  assert.equal(pending.length, 1);
  assert.equal(streams.length, 0);
});

test("follower: a repos change moves a stream off a deleted repo", async () => {
  const { api, streams, settle, pending, setRepos, notify } =
    followerApi(REPOS);
  const f = createFollower({ api, pickRepo: pickFirst, routes: ROUTES });
  f.follow(at("board", "AAAAAAAA"));
  await settle(0);
  notify({ repos: false });
  assert.equal(pending.length, 1, "a card change lists no repos");
  notify({ repos: true });
  await settle(1);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [["AAAAAAAA", false]],
    "the repo is still there: the stream stays",
  );
  setRepos([{ hash: "BBBBBBBB" }]);
  notify({ repos: true });
  await settle(2);
  await settle(3);
  assert.deepEqual(
    streams.map((s) => [s.repo, s.stopped]),
    [
      ["AAAAAAAA", true],
      ["BBBBBBBB", false],
    ],
  );
  assert.equal(f.watching(), "BBBBBBBB");
});

test("every status has indicator text", () => {
  for (const s of ["connecting", "live", "reconnecting", "paused"])
    assert.equal(typeof LIVE_TEXT[s], "string");
});
