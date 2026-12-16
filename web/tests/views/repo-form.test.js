// Tests for views/repo-form.js: the repo forms' input, the read status badge
// and the sign-in and token notices.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { ApiError } from "../../static/js/lib/api.js";
import {
  authFix,
  authNotice,
  linkSignIn,
  isSample,
  needsAttention,
  readBadge,
  readState,
  repoForm,
  repoInput,
  sourceForm,
  tokenForm,
} from "../../static/js/views/repo-form.js";
import { ownText, settle, tipOf, walker } from "../support/helpers.js";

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

const walk = walker(FakeNode);

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createElementNS: (_ns, tag) => new FakeNode(tag),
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
  assert.equal(link.attrs.title, undefined, "no native title");
  assert.equal(tipOf(link), "auth: 401");
  assert.equal(link.className, "read-badge read-alarm tip-host");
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

test("repoForm adds a Cancel button only with onCancel", () => {
  const api = createFakeApi();
  const buttons = (el) =>
    walk(el)
      .filter((n) => n.tag === "button")
      .map((n) => n.textContent);
  assert.deepEqual(buttons(repoForm({ api, toast() {} })), [
    "Register repository",
  ]);
  let cancelled = 0;
  const form = repoForm({ api, toast() {}, onCancel: () => cancelled++ });
  assert.deepEqual(buttons(form), ["Cancel", "Register repository"]);
  walk(form)
    .find((n) => n.textContent === "Cancel")
    .listeners.click();
  assert.equal(cancelled, 1);
});

const refused = (extra = {}) => ({
  hash: "AB12CD34",
  url: GH,
  hasToken: true,
  tokenSource: "login",
  readStatus: "unreadable",
  lastReadError: "repository unreadable: auth",
  ...extra,
});

test("authFix offers a re-login only for auth on a borrowed sign-in token", () => {
  assert.equal(authFix(refused()), "relogin");
  assert.equal(authFix(refused({ tokenSource: "repo" })), "token");
  assert.equal(authFix(refused({ tokenSource: "none" })), null);
  assert.equal(authFix(refused(), { signIn: false }), null);
  for (const reason of ["not_found", "network", "rate_limited", "unsupported"])
    assert.equal(
      authFix(refused({ lastReadError: `repository unreadable: ${reason}` })),
      null,
      reason,
    );
  assert.equal(
    authFix(refused({ readStatus: "ok", lastReadError: null })),
    null,
  );
  assert.equal(authFix(refused({ lastReadError: null })), null);
  assert.equal(authFix(undefined), null);
});

test("authNotice explains a refused sign-in token and links to sign in again", () => {
  const el = authNotice(refused(), {
    next: "#/board?repo=AB12CD34",
    setupHref: "#/settings?repo=AB12CD34",
  });
  assert.equal(el.attrs.role, "status");
  assert.match(el.textContent, /GitHub no longer accepts the sign-in token/);
  assert.match(el.textContent, /token of its own in Repo setup/);
  const links = walk(el).filter((n) => n.tag === "a");
  assert.equal(links.length, 1);
  assert.equal(links[0].textContent, "Sign in to GitHub again");
  assert.equal(
    links[0].attrs.href,
    "/auth/github/login?next=%23%2Fboard%3Frepo%3DAB12CD34",
  );
  assert.ok(!el.textContent.includes("gho_"));
});

test("authNotice points a repo with its own token to Repo setup instead", () => {
  const board = authNotice(refused({ tokenSource: "repo" }), {
    next: "#/board",
    setupHref: "#/settings?repo=AB12CD34",
  });
  const links = walk(board).filter((n) => n.tag === "a");
  assert.deepEqual(
    links.map((a) => [a.textContent, a.attrs.href]),
    [["Open Repo setup", "#/settings?repo=AB12CD34"]],
  );
  assert.ok(!board.textContent.includes("Sign in"));

  const setup = authNotice(refused({ tokenSource: "repo" }), {
    next: "#/settings",
  });
  assert.match(setup.textContent, /Replace the token below/);
  assert.equal(walk(setup).filter((n) => n.tag === "a").length, 0);
});

