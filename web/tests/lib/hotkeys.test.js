// Tests for hotkeys.js: the registry, when a key fires and when it must not,
// and the guide that lists it.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  CHORD_MS,
  HOTKEYS,
  available,
  blocked,
  createHotkeys,
  openGuide,
  register,
} from "../../static/js/lib/hotkeys.js";
import { walker } from "../support/helpers.js";

// A DOM node with what the hotkeys and the guide touch.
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
      open: false,
    });
  }
  get classList() {
    return { contains: (c) => this.className.split(" ").includes(c) };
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
  addEventListener(type, fn, opts) {
    (this.listeners[type] ??= []).push({ fn, once: opts?.once });
  }
  removeEventListener(type, fn) {
    this.listeners[type] = (this.listeners[type] ?? []).filter(
      (l) => l.fn !== fn,
    );
  }
  dispatch(type, e = {}) {
    const ev = {
      type,
      target: this,
      defaultPrevented: false,
      stopped: false,
      preventDefault() {
        this.defaultPrevented = true;
      },
      stopPropagation() {
        this.stopped = true;
      },
      ...e,
    };
    for (let n = this; n && !ev.stopped; n = n.parentNode) {
      for (const l of [...(n.listeners[type] ?? [])]) {
        if (l.once) n.removeEventListener(type, l.fn);
        l.fn(ev);
      }
    }
    return ev;
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n instanceof Node) n.parentNode = this;
      this.children.push(n);
    }
  }
  replaceChildren(...nodes) {
    this.children = [];
    this.append(...nodes);
  }
  closest(sel) {
    for (let n = this; n; n = n.parentNode) if (n.matches?.(sel)) return n;
    return null;
  }
  // One or more simple selectors: a tag, classes and bare [attr]s; a part
  // with a pseudo-class never matches.
  matches(sel) {
    return sel.split(",").some((part) => {
      const m = /^([a-z]*)((?:\.[\w-]+)*)((?:\[[\w-]+\])*)$/.exec(part.trim());
      if (!m || !(m[1] || m[2] || m[3])) return false;
      const [, tag, cls, attrs] = m;
      const classes = this.className.split(" ");
      return (
        (!tag || tag === this.tag) &&
        cls
          .split(".")
          .slice(1)
          .every((c) => classes.includes(c)) &&
        [...attrs.matchAll(/\[([\w-]+)\]/g)].every(
          ([, a]) => a in this.attrs || (a === "hidden" && this.hidden),
        )
      );
    });
  }
  querySelector(sel) {
    return (
      walk(this)
        .slice(1)
        .find((n) => n.matches(sel)) ?? null
    );
  }
  click() {
    this.clicks = (this.clicks ?? 0) + 1;
  }
  focus() {
    doc.activeElement = this;
  }
  get isConnected() {
    return true;
  }
  showModal() {
    this.open = true;
  }
  close() {
    if (!this.open) return;
    this.open = false;
    this.dispatch("close");
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
}

const walk = walker(Node);

// The document: a body holding the dialogs, an optional open menu, and an
// event target of its own (keydown bubbles up to it from the body).
const doc = new Node("#document");
const body = new Node("body");
doc.append(body);
doc.activeElement = body;
doc.createElement = (tag) => new Node(tag);
doc.createElementNS = (_ns, tag) => new Node(tag);
doc.createTextNode = (text) => ({ text });
doc.querySelector = (sel) => {
  if (sel.startsWith("[aria-haspopup"))
    return (
      walk(body).find(
        (n) =>
          n.attrs["aria-haspopup"] === "menu" &&
          n.attrs["aria-expanded"] === "true",
      ) ?? null
    );
  if (sel === ".board-search-input")
    return walk(body).find((n) => n.className === sel.slice(1)) ?? null;
  if (sel === ".card-modal[open] .comment-button")
    return (
      walk(body).find(
        (n) =>
          n.matches(".comment-button") &&
          n.parentNode?.closest(".card-modal")?.open,
      ) ?? null
    );
  return null;
};
doc.querySelectorAll = (sel) => {
  if (sel === "dialog[open]")
    return walk(body).filter((n) => n.tag === "dialog" && n.open);
  if (sel === ".board .board-card")
    return walk(body).filter(
      (n) => n.matches(".board-card") && n.parentNode?.closest(".board"),
    );
  return [];
};
globalThis.document = doc;
for (const n of [doc, body]) n.ownerDocument = doc;

