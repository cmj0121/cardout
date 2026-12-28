// Tests for app.js mount(): a new filter on the same workspace's board goes to
// the board on screen, which redraws in place, while a repo or workspace
// change, or a board that declines, still remounts; the dependency flow does
// the same. app.js runs against the fake DOM with the board view swapped for a
// recorder and the flow as it is.
import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { installDom } from "./support/fake-dom.js";
import { settleAll } from "./support/helpers.js";

const FAKE_BOARD = new URL("./support/fake-board.js", import.meta.url).href;

// Only app.js's own import of the board view is swapped; other views keep the real one.
registerHooks({
  resolve(specifier, context, next) {
    if (
      specifier === "./js/views/board.js" &&
      context.parentURL?.endsWith("/static/app.js")
    )
      return { url: FAKE_BOARD, shortCircuit: true };
    return next(specifier, context);
  },
});

const { doc } = installDom();
const app = doc.createElement("div");
app.id = "app";
const dialog = doc.createElement("dialog");
dialog.id = "dialog";
doc.body.append(app, dialog);

const hashListeners = [];
const win = globalThis.window;
win.addEventListener = (type, fn) =>
  type === "hashchange" && hashListeners.push(fn);
win.removeEventListener = () => {};
// Node has its own navigator and localStorage, which only a defined property replaces.
const define = (name, value) =>
  Object.defineProperty(globalThis, name, { value, configurable: true });
define("navigator", { languages: ["en"], language: "en" });
define("localStorage", {
  getItem: () => null,
  setItem: () => {},
  removeItem: () => {},
});
globalThis.location = {
  hash: "#/board?repo=AAAAAAAA",
  replace(hash) {
    this.hash = hash;
  },
};
globalThis.EventSource = class {
  addEventListener() {}
  close() {}
};
// With no repo the follower polls; its timer must not keep the test process alive.
const every = globalThis.setInterval;
globalThis.setInterval = (...args) => every(...args).unref();
// Each repository's cards: an epic and, under it, a card that waits on another.
const cardsOf = (repo) =>
  ["epic", "task", "task"].map((type, i) => ({
    id: i + 1,
    key: `CO-${repo}-${i + 1}`,
    repo,
    type,
    subject: `card ${i + 1}`,
    status: "queued",
    rank: i + 1,
    dependsOn: i === 2 ? [`CO-${repo}-2`] : [],
    parent: i === 2 ? `CO-${repo}-1` : null,
  }));
const json = (body) => ({
  ok: true,
  status: 200,
  json: async () => body,
  headers: { get: () => null },
});
globalThis.fetch = async (url) => {
  if (url.endsWith("/session")) return json({ authEnabled: false });
  if (url.endsWith("/version")) return json({ version: "1", commit: "c" });
  if (url.endsWith("/repos"))
    return json(["AAAAAAAA", "BBBBBBBB"].map((hash) => ({ hash, name: hash })));
  const cards = /\/repos\/(\w+)\/cards/.exec(url);
  return json(cards ? cardsOf(cards[1]) : []);
};

const board = (await import("./support/fake-board.js")).default;
await import("../static/app.js");

// The browser's hashchange: the hash moves, then app.js renders it.
async function navigate(hash) {
  location.hash = hash;
  for (const fn of hashListeners) fn();
  await settleAll();
}

const view = () => app.children.find((c) => c.className === "view");

test("a filter-only change goes to the board's update and keeps the view", async () => {
  await settleAll();
  assert.equal(board.renders.length, 1);
  board.answer = true;
  const before = view();
  await navigate("#/board?repo=AAAAAAAA&type=story");
  assert.equal(board.renders.length, 1);
  assert.equal(board.stops, 0);
  assert.equal(view(), before);
  assert.equal(board.updates.length, 1);
  assert.equal(board.updates[0].name, "board");
  assert.equal(board.updates[0].query.get("type"), "story");
});

test("a board that does not handle the change in place is remounted", async () => {
  board.answer = false;
  const before = view();
  await navigate("#/board?repo=BBBBBBBB");
  assert.equal(board.renders.length, 2);
  assert.equal(board.stops, 1);
  assert.notEqual(view(), before);
  assert.equal(
    board.renders[1].query.get("repo"),
    "BBBBBBBB",
    "the new board is drawn for the new repo",
  );
});

test("a workspace change remounts without asking the board", async () => {
  board.answer = true;
  const asked = board.updates.length;
  await navigate("#/w/other-team/board?repo=BBBBBBBB");
  assert.equal(board.updates.length, asked);
  assert.equal(board.renders.length, 3);
  assert.equal(board.renders[2].workspace, "other-team");
});

test("the flow takes a new parent in place and remounts for another repository", async () => {
  const outside = () => view().querySelectorAll(".flow-outside").length;
  const keys = () =>
    [...view().querySelectorAll(".flow-node")].map((el) => el.dataset.key);
  await navigate("#/deps?repo=AAAAAAAA");
  await settleAll();
  const before = view();
  assert.deepEqual(keys(), ["CO-AAAAAAAA-2", "CO-AAAAAAAA-3"]);
  assert.equal(outside(), 0);
  await navigate("#/deps?repo=AAAAAAAA&parent=CO-AAAAAAAA-1");
  assert.ok(view() === before);
  assert.equal(outside(), 1);
  await navigate("#/deps?repo=BBBBBBBB&parent=CO-AAAAAAAA-1");
  await settleAll();
  assert.ok(view() !== before);
  assert.deepEqual(keys(), ["CO-BBBBBBBB-2", "CO-BBBBBBBB-3"]);
  assert.equal(outside(), 0);
});

test("a repo= that names no repository remounts once a navigation, not in a loop", async () => {
  board.answer = false;
  await navigate("#/board?repo=AAAAAAAA");
  const renders = board.renders.length;
  await navigate("#/board?repo=DEADBEEF");
  await settleAll();
  assert.equal(board.renders.length, renders + 1);
  await navigate("#/board?repo=DEADBEEF");
  assert.equal(board.renders.length, renders + 1, "the same hash is kept");

  await navigate("#/deps?repo=AAAAAAAA");
  const before = view();
  await navigate("#/deps?repo=DEADBEEF");
  const after = view();
  assert.ok(after !== before);
  await settleAll();
  assert.ok(view() === after);
  assert.equal(location.hash, "#/deps?repo=DEADBEEF");
  assert.equal(after.querySelectorAll(".flow-node").length, 2);
});
