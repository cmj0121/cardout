// Tests for toast.js: stacking, dismissing and the countdown that pauses on
// hover and focus, on fake nodes and timers.
import { beforeEach, afterEach, mock, test } from "node:test";
import assert from "node:assert/strict";

import {
  LEAVE_MS,
  NOTICE_MS,
  TOAST_MS,
  notice,
  toast,
} from "../../static/js/lib/toast.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
      parent: null,
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n instanceof FakeNode) n.parent = this;
      this.children.push(n);
    }
  }
  remove() {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((c) => c !== this);
    this.parent = null;
  }
  get isConnected() {
    let n = this;
    while (n.parent) n = n.parent;
    return n === document.body;
  }
  fire(type) {
    this.listeners[type]?.();
  }
  find(cls) {
    if (this.className?.split(" ").includes(cls)) return this;
    for (const c of this.children) {
      const hit = c instanceof FakeNode && c.find(cls);
      if (hit) return hit;
    }
    return null;
  }
  get text() {
    return this.children
      .map((c) => (c instanceof FakeNode ? c.text : c.text))
      .join("");
  }
}

const region = () => document.body.children[0];
const shown = () => region()?.children ?? [];

beforeEach(() => {
  mock.timers.enable({ apis: ["setTimeout", "Date"], now: 0 });
  globalThis.document = {
    body: new FakeNode("body"),
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
    createElementNS: (ns, tag) => new FakeNode(tag),
  };
});

afterEach(() => mock.timers.reset());

test("toasts stack in one live region, oldest on top", () => {
  toast("Card created", "success");
  toast("Card moved to queued");
  notice("3 cards moved while you were away");
  assert.equal(document.body.children.length, 1);
  assert.equal(region().className, "toasts");
  assert.equal(region().attrs.role, "status");
  assert.equal(region().attrs["aria-live"], "polite");
  assert.deepEqual(
    shown().map((t) => t.find("toast-text").text),
    [
      "Card created",
      "Card moved to queued",
      "3 cards moved while you were away",
    ],
  );
});

test("each kind gets its class and icon; an unknown kind shows as info", () => {
  const icons = { success: "check", info: "info", warning: "warning" };
  for (const kind of [...Object.keys(icons), "error", "bogus"])
    toast(kind, kind);
  icons.error = "alert";
  icons.bogus = "info";
  assert.deepEqual(
    shown().map((t) => [
      t.className,
      t.find("toast-icon").children[0].attrs.class,
    ]),
    Object.entries(icons).map(([kind, name]) => [
      `toast toast-${kind === "bogus" ? "info" : kind}`,
      `icon icon-${name}`,
    ]),
  );
});

test("every toast has a Dismiss button that closes it", () => {
  toast("Card created");
  const el = shown()[0];
  const button = el.find("toast-dismiss");
  assert.equal(button.tag, "button");
  assert.equal(button.attrs.type, "button");
  assert.equal(button.attrs["aria-label"], "Dismiss");
  button.fire("click");
  assert.equal(el.dataset.leaving, "");
  mock.timers.tick(LEAVE_MS);
  assert.equal(shown().length, 0);
});

test("a toast leaves after TOAST_MS and a notice after NOTICE_MS", () => {
  toast("Card created");
  notice("3 cards moved while you were away");
  mock.timers.tick(TOAST_MS);
  mock.timers.tick(LEAVE_MS);
  assert.deepEqual(
    shown().map((t) => t.find("toast-text").text),
    ["3 cards moved while you were away"],
  );
  mock.timers.tick(NOTICE_MS - TOAST_MS - LEAVE_MS);
  mock.timers.tick(LEAVE_MS);
  assert.equal(shown().length, 0);
  assert.equal(TOAST_MS, 4000);
  assert.equal(NOTICE_MS, 8000);
});

test("hover and focus pause the countdown, which resumes with what was left", () => {
  toast("Card created");
  const el = shown()[0];
  mock.timers.tick(1000);
  el.fire("mouseenter");
  el.fire("focusin");
  mock.timers.tick(TOAST_MS * 3);
  assert.equal(el.dataset.leaving, undefined);
  el.fire("mouseleave");
  mock.timers.tick(TOAST_MS);
  assert.equal(el.dataset.leaving, undefined, "focus still holds it");
  el.fire("focusout");
  mock.timers.tick(TOAST_MS - 1000 - 1);
  assert.equal(el.dataset.leaving, undefined);
  mock.timers.tick(1);
  assert.equal(el.dataset.leaving, "");
});

test("close() is idempotent and a closed toast ignores hover", () => {
  const close = toast("Card created");
  close();
  close();
  shown()[0].fire("mouseleave");
  mock.timers.tick(LEAVE_MS);
  assert.equal(shown().length, 0);
});

test("a new region is made when the old one left the page", () => {
  toast("one");
  const first = region();
  document.body.children = [];
  first.parent = null;
  toast("two");
  assert.notEqual(region(), first);
  assert.equal(shown().length, 1);
});

test("a toast with undo offers an Undo icon that closes it and takes the change back", () => {
  let undone = 0;
  toast("Card queued", "info", { undo: () => undone++ });
  const el = shown()[0];
  const button = el.find("toast-undo");
  assert.equal(button.tag, "button");
  assert.equal(button.attrs["aria-label"], "Undo");
  assert.equal(button.children[0].attrs.class, "icon icon-undo");
  button.fire("click");
  assert.equal(undone, 1);
  assert.equal(el.dataset.leaving, "", "it closes");
  toast("Card created");
  assert.equal(shown().at(-1).find("toast-undo"), null, "only with undo");
});

test("an undo toast stays as long as a notice, and only the newest offers Undo", () => {
  toast("Moved CO-1", "info", { undo: () => {} });
  const first = shown()[0];
  toast("Moved CO-1", "info", { undo: () => {} });
  assert.equal(first.dataset.leaving, "", "a newer undo closes the older");
  mock.timers.tick(LEAVE_MS);
  assert.equal(shown().length, 1);
  mock.timers.tick(TOAST_MS);
  assert.equal(shown().length, 1, "still there after TOAST_MS");
  mock.timers.tick(NOTICE_MS - TOAST_MS);
  mock.timers.tick(LEAVE_MS);
  assert.equal(shown().length, 0);
});