function fresh() {
  body.children = [];
  doc.listeners = {};
  doc.activeElement = body;
  const card = new Node("dialog");
  card.className = "card-modal";
  const action = new Node("dialog");
  action.attrs.id = "dialog";
  const guide = new Node("dialog");
  guide.attrs.id = "guide";
  guide.ownerDocument = doc;
  body.append(card, action, guide);
  return { card, action, guide };
}

// Installs the hotkeys on route `name` → what they did, and press(key, opts).
function setup(name = "board", { now = () => 0 } = {}) {
  const dialogs = fresh();
  const did = [];
  const env = {
    go: (hash) => did.push(["go", hash]),
    href: (view) => `#/${view}`,
    create: () => did.push(["create"]),
    help: () => openGuide(dialogs.guide, { route: name }),
  };
  let route = name;
  const keys = createHotkeys({ doc, route: () => route, env, now });
  const press = (key, opts = {}) =>
    (opts.target ?? body).dispatch("keydown", { key, ...opts });
  return {
    ...dialogs,
    did,
    keys,
    press,
    setRoute: (r) => (route = r),
  };
}

test("every built-in hotkey has keys, a scope, a label and a run", () => {
  for (const d of HOTKEYS) {
    assert.match(d.keys, /^(\S|Enter)( \S)?$/, d.keys);
    assert.ok(d.scope === "global" || Array.isArray(d.scope), d.keys);
    assert.match(d.label, /^keys\./, d.keys);
    assert.equal(typeof d.run, "function", d.keys);
  }
  assert.deepEqual(
    HOTKEYS.map((d) => d.keys),
    [
      "?",
      "/",
      "n",
      "j",
      "k",
      "Enter",
      "c",
      "g b",
      "g d",
      "g o",
      "g s",
      "g x",
      "g l",
    ],
  );
});

test("available keeps the global hotkeys and the route's own", () => {
  const keys = (name) => available(name).map((d) => d.keys);
  assert.deepEqual(keys("board"), [
    "?",
    "/",
    "n",
    "j",
    "k",
    "Enter",
    "g b",
    "g d",
    "g o",
    "g s",
    "g x",
    "g l",
  ]);
  assert.deepEqual(keys("card"), [
    "?",
    "c",
    "g b",
    "g d",
    "g o",
    "g s",
    "g x",
    "g l",
  ]);
  assert.deepEqual(keys("status"), [
    "?",
    "n",
    "g b",
    "g d",
    "g o",
    "g s",
    "g x",
    "g l",
  ]);
});

test("register adds a hotkey to its scope until it is taken out", () => {
  const def = { keys: "e", scope: ["card"], label: "keys.help", run() {} };
  const drop = register(def);
  assert.ok(available("card").includes(def));
  assert.ok(!available("board").includes(def));
  drop();
  drop();
  assert.ok(!available("card").includes(def));
});

test("the guide lists exactly the route's hotkeys from the registry", () => {
  for (const name of ["board", "deps", "card", "overview", "settings"]) {
    const { guide, press } = setup(name);
    const ev = press("?", { shiftKey: true });
    assert.ok(ev.defaultPrevented);
    assert.equal(guide.open, true, name);
    const rows = walk(guide).filter((n) => n.className === "guide-row");
    assert.deepEqual(
      rows.map((r) =>
        walk(r.children[0])
          .filter((n) => n.tag === "kbd")
          .map((k) => k.textContent)
          .join(" "),
      ),
      available(name).map((d) => d.keys),
      name,
    );
    assert.equal(rows.length, available(name).length);
    assert.equal(guide.attrs["aria-labelledby"], "guide-title");
  }
});

