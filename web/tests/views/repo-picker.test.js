// Tests for views/repo-picker.js: the GitHub repo picker's filter, selection,
// paging and import.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  createPicker,
  importLabel,
  matches,
  repoPicker,
  rowNote,
  summary,
} from "../../static/js/views/repo-picker.js";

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

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

const GH = [
  { fullName: "me/alpha", description: "Card board", private: true },
  { fullName: "me/beta", description: "Docs site" },
  { fullName: "org/gamma", description: "" },
  { fullName: "org/delta", description: "Alpha tools" },
];

const taken = [
  { hash: "0000000A", name: "me/beta", url: "https://github.com/me/beta" },
];

test("matches filters on name and description, ignoring case", () => {
  assert.ok(matches(GH[0], ""));
  assert.ok(matches(GH[0], "  ALPHA "));
  assert.ok(matches(GH[3], "alpha"));
  assert.ok(!matches(GH[2], "docs"));
  assert.ok(matches({ fullName: "x/y", description: null }, "x/"));
});

test("importLabel counts the picked repositories", () => {
  assert.equal(importLabel(0), "Import repositories");
  assert.equal(importLabel(1), "Import 1 repository");
  assert.equal(importLabel(3), "Import 3 repositories");
});

test("the picker pages, skips imported repos and selects all visible", async () => {
  const api = createFakeApi({ repos: taken, github: GH, githubPerPage: 3 });
  const p = createPicker(api);
  await p.loadMore();
  assert.deepEqual(
    p.state.repos.map((r) => r.fullName),
    ["me/alpha", "me/beta", "org/gamma"],
  );
  assert.equal(p.state.nextPage, 2);
  await p.loadMore();
  assert.equal(p.state.repos.length, 4);
  assert.equal(p.state.nextPage, null);
  await p.loadMore();
  assert.equal(api.calls.filter((c) => c.method === "githubRepos").length, 2);

  p.toggle("me/beta");
  assert.deepEqual(p.picked(), [], "an imported repo cannot be picked");

  p.setQuery("alpha");
  assert.deepEqual(
    p.visible().map((r) => r.fullName),
    ["me/alpha", "org/delta"],
  );
  p.toggle("me/alpha");
  assert.equal(p.allState(), "some");
  p.toggleAll();
  assert.equal(p.allState(), "all");
  p.setQuery("");
  assert.equal(p.allState(), "some");
  p.toggleAll();
  assert.deepEqual(p.picked(), ["me/alpha", "org/gamma", "org/delta"]);
  p.toggleAll();
  assert.deepEqual(p.picked(), []);
});

test("importSelected sends one request in list order and keeps failures picked", async () => {
  const api = createFakeApi({
    github: GH,
    githubErrors: { "org/gamma": "not found or no access" },
  });
  const p = createPicker(api);
  await p.loadMore();
  p.toggle("org/delta");
  p.toggle("org/gamma");
  p.toggle("me/alpha");
  const results = await p.importSelected();
  const imports = api.calls.filter((c) => c.method === "importRepos");
  assert.deepEqual(imports, [
    { method: "importRepos", args: [["me/alpha", "org/gamma", "org/delta"]] },
  ]);
  assert.deepEqual(
    results.map((r) => [r.fullName, r.status]),
    [
      ["me/alpha", "created"],
      ["org/gamma", "error"],
      ["org/delta", "created"],
    ],
  );
  assert.deepEqual(p.picked(), ["org/gamma"]);
  p.toggle("me/alpha");
  assert.deepEqual(p.picked(), ["org/gamma"], "an imported row stays done");
  assert.equal((await api.listRepos()).length, 2);
  assert.equal(summary(results), "Imported 2 repositories, 1 failed");
});