test("authNotice shows nothing for other read failures", () => {
  for (const repo of [
    refused({ lastReadError: "repository unreadable: not_found" }),
    refused({ lastReadError: "repository unreadable: network" }),
    refused({ readStatus: "ok", lastReadError: null }),
    refused({ tokenSource: "none" }),
  ])
    assert.equal(authNotice(repo, { next: "#/board" }), null);
});

// An imported private repo: GitHub does not show it to a read with no token.
const hidden = (extra = {}) =>
  refused({
    hasToken: false,
    tokenSource: "none",
    lastReadError: "repository unreadable: not_found",
    ...extra,
  });

test("authFix links the sign-in only for not_found on a GitHub repo with no token", () => {
  assert.equal(authFix(hidden()), "link");
  assert.equal(authFix(hidden(), { signIn: false }), "addtoken");
  for (const repo of [
    hidden({ tokenSource: "login" }),
    hidden({ tokenSource: "repo" }),
    hidden({ lastReadError: "repository unreadable: network" }),
    hidden({ readStatus: "ok", lastReadError: null }),
    hidden({ url: "https://gitlab.com/me/demo" }),
  ])
    assert.notEqual(authFix(repo), "link", JSON.stringify(repo));
  assert.equal(authFix(hidden({ tokenSource: "login" })), null);
  assert.equal(authFix(hidden({ url: "https://gitlab.com/me/demo" })), null);
});

test("authNotice offers the sign-in's token to a hidden repo", async () => {
  let linked = 0;
  const el = authNotice(hidden(), {
    next: "#/board",
    setupHref: "#/settings?repo=AB12CD34",
    onLink: async () => linked++,
  });
  assert.equal(el.attrs.role, "status");
  assert.match(el.textContent, /A private repository needs one/);
  assert.match(el.textContent, /read it with your GitHub sign-in/);
  const use = walk(el).find(
    (n) => n.tag === "button" && n.textContent === "Use my GitHub sign-in",
  );
  assert.ok(use);
  assert.deepEqual(
    walk(el)
      .filter((n) => n.tag === "a")
      .map((a) => [a.textContent, a.attrs.href]),
    [["Open Repo setup", "#/settings?repo=AB12CD34"]],
  );
  await use.listeners.click();
  assert.equal(linked, 1);
  assert.notEqual(use.disabled, true);

  const setup = authNotice(hidden(), { next: "#/settings", onLink() {} });
  assert.match(setup.textContent, /token of its own below/);
  assert.equal(walk(setup).filter((n) => n.tag === "a").length, 0);

  const off = authNotice(hidden(), {
    next: "#/board",
    setupHref: "#/settings?repo=AB12CD34",
    signIn: false,
  });
  assert.match(off.textContent, /give it an access token in Repo setup/);
  assert.equal(walk(off).filter((n) => n.tag === "button").length, 0);
});

test("authNotice shows no sign-in link for a repo that has a token", () => {
  for (const repo of [
    hidden({ tokenSource: "login" }),
    hidden({ tokenSource: "repo" }),
  ])
    assert.equal(authNotice(repo, { next: "#/board", onLink() {} }), null);
});

test("a repo whose linked account is deactivated says so and offers a new link", () => {
  const gone = hidden({ linkDeactivated: true });
  const kinds = (el, tag) =>
    walk(el)
      .filter((n) => n.tag === tag)
      .map((n) => n.textContent);
  assert.equal(authFix(gone), "link");
  assert.equal(authFix(gone, { signIn: false }), "addtoken");

  const board = authNotice(gone, { next: "#/board", setupHref: "#/settings" });
  assert.match(board.textContent, /is deactivated on this server/);
  assert.match(board.textContent, /in Repo setup/);
  assert.deepEqual(kinds(board, "button"), ["Use my GitHub sign-in"]);

  const off = authNotice(gone, { next: "#/settings", signIn: false });
  assert.match(off.textContent, /is deactivated on this server/);
  assert.match(off.textContent, /give it an access token below/);
  assert.deepEqual(kinds(off, "button"), []);

  // a public repo still reads: its board is left alone, Repo setup explains
  const open = { ...gone, readStatus: "ok", lastReadError: null };
  assert.equal(
    authNotice(open, { next: "#/board", setupHref: "#/settings" }),
    null,
  );
  assert.match(
    authNotice(open, { next: "#/settings" }).textContent,
    /token of its own below/,
  );
});

