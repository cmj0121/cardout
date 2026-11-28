import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../../../testdata/fake-api.js";
import { noRepos } from "./board.js";
import { repoForm, repoInput } from "./repo-form.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      value: "",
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
    createTextNode: (text) => ({ text }),
  };
  globalThis.FormData = class {
    constructor(form) {
      return walk(form)
        .filter((n) => n.tag === "input")
        .map((n) => [n.attrs.name, n.value]);
    }
  };
});

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

function setup(api = createFakeApi()) {
  const toasts = [];
  const created = [];
  const form = repoForm({
    api,
    toast: (...args) => toasts.push(args),
    onCreated: (repo) => created.push(repo),
  });
  const nodes = walk(form);
  const input = (name) =>
    nodes.find((n) => n.tag === "input" && n.attrs.name === name);
  const type = (field, value) => {
    input(field).value = value;
    form.listeners.input();
  };
  const submit = async (name, hash = "") => {
    input("name").value = name;
    input("hash").value = hash;
    form.listeners.submit({ preventDefault() {} });
    await settle();
  };
  const error = () => nodes.find((n) => n.attrs.role === "alert").textContent;
  return { api, form, input, type, submit, error, toasts, created };
}

test("repoInput trims the name and upper-cases an optional hash", () => {
  assert.deepEqual(repoInput("  me/demo ", ""), { name: "me/demo" });
  assert.deepEqual(repoInput("me/demo", " ab12cd34 "), {
    name: "me/demo",
    hash: "AB12CD34",
  });
});

test("repoInput rejects a blank name and a malformed hash", () => {
  assert.throws(() => repoInput(" ", ""), { field: "name" });
  for (const bad of ["AB12", "AB12CD345", "GG12CD34"])
    assert.throws(() => repoInput("me/demo", bad), { field: "hash" }, bad);
});

test("submitting registers the repo through the API", async () => {
  const t = setup();
  await t.submit("me/demo", "ab12cd34");
  assert.deepEqual(t.api.calls, [
    { method: "createRepo", args: [{ name: "me/demo", hash: "AB12CD34" }] },
  ]);
  assert.deepEqual(t.created, [
    { hash: "AB12CD34", name: "me/demo", nextId: 1 },
  ]);
  assert.deepEqual(t.toasts, [["Registered me/demo"]]);
  assert.equal(t.error(), "");
});

test("a bad hash is caught before any request", async () => {
  const t = setup();
  await t.submit("me/demo", "xyz");
  assert.deepEqual(t.api.calls, []);
  assert.equal(t.error(), "Hash must be 8 hex digits");
  assert.ok(t.input("hash").focused);
});

test("a server error shows inline and toasts", async () => {
  const api = createFakeApi({ repos: [{ hash: "AB12CD34", name: "taken" }] });
  const t = setup(api);
  await t.submit("me/demo", "AB12CD34");
  assert.equal(t.error(), "Repository AB12CD34 already exists");
  assert.deepEqual(t.toasts, [["Repository AB12CD34 already exists", "error"]]);
  assert.deepEqual(t.created, []);
});

test("a half-typed form is dirty, so live redraws hold off", () => {
  const t = setup();
  assert.ok(!("data-live-ok" in t.form.attrs));
  assert.ok(!t.form.hasAttribute("data-dirty"));
  t.type("name", "me/de");
  assert.ok(t.form.hasAttribute("data-dirty"));
  t.type("name", "");
  assert.ok(!t.form.hasAttribute("data-dirty"));
  t.type("hash", "AB12");
  assert.ok(t.form.hasAttribute("data-dirty"));
});

test("the write's own redraw is not held; a failed write holds again", async () => {
  const api = createFakeApi({ repos: [{ hash: "AB12CD34", name: "taken" }] });
  const t = setup(api);
  const seen = [];
  const createRepo = api.createRepo.bind(api);
  api.createRepo = (input) => {
    seen.push(t.form.hasAttribute("data-dirty"));
    return createRepo(input);
  };
  t.type("name", "me/demo");
  t.type("hash", "AB12CD34");
  await t.submit("me/demo", "AB12CD34");
  assert.deepEqual(seen, [false]);
  assert.ok(t.form.hasAttribute("data-dirty"));

  t.type("hash", "CD34AB12");
  await t.submit("me/demo", "CD34AB12");
  assert.deepEqual(seen, [false, false]);
  assert.ok(!t.form.hasAttribute("data-dirty"));
});

test("noRepos offers the register form and opens the new repo's board", async () => {
  const api = createFakeApi();
  const went = [];
  const el = noRepos({ api, toast() {}, go: (hash) => went.push(hash) });
  assert.match(el.textContent, /No repositories yet/);
  assert.match(el.textContent, /cardout serve --demo/);
  const nodes = walk(el);
  const form = nodes.find((n) => n.tag === "form");
  nodes.find((n) => n.attrs.name === "name").value = "me/demo";
  form.listeners.submit({ preventDefault() {} });
  await settle();
  const [repo] = await api.listRepos();
  assert.deepEqual(went, [`#/board?repo=${repo.hash}`]);
});
