// Tests for views/add-repo.js: the Add repository dialog, its From GitHub and
// Manual tabs and the empty server's call to action.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  githubOffHint,
  addRepoButton,
  addRepoView,
  firstTab,
  openAddRepo,
} from "../../static/js/views/add-repo.js";
import { noRepos } from "../../static/js/views/board.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      value: "",
      checked: false,
      disabled: false,
      focused: false,
    });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  hasAttribute(k) {
    return k in this.attrs;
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
  focus() {
    this.focused = true;
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
  set textContent(text) {
    this.children = text ? [{ text }] : [];
  }
}

const walk = (node, out = []) => {
  if (node instanceof FakeNode) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
};

let dialog;

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
    getElementById: (id) => (id === "dialog" ? dialog : null),
  };
  globalThis.FormData = class {
    constructor(form) {
      return walk(form)
        .filter((n) => n.tag === "input")
        .map((n) => [n.attrs.name, n.value]);
    }
  };
});

const freshDialog = () => {
  dialog = new FakeNode("dialog");
  dialog.open = false;
  dialog.showModal = () => (dialog.open = true);
  dialog.close = () => (dialog.open = false);
  return dialog;
};

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

const GH = [{ fullName: "me/alpha", description: "Card board" }];

const view = (opts = {}) =>
  addRepoView({ api: createFakeApi(opts.fake), toast() {}, ...opts });

const selected = (v) =>
  Object.entries(v.tabs)
    .filter(([, t]) => t.attrs["aria-selected"] === "true")
    .map(([n]) => n);

const shown = (v) =>
  Object.entries(v.panels)
    .filter(([, p]) => !p.hasAttribute("hidden"))
    .map(([n]) => n);

test("firstTab opens GitHub while sign-in is on, else Manual", () => {
  assert.equal(firstTab(true), "github");
  assert.equal(firstTab(false), "manual");
  assert.equal(firstTab(true, "manual"), "manual");
  assert.equal(firstTab(false, "github"), "manual");
  assert.equal(firstTab(true, "nope"), "github");
});

test("the tabs read From GitHub and Manual, in that order", () => {
  const v = view({ github: true });
  const tabs = walk(v.el).filter((n) => n.attrs.role === "tab");
  assert.deepEqual(
    tabs.map((t) => t.textContent),
    ["From GitHub", "Manual"],
  );
  assert.match(v.el.textContent, /Add repository/);
  for (const t of tabs) {
    const panel = v.panels[t.attrs.id.replace("add-repo-tab-", "")];
    assert.equal(t.attrs["aria-controls"], panel.attrs.id);
    assert.equal(panel.attrs["aria-labelledby"], t.attrs.id);
  }
});

test("with sign-in on, GitHub is selected and the picker loads", async () => {
  const v = view({ github: true, fake: { github: GH } });
  assert.deepEqual(selected(v), ["github"]);
  assert.deepEqual(shown(v), ["github"]);
  assert.equal(v.tabs.github.attrs.tabindex, "0");
  assert.equal(v.tabs.manual.attrs.tabindex, "-1");
  assert.ok(!v.tabs.github.hasAttribute("aria-disabled"));
  assert.ok(!v.el.textContent.includes(githubOffHint()));
  await settle();
  assert.match(v.picker.form.textContent, /me\/alpha/);
  // The dialog carries the title; the embedded picker drops its own.
  assert.ok(!/Import from GitHub/.test(v.picker.form.textContent));
});

test("Manual shows the URL form; switching back keeps the one picker", async () => {
  const v = view({ github: true, fake: { github: GH } });
  const picker = v.picker;
  v.tabs.manual.listeners.click();
  assert.deepEqual(selected(v), ["manual"]);
  assert.deepEqual(shown(v), ["manual"]);
  assert.ok(walk(v.panels.manual).some((n) => n.attrs.name === "url"));
  v.tabs.github.listeners.click();
  assert.equal(v.picker, picker);
  assert.equal(v.panels.github.children.length, 1);
});