test("linkSignIn links the repo and toasts the outcome", async () => {
  const calls = [];
  const toasts = [];
  const toast = (...args) => toasts.push(args);
  const repo = { hash: "AB12CD34", name: "me/demo" };
  await linkSignIn({
    api: { linkLogin: async (hash) => calls.push(hash) },
    toast,
    repo,
  });
  await linkSignIn({
    api: {
      linkLogin: async () => {
        throw new Error("your GitHub sign-in cannot read me/demo");
      },
    },
    toast,
    repo,
  });
  assert.deepEqual(calls, ["AB12CD34"]);
  assert.deepEqual(toasts, [
    ["me/demo now reads with your GitHub sign-in"],
    ["Your GitHub sign-in cannot read me/demo", "error"],
  ]);
});

// A repo a workspace import brought in with no token and no installation.
const imported = (extra = {}) => ({
  hash: "AB12CD34",
  url: GH,
  hasToken: false,
  tokenSource: "none",
  readStatus: "ok",
  lastReadError: null,
  needsRelink: true,
  ...extra,
});

test("a repo to re-link needs attention until the server reads it", () => {
  assert.equal(needsAttention(imported()), true);
  assert.equal(needsAttention(imported({ readStatus: "unknown" })), true);
  assert.equal(needsAttention(imported({ needsRelink: false })), false);
  assert.equal(authFix(imported()), "relink");
  assert.equal(authFix(imported(), { signIn: false }), "relink");
  assert.equal(authFix(imported({ needsRelink: false })), null);
  // a read that names its own fix comes first
  assert.equal(
    authFix(
      imported({
        readStatus: "unreadable",
        lastReadError: "repository unreadable: not_found",
      }),
    ),
    "link",
  );
});

test("authNotice on the board points a repo to re-link to Repo setup", () => {
  const el = authNotice(imported(), {
    next: "#/board",
    setupHref: "#/settings?repo=AB12CD34",
    onToken: () => {},
    appHref: "#/settings/members",
  });
  assert.equal(el.attrs.role, "status");
  assert.match(el.textContent, /workspace import/);
  assert.match(el.textContent, /in Repo setup/);
  assert.deepEqual(
    walk(el)
      .filter((n) => n.tag === "a" || n.tag === "button")
      .map((n) => [n.tag, n.textContent, n.attrs.href]),
    [["a", "Open Repo setup", "#/settings?repo=AB12CD34"]],
  );
});

test("authNotice in Repo setup offers a token and the GitHub App to re-link", () => {
  let opened = 0;
  const el = authNotice(imported(), {
    next: "#/settings",
    onToken: () => opened++,
    appHref: "#/repo/settings/members?repo=AB12CD34",
  });
  assert.match(el.textContent, /Set a token below or link the GitHub App/);
  const [token] = walk(el).filter((n) => n.tag === "button");
  assert.equal(token.textContent, "Add token");
  token.listeners.click();
  assert.equal(opened, 1);
  assert.deepEqual(
    walk(el)
      .filter((n) => n.tag === "a")
      .map((a) => [a.textContent, a.attrs.href]),
    [["Link the GitHub App", "#/repo/settings/members?repo=AB12CD34"]],
  );
  // without either entry, the note alone
  const bare = authNotice(imported(), { next: "#/settings" });
  assert.equal(
    walk(bare).filter((n) => n.tag === "a" || n.tag === "button").length,
    0,
  );
  assert.equal(
    authNotice(imported({ needsRelink: false }), { next: "#/settings" }),
    null,
  );
});

test("a sample repo on the reserved .invalid domain raises no alarm", () => {
  const sample = {
    url: "https://example.invalid/cmj/cardout",
    readStatus: "unreadable",
  };
  assert.equal(isSample(sample), true);
  assert.equal(needsAttention(sample), false);
  for (const url of [
    "https://github.com/cmj/cardout",
    "https://invalid.example.com/x",
    "not a url",
    null,
  ]) {
    assert.equal(isSample({ url }), false, String(url));
    assert.equal(needsAttention({ url, readStatus: "unreadable" }), true);
  }
});