test("rowNote names each result and an already imported repo", () => {
  const repo = { fullName: "me/a", imported: null };
  assert.equal(rowNote(repo, undefined), null);
  assert.deepEqual(rowNote({ ...repo, imported: "AB12CD34" }), {
    tone: "muted",
    text: "On the board",
  });
  assert.deepEqual(rowNote(repo, { status: "created" }), {
    tone: "ok",
    text: "Imported",
  });
  assert.deepEqual(rowNote(repo, { status: "exists" }), {
    tone: "muted",
    text: "Already on the board",
  });
  assert.deepEqual(
    rowNote(repo, { status: "error", message: "not found or no access" }),
    { tone: "alarm", text: "Not found or no access" },
  );
  assert.deepEqual(rowNote(repo, { status: "linked" }), {
    tone: "ok",
    text: "Now reads with your sign-in",
  });
  assert.equal(
    summary([{ status: "exists" }, { status: "created" }]),
    "Imported 1 repository, 1 already on the board",
  );
  assert.equal(
    summary([{ status: "linked" }, { status: "exists" }]),
    "1 now read with your GitHub sign-in, 1 already on the board",
  );
});

function mountPicker(opts) {
  const api = createFakeApi(opts);
  const toasts = [];
  const imported = [];
  const view = repoPicker({
    api,
    toast: (text, kind = "info") => toasts.push([kind, text]),
    onImported: (results) => imported.push(results),
    onClose() {},
  });
  const nodes = () => walk(view.form);
  const box = (name) =>
    nodes().find((n) => n.tag === "input" && n.attrs.value === name);
  const rowOf = (name) =>
    nodes().find((n) => n.tag === "li" && walk(n).includes(box(name)));
  const named = (name) => nodes().find((n) => n.attrs.name === name);
  const submit = () => nodes().find((n) => n.attrs.type === "submit");
  const click = (name, on = !box(name).checked) => {
    box(name).checked = on;
    box(name).listeners.change();
  };
  return {
    api,
    view,
    toasts,
    imported,
    nodes,
    box,
    rowOf,
    named,
    submit,
    click,
  };
}

test("rows show the private badge, description and imported state", async () => {
  const t = mountPicker({ repos: taken, github: GH });
  await t.view.ready;
  const alpha = t.rowOf("me/alpha");
  assert.match(alpha.textContent, /me\/alphaPrivateCard board/);
  assert.doesNotMatch(t.rowOf("org/gamma").textContent, /Private/);
  assert.ok(t.box("me/beta").disabled);
  assert.ok(t.box("me/beta").checked);
  assert.match(t.rowOf("me/beta").textContent, /On the board/);
  assert.ok(!t.box("me/alpha").disabled);
  assert.equal(t.submit().textContent, "Import repositories");
  assert.ok(t.submit().disabled);
  const more = t.nodes().find((n) => n.textContent === "Load more");
  assert.ok(more.hasAttribute("hidden"), "one page only");
});

test("clicks, select all, the filter and arrow keys drive the selection", async () => {
  const t = mountPicker({ github: GH });
  await t.view.ready;
  t.click("me/alpha");
  t.click("org/gamma");
  assert.equal(t.submit().textContent, "Import 2 repositories");
  assert.ok(!t.submit().disabled);
  assert.match(t.rowOf("me/alpha").className, /is-picked/);

  const search = t.named("filter");
  search.value = "alpha";
  search.listeners.input();
  assert.ok(t.rowOf("me/beta").hasAttribute("hidden"));
  assert.ok(!t.rowOf("org/delta").hasAttribute("hidden"));
  const all = t.named("all");
  assert.equal(all.indeterminate, true);
  all.listeners.change();
  assert.equal(all.checked, true);
  assert.equal(t.submit().textContent, "Import 3 repositories");

  search.value = "";
  search.listeners.input();
  const list = t.nodes().find((n) => n.tag === "ul");
  let prevented = false;
  list.listeners.keydown({
    key: "ArrowDown",
    target: t.box("me/alpha"),
    preventDefault: () => (prevented = true),
  });
  assert.ok(prevented);
  assert.ok(t.box("me/beta").focused);
  list.listeners.keydown({
    key: "ArrowUp",
    target: t.box("me/alpha"),
    preventDefault() {},
  });
  assert.ok(!t.nodes().some((n) => n.focused && n !== t.box("me/beta")));
});

