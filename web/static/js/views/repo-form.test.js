import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../../../testdata/fake-api.js";
import { ApiError } from "../api.js";
import { noRepos } from "./board.js";
import {
  needsAttention,
  readBadge,
  readState,
  repoForm,
  repoInput,
  sourceForm,
  tokenForm,
} from "./repo-form.js";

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

const GH = "https://github.com/me/demo";

// Drives any of the repo forms: type into inputs by name, submit, read the error.
function drive(form) {
  const nodes = walk(form);
  const input = (name) =>
    nodes.find((n) => n.tag === "input" && n.attrs.name === name);
  const type = (field, value) => {
    input(field).value = value;
    input(field).listeners.input?.();
    form.listeners.input?.();
  };
  const submit = async (values = {}) => {
    for (const [k, v] of Object.entries(values)) type(k, v);
    form.listeners.submit({ preventDefault() {} });
    await settle();
  };
  const error = () => nodes.find((n) => n.attrs.role === "alert").textContent;
  // The label wrapping an input, which carries `hidden`.
  const fieldOf = (name) =>
    nodes.find((n) => n.tag === "label" && n.children.includes(input(name)));
  return { nodes, input, type, submit, error, fieldOf };
}

function setup(api = createFakeApi()) {
  const toasts = [];
  const created = [];
  const form = repoForm({
    api,
    toast: (...args) => toasts.push(args),
    onCreated: (repo) => created.push(repo),
  });
  return { api, form, toasts, created, ...drive(form) };
}

test("repoInput needs a URL, keeps an optional name and a GitHub-only token", () => {
  assert.deepEqual(repoInput({ url: ` ${GH} `, name: "  " }), { url: GH });
  assert.deepEqual(repoInput({ url: GH, name: " Demo ", token: " ghp_x " }), {
    url: GH,
    name: "Demo",
    token: "ghp_x",
  });
  assert.deepEqual(
    repoInput({ url: "https://gitlab.com/me/demo", token: "glpat" }),
    { url: "https://gitlab.com/me/demo" },
  );
  assert.throws(() => repoInput({ url: " " }), {
    field: "url",
    message: "repository URL is required",
  });
  assert.deepEqual(repoInput({ url: "demo", token: "ghp_x" }), { url: "demo" });
});

test("the form has URL, name and token fields and no hash field", () => {
  const t = setup();
  assert.deepEqual(
    t.nodes.filter((n) => n.tag === "input").map((n) => n.attrs.name),
    ["url", "name", "token"],
  );
  assert.equal(t.input("url").attrs.type, "url");
  assert.ok("required" in t.input("url").attrs);
  assert.ok(!("required" in t.input("name").attrs));
  assert.equal(t.input("name").attrs.placeholder, "owner/repo");
  const token = t.input("token");
  assert.equal(token.attrs.type, "password");
  assert.equal(token.attrs.autocomplete, "off");
});

test("the token field shows only for a github.com URL", () => {
  const t = setup();
  assert.ok(t.fieldOf("token").hasAttribute("hidden"));
  t.type("url", "git@github.com:me/demo.git");
  assert.ok(!t.fieldOf("token").hasAttribute("hidden"));
  t.type("url", "https://gitlab.com/me/demo");
  assert.ok(t.fieldOf("token").hasAttribute("hidden"));
});

test("the name placeholder follows the URL's owner/repo", () => {
  const t = setup();
  t.type("url", "https://github.com/Cmj0121/CardOut.git");
  assert.equal(t.input("name").attrs.placeholder, "Cmj0121/CardOut");
  t.type("url", "nope");
  assert.equal(t.input("name").attrs.placeholder, "owner/repo");
});

test("submitting registers the repo; the token leaves the page", async () => {
  const t = setup();
  await t.submit({ url: GH, token: "ghp_secret" });
  assert.deepEqual(t.api.calls, [
    { method: "createRepo", args: [{ url: GH, token: "ghp_secret" }] },
  ]);
  const [repo] = t.created;
  assert.equal(repo.name, "me/demo");
  assert.equal(repo.url, GH);
  assert.equal(repo.hasToken, true);
  assert.ok(!JSON.stringify(repo).includes("ghp_secret"));
  assert.deepEqual(t.toasts, [["Registered me/demo"]]);
  assert.equal(t.input("token").value, "");
  assert.equal(t.error(), "");
});