test("a guide already open is left as it is", () => {
  const { guide } = setup();
  openGuide(guide, { route: "board" });
  const first = guide.children[0];
  openGuide(guide, { route: "board" });
  assert.equal(guide.children[0], first);
});

test("the guide's close button closes it and focus goes back", () => {
  const { guide } = setup();
  const opener = new Node("button");
  body.append(opener);
  openGuide(guide, { route: "board", opener });
  const close = walk(guide).find((n) => n.className.includes("guide-close"));
  close.dispatch("click");
  assert.equal(guide.open, false);
  assert.equal(doc.activeElement, opener);
});

test("/ focuses the board search, and ? does not", () => {
  const { press, did, guide } = setup("board");
  const search = new Node("input");
  search.className = "board-search-input";
  body.append(search);
  press("?", { shiftKey: true });
  assert.notEqual(doc.activeElement, search);
  guide.close();
  const ev = press("/");
  assert.ok(ev.defaultPrevented);
  assert.equal(doc.activeElement, search);
  assert.deepEqual(did, []);
});

test("/ on a route without a search box does nothing", () => {
  const { press, setRoute } = setup("board");
  press("/");
  setRoute("overview");
  const ev = press("/");
  assert.equal(ev.defaultPrevented, false);
});

test("n opens New card on a repo's views only", () => {
  const { press, did, setRoute } = setup("board");
  for (const name of ["board", "deps", "status", "settings"]) {
    setRoute(name);
    press("n");
    assert.deepEqual(did.splice(0), [["create"]], name);
  }
  for (const name of ["overview", "card"]) {
    setRoute(name);
    press("n");
    assert.deepEqual(did, [], name);
  }
});

test("g then a letter goes to that view", () => {
  const { press, did } = setup("board");
  for (const k of ["b", "d", "o", "s", "x", "l"]) {
    const lead = press("g");
    assert.ok(lead.defaultPrevented);
    press(k);
  }
  assert.deepEqual(did, [
    ["go", "#/board"],
    ["go", "#/deps"],
    ["go", "#/overview"],
    ["go", "#/settings"],
    ["go", "#/blocked"],
    ["go", "#/closed"],
  ]);
});

test("a g chord times out, and Shift between its keys is ignored", () => {
  let clock = 0;
  const { press, did } = setup("board", { now: () => clock });
  press("g");
  press("Shift", { shiftKey: true });
  clock = CHORD_MS + 1;
  press("b");
  assert.deepEqual(did, []);
  press("g");
  clock += CHORD_MS;
  press("b");
  assert.deepEqual(did, [["go", "#/board"]]);
});

test("an unknown second key ends the chord; a lone key still works", () => {
  const { press, did, guide } = setup("board");
  press("g");
  press("z");
  press("b");
  assert.deepEqual(did, []);
  press("g");
  press("n");
  assert.deepEqual(did, [["create"]]);
  press("g");
  press("?", { shiftKey: true });
  assert.equal(guide.open, true);
});

test("no hotkey fires while typing, composing or with a modifier", () => {
  const { press, did } = setup("board");
  const field = new Node("textarea");
  const inField = new Node("span");
  field.append(inField);
  const rich = new Node("div");
  rich.isContentEditable = true;
  body.append(field, rich);
  for (const target of [field, inField, rich, new Node("input")]) {
    if (!target.parentNode) body.append(target);
    press("n", { target });
  }
  press("n", { isComposing: true });
  press("n", { keyCode: 229 });
  for (const mod of ["altKey", "ctrlKey", "metaKey"]) {
    press("n", { [mod]: true });
    press("g", { [mod]: true });
    press("b");
  }
  press("n", { defaultPrevented: true });
  assert.deepEqual(did, []);
});

