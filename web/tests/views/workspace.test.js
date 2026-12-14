// Tests for views/workspace.js: when the workspace switcher shows and where a
// pick leads.
import { test } from "node:test";
import assert from "node:assert/strict";

import { setLocale } from "../../static/js/lib/i18n.js";
import {
  switches,
  workspaceSwitcher,
} from "../../static/js/views/workspace.js";

class Node {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = [...nodes];
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text ?? "").join("");
  }
}

globalThis.document = {
  createElement: (tag) => new Node(tag),
  createTextNode: (text) => ({ text }),
};

const ws = (slug, name = slug) => ({ slug, name, role: "owner" });

test("switches only with more than one workspace", () => {
  assert.equal(switches(null), false);
  assert.equal(switches([]), false);
  assert.equal(switches([ws("default")]), false);
  assert.equal(switches([ws("default"), ws("acme")]), true);
});

test("the switcher hides with the default workspace alone", () => {
  const sw = workspaceSwitcher({ go: () => assert.fail("navigated") });
  assert.equal(sw.el.attrs.hidden, "");
  sw.paint([ws("default", "Default")], null);
  assert.equal(sw.el.hidden, true);
  assert.equal(sw.el.children[1].children.length, 0);
});

test("the switcher lists the workspaces and opens the picked one's board under its slug", () => {
  const went = [];
  const sw = workspaceSwitcher({ go: (hash) => went.push(hash) });
  const list = [ws("default", "Default"), ws("acme", "Acme Inc"), ws("beta")];
  sw.paint(list, "acme");
  assert.equal(sw.el.hidden, false);
  assert.equal(sw.el.className, "repo-picker workspace-picker");
  const select = sw.el.children[1];
  assert.deepEqual(
    select.children.map((o) => [o.attrs.value, o.textContent, o.selected]),
    [
      ["default", "Default", false],
      ["acme", "Acme Inc", true],
      ["beta", "beta", false],
    ],
  );
  const options = select.children;
  sw.paint(list, "beta");
  assert.equal(select.children, options, "same list, same options");
  assert.deepEqual(
    select.children.map((o) => o.selected),
    [false, false, true],
  );

  select.listeners.change({ target: { value: "beta" } });
  select.listeners.change({ target: { value: "default" } });
  assert.deepEqual(went, ["#/w/beta/board", "#/w/default/board"]);

  sw.paint([ws("default")], "default");
  assert.equal(sw.el.hidden, true);
});

test("the switcher is labelled in the current language", () => {
  setLocale("zh-TW");
  try {
    const sw = workspaceSwitcher({ go: () => {} });
    assert.equal(sw.el.children[0].textContent, "工作區");
  } finally {
    setLocale("en");
  }
});