test("import posts once, then marks each row with its result", async () => {
  const t = mountPicker({
    github: GH,
    githubErrors: { "org/gamma": "GitHub is rate limiting; try again later" },
  });
  await t.view.ready;
  t.click("me/alpha");
  t.click("org/gamma");
  const form = t.view.form;
  const done = form.listeners.submit({ preventDefault() {} });
  assert.equal(t.submit().textContent, "Importing");
  assert.ok(t.submit().disabled);
  assert.equal(t.submit().attrs["aria-busy"], "true");
  await done;
  assert.ok(!t.submit().hasAttribute("aria-busy"));
  assert.equal(t.api.calls.filter((c) => c.method === "importRepos").length, 1);
  assert.match(t.rowOf("me/alpha").textContent, /Imported$/);
  assert.ok(t.box("me/alpha").disabled);
  assert.match(t.rowOf("me/alpha").className, /is-done/);
  assert.match(
    t.rowOf("org/gamma").textContent,
    /GitHub is rate limiting; try again later$/,
  );
  assert.ok(t.box("org/gamma").checked, "a failed row stays picked to retry");
  assert.equal(t.submit().textContent, "Import 1 repository");
  assert.deepEqual(t.toasts, [["error", "Imported 1 repository, 1 failed"]]);
  assert.equal(t.imported.length, 1);
});

test("rows get distinct ids even when names differ only in punctuation", async () => {
  const t = mountPicker({
    github: [{ fullName: "acme/web.app" }, { fullName: "acme/web-app" }],
  });
  await t.view.ready;
  const dot = t.box("acme/web.app");
  const dash = t.box("acme/web-app");
  assert.notEqual(dot.attrs.id, dash.attrs.id);
  for (const box of [dot, dash]) {
    const label = t
      .nodes()
      .find((n) => n.tag === "label" && n.attrs.for === box.attrs.id);
    assert.ok(walk(label).includes(box), "the label points at its own box");
    const note = t
      .nodes()
      .find((n) => n.attrs.id === box.attrs["aria-describedby"]);
    assert.ok(walk(label).includes(note), "the box describes its own row");
  }
  t.click("acme/web.app");
  assert.deepEqual(t.view.picker.picked(), ["acme/web.app"]);
});

test("Load more appends the next page", async () => {
  const t = mountPicker({ github: GH, githubPerPage: 2 });
  await t.view.ready;
  assert.equal(t.nodes().filter((n) => n.tag === "li").length, 2);
  const more = t.nodes().find((n) => n.textContent === "Load more");
  assert.ok(!more.hasAttribute("hidden"));
  await more.listeners.click();
  assert.equal(t.nodes().filter((n) => n.tag === "li").length, 4);
  assert.ok(more.hasAttribute("hidden"));
});

test("a failed list shows the server's reason", async () => {
  const t = mountPicker({ github: null });
  await t.view.ready;
  const err = t.nodes().find((n) => n.attrs.role === "alert");
  assert.equal(err.textContent, "GitHub sign-in is not configured");
});

test("the first page animates a loader, not a status line, then hides it", async () => {
  const t = mountPicker({ github: GH, githubPerPage: 2 });
  const loader = () => t.nodes().find((n) => n.className === "loader");
  const more = () =>
    t.nodes().find((n) => n.className === "icon-button gh-more");
  assert.ok(!loader().hasAttribute("hidden"));
  assert.match(loader().textContent, /Loading your repositories/);
  assert.equal(loader().attrs.role, "status");
  assert.ok(more().hasAttribute("hidden"), "no Load more under the loader");
  assert.equal(
    t.nodes().find((n) => n.className === "gh-status").textContent,
    "",
  );
  await t.view.ready;
  assert.ok(loader().hasAttribute("hidden"));
  assert.ok(!more().hasAttribute("hidden"));
  more().listeners.click();
  assert.equal(more().attrs["aria-busy"], "true");
  assert.ok(more().disabled);
  assert.equal(more().textContent, "Load more");
  assert.ok(
    loader().hasAttribute("hidden"),
    "later pages busy the button only",
  );
  await settle();
  assert.ok(!more().hasAttribute("aria-busy"));
});