test("no hotkey fires while a menu is open", () => {
  const { press, did } = setup("board");
  const trigger = new Node("button");
  trigger.setAttribute("aria-haspopup", "menu");
  trigger.setAttribute("aria-expanded", "true");
  body.append(trigger);
  press("n");
  press("g");
  press("b");
  trigger.setAttribute("aria-expanded", "false");
  press("n");
  assert.deepEqual(did, [["create"]]);
});

test("over the card modal, ? and g b work", () => {
  const { press, did, card, guide } = setup("card");
  card.showModal();
  press("g");
  press("b");
  assert.deepEqual(did, [["go", "#/board"]]);
  press("?", { shiftKey: true });
  assert.equal(guide.open, true);
  assert.equal(card.open, true);
});

test("an open #dialog or #guide blocks every hotkey", () => {
  for (const which of ["action", "guide"]) {
    const ctx = setup("card");
    ctx.card.showModal();
    ctx[which].showModal();
    ctx.press("g");
    ctx.press("b");
    ctx.press("?", { shiftKey: true });
    assert.deepEqual(ctx.did, [], which);
    if (which === "action") assert.equal(ctx.guide.open, false);
    assert.equal(blocked({ key: "n", target: body }, doc), true, which);
  }
});

test("one Escape on the guide over the card modal closes only the guide", () => {
  const { press, card, guide } = setup("card");
  card.showModal();
  press("?", { shiftKey: true });
  assert.equal(guide.open, true);
  let cancelled = 0;
  card.addEventListener("keydown", () => cancelled++);
  doc.addEventListener("keydown", () => cancelled++);
  const ev = guide.dispatch("keydown", { key: "Escape" });
  assert.ok(ev.defaultPrevented);
  assert.equal(guide.open, false);
  assert.equal(card.open, true);
  assert.equal(cancelled, 0);
  guide.dispatch("keydown", { key: "a" });
  assert.equal(card.open, true);
});

test("Escape is left to the dialogs and menus", () => {
  const { press, did } = setup("board");
  const ev = press("Escape");
  assert.equal(ev.defaultPrevented, false);
  assert.deepEqual(did, []);
});

test("no hotkey fires while route() is null, and stop() removes them", () => {
  const { press, did, setRoute, keys } = setup("board");
  setRoute(null);
  press("n");
  setRoute("board");
  keys.stop();
  press("n");
  assert.deepEqual(did, []);
});

// A board of piles, each a list of tiles → { board, piles, tiles }. A tile
// holds its subject link, a focusable mark and its menu button.
function boardOf(columns, { single = false } = {}) {
  const board = new Node("div");
  board.className = single ? "board board-single" : "board";
  const tiles = {};
  const piles = columns.map((keys, i) => {
    const pile = new Node("section");
    pile.className = i === 0 ? "pile is-current" : "pile";
    const list = new Node("ol");
    pile.append(list);
    for (const key of keys) {
      const tile = new Node("li");
      tile.className = "board-card";
      tile.dataset.key = key;
      const link = new Node("a");
      link.className = "card-subject";
      link.setAttribute("href", `#/card/${key}`);
      const mark = new Node("span");
      mark.className = "wait-mark";
      const button = new Node("button");
      button.className = "tile-menu-button";
      tile.append(link, mark, button);
      list.append(tile);
      tiles[key] = { tile, link, mark, button };
    }
    board.append(pile);
    return pile;
  });
  body.append(board);
  return { board, piles, tiles };
}

const focusedKey = () =>
  doc.activeElement.closest?.(".board-card")?.dataset.key;