test("without sign-in the GitHub tab shows but is disabled, with the reason", () => {
  const api = createFakeApi({ github: GH });
  const v = addRepoView({ api, toast() {} });
  assert.deepEqual(selected(v), ["manual"]);
  assert.equal(v.tabs.github.attrs["aria-disabled"], "true");
  assert.equal(v.tabs.github.attrs["aria-describedby"], "add-repo-off");
  assert.match(v.el.textContent, /needs GitHub sign-in/);
  v.tabs.github.listeners.click();
  assert.deepEqual(selected(v), ["manual"]);
  assert.equal(v.picker, null);
  assert.ok(!api.calls.some((c) => c.method === "githubRepos"));
});

test("arrow keys, Home and End move between the usable tabs", () => {
  const v = view({ github: true });
  const list = walk(v.el).find((n) => n.attrs.role === "tablist");
  const key = (k) => {
    let prevented = false;
    list.listeners.keydown({
      key: k,
      target: v.tabs[v.current],
      preventDefault: () => (prevented = true),
    });
    return prevented;
  };
  assert.ok(key("ArrowRight"));
  assert.deepEqual(selected(v), ["manual"]);
  assert.ok(v.tabs.manual.focused);
  key("ArrowRight");
  assert.deepEqual(selected(v), ["github"]);
  key("End");
  assert.deepEqual(selected(v), ["manual"]);
  key("Home");
  assert.deepEqual(selected(v), ["github"]);
  assert.ok(!key("a"));

  const off = view();
  const offList = walk(off.el).find((n) => n.attrs.role === "tablist");
  offList.listeners.keydown({
    key: "ArrowLeft",
    target: off.tabs.manual,
    preventDefault() {},
  });
  assert.deepEqual(selected(off), ["manual"]);
});

test("the button opens the dialog; a manual register closes it, then onCreated", async () => {
  freshDialog();
  const api = createFakeApi();
  const created = [];
  const button = addRepoButton({
    api,
    toast() {},
    onCreated: (repo) => created.push([dialog.open, repo.name]),
  });
  assert.equal(button.textContent, "Add repository");
  button.listeners.click();
  assert.ok(dialog.open);
  const nodes = walk(dialog);
  nodes.find((n) => n.attrs.name === "url").value =
    "https://github.com/me/demo";
  nodes
    .filter((n) => n.tag === "form")
    .at(-1)
    .listeners.submit({ preventDefault() {} });
  await settle();
  assert.deepEqual(created, [[false, "me/demo"]]);
});

test("Cancel and the picker's Close both close the dialog", () => {
  freshDialog();
  openAddRepo({ api: createFakeApi({ github: GH }), toast() {}, github: true });
  const button = (text) =>
    walk(dialog).find((n) => n.tag === "button" && n.textContent === text);
  button("Close").listeners.click();
  assert.ok(!dialog.open);
  dialog.showModal();
  button("Cancel").listeners.click();
  assert.ok(!dialog.open);
});

test("noRepos offers Add repository and opens the new repo's board", async () => {
  freshDialog();
  const api = createFakeApi();
  const went = [];
  const el = noRepos({ api, toast() {}, go: (hash) => went.push(hash) });
  assert.match(el.textContent, /No repositories yet/);
  assert.match(el.textContent, /by its git URL/);
  assert.match(el.textContent, /cardout serve --demo/);
  assert.ok(!walk(el).some((n) => n.tag === "form"));
  walk(el)
    .find((n) => n.textContent === "Add repository")
    .listeners.click();
  const nodes = walk(dialog);
  assert.equal(
    nodes.find((n) => n.attrs.id === "add-repo-tab-github").attrs[
      "aria-disabled"
    ],
    "true",
  );
  nodes.find((n) => n.attrs.name === "url").value =
    "https://github.com/me/demo";
  nodes.find((n) => n.tag === "form").listeners.submit({ preventDefault() {} });
  await settle();
  const [repo] = await api.listRepos();
  assert.deepEqual(went, [`#/board?repo=${repo.hash}`]);
});

test("noRepos with sign-in opens the dialog on the GitHub tab", () => {
  freshDialog();
  const el = noRepos({
    api: createFakeApi({ github: GH }),
    toast() {},
    go() {},
    session: { authEnabled: true },
  });
  assert.match(el.textContent, /Pick yours from GitHub/);
  walk(el)
    .find((n) => n.textContent === "Add repository")
    .listeners.click();
  const tab = walk(dialog).find((n) => n.attrs.id === "add-repo-tab-github");
  assert.equal(tab.attrs["aria-selected"], "true");
});