test("only an empty URL is caught before any request", async () => {
  const t = setup();
  await t.submit({ url: " " });
  assert.deepEqual(t.api.calls, []);
  assert.equal(t.error(), "Repository URL is required");
  assert.ok(t.input("url").focused);
});

test("the server's message is the validation for a bad URL", async () => {
  const t = setup();
  await t.submit({ url: "me/demo" });
  assert.deepEqual(t.api.calls, [
    { method: "createRepo", args: [{ url: "me/demo" }] },
  ]);
  const msg = "Bad repository URL: use https://, ssh:// or git@host:owner/repo";
  assert.equal(t.error(), msg);
  assert.deepEqual(t.toasts, [[msg, "error"]]);
  assert.ok(t.input("url").focused);
});

// The server's 502 when GitHub cannot be reached while probing.
const unavailable = () =>
  Promise.reject(
    new ApiError("unavailable", "github.com unavailable: timeout", 502),
  );

test("a 502 from the register probe shows inline, toasts and clears the token", async () => {
  const t = setup();
  t.api.createRepo = unavailable;
  await t.submit({ url: GH, token: "ghp_secret" });
  assert.equal(t.error(), "Github.com unavailable: timeout");
  assert.deepEqual(t.toasts, [["Github.com unavailable: timeout", "error"]]);
  assert.equal(t.input("token").value, "");
  assert.deepEqual(t.created, []);
  assert.ok(t.form.hasAttribute("data-dirty"));
});

test("a 502 while saving a token shows inline, toasts and clears the token", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "me/demo", url: GH }],
  });
  api.updateRepo = unavailable;
  const toasts = [];
  const repo = (await api.listRepos())[0];
  const form = tokenForm({ api, toast: (...a) => toasts.push(a), repo });
  form.removeAttribute("hidden");
  const t = drive(form);
  await t.submit({ token: "ghp_secret" });
  assert.equal(t.error(), "Github.com unavailable: timeout");
  assert.deepEqual(toasts, [["Github.com unavailable: timeout", "error"]]);
  assert.equal(t.input("token").value, "");
  assert.ok(t.input("token").focused);
  assert.ok(!form.hasAttribute("hidden"));
});

test("a server error shows inline and toasts, and the token is cleared", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "taken", url: GH }],
  });
  const t = setup(api);
  await t.submit({ url: `${GH}.git`, token: "ghp_secret" });
  const msg = `Repository ${GH} already exists as AB12CD34`;
  assert.equal(t.error(), msg);
  assert.deepEqual(t.toasts, [[msg, "error"]]);
  assert.deepEqual(t.created, []);
  assert.equal(t.input("token").value, "");
  assert.ok(t.input("url").focused);
  assert.ok(!t.nodes.some((n) => n.textContent === "ghp_secret"));
});

test("a half-typed form is dirty, so live redraws hold off", () => {
  const t = setup();
  assert.ok(!("data-live-ok" in t.form.attrs));
  assert.ok(!t.form.hasAttribute("data-dirty"));
  t.type("url", "https://github.com/me/de");
  assert.ok(t.form.hasAttribute("data-dirty"));
  t.type("url", "");
  assert.ok(!t.form.hasAttribute("data-dirty"));
  t.type("name", "x");
  assert.ok(t.form.hasAttribute("data-dirty"));
});

test("the write's own redraw is not held; a failed write holds again", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "taken", url: GH }],
  });
  const t = setup(api);
  const seen = [];
  const createRepo = api.createRepo.bind(api);
  api.createRepo = (input) => {
    seen.push(t.form.hasAttribute("data-dirty"));
    return createRepo(input);
  };
  await t.submit({ url: GH });
  assert.deepEqual(seen, [false]);
  assert.ok(t.form.hasAttribute("data-dirty"));

  await t.submit({ url: "https://github.com/me/other" });
  assert.deepEqual(seen, [false, false]);
  assert.ok(!t.form.hasAttribute("data-dirty"));
});

test("noRepos offers the register form and opens the new repo's board", async () => {
  const api = createFakeApi();
  const went = [];
  const el = noRepos({ api, toast() {}, go: (hash) => went.push(hash) });
  assert.match(el.textContent, /No repositories yet/);
  assert.match(el.textContent, /by its git URL/);
  assert.match(el.textContent, /cardout serve --demo/);
  const nodes = walk(el);
  const form = nodes.find((n) => n.tag === "form");
  nodes.find((n) => n.attrs.name === "url").value = GH;
  form.listeners.submit({ preventDefault() {} });
  await settle();
  const [repo] = await api.listRepos();
  assert.deepEqual(went, [`#/board?repo=${repo.hash}`]);
});

