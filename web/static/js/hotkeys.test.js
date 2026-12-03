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
} from "./hotkeys.js";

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
  matches(sel) {
    return sel
      .split(",")
      .map((s) => s.trim().split(/[[:]/)[0])
      .some((tag) => tag && tag === this.tag && tag !== "");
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

const walk = (node, out = []) => {
  if (node instanceof Node) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
};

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
  return null;
};
doc.querySelectorAll = (sel) =>
  sel === "dialog[open]"
    ? walk(body).filter((n) => n.tag === "dialog" && n.open)
    : [];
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
    assert.match(d.keys, /^\S( \S)?$/, d.keys);
    assert.ok(d.scope === "global" || Array.isArray(d.scope), d.keys);
    assert.match(d.label, /^keys\./, d.keys);
    assert.equal(typeof d.run, "function", d.keys);
  }
  assert.deepEqual(
    HOTKEYS.map((d) => d.keys),
    ["?", "/", "n", "g b", "g o", "g s", "g x", "g l"],
  );
});

test("available keeps the global hotkeys and the route's own", () => {
  const keys = (name) => available(name).map((d) => d.keys);
  assert.deepEqual(
    keys("board"),
    HOTKEYS.map((d) => d.keys),
  );
  assert.deepEqual(keys("card"), ["?", "g b", "g o", "g s", "g x", "g l"]);
  assert.deepEqual(keys("status"), [
    "?",
    "n",
    "g b",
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
  for (const name of ["board", "card", "overview", "settings"]) {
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
  press("n");
  setRoute("overview");
  press("n");
  setRoute("card");
  press("n");
  assert.deepEqual(did, [["create"]]);
});

test("g then a letter goes to that view", () => {
  const { press, did } = setup("board");
  for (const k of ["b", "o", "s", "x", "l"]) {
    const lead = press("g");
    assert.ok(lead.defaultPrevented);
    press(k);
  }
  assert.deepEqual(did, [
    ["go", "#/board"],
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