test("j and k walk the tiles column by column and stop at either end", () => {
  const { press } = setup("board");
  const { tiles } = boardOf([["A1", "A2"], [], ["C1"]]);
  const seen = [];
  for (const key of ["j", "j", "j", "j"]) {
    assert.ok(press(key).defaultPrevented, key);
    seen.push(focusedKey());
  }
  for (const key of ["k", "k", "k"]) {
    press(key);
    seen.push(focusedKey());
  }
  assert.deepEqual(seen, ["A1", "A2", "C1", "C1", "A2", "A1", "A1"]);
  assert.equal(doc.activeElement, tiles.A1.link, "focus lands on the subject");
  // From a control inside a tile, j moves on from that tile.
  tiles.A2.button.focus();
  press("j", { target: tiles.A2.button });
  assert.equal(focusedKey(), "C1");
});

test("from outside every tile, j starts at the first and k at the last", () => {
  const { press } = setup("board");
  boardOf([["A1"], ["B1", "B2"]]);
  press("k");
  assert.equal(focusedKey(), "B2");
  doc.activeElement = body;
  press("j");
  assert.equal(focusedKey(), "A1");
});

test("j and k skip hidden tiles and, on a narrow board, other columns", () => {
  const { press } = setup("board");
  const { tiles, piles } = boardOf([["A1", "A2", "A3"], ["B1"]]);
  tiles.A2.tile.hidden = true;
  piles[1].setAttribute("hidden", "");
  press("j");
  press("j");
  press("j");
  assert.equal(focusedKey(), "A3");
  body.children = [];
  boardOf([["A1"], ["B1"]], { single: true });
  doc.activeElement = body;
  press("j");
  press("j");
  assert.equal(focusedKey(), "A1", "B1's column is not on show");
});

test("j, k and Enter on a board without tiles do nothing", () => {
  const { press, did } = setup("board");
  boardOf([[], []]);
  assert.ok(press("j").defaultPrevented);
  assert.equal(doc.activeElement, body);
  assert.equal(press("Enter").defaultPrevented, false);
  assert.deepEqual(did, []);
});

test("Enter opens the focused tile's card, but leaves links and buttons alone", () => {
  const { press, did } = setup("board");
  const { tiles } = boardOf([["A1"]]);
  tiles.A1.mark.focus();
  assert.ok(press("Enter", { target: tiles.A1.mark }).defaultPrevented);
  assert.deepEqual(did, [["go", "#/card/A1"]]);
  for (const el of [tiles.A1.link, tiles.A1.button, body]) {
    el.focus();
    const ev = press("Enter", { target: el });
    assert.equal(ev.defaultPrevented, false, el.tag);
  }
  assert.equal(did.length, 1);
  // A tile with no subject link has nothing to open.
  tiles.A1.tile.children = [tiles.A1.mark];
  tiles.A1.mark.focus();
  assert.equal(
    press("Enter", { target: tiles.A1.mark }).defaultPrevented,
    false,
  );
});

test("j, k and Enter work on the board only, and never with Alt", () => {
  const { press, did, setRoute } = setup("card");
  boardOf([["A1"]]);
  press("j");
  assert.equal(doc.activeElement, body, "the card modal is on top");
  setRoute("board");
  for (const key of ["j", "k", "ArrowDown", "ArrowUp"])
    assert.equal(press(key, { altKey: true }).defaultPrevented, false, key);
  assert.equal(doc.activeElement, body);
  assert.deepEqual(did, []);
});

test("c in the card modal presses its Comment button", () => {
  const { press, card, setRoute } = setup("card");
  const comment = new Node("button");
  comment.className = "icon-button-primary comment-button";
  card.append(comment);
  card.showModal();
  assert.ok(press("c").defaultPrevented);
  assert.equal(comment.clicks, 1);
  // While editing the foot has no Comment button: c is left alone.
  card.children = [];
  assert.equal(press("c").defaultPrevented, false);
  card.append(comment);
  setRoute("board");
  press("c");
  assert.equal(comment.clicks, 1, "c is the card modal's only");
});
