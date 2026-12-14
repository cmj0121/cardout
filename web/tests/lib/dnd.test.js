// Tests for dnd.js: reordering a list and carrying a card between lists by
// drag, keyboard and move buttons, on fake nodes.
import { afterEach, before, test } from "node:test";
import assert from "node:assert/strict";

import {
  afterCarry,
  carrying,
  dropTarget,
  enableDrag,
  enableDropZone,
  enableReorder,
  slotTarget,
  stepTarget,
} from "../../static/js/lib/dnd.js";

const keys = ["A", "B", "C"];

test("stepTarget moves before the previous or after the next key", () => {
  assert.deepEqual(stepTarget(keys, "B", -1), { before: "A" });
  assert.deepEqual(stepTarget(keys, "B", 1), { after: "C" });
  assert.deepEqual(stepTarget(keys, "C", -1), { before: "B" });
});

test("stepTarget is null at either end or for an unknown key", () => {
  assert.equal(stepTarget(keys, "A", -1), null);
  assert.equal(stepTarget(keys, "C", 1), null);
  assert.equal(stepTarget(keys, "Z", 1), null);
});

test("dropTarget places the card before or after the card it lands on", () => {
  assert.deepEqual(dropTarget(keys, "A", "C", "before"), { before: "C" });
  assert.deepEqual(dropTarget(keys, "A", "C", "after"), { after: "C" });
  assert.deepEqual(dropTarget(keys, "C", "A", "before"), { before: "A" });
});

test("dropTarget is null when the order would not change", () => {
  assert.equal(dropTarget(keys, "B", "B", "before"), null);
  assert.equal(dropTarget(keys, "A", "B", "before"), null);
  assert.equal(dropTarget(keys, "C", "B", "after"), null);
  assert.equal(dropTarget(keys, "Z", "A", "before"), null);
  assert.equal(dropTarget(keys, "A", "Z", "before"), null);
});

test("dropTarget on empty list space moves the card to the end", () => {
  assert.deepEqual(dropTarget(keys, "A", null), { after: "C" });
  assert.equal(dropTarget(keys, "C", null), null);
});

