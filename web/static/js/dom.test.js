import { before, test } from "node:test";
import assert from "node:assert/strict";

import { avatar, clear, h, icon, illustration } from "./dom.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
    });
    this.style = {
      props: {},
      setProperty: (k, v) => (this.style.props[k] = v),
    };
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
  replaceChildren() {
    this.children = [];
  }
}

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
    createElementNS: (ns, tag) => Object.assign(new FakeNode(tag), { ns }),
  };
});

test("h sets class, dataset, listeners and attributes", () => {
  const onClick = () => {};
  const el = h("button", {
    class: "button",
    dataset: { key: "CO-1" },
    onClick,
    "aria-label": "Go",
    disabled: true,
    hidden: false,
    title: null,
  });
  assert.equal(el.className, "button");
  assert.deepEqual(el.dataset, { key: "CO-1" });
  assert.equal(el.listeners.click, onClick);
  assert.deepEqual(el.attrs, { "aria-label": "Go", disabled: "" });
});

test("h turns strings into text nodes, flattens arrays and skips empty children", () => {
  const child = h("span");
  const el = h("p", null, "<b>hi</b>", 3, null, false, [child, ["x"]]);
  assert.deepEqual(el.children, [
    { text: "<b>hi</b>" },
    { text: "3" },
    child,
    { text: "x" },
  ]);
});

test("clear empties an element", () => {
  const el = h("div", {}, "a");
  clear(el);
  assert.deepEqual(el.children, []);
});

test("avatar shows initials on the user's hue", () => {
  const el = avatar({ login: "cmj", initials: "CM", hue: 222 });
  assert.deepEqual(el.children, [{ text: "CM" }]);
  assert.equal(el.style.props["--hue"], "222");
});

test("icon builds an aria-hidden SVG node by node", () => {
  const el = icon("more");
  assert.equal(el.ns, "http://www.w3.org/2000/svg");
  assert.equal(el.tag, "svg");
  assert.equal(el.attrs["aria-hidden"], "true");
  assert.equal(el.attrs.viewBox, "0 0 16 16");
  assert.equal(el.children.length, 3);
  assert.ok(el.children.every((c) => c.tag === "circle" && c.ns === el.ns));
  assert.ok(icon("working").children.length > 1);
  assert.ok(icon("gear").children.length > 2);
});

test("picked icon is a tilted card drawn off a filled deck with a live dot", () => {
  const el = icon("picked");
  assert.equal(el.attrs.class, "icon icon-picked");
  const [deck, face, pulse, dot] = el.children;
  assert.equal(deck.tag, "path");
  assert.equal(deck.attrs.fill, "currentColor");
  assert.equal(face.tag, "rect");
  assert.equal(face.attrs.fill, undefined);
  assert.match(face.attrs.transform, /^rotate\((1[5-9]|20) /);
  assert.deepEqual(
    [pulse.attrs.class, dot.attrs.class],
    ["pick-pulse", "pick-dot"],
  );
  assert.ok(el.children.every((c) => c.ns === el.ns));
});

test("empty-column icons exist for every board column", () => {
  for (const name of ["tray", "plan", "working", "check", "merge", "chevron"])
    assert.ok(icon(name).children.length > 0, name);
});

test("illustration builds an aria-hidden 64x48 SVG with classed parts", () => {
  const el = illustration("no-match");
  assert.equal(el.ns, "http://www.w3.org/2000/svg");
  assert.equal(el.attrs.viewBox, "0 0 64 48");
  assert.equal(el.attrs["aria-hidden"], "true");
  assert.ok(el.children.length > 2);
  assert.ok(el.children.every((c) => c.ns === el.ns && c.attrs.class));
});
