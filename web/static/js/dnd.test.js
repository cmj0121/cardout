import { before, test } from "node:test";
import assert from "node:assert/strict";

import { dropTarget, enableReorder, stepTarget } from "./dnd.js";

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
    if (sel !== ":scope > [data-key]") throw new Error(`unsupported ${sel}`);
    return this.children.filter((c) => c.dataset.key);
  }
  querySelector(sel) {
    const key = /^:scope > \[data-key="(.+)"\]$/.exec(sel)?.[1];
    if (!key) throw new Error(`unsupported ${sel}`);
    return this.children.find((c) => c.dataset.key === key) ?? null;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  removeEventListener(type) {
    delete this.listeners[type];
  }
}

before(() => {
  globalThis.Element = FakeEl;
  globalThis.document = { createElement: (tag) => new FakeEl(tag) };
  globalThis.requestAnimationFrame = (fn) => fn();
});

function setup(keys = ["A", "B", "C"]) {
  const list = new FakeEl("ol");
  const items = keys.map((key, i) => {
    const li = new FakeEl("li");
    li.dataset.key = key;
    li.box = { top: i * 50, height: 40 };
    list.append(li);
    return li;
  });
  const moves = [];
  enableReorder(list, { onMove: (...args) => moves.push(args) });
  const fire = (type, target, clientY = 0, extra = {}) =>
    list.listeners[type]({
      target,
      clientY,
      dataTransfer: { setData() {} },
      preventDefault() {},
      ...extra,
    });
  const order = () =>
    list.children.map((c) => c.dataset.key ?? (c.className && "slot"));
  return { list, items, moves, fire, order };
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