// Minimal DOM for enableReorder: a list of items stacked 50px apart, 40px tall.
class FakeEl {
  constructor(tag) {
    this.tag = tag;
    this.parent = null;
    this.children = [];
    this.dataset = {};
    this.attrs = {};
    this.listeners = {};
    this.box = { top: 0, height: 0 };
    this.style = { setProperty: (k, v) => (this.attrs[k] = v) };
    const set = new Set();
    this.classList = {
      add: (...c) => c.forEach((x) => set.add(x)),
      remove: (...c) => c.forEach((x) => set.delete(x)),
      contains: (c) => set.has(c),
    };
  }
  get parentElement() {
    return this.parent;
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  getBoundingClientRect() {
    return { ...this.box, bottom: this.box.top + this.box.height };
  }
  closest(sel) {
    const name = { "[data-key]": "key", "[data-move]": "move" }[sel];
    if (!name) throw new Error(`unsupported ${sel}`);
    for (let el = this; el; el = el.parent) if (el.dataset[name]) return el;
    return null;
  }
  remove() {
    if (!this.parent) return;
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
  insert(node, at) {
    node.remove();
    node.parent = this;
    this.children.splice(at, 0, node);
  }
  append(node) {
    this.insert(node, this.children.length);
  }
  before(node) {
    node.remove();
    this.parent.insert(node, this.parent.children.indexOf(this));
  }
  after(node) {
    node.remove();
    this.parent.insert(node, this.parent.children.indexOf(this) + 1);
  }
  contains(node) {
    for (let el = node; el; el = el.parent) if (el === this) return true;
    return false;
  }
  querySelectorAll(sel) {
    if (sel === "[data-drag-keep]")
      return this.children.flatMap((c) => [
        ...(c.dataset.dragKeep !== undefined ? [c] : []),
        ...c.querySelectorAll(sel),
      ]);
    if (sel !== ":scope > [data-key]") throw new Error(`unsupported ${sel}`);
    return this.children.filter((c) => c.dataset.key);
  }
  querySelector(sel) {
    const key = /^:scope > \[data-key="(.+)"\]$/.exec(sel)?.[1];
    if (!key) throw new Error(`unsupported ${sel}`);
    return this.children.find((c) => c.dataset.key === key) ?? null;
  }
  addEventListener(type, fn) {
    (this.listeners[type] ??= []).push(fn);
  }
  removeEventListener(type, fn) {
    this.listeners[type] = this.listeners[type].filter((f) => f !== fn);
  }
  fire(type, e) {
    for (const fn of this.listeners[type] ?? []) fn(e);
  }
}

before(() => {
  globalThis.Element = FakeEl;
  const doc = new FakeEl("document");
  doc.createElement = (tag) => new FakeEl(tag);
  globalThis.document = doc;
  globalThis.requestAnimationFrame = (fn) => fn();
});

// The drag's data, as the browser keeps it from dragstart to drop.
let dragData = "";
const event = (target, clientY = 0, extra = {}) => ({
  target,
  clientY,
  dataTransfer: {
    setData: (_, v) => (dragData = v),
    getData: () => dragData,
  },
  preventDefault() {},
  ...extra,
});

// Every test's drags end, so no carry leaks into the next test.
const made = [];
afterEach(() => {
  for (const { list, off } of made.splice(0)) {
    list.fire("dragend", event(list));
    off();
  }
  dragData = "";
});

function setup(keys = ["A", "B", "C"], opts = {}) {
  const list = new FakeEl("ol");
  const items = keys.map((key, i) => {
    const li = new FakeEl("li");
    li.dataset.key = key;
    li.box = { top: i * 50, height: 40 };
    list.append(li);
    return li;
  });
  const moves = [];
  const drops = [];
  const off = enableReorder(list, {
    onMove: (...args) => moves.push(args),
    onDrop: (...args) => drops.push(args),
    ...opts,
  });
  const fire = (type, target, clientY = 0, extra = {}) => {
    const e = event(target, clientY, extra);
    let prevented = false;
    e.preventDefault = () => (prevented = true);
    list.fire(type, e);
    return { prevented, dropEffect: e.dataTransfer.dropEffect };
  };
  const order = () =>
    list.children.map((c) => c.dataset.key ?? (c.className && "slot"));
  made.push({ list, off });
  return { list, items, moves, drops, fire, order, off };
}

test("dragging fades the source and highlights the list", () => {
  const { list, items, fire } = setup();
  fire("dragstart", items[0]);
  assert.ok(items[0].classList.contains("dragging"));
  fire("dragover", items[2], 145);
  assert.ok(list.classList.contains("drag-over"));
});

test("dragover shows a slot only where the order would change", () => {
  const { items, fire, order } = setup();
  fire("dragstart", items[0]);
  fire("dragover", items[1], 60); // upper half of B: A stays first
  assert.deepEqual(order(), ["A", "B", "C"]);
  fire("dragover", items[1], 85); // lower half of B
  assert.deepEqual(order(), ["A", "B", "slot", "C"]);
  fire("dragover", items[0], 20); // back over the source
  assert.deepEqual(order(), ["A", "B", "C"]);
});

test("dragover in a gap uses the nearest item, below all goes to the end", () => {
  const { list, items, fire, order } = setup();
  fire("dragstart", items[0]);
  fire("dragover", list, 95); // gap between B (50-90) and C (100-140)
  assert.deepEqual(order(), ["A", "B", "slot", "C"]);
  fire("dragover", list, 200);
  assert.deepEqual(order(), ["A", "B", "C", "slot"]);
});

test("drop moves to the slot's target and resets the drag state", () => {
  const { list, items, moves, fire, order } = setup();
  fire("dragstart", items[0]);
  fire("dragover", items[2], 130);
  const slot = list.children[3];
  fire("drop", slot);
  assert.deepEqual(moves, [["A", { after: "C" }, null]]);
  assert.deepEqual(order(), ["A", "B", "C"]);
  assert.ok(!list.classList.contains("drag-over"));
  assert.ok(!items[0].classList.contains("dragging"));
});

test("drop without a changed position does not move", () => {
  const { items, moves, fire } = setup();
  fire("dragstart", items[1]);
  fire("dragover", items[0], 35); // lower half of A: right before B already
  fire("drop", items[0], 35);
  assert.deepEqual(moves, []);
});

test("dragend cancels: slot, highlight and fade are cleared", () => {
  const { list, items, moves, fire, order } = setup();
  fire("dragstart", items[2]);
  fire("dragover", items[0], 10);
  assert.deepEqual(order(), ["slot", "A", "B", "C"]);
  fire("dragend", items[2]);
  assert.deepEqual(order(), ["A", "B", "C"]);
  assert.ok(!list.classList.contains("drag-over"));
  assert.ok(!items[2].classList.contains("dragging"));
  assert.deepEqual(moves, []);
});

test("move buttons and Alt+arrows step one place and pass the button", () => {
  const { items, moves, fire } = setup();
  const up = new FakeEl("button");
  up.dataset.move = "up";
  items[1].append(up);
  fire("click", up);
  fire("keydown", items[1], 0, { altKey: true, key: "ArrowDown" });
  assert.deepEqual(moves, [
    ["B", { before: "A" }, up],
    ["B", { after: "C" }, null],
  ]);
});

test("Alt+left and right ask to carry the item to the list on that side", () => {
  const crosses = [];
  const { items, moves, fire } = setup(undefined, {
    onCross: (...args) => crosses.push(args),
  });
  const left = fire("keydown", items[1], 0, { altKey: true, key: "ArrowLeft" });
  const right = fire("keydown", items[2], 0, {
    altKey: true,
    key: "ArrowRight",
  });
  assert.deepEqual(crosses, [
    ["B", -1],
    ["C", 1],
  ]);
  assert.ok(left.prevented && right.prevented);
  assert.deepEqual(moves, []);
});

test("Alt+left and right do nothing without onCross or without Alt", () => {
  const crosses = [];
  const plain = setup();
  const off = plain.fire("keydown", plain.items[0], 0, {
    altKey: true,
    key: "ArrowRight",
  });
  assert.ok(!off.prevented);
  const { items, fire } = setup(["X"], {
    onCross: (...args) => crosses.push(args),
  });
  const bare = fire("keydown", items[0], 0, { key: "ArrowLeft" });
  assert.ok(!bare.prevented);
  assert.deepEqual(crosses, []);
});

// Each status column is its own list, so no card (derived epic/story
// included) changes status by drag-and-drop.
test("a card dragged into another list neither shows a slot nor moves", () => {
  const from = setup(["E1", "E2"]);
  const to = setup(["T1", "T2"]);
  from.fire("dragstart", from.items[0]);
  to.fire("dragover", to.items[1], 85);
  to.fire("drop", to.items[1], 85);
  assert.deepEqual(to.order(), ["T1", "T2"]);
  assert.ok(!to.list.classList.contains("drag-over"));
  assert.deepEqual(from.moves, []);
  assert.deepEqual(to.moves, []);
});

test("slotTarget lands before or after an item, else after the last", () => {
  assert.deepEqual(slotTarget(keys, "B", "before"), { before: "B" });
  assert.deepEqual(slotTarget(keys, "B", "after"), { after: "B" });
  assert.deepEqual(slotTarget(keys, null), { after: "C" });
  assert.equal(slotTarget([], null), null);
});

test("a drag marks the lists that accept the card and those that refuse it", () => {
  const from = setup(["E1"]);
  const yes = setup(["T1"], { accepts: (k) => k === "E1" });
  const no = setup(["P1"]);
  from.fire("dragstart", from.items[0]);
  assert.ok(yes.list.classList.contains("drop-ok"));
  assert.ok(no.list.classList.contains("drop-no"));
  assert.ok(!from.list.classList.contains("drop-ok"), "not its own list");
  assert.ok(!from.list.classList.contains("drop-no"));
  from.fire("dragend", from.items[0]);
  for (const s of [yes, no])
    assert.ok(
      !s.list.classList.contains("drop-ok") &&
        !s.list.classList.contains("drop-no"),
    );
  [from, yes, no].forEach((s) => s.off());
});

test("a refusing list shows no drop and never takes the card", () => {
  const from = setup(["E1"]);
  const to = setup(["T1", "T2"], { accepts: () => false });
  from.fire("dragstart", from.items[0]);
  const over = to.fire("dragover", to.items[1], 85);
  assert.equal(over.prevented, false);
  assert.equal(over.dropEffect, "none");
  to.fire("drop", to.items[1], 85);
  assert.deepEqual(to.order(), ["T1", "T2"]);
  assert.deepEqual(to.drops, []);
  [from, to].forEach((s) => s.off());
});

test("an accepting list shows a slot and drops at its position", () => {
  const from = setup(["E1"]);
  const to = setup(["T1", "T2"], { accepts: () => true });
  from.fire("dragstart", from.items[0]);
  const over = to.fire("dragover", to.items[0], 35); // lower half of T1
  assert.equal(over.prevented, true);
  assert.equal(over.dropEffect, "move");
  assert.deepEqual(to.order(), ["T1", "slot", "T2"]);
  assert.ok(to.list.classList.contains("drag-over"));
  to.fire("drop", to.list.children[1]);
  assert.deepEqual(to.drops, [["E1", { after: "T1" }]]);
  assert.deepEqual(to.order(), ["T1", "T2"]);
  assert.ok(!to.list.classList.contains("drag-over"));
  assert.deepEqual(from.moves, []);
  [from, to].forEach((s) => s.off());
});

test("an accepting empty list drops with no target", () => {
  const from = setup(["E1"]);
  const to = setup([], { accepts: () => true });
  from.fire("dragstart", from.items[0]);
  to.fire("dragover", to.list, 10);
  assert.deepEqual(to.order(), ["slot"]);
  to.fire("drop", to.list.children[0]);
  assert.deepEqual(to.drops, [["E1", null]]);
  [from, to].forEach((s) => s.off());
});

test("leaving an accepting list removes its slot and highlight", () => {
  const from = setup(["E1"]);
  const to = setup(["T1"], { accepts: () => true });
  from.fire("dragstart", from.items[0]);
  to.fire("dragover", to.items[0], 35);
  to.fire("dragleave", to.items[0], 0, { relatedTarget: null });
  assert.deepEqual(to.order(), ["T1"]);
  assert.ok(!to.list.classList.contains("drag-over"));
  [from, to].forEach((s) => s.off());
});

test("a drop zone takes only the cards it accepts", () => {
  const from = setup(["E1", "E2"]);
  const zone = new FakeEl("a");
  const got = [];
  const off = enableDropZone(zone, {
    accepts: (k) => k === "E1",
    onDrop: (k) => got.push(k),
  });
  const fire = (type) => {
    const e = event(zone);
    let prevented = false;
    e.preventDefault = () => (prevented = true);
    zone.fire(type, e);
    return { prevented, dropEffect: e.dataTransfer.dropEffect };
  };
  from.fire("dragstart", from.items[1]);
  assert.ok(zone.classList.contains("drop-no"));
  assert.equal(fire("dragover").dropEffect, "none");
  fire("drop");
  from.fire("dragend", from.items[1]);
  from.fire("dragstart", from.items[0]);
  assert.ok(zone.classList.contains("drop-ok"));
  assert.equal(fire("dragover").prevented, true);
  assert.ok(zone.classList.contains("drag-over"));
  fire("drop");
  assert.deepEqual(got, ["E1"]);
  assert.ok(!zone.classList.contains("drag-over"));
  off();
  from.off();
});

test("enableDrag carries items out but never reorders them", () => {
  const list = new FakeEl("ol");
  for (const [i, key] of ["B1", "B2"].entries()) {
    const li = new FakeEl("li");
    li.dataset.key = key;
    li.box = { top: i * 50, height: 40 };
    list.append(li);
  }
  const off = enableDrag(list);
  const e = event(list.children[0]);
  list.fire("dragstart", e);
  let prevented = false;
  list.fire("dragover", {
    ...event(list.children[1], 85),
    preventDefault: () => (prevented = true),
  });
  assert.equal(prevented, false);
  assert.equal(list.children.length, 2, "no slot");
  list.fire("dragend", e);
  off();
});

test("a list that accepts carried cards still reorders its own as before", () => {
  const { list, items, moves, drops, fire, order, off } = setup(
    ["A", "B", "C"],
    { accepts: () => true },
  );
  fire("dragstart", items[0]);
  assert.ok(!list.classList.contains("drop-ok"), "its own list is not marked");
  fire("dragover", items[1], 60);
  assert.deepEqual(order(), ["A", "B", "C"]);
  fire("dragover", items[2], 130);
  fire("drop", list.children[3]);
  assert.deepEqual(moves, [["A", { after: "C" }, null]]);
  assert.deepEqual(drops, []);
  off();
});

test("a list detached mid-drag ends the carry at the source's dragend", () => {
  const from = setup(["E1"]);
  from.fire("dragstart", from.items[0]);
  from.off(); // a redraw rebuilds every list while the drag runs
  const to = setup(["T1"], { accepts: () => true });
  assert.ok(to.list.classList.contains("drop-ok"), "a rebuilt zone is marked");
  to.fire("dragover", to.items[0], 35);
  to.fire("drop", to.list.children[1]);
  assert.deepEqual(to.drops, [["E1", { after: "T1" }]], "the drag still lands");
  to.off();

  const again = setup(["E2"]);
  again.fire("dragstart", again.items[0]);
  again.off();
  again.items[0].fire("dragend", event(again.items[0]));
  const later = setup(["T1"], { accepts: () => true });
  assert.ok(!later.list.classList.contains("drop-ok"), "nothing carried");
  dragData = "some text";
  const over = later.fire("dragover", later.items[0], 35);
  assert.equal(over.prevented, false);
  later.fire("drop", later.items[0], 35);
  assert.deepEqual(later.drops, [], "no stale key lands");
  later.off();
});

test("a drop whose data is not the carried card is refused", () => {
  const from = setup(["E1"]);
  const to = setup(["T1"], { accepts: () => true });
  from.fire("dragstart", from.items[0]);
  to.fire("dragover", to.items[0], 35);
  dragData = "dragged-in text";
  to.fire("drop", to.list.children[1]);
  assert.deepEqual(to.drops, []);
  from.fire("dragend", from.items[0]);
  [from, to].forEach((s) => s.off());
});

test("the document's dragend ends a carry whose source missed its own", () => {
  const from = setup(["E1"]);
  const to = setup(["T1"], { accepts: () => true });
  from.fire("dragstart", from.items[0]);
  assert.ok(carrying());
  from.list.children.splice(0); // the source left the document
  document.fire("dragend", event(document));
  assert.ok(!carrying());
  assert.ok(!to.list.classList.contains("drop-ok"));
  const over = to.fire("dragover", to.items[0], 35);
  assert.equal(over.prevented, false, "no carry, no drop");
});

test("afterCarry runs once when the carry ends, or at once without one", async () => {
  let runs = 0;
  const fn = () => runs++;
  afterCarry(fn);
  assert.equal(runs, 1);
  const from = setup(["E1"]);
  from.fire("dragstart", from.items[0]);
  afterCarry(fn);
  afterCarry(fn);
  await Promise.resolve();
  assert.equal(runs, 1, "held while the drag runs");
  from.fire("dragend", from.items[0]);
  await Promise.resolve();
  assert.equal(runs, 2);
});

test("a drag that ends without a drop is not accepted and moves nothing", async () => {
  const from = setup(["A", "B"]);
  const no = setup(["P"], { accepts: () => false });
  const seen = [];
  const watch = () => afterCarry((ended) => seen.push(ended));

  from.fire("dragstart", from.items[0]);
  watch();
  from.fire("dragover", from.items[1], 60); // back where A already sits
  from.fire("drop", from.items[1], 60);
  await Promise.resolve();
  assert.deepEqual(from.moves, [], "own position sends no reorder");
  assert.deepEqual(seen, [{ key: "A", accepted: false }]);

  seen.length = 0;
  from.fire("dragstart", from.items[0]);
  watch();
  no.fire("dragover", no.items[0], 10);
  no.fire("drop", no.items[0], 10);
  from.fire("dragend", from.items[0]);
  await Promise.resolve();
  assert.deepEqual(no.drops, [], "a refusing column takes nothing");
  assert.deepEqual(from.moves, []);
  assert.deepEqual(seen, [{ key: "A", accepted: false }]);

  seen.length = 0;
  from.fire("dragstart", from.items[0]);
  watch();
  from.fire("dragend", from.items[0]); // Escape, or a release outside
  await Promise.resolve();
  assert.deepEqual(from.moves, []);
  assert.deepEqual(seen, [{ key: "A", accepted: false }]);
  [from, no].forEach((s) => s.off());
});

test("a drop on an accepting list is accepted and still moves", async () => {
  const from = setup(["E1"]);
  const to = setup(["T1"], { accepts: () => true });
  const seen = [];
  from.fire("dragstart", from.items[0]);
  afterCarry((ended) => seen.push(ended));
  to.fire("dragover", to.items[0], 35);
  to.fire("drop", to.list.children[1]);
  await Promise.resolve();
  assert.deepEqual(to.drops, [["E1", { after: "T1" }]]);
  assert.deepEqual(from.moves, []);
  assert.deepEqual(seen, [{ key: "E1", accepted: true }]);
  [from, to].forEach((s) => s.off());
});

test("releasing outside every list is a handled drop and not a move", async () => {
  const from = setup(["A"]);
  const no = new FakeEl("section");
  no.classList.add("drop-no");
  from.fire("dragstart", from.items[0]);

  const outside = event(document, 30, { clientX: 40 });
  let prevented = false;
  outside.preventDefault = () => (prevented = true);
  document.fire("dragover", outside);
  assert.equal(prevented, true);
  assert.equal(outside.dataTransfer.dropEffect, "move");

  const child = new FakeEl("li");
  no.append(child);
  const refused = event(child, 10, { clientX: 12 });
  let refusedPrevented = false;
  refused.preventDefault = () => (refusedPrevented = true);
  document.fire("dragover", refused);
  assert.equal(refusedPrevented, false, "a refusing column keeps no drop");
  assert.equal(refused.dataTransfer.dropEffect, undefined);

  document.fire("drop", event(document));
  assert.deepEqual(from.moves, []);
  assert.ok(carrying(), "zone handlers still see the carry");
  await new Promise((r) => setTimeout(r));
  assert.ok(!carrying());
  assert.deepEqual(from.moves, [], "a release outside sends no reorder");
});

test("dragstart tells Firefox not to fly a cancelled drag back", () => {
  const { list, items } = setup();
  const dt = {
    setData() {},
    getData() {
      return "";
    },
    mozShowFailAnimation: true,
  };
  list.fire("dragstart", {
    target: items[0],
    dataTransfer: dt,
    clientX: 8,
    clientY: 8,
    preventDefault() {},
  });
  assert.equal(dt.mozShowFailAnimation, false);
  assert.equal(dt.effectAllowed, "move");
});

test("Escape parks the card on the pointer so the fly-back has no distance", () => {
  const { list, items } = setup();
  items[0].box.left = 10;
  items[0].box.width = 100;
  list.fire("dragstart", event(items[0], 20, { clientX: 40 }));
  list.fire("dragover", event(items[0], 80, { clientX: 200 }));
  const frames = [];
  const prev = globalThis.requestAnimationFrame;
  globalThis.requestAnimationFrame = (fn) => frames.push(fn);
  try {
    const end = event(items[0], 80, { clientX: 200 });
    end.dataTransfer.dropEffect = "none";
    list.fire("dragend", end);
    // Resting center is (60, 20); the pointer was (200, 80).
    assert.equal(items[0].attrs.transform, "translate(140px, 60px)");
    assert.equal(items[0].attrs.transition, "none");
    assert.equal(frames.length, 1);
    frames[0]();
    assert.equal(items[0].attrs.transform, "");
    assert.equal(items[0].attrs.transition, "");
  } finally {
    globalThis.requestAnimationFrame = prev;
  }
  assert.deepEqual(
    list.children.map((c) => c.dataset.key),
    ["A", "B", "C"],
  );
});

test("a drop outside every zone ends the carry once the drop is handled", async () => {
  const from = setup(["E1"]);
  const to = setup(["T1"], { accepts: () => true });
  const no = setup(["P1"]);
  from.fire("dragstart", from.items[0]);
  assert.ok(to.list.classList.contains("drop-ok"));
  document.fire("drop", event(document));
  assert.ok(carrying(), "zone handlers still see the carry");
  await new Promise((r) => setTimeout(r));
  assert.ok(!carrying());
  assert.ok(!to.list.classList.contains("drop-ok"));
  assert.ok(!no.list.classList.contains("drop-no"));
});

// A page around the lists: a header with a label kept clear, a drop zone
// that takes the card and one that refuses it, and the lists in a main.
function page() {
  const body = new FakeEl("body");
  document.body = body;
  const header = new FakeEl("header");
  const title = new FakeEl("h1");
  const label = new FakeEl("span");
  label.dataset.dragKeep = "";
  const ok = new FakeEl("a");
  const no = new FakeEl("a");
  [title, label, ok, no].forEach((el) => header.append(el));
  const main = new FakeEl("main");
  [header, main].forEach((el) => body.append(el));
  const offs = [
    enableDropZone(ok, { accepts: () => true, onDrop() {} }),
    enableDropZone(no, { accepts: () => false, onDrop() {} }),
  ];
  const dimmed = (...els) => els.map((el) => el.classList.contains("drag-dim"));
  const off = () => {
    offs.forEach((fn) => fn());
    delete document.body;
  };
  return { body, header, title, label, ok, no, main, dimmed, off };
}

test("a drag blurs all but the card, the places it can land and kept labels", () => {
  const p = page();
  const from = setup(["A", "B"]);
  const to = setup(["T"], { accepts: () => true });
  const refusing = setup(["P"]);
  [from, to, refusing].forEach((s) => p.main.append(s.list));
  from.fire("dragstart", from.items[0]);
  assert.ok(p.body.classList.contains("is-dragging"));
  assert.deepEqual(
    p.dimmed(p.title, p.no, refusing.list),
    [true, true, true],
    "other content and refusing zones recede",
  );
  assert.deepEqual(
    p.dimmed(p.header, p.main, p.label, p.ok, from.list, to.list),
    [false, false, false, false, false, false],
    "the card's list, accepting zones and their ancestors stay clear",
  );
  assert.ok(
    !from.items[1].classList.contains("drag-dim"),
    "reorder spots stay clear",
  );
  from.fire("dragend", from.items[0]);
  p.off();
});

test("a list that only carries keeps the card clear and blurs its siblings", () => {
  const p = page();
  const { list, items, fire } = setup(["A", "B"], { onMove: null });
  p.main.append(list);
  fire("dragstart", items[0]);
  assert.deepEqual(p.dimmed(list, items[0], items[1]), [false, false, true]);
  fire("dragend", items[0]);
  p.off();
});

test("the blur clears at once on a drop, a cancel or the document's dragend", async () => {
  const p = page();
  const from = setup(["A", "B"]);
  const to = setup(["T"], { accepts: () => true });
  [from, to].forEach((s) => p.main.append(s.list));
  const clear = () =>
    !p.body.classList.contains("is-dragging") &&
    p.dimmed(p.title, p.no, p.header, from.list, to.list).every((d) => !d);

  from.fire("dragstart", from.items[0]);
  from.fire("dragover", from.items[1], 85);
  from.fire("drop", from.items[1], 85);
  assert.ok(clear(), "a reorder drop");

  from.fire("dragstart", from.items[0]);
  to.fire("dragover", to.items[0], 35);
  to.fire("drop", to.list.children[1]);
  assert.ok(clear(), "a drop on another list");

  from.fire("dragstart", from.items[0]);
  from.fire("dragend", from.items[0]); // Escape, or a release outside
  assert.ok(clear(), "a cancelled drag");

  from.fire("dragstart", from.items[0]);
  document.fire("dragend", event(document));
  assert.ok(clear(), "a source that missed its own dragend");
  p.off();
});

test("a zone built mid-drag is kept clear when it takes the card", async () => {
  const p = page();
  const from = setup(["A"]);
  p.main.append(from.list);
  const aside = new FakeEl("aside");
  const late = new FakeEl("a");
  aside.append(late);
  p.body.append(aside);
  from.fire("dragstart", from.items[0]);
  assert.deepEqual(p.dimmed(aside), [true], "no zone in it yet");
  const off = enableDropZone(late, { accepts: () => true, onDrop() {} });
  await Promise.resolve();
  assert.ok(late.classList.contains("drop-ok"));
  assert.deepEqual(p.dimmed(aside, late, p.title), [false, false, true]);
  from.fire("dragend", from.items[0]);
  off();
  p.off();
});

test("Alt+arrow reordering never blurs the page", () => {
  const p = page();
  const { list, items, fire, moves } = setup(["A", "B"]);
  p.main.append(list);
  fire("keydown", items[0], 0, { altKey: true, key: "ArrowDown" });
  assert.deepEqual(moves, [["A", { after: "B" }, null]]);
  assert.ok(!p.body.classList.contains("is-dragging"));
  assert.deepEqual(p.dimmed(p.title, p.header, p.no), [false, false, false]);
  p.off();
});