test("readState names each read status; the board flags only stuck repos", () => {
  const at = (readStatus, extra) => ({ readStatus, ...extra });
  assert.deepEqual(readState(at("ok")), { tone: "ok", label: "Read" });
  assert.deepEqual(readState(at("unknown")), {
    tone: "pending",
    label: "Not read yet",
  });
  assert.deepEqual(readState(at("no_url")), { tone: "warn", label: "No URL" });
  assert.deepEqual(
    readState(at("unreadable", { lastReadError: "auth: 401" })),
    {
      tone: "alarm",
      label: "Unreadable",
      detail: "auth: 401",
    },
  );
  assert.deepEqual(
    ["ok", "unknown", "unreadable", "no_url"].map((s) => needsAttention(at(s))),
    [false, false, true, true],
  );
  const link = readBadge(
    at("unreadable", { lastReadError: "auth: 401" }),
    "#/x",
  );
  assert.equal(link.tag, "a");
  assert.equal(link.attrs.href, "#/x");
  assert.equal(link.attrs.title, "auth: 401");
  assert.equal(link.className, "read-badge read-alarm");
  assert.equal(readBadge(at("ok")).tag, "span");
});

test("sourceForm adds a URL to a legacy repo, with a token for GitHub", async () => {
  const api = createFakeApi({ repos: [{ hash: "AB12CD34", name: "old" }] });
  const toasts = [];
  const form = sourceForm({
    api,
    toast: (...a) => toasts.push(a),
    repo: (await api.listRepos())[0],
  });
  const t = drive(form);
  assert.ok(t.fieldOf("token").hasAttribute("hidden"));
  await t.submit({ url: GH, token: "ghp_secret" });
  assert.deepEqual(api.calls.at(-1), {
    method: "updateRepo",
    args: ["AB12CD34", { url: GH, token: "ghp_secret" }],
  });
  const [repo] = await api.listRepos();
  assert.equal(repo.readStatus, "ok");
  assert.equal(repo.hasToken, true);
  assert.deepEqual(toasts, [["Added the URL to old"]]);
  assert.equal(t.input("token").value, "");
});

test("tokenForm starts hidden, needs a token and closes once saved", async () => {
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "me/demo", url: GH, hasToken: true }],
  });
  const toasts = [];
  const repo = (await api.listRepos())[0];
  const form = tokenForm({ api, toast: (...a) => toasts.push(a), repo });
  const t = drive(form);
  assert.ok(form.hasAttribute("hidden"));
  assert.match(form.textContent, /New access token/);
  form.removeAttribute("hidden");
  await t.submit({ token: " " });
  assert.equal(t.error(), "Enter the token to save");
  assert.ok(t.input("token").focused);
  assert.equal(api.calls.length, 1);
  await t.submit({ token: "ghp_new" });
  assert.deepEqual(api.calls.at(-1), {
    method: "updateRepo",
    args: ["AB12CD34", { token: "ghp_new" }],
  });
  assert.deepEqual(toasts, [["Saved the access token"]]);
  assert.ok(form.hasAttribute("hidden"));
  assert.equal(t.input("token").value, "");
});

test("the From GitHub button shows only while GitHub sign-in is on", () => {
  const api = createFakeApi();
  const buttons = (el) =>
    walk(el)
      .filter((n) => n.tag === "button")
      .map((n) => n.textContent);
  assert.deepEqual(buttons(repoForm({ api, toast() {} })), [
    "Register repository",
  ]);
  assert.deepEqual(buttons(repoForm({ api, toast() {}, github: true })), [
    "From GitHub",
    "Register repository",
  ]);
  const ctx = { api, toast() {}, go() {} };
  assert.ok(!buttons(noRepos(ctx)).includes("From GitHub"));
  assert.ok(
    !buttons(noRepos({ ...ctx, session: { authEnabled: false } })).includes(
      "From GitHub",
    ),
  );
  const on = noRepos({ ...ctx, session: { authEnabled: true } });
  assert.ok(buttons(on).includes("From GitHub"));
  assert.match(on.textContent, /pick yours from GitHub/);
});
